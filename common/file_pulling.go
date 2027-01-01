/* *********************************************************************
 * This Original Work is copyright of 51 Degrees Mobile Experts Limited.
 * Copyright 2027 51 Degrees Mobile Experts Limited, Davidson House,
 * Forbury Square, Reading, Berkshire, United Kingdom RG1 3EU.
 *
 * This Original Work is licensed under the European Union Public Licence
 * (EUPL) v.1.2 and is subject to its terms as set out below.
 *
 * If a copy of the EUPL was not distributed with this file, You can obtain
 * one at https://opensource.org/licenses/EUPL-1.2.
 *
 * The 'Compatible Licences' set out in the Appendix to the EUPL (as may be
 * amended by the European Commission) shall be deemed incompatible for
 * the purposes of the Work and the provisions of the compatibility
 * clause in Article 5 of the EUPL shall not apply.
 *
 * If using the Work as, or as part of, a network application, by
 * including the attribution notice(s) required under Article 5 of the EUPL
 * in the end user terms of the application under an appropriate heading,
 * such notice(s) shall fulfill the requirements of that article.
 * ********************************************************************* */

package common_go

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/md5"
	cryptorand "crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// pullRandom draws the random time added to each polling interval. It has
// its own source, seeded from crypto/rand, because the global source is not
// seeded by every Go version this module supports, and unseeded servers
// would draw the same times and poll in step.
var (
	pullRandomMu sync.Mutex
	pullRandom   = rand.New(rand.NewSource(randomSeed()))
)

// randomSeed returns a seed read from crypto/rand, or the time if that fails.
func randomSeed() int64 {
	var b [8]byte
	if _, err := cryptorand.Read(b[:]); err != nil {
		return time.Now().UnixNano()
	}
	return int64(binary.LittleEndian.Uint64(b[:]))
}

// randomizationMs returns a random number of milliseconds from 0 up to and
// including maxMs, or 0 when maxMs is 0 or less. A new time is drawn for each
// interval so that servers with the same setting do not poll in step.
func randomizationMs(maxMs int) int {
	if maxMs <= 0 {
		return 0
	}
	pullRandomMu.Lock()
	defer pullRandomMu.Unlock()
	if int64(maxMs) == math.MaxInt64 {
		return int(pullRandom.Int63())
	}
	return int(pullRandom.Int63n(int64(maxMs) + 1))
}

// drawRandomizationMs is the draw the scheduler uses. It is a variable so that
// a test can see the maximum the scheduler passes to it.
var drawRandomizationMs = randomizationMs

// ScheduleFilePulling schedules periodic file pulling based on specified intervals and handles stop signals gracefully.
// It performs an immediate pull on startup if the update-on-start feature is enabled and PullOnStart has not
// already done so. When the loaded data file expects an update after a later date, the first pull waits until then.
func (e *FileUpdater) ScheduleFilePulling(stopCh chan *sync.WaitGroup, reloadFileEvents chan struct{}) {
	nextIterationInMs := e.dataFilePullEveryMs

	// if update on start is enabled and has not run yet, perform the pull immediately
	if e.isUpdateOnStartEnabled && !e.startUpPullDone {
		e.logger.Infof("Updating on start-up")
		next, stop := e.pullUnlessStopped(stopCh, reloadFileEvents)
		if stop != nil {
			stop.Done()
			return
		}
		nextIterationInMs = next
	}

	nextIterationInMs = e.delayBeforeFirstPull(nextIterationInMs)

	for {
		select {
		case wg := <-stopCh:
			wg.Done()
			return
		// interval to perform the pull of updated data, plus a random time
		// up to the randomization maximum
		case <-time.After(time.Duration(nextIterationInMs+drawRandomizationMs(e.randomization)) * time.Millisecond):
			next, stop := e.pullUnlessStopped(stopCh, reloadFileEvents)
			if stop != nil {
				stop.Done()
				return
			}
			nextIterationInMs = next
		}
	}
}

// PullOnStart runs the start-up update, which blocks until the pull has finished and does not announce the new
// file, as the caller loads the data file afterwards. It returns true when a new data file replaced the old one.
// A data file that is already current is not an error, and a failed pull falls back to the local data file. It
// returns an error when the pull failed and there is no local data file to fall back to, or when an update
// callback panicked. A pull that downloaded a new file is left for the caller to report once it has loaded it.
func (e *FileUpdater) PullOnStart() (bool, error) {
	e.startUpPullDone = true
	e.logger.Infof("Updating on start-up")
	_, downloaded, err := e.pull(nil)
	if !downloaded {
		if callbackErr := e.ReportUpdateComplete(pullUpdateStatus(err)); callbackErr != nil {
			return false, callbackErr
		}
	}
	if err == nil || errors.Is(err, ErrFileNotModified) || errors.Is(err, ErrDataNotNewer) ||
		e.HasLocalDataFile() {
		return downloaded, nil
	}
	return false, fmt.Errorf("the update on start-up failed and there is no local data file: %w", err)
}

// CheckDataFile checks that the data file exists. A missing data file is allowed when update on start-up is on,
// as the start-up update downloads it.
func (e *FileUpdater) CheckDataFile() error {
	_, err := os.Stat(e.GetDataFile())
	if err != nil && !(e.isUpdateOnStartEnabled && os.IsNotExist(err)) {
		return fmt.Errorf("failed to get file path: %w", err)
	}
	return nil
}

// HasLocalDataFile reports whether the data file exists.
func (e *FileUpdater) HasLocalDataFile() bool {
	if e.GetDataFile() == "" {
		return false
	}
	_, err := os.Stat(e.GetDataFile())
	return err == nil
}

// earliestDate is the first year taken as a real date. A data file that carries no date reads as year 0.
const earliestDate = 1970

// validDate reports whether a date read from a data file is set.
func validDate(t time.Time) bool {
	return !t.IsZero() && t.Year() >= earliestDate
}

// delayBeforeFirstPull returns the wait before the first scheduled pull. Polling does not start before the date
// the data file expects an update, so that date replaces the regular interval. A longer wait that the server asked
// for is kept.
func (e *FileUpdater) delayBeforeFirstPull(delayMs int) int {
	untilMs, ok := e.msUntilNextUpdate()
	if ok && (delayMs == e.dataFilePullEveryMs || untilMs > delayMs) {
		return untilMs
	}
	return delayMs
}

// msUntilNextUpdate returns the milliseconds until the date the data file expects an update, and false when the
// data file gives no date or the date has passed.
func (e *FileUpdater) msUntilNextUpdate() (int, bool) {
	if e.nextUpdate == nil {
		return 0, false
	}
	next := e.nextUpdate()
	if !validDate(next) {
		return 0, false
	}
	until := time.Until(next)
	if until <= 0 {
		return 0, false
	}
	ms := until / time.Millisecond
	if ms > math.MaxInt32 {
		return math.MaxInt32, true
	}
	return int(ms), true
}

// ifModifiedSince returns the date sent as If-Modified-Since, which is the published date of the data the engine
// has loaded. It returns nil when that date is not known, and the request then has no such header.
func (e *FileUpdater) ifModifiedSince() *time.Time {
	if e.publishedDate == nil {
		return nil
	}
	published := e.publishedDate()
	if !validDate(published) {
		return nil
	}
	published = published.UTC()
	return &published
}

// productName is the name the Distributor gives the product of the data file the engine has loaded,
// or an empty string when the engine names none.
func (e *FileUpdater) productName() string {
	if e.product == nil {
		return ""
	}
	return e.product()
}

// engineLabel names the engine in log messages.
func (e *FileUpdater) engineLabel() string {
	if e.engineName == "" {
		return "Engine"
	}
	return e.engineName
}

// pullUnlessStopped makes one pull and returns the time in milliseconds before
// the next. A stop that arrives while the pull runs cancels its request, so a
// stop does not wait for a large data file to download, and is returned once
// the pull has ended for the caller to answer.
func (e *FileUpdater) pullUnlessStopped(
	stopCh chan *sync.WaitGroup,
	reloadFileEvents chan struct{}) (int, *sync.WaitGroup) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int, 1)
	go func() { done <- e.pullRecovering(ctx, reloadFileEvents) }()
	select {
	case next := <-done:
		return next, nil
	case stop := <-stopCh:
		cancel()
		<-done
		return 0, stop
	}
}

// pullRecovering makes one pull and returns the time in milliseconds before
// the next. A panic in the pull is logged and the next pull comes after the
// polling interval, so one failed pull does not end automatic updates. A pull
// that ends without new data is reported to the update callbacks, and one
// that downloaded a new file is reported by the engine once it has loaded it.
func (e *FileUpdater) pullRecovering(ctx context.Context, reloadFileEvents chan struct{}) (nextMs int) {
	defer func() {
		if r := recover(); r != nil {
			e.logUnhandledError(fmt.Errorf("panic: %v", r))
			nextMs = e.dataFilePullEveryMs
			e.reportPolled(ctx, UpdateUnknownError)
		}
	}()
	var downloaded bool
	var err error
	nextMs, downloaded, err = e.pullWith(ctx, reloadFileEvents)
	if !downloaded {
		e.reportPolled(ctx, pullUpdateStatus(err))
	}
	return nextMs
}

// reportPolled reports a pull made by update polling to the update callbacks,
// unless a stop ended it, and logs a callback's panic with the error table's
// last row.
func (e *FileUpdater) reportPolled(ctx context.Context, status UpdateStatus) {
	if ctx.Err() != nil {
		return
	}
	if err := e.ReportUpdateComplete(status); err != nil {
		e.logUnhandledError(err)
	}
}

// pull does one pull and returns the time in milliseconds before the next one, whether a new data file replaced
// the old one, and the error that stopped it. The new file is announced on reloadFileEvents, unless the file
// watcher does that or the channel is nil.
func (e *FileUpdater) pull(reloadFileEvents chan struct{}) (int, bool, error) {
	return e.pullWith(context.Background(), reloadFileEvents)
}

// pullWith does one pull as pull does, with its request ended when ctx is.
// A pull that ctx ended is not logged as a failure.
func (e *FileUpdater) pullWith(ctx context.Context, reloadFileEvents chan struct{}) (int, bool, error) {
	e.pullMu.Lock()
	defer e.pullMu.Unlock()
	return e.pullFrom(ctx, e.dataFileUrl, reloadFileEvents, true)
}

// CheckURL makes one check for an update that an application asked for. It requests url, whatever the automatic
// update settings are, and calls load once a newer data file has replaced the old one. It returns the status the
// check ended with, for the engine to report, and the error of a check that failed, which is not logged because the
// caller gets it. A check waits for a pull that is running, and ends when ctx does. It is for the engine, whose
// CheckForUpdate an application calls.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/features/data-updates.md#programmatic-update
func (e *FileUpdater) CheckURL(ctx context.Context, url string, load func() (UpdateStatus, error)) (UpdateStatus, error) {
	e.pullMu.Lock()
	defer e.pullMu.Unlock()
	if err := ctx.Err(); err != nil {
		return UpdateUnknownError, err
	}
	_, downloaded, err := e.pullFrom(ctx, url, nil, false)
	if downloaded {
		return load()
	}
	status := pullUpdateStatus(err)
	if status == UpdateNotNeeded {
		return status, nil
	}
	return status, err
}

// distributorHost is the host of the 51Degrees Distributor.
const distributorHost = "distributor.51degrees.com"

// IsDistributorURLWithoutKey says whether url is the 51Degrees Distributor's and holds no license key. The
// Distributor answers only requests with a key, so a check an application asks for treats that as no URL.
func IsDistributorURLWithoutKey(url string) bool {
	parsed, err := neturl.Parse(url)
	return err == nil && strings.EqualFold(parsed.Hostname(), distributorHost) &&
		len(LicenseKeysInURL(url)) == 0
}

// CheckError is a failed check whose error goes to the caller. Its message is that of the specification's error
// table, which includes the detail of the error it wraps.
type CheckError struct {
	// Message is the message of the error table.
	Message string
	// Err is the error that ended the check.
	Err error
}

func (c *CheckError) Error() string { return c.Message }

// Unwrap returns the error that ended the check.
func (c *CheckError) Unwrap() error { return c.Err }

// How often the header of a downloaded file is read, as a load of the data file is tried, because another process
// can hold the file for a moment.
const headerReadTries = 10

// headerReadWait is the wait between those tries. It is a variable so that a test does not wait.
var headerReadWait = 200 * time.Millisecond

// wantsDownload says whether the file downloaded to path is to replace the data file. A file whose header gives a
// published date replaces it when that date is later than that of the loaded data, or the loaded data has none. The
// result is false with an error when the header cannot be read, and true when the engine has no way to read one.
func (e *FileUpdater) wantsDownload(path string) (bool, error) {
	if e.filePublishedDate == nil {
		return true, nil
	}
	published, err := e.filePublishedDate(path)
	for tries := 1; err != nil; tries++ {
		if tries == headerReadTries {
			return false, &headerError{err}
		}
		time.Sleep(headerReadWait)
		published, err = e.filePublishedDate(path)
	}
	if !validDate(published) || e.publishedDate == nil {
		return true, nil
	}
	loaded := e.publishedDate()
	return !validDate(loaded) || published.After(loaded), nil
}

// headerError is a downloaded file whose header could not be read.
type headerError struct{ err error }

func (h *headerError) Error() string { return h.err.Error() }
func (h *headerError) Unwrap() error { return h.err }

// pullFrom does one pull from url. With logErrors a failure is logged, and otherwise the error returned has the
// message that would have been logged. The caller holds pullMu.
func (e *FileUpdater) pullFrom(ctx context.Context, url string, reloadFileEvents chan struct{},
	logErrors bool) (int, bool, error) {
	// failed gives the error of a failure the error table has a row for.
	failed := func(message string, err error) error {
		if logErrors {
			e.logCheckError(message)
			return err
		}
		return &CheckError{Message: message, Err: err}
	}
	e.logger.Infof("Checking for update")

	// The download is written next to the data file, so without a data file
	// path there is nowhere to put it.
	if e.GetDataFile() == "" {
		return e.GetDataFilePullEveryMs(), false, failed(fmt.Sprintf("The data file '%s' is checking for "+
			"updates but does not have a temporary file path configured.", e.engineLabel()), ErrNoDataFileProvided)
	}

	since := e.ifModifiedSince()

	e.logger.Infof("Checking for update from '%s' for Engine '%s'",
		MaskLicenseKeysIn(url, LicenseKeysInURL(url)), e.engineLabel())

	// The download goes to a temp file next to the data file and is renamed over it, so the
	// engine only ever sees the complete old file or the complete new one. The messages that
	// follow name the URL whose response they report.
	fileResponse, shown, err := doProductDataFileRequest(ctx, url, e.logger,
		since, e.GetDataFile(), e.productName, e.engineLabel())
	if err != nil {
		if ctx.Err() != nil {
			return e.GetDataFilePullEveryMs(), false, err
		}
		if errors.Is(err, ErrFileNotModified) {
			e.logger.Infof("No data newer than %s found at '%s' for Engine '%s'",
				formatSince(since), shown, e.engineLabel())
			return e.GetDataFilePullEveryMs(), false, err
		}
		if !logErrors {
			if message, ok := e.pullErrorMessage(err, shown); ok {
				err = failed(message, err)
			}
			return e.GetDataFilePullEveryMs(), false, err
		}
		e.logPullError(err, shown)
		if fileResponse != nil && fileResponse.retryAfter > 0 {
			e.logger.Printf("received retry-after, retrying after %d seconds", fileResponse.retryAfter)
			// retry after the specified time
			return fileResponse.retryAfter * 1000, false, err
		}
		e.logger.Printf("retrying after the polling interval")
		return e.GetDataFilePullEveryMs(), false, err
	}

	e.logger.Infof("Downloaded new data from '%s' for Engine '%s'", shown, e.engineLabel())

	// The published date in the header decides whether the download is
	// loaded, because a file's times do not say how old its data is.
	wanted, err := e.wantsDownload(fileResponse.path)
	if err != nil {
		os.Remove(fileResponse.path)
		return e.GetDataFilePullEveryMs(), false, failed(fmt.Sprintf("An error occurred when reading the "+
			"header of a new data file for engine '%s' after %d tries. Error detail: %v",
			e.engineLabel(), headerReadTries, err), err)
	}
	if !wanted {
		os.Remove(fileResponse.path)
		e.logger.Infof("The data downloaded from '%s' for Engine '%s' was not published after the data "+
			"loaded, so it is not loaded", shown, e.engineLabel())
		return e.GetDataFilePullEveryMs(), false, ErrDataNotNewer
	}

	err = os.Rename(fileResponse.path, e.GetDataFile())
	if err != nil {
		os.Remove(fileResponse.path)
		return e.GetDataFilePullEveryMs(), false, failed(fmt.Sprintf("An error occurred when copying a data "+
			"file to replace the existing one at '%s'. Error detail: %v", e.GetDataFile(), err), &renameError{err})
	}
	e.logger.Printf("data file written successfully: %d bytes", fileResponse.size)

	if reloadFileEvents != nil && !e.isFileWatcherEnabled {
		// use the chan for reload the file and reload manager
		reloadFileEvents <- struct{}{}
	}

	if !e.fileSynced {
		e.fileSynced = true
	}

	timestamp := time.Now().UTC()
	e.SetLastModificationTimestamp(&timestamp)
	e.totalFilePulls++

	// reset nextIterationInMs
	return e.dataFilePullEveryMs, true, nil
}

// formatSince writes the date a pull asked for newer data than, for the log.
func formatSince(since *time.Time) string {
	if since == nil {
		return "the current data"
	}
	return since.UTC().Format(time.RFC3339)
}

// logPullError logs a failed pull as the specification's error table gives it,
// which follows .NET. A failure the table has a row for is logged at Error as
// "Error during check for data update", followed by the row's message, which
// names url, and any other failure at Error with the table's last row.
func (e *FileUpdater) logPullError(err error, url string) {
	if message, ok := e.pullErrorMessage(err, url); ok {
		e.logCheckError(message)
		return
	}
	e.logUnhandledError(err)
}

// logCheckError logs a failure the error table has a row for.
func (e *FileUpdater) logCheckError(message string) {
	e.logger.Errorf("Error during check for data update. %s", message)
}

// logUnhandledError logs a failure the error table has no row for.
func (e *FileUpdater) logUnhandledError(err error) {
	e.logger.Errorf("An unhandled error occurred while checking for automatic updates for engine '%s'. "+
		"Error detail: %v", e.engineLabel(), err)
}

// pullErrorMessage gives the error table's message for a failed pull, naming
// url, the masked URL of the request that failed, and false for a failure the
// table has no row for.
func (e *FileUpdater) pullErrorMessage(err error, url string) (string, bool) {
	var pe *pullError
	if !errors.As(err, &pe) {
		return "", false
	}
	engine := e.engineLabel()
	switch pe.kind {
	case pullConnect, pullRead:
		return fmt.Sprintf("Error accessing data update service at '%s' for engine '%s'. Error detail: %v",
			url, engine, pe.err), true
	case pullTooManyRequests:
		return fmt.Sprintf("Too many requests to '%s' for engine '%s'", url, engine), true
	case pullForbidden:
		return fmt.Sprintf("Access denied to data update service at '%s' for engine '%s'", url, engine), true
	case pullStatus:
		return fmt.Sprintf("HTTP status code '%d' from data update service at '%s' for engine '%s'",
			pe.status, url, engine), true
	case pullProductChoice:
		return fmt.Sprintf("Product '%s' is not offered by data update service at '%s' for engine '%s'. "+
			"Products offered: '%s'", pe.product, url, engine, strings.Join(pe.products, productSeparator)), true
	case pullIntegrity:
		// The table, as .NET, has no space after the engine's name.
		return fmt.Sprintf("Integrity check failed. MD5 hash in HTTP response '%s' for '%s'data update does "+
			"not match calculated hash for the downloaded file '%s'.", pe.expectedMD5, engine, pe.actualMD5), true
	}
	return "", false
}

// pullUpdateStatus gives the status a pull that ended with err reports, being
// that of the error table row its log message comes from, and the unknown
// error for a failure the table has no row for.
// See https://github.com/51Degrees/specifications/blob/6570727d2af6967390d3c4fbec77b9cf0540d3f3/pipeline-specification/features/data-updates.md#errors
func pullUpdateStatus(err error) UpdateStatus {
	if errors.Is(err, ErrFileNotModified) || errors.Is(err, ErrDataNotNewer) {
		return UpdateNotNeeded
	}
	if errors.Is(err, ErrNoDataFileProvided) {
		return UpdateTempPathNotSet
	}
	var re *renameError
	if errors.As(err, &re) {
		return UpdateCannotRename
	}
	var pe *pullError
	if errors.As(err, &pe) {
		switch pe.kind {
		case pullConnect, pullRead, pullStatus, pullProductChoice:
			return UpdateHTTPSError
		case pullTooManyRequests:
			return UpdateTooManyRequests
		case pullForbidden:
			return UpdateForbidden
		case pullIntegrity:
			return UpdateMD5ValidationFailed
		}
	}
	return UpdateUnknownError
}

// renameError is a download that could not replace the data file.
type renameError struct{ err error }

func (r *renameError) Error() string { return r.err.Error() }
func (r *renameError) Unwrap() error { return r.err }

// pullErrorKind says which step of a pull failed, which decides the log message.
type pullErrorKind int

const (
	pullConnect pullErrorKind = iota
	// pullRead is a download that ended before the whole file arrived, which
	// the table gives the same row as pullConnect, as .NET does.
	pullRead
	pullDownload
	pullTooManyRequests
	pullForbidden
	pullStatus
	pullIntegrity
	pullWrite
	// pullProductChoice is a 300 (Multiple Choices) response that does not
	// offer the product of the data file.
	pullProductChoice
)

// pullError is an error from a pull tagged with the step that failed. Its text is the text of the error it wraps.
type pullError struct {
	kind pullErrorKind
	err  error
	// status is the HTTP status code of a pullStatus failure.
	status int
	// expectedMD5 and actualMD5 are the hashes of a pullIntegrity failure,
	// the first as the response gave it and the second as read from the file.
	expectedMD5 string
	actualMD5   string
	// product is the product of the data file and products are those the
	// response offered, of a pullProductChoice failure.
	product  string
	products []string
}

func (p *pullError) Error() string { return p.err.Error() }
func (p *pullError) Unwrap() error { return p.err }

func newPullError(kind pullErrorKind, err error) error {
	return &pullError{kind: kind, err: err}
}

// FileResponse represents the response obtained from a file request: the path of the temp file
// holding the uncompressed data and its size, or the retry interval when the server asked to wait.
type FileResponse struct {
	path       string
	size       int64
	retryAfter int
}

// tempFilePattern names the file a pull is streamed into, next to the data file. It carries the data
// file's name so that updaters sharing a directory never touch each other's downloads.
func tempFilePattern(dataFile string) string {
	return "." + filepath.Base(dataFile) + ".pull-*"
}

// doDataFileRequest performs an HTTP GET request to fetch a data file and handles retries, caching, and decompression.
// It accepts a URL, a logger for logging messages, an optional timestamp for conditional requests, and the data file
// path: the body is streamed into a temp file in that file's directory, decompressed on the fly while the MD5 of the
// raw body is computed, so a multi-gigabyte data file needs no extra RAM. The directory needs free space for a second
// copy of the data file until the caller renames the temp file over it.
// Returns a FileResponse with the temp file path or an error if the request fails or conditions are not met.
func doDataFileRequest(ctx context.Context, url string, logger *LogWrapper, timestamp *time.Time,
	dataFile string) (*FileResponse, error) {
	response, _, err := doProductDataFileRequest(ctx, url, logger, timestamp, dataFile, noProduct, "Engine")
	return response, err
}

// noProduct names no product of the loaded data file.
func noProduct() string { return "" }

// doProductDataFileRequest fetches a data file as doDataFileRequest does, and also returns the URL of
// the request whose response it reports, with its license keys masked, for the messages that follow.
//
// When the server answers 300 (Multiple Choices), which the Distributor does for license keys that
// hold several products, and neither url nor the address that answered names a product, the request
// is made again to the address that answered, with the product of the loaded data file added to its
// query. product gives that product, and is called only then. Only the product is taken from the
// response, and the Location header is never followed. A request that names a product, which is a
// configured product, is not repeated, so its 300 is the error of any other response. engine names
// the engine in the messages logged.
// See https://github.com/51Degrees/specifications/blob/1651a6449e746bc33260e43c2d15610710f15375/pipeline-specification/features/data-updates.md#license-keys-with-several-products
func doProductDataFileRequest(ctx context.Context, url string, logger *LogWrapper, timestamp *time.Time,
	dataFile string, product func() string, engine string) (*FileResponse, string, error) {
	removeStaleTempFiles(dataFile, logger)

	// An error net/http raises names the URL, so its license keys are masked.
	keys := LicenseKeysInURL(url)
	shown := MaskLicenseKeysIn(url, keys)
	client := newDataFileClient()
	resp, err := getDataFile(ctx, client, url, timestamp, keys)
	if err != nil {
		return nil, shown, err
	}
	if resp.StatusCode == http.StatusMultipleChoices {
		// After a redirect, the address that answered 300 is the URL of the first request.
		first := answeredBy(resp, url)
		keys = append(keys, LicenseKeysInURL(first)...)
		shown = MaskLicenseKeysIn(first, keys)
		var products []string
		listed := false
		if !namesProduct(url) && !namesProduct(first) {
			products, listed = productsOffered(resp)
		}
		if listed {
			resp.Body.Close()
			chosen, err := chooseProduct(product(), products, keys)
			if err != nil {
				return nil, shown, err
			}
			withProduct, err := urlWithProduct(first, chosen)
			if err != nil {
				return nil, shown, newPullError(pullConnect, MaskLicenseKeysInError(err, keys))
			}
			logger.Infof("Requesting product '%s' from '%s' for Engine '%s'", chosen, shown, engine)
			// The second request is logged as the first is, and the messages after it name it.
			shown = MaskLicenseKeysIn(withProduct, keys)
			logger.Infof("Checking for update from '%s' for Engine '%s'", shown, engine)
			resp, err = getDataFile(ctx, client, withProduct, timestamp, keys)
			if err != nil {
				return nil, shown, err
			}
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		return nil, shown, ErrFileNotModified
	}

	//handle retry after
	if resp.StatusCode == http.StatusTooManyRequests {
		retryAfter := resp.Header.Get("Retry-After")
		retryAfterSeconds, err := strconv.Atoi(retryAfter)
		if err != nil || len(retryAfter) == 0 {
			return nil, shown, newPullError(pullTooManyRequests,
				fmt.Errorf("failed to parse Retry-After header: %v", err))
		}

		return &FileResponse{
			retryAfter: retryAfterSeconds,
		}, shown, newPullError(pullTooManyRequests, fmt.Errorf("retrying after %d seconds", retryAfterSeconds))
	}

	if resp.StatusCode == http.StatusForbidden {
		return nil, shown, newPullError(pullForbidden, errors.New(resp.Status))
	}

	if resp.StatusCode != http.StatusOK {
		return nil, shown, &pullError{
			kind:   pullStatus,
			err:    errors.New(resp.Status),
			status: resp.StatusCode,
		}
	}

	// the MD5 header covers the raw body, compressed or not, so hash everything read from it
	hash := md5.New()
	received := &readRecorder{r: resp.Body}
	body := bufio.NewReader(io.TeeReader(received, hash))

	// check if the response is compressed
	// if it is, decompress it
	head, _ := body.Peek(512)
	var fileBytes io.Reader = body
	if isGzip(http.DetectContentType(head)) {
		fileBytes, err = gzip.NewReader(body)
		if received.err != nil {
			return nil, shown, newPullError(pullRead, received.err)
		}
		if err != nil {
			return nil, shown, newPullError(pullDownload, fmt.Errorf("failed to decompress file: %v", err))
		}
	}

	tempFile, err := os.CreateTemp(filepath.Dir(dataFile), tempFilePattern(dataFile))
	if err != nil {
		return nil, shown, newPullError(pullWrite, fmt.Errorf("failed to create temp file: %v", err))
	}
	size, err := writeDataFile(tempFile, fileBytes, received, dataFile)
	if err == nil {
		contentMD5 := resp.Header.Get("Content-MD5")
		if len(contentMD5) > 0 {
			if actual := hex.EncodeToString(hash.Sum(nil)); actual != contentMD5 {
				err = &pullError{
					kind:        pullIntegrity,
					err:         errors.New("MD5 validation failed"),
					expectedMD5: contentMD5,
					actualMD5:   actual,
				}
			}
		} else {
			logger.Warnf("No MD5 hash included in data update response for '%s'. "+
				"Unable to verify data integrity", shown)
		}
	}
	if err != nil {
		os.Remove(tempFile.Name())
		return nil, shown, err
	}

	return &FileResponse{
		path:       tempFile.Name(),
		size:       size,
		retryAfter: 0,
	}, shown, nil
}

// redirectLimit is the most redirects that one check for an update follows, over all its requests.
const redirectLimit = 20

// dataFileTransport, when a test sets it, makes the requests of each check for an update in place
// of the transport of http.DefaultClient.
var dataFileTransport http.RoundTripper

// newDataFileClient returns the HTTP client for one check for an update. It is a copy of
// http.DefaultClient, so a program's own transport, timeout and cookie jar there still apply, with
// its own redirect policy. It follows a 301, 302, 303, 307 or 308 response up to redirectLimit times
// over all the requests of the check, and never from an https address to an http address. A
// redirect it does not follow is returned as the response, which is then the error of any other
// response. net/http never follows a 300 (Multiple Choices) response, so its Location header is not
// requested.
// See https://github.com/51Degrees/specifications/blob/1651a6449e746bc33260e43c2d15610710f15375/pipeline-specification/features/data-updates.md#license-keys-with-several-products
func newDataFileClient() *http.Client {
	client := *http.DefaultClient
	if dataFileTransport != nil {
		client.Transport = dataFileTransport
	}
	followed := 0
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		from := via[len(via)-1].URL
		if followed >= redirectLimit || (from.Scheme == "https" && req.URL.Scheme == "http") {
			return http.ErrUseLastResponse
		}
		followed++
		return nil
	}
	return &client
}

// foundLicenseKeyMinimumCharacters is the shortest value found in an error that is masked as a
// license key. Each one is masked wherever it appears in the message, so a shorter value, which is
// no license key, would mask those characters in every word.
const foundLicenseKeyMinimumCharacters = 5

// getDataFile makes the GET request for a data file with client, with If-Modified-Since when timestamp
// is given. The caller closes the body of the response.
func getDataFile(ctx context.Context, client *http.Client, url string, timestamp *time.Time,
	keys []string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, newPullError(pullConnect, MaskLicenseKeysInError(err, keys))
	}

	if timestamp != nil {
		req.Header.Set("If-Modified-Since", timestamp.UTC().Format(http.TimeFormat))
	}

	resp, err := client.Do(req)
	if err != nil {
		// The error names the URL of the request that failed, which after a redirect is the
		// address it named, and may quote a Location header that could not be parsed, so the
		// keys of every address its text names are masked too.
		found := licenseKeysInText(err.Error())
		var urlErr *neturl.Error
		if errors.As(err, &urlErr) {
			found = append(found, LicenseKeysInURL(urlErr.URL)...)
		}
		for _, key := range found {
			if len(key) >= foundLicenseKeyMinimumCharacters {
				keys = append(keys, key)
			}
		}
		return nil, newPullError(pullConnect, MaskLicenseKeysInError(err, keys))
	}
	return resp, nil
}

// productParameter is the query parameter of a Distributor URL that names the product.
const productParameter = "Product"

// productSeparator is written between the products offered in a message.
const productSeparator = ","

// productNameCharacters is the longest product name taken from a response.
const productNameCharacters = 64

// productsOfferedCount is the most products taken from a response.
const productsOfferedCount = 32

// productChoiceBytes is the most that is read of a 300 (Multiple Choices) response.
const productChoiceBytes = 1 << 20

// availableUrisName names the list in the body of the 300 (Multiple Choices) response the Distributor
// gives for a license key that holds several products, which holds one URI for each product, with
// the product as its Product parameter. The name is matched by exact case.
const availableUrisName = "AvailableUris"

// productsOffered reads the products a 300 (Multiple Choices) response offers, being the Product
// parameter of each URI in its AvailableUris list, in the order of the response. An entry that is
// not a string, a URI with no Product, or one whose Product is not a product name, is left out, and
// the first productsOfferedCount products are kept. It reports false when the body is not a JSON
// object with an AvailableUris list, or when the list gives no product.
func productsOffered(resp *http.Response) ([]string, bool) {
	body, err := io.ReadAll(io.LimitReader(resp.Body, productChoiceBytes))
	if err != nil {
		return nil, false
	}
	// A map keeps the exact case of each name, where decoding into a struct would match any case.
	var fields map[string]json.RawMessage
	var entries []json.RawMessage
	if json.Unmarshal(body, &fields) != nil || json.Unmarshal(fields[availableUrisName], &entries) != nil ||
		len(entries) == 0 {
		return nil, false
	}
	var offered []string
	for _, entry := range entries {
		var uri string
		if json.Unmarshal(entry, &uri) != nil {
			continue
		}
		parsed, err := neturl.Parse(uri)
		if err != nil {
			continue
		}
		if name := queryValue(parsed, productParameter); isProductName(name) {
			offered = append(offered, name)
			if len(offered) == productsOfferedCount {
				break
			}
		}
	}
	return offered, len(offered) > 0
}

// isProductName reports whether name is one to productNameCharacters letters, digits, '_', '-' and
// '.', which is all a product name holds.
func isProductName(name string) bool {
	if name == "" || len(name) > productNameCharacters {
		return false
	}
	for _, c := range name {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '_', c == '-', c == '.':
		default:
			return false
		}
	}
	return true
}

// chooseProduct returns the product offered that is product, whatever its case, as the response wrote
// it. When product is empty or is not offered, it returns an error that holds the products offered.
func chooseProduct(product string, offered []string, keys []string) (string, error) {
	if product != "" {
		for _, name := range offered {
			if strings.EqualFold(name, product) {
				return name, nil
			}
		}
	}
	masked := make([]string, 0, len(offered))
	for _, name := range offered {
		masked = append(masked, MaskLicenseKeysIn(name, keys))
	}
	return "", &pullError{
		kind: pullProductChoice,
		err: fmt.Errorf("product '%s' is not offered, the products offered being '%s'",
			product, strings.Join(masked, productSeparator)),
		status:   http.StatusMultipleChoices,
		product:  product,
		products: masked,
	}
}

// urlWithProduct returns rawURL with product added to the end of its query as its one Product
// parameter. Any Product parameter it has, whatever the case or escaping of its name, is removed,
// and the other parameters are kept as they are written, in their order.
func urlWithProduct(rawURL string, product string) (string, error) {
	parsed, err := neturl.Parse(rawURL)
	if err != nil {
		return "", err
	}
	var kept []string
	for _, pair := range queryPairs(parsed.RawQuery) {
		if !isProductPair(pair) {
			kept = append(kept, pair)
		}
	}
	parsed.RawQuery = strings.Join(
		append(kept, productParameter+"="+neturl.QueryEscape(product)), "&")
	return parsed.String(), nil
}

// queryPairs splits a query as it is written into its pairs, empty ones included, and gives none for
// an empty query.
func queryPairs(rawQuery string) []string {
	if rawQuery == "" {
		return nil
	}
	return strings.Split(rawQuery, "&")
}

// isProductPair reports whether a pair of a query as it is written is a Product parameter, whatever
// the case or escaping of its name.
func isProductPair(pair string) bool {
	name, _, _ := strings.Cut(pair, "=")
	if unescaped, err := neturl.QueryUnescape(name); err == nil {
		name = unescaped
	}
	return strings.EqualFold(name, productParameter)
}

// queryValue returns the value of the first parameter of u called name, whatever its case, in the
// order the query is written. A pair whose escaping does not decode is passed over.
func queryValue(u *neturl.URL, name string) string {
	for _, pair := range queryPairs(u.RawQuery) {
		key, value, _ := strings.Cut(pair, "=")
		key, keyErr := neturl.QueryUnescape(key)
		value, valueErr := neturl.QueryUnescape(value)
		if keyErr == nil && valueErr == nil && strings.EqualFold(key, name) {
			return value
		}
	}
	return ""
}

// namesProduct reports whether rawURL has a Product parameter with a value, whatever the case or
// escaping of its name, taking the value as it is written. A request to such a URL asks for a
// configured product.
func namesProduct(rawURL string) bool {
	parsed, err := neturl.Parse(rawURL)
	if err != nil {
		return false
	}
	for _, pair := range queryPairs(parsed.RawQuery) {
		if _, value, _ := strings.Cut(pair, "="); value != "" && isProductPair(pair) {
			return true
		}
	}
	return false
}

// answeredBy returns the address that gave resp, which is url unless the client followed a redirect.
func answeredBy(resp *http.Response, url string) string {
	if resp.Request == nil || resp.Request.Response == nil || resp.Request.URL == nil {
		return url
	}
	return resp.Request.URL.String()
}

// writeDataFile copies the uncompressed data into the temp file, flushes the file to disk and gives it the
// data file's permissions (0644 for a new data file). The copy reads the response to its end, as the gzip
// reader reads every gzip stream up to the end of its input, so the MD5 hash covers the whole body.
// received says whether a failed copy stopped on reading the response, rather than on decompressing the
// data or writing the file.
func writeDataFile(tempFile *os.File, data io.Reader, received *readRecorder,
	dataFile string) (int64, error) {
	unpacked := &readRecorder{r: data}
	size, err := io.Copy(tempFile, unpacked)
	if err != nil {
		tempFile.Close()
		if received.err != nil {
			return 0, newPullError(pullRead, received.err)
		}
		if unpacked.err != nil {
			return 0, newPullError(pullDownload, fmt.Errorf("failed to decompress file: %v", unpacked.err))
		}
		return 0, newPullError(pullWrite, fmt.Errorf("failed to write temp file: %v", err))
	}
	// a rename after a power loss must not leave an empty data file behind
	if err = tempFile.Sync(); err != nil {
		tempFile.Close()
		return 0, newPullError(pullWrite, fmt.Errorf("failed to flush temp file: %v", err))
	}
	if err = tempFile.Close(); err != nil {
		return 0, newPullError(pullWrite, fmt.Errorf("failed to close temp file: %v", err))
	}
	mode := os.FileMode(0644)
	if info, statErr := os.Stat(dataFile); statErr == nil {
		mode = info.Mode().Perm()
	}
	if err = os.Chmod(tempFile.Name(), mode); err != nil {
		return 0, newPullError(pullWrite, fmt.Errorf("failed to set temp file permissions: %v", err))
	}
	return size, nil
}

// readRecorder keeps the first error, other than the end of the data, that
// reading the response gave, so a download cut short is told apart from a
// file that could not be written or decompressed.
type readRecorder struct {
	r   io.Reader
	err error
}

func (rr *readRecorder) Read(p []byte) (int, error) {
	n, err := rr.r.Read(p)
	if err != nil && err != io.EOF && rr.err == nil {
		rr.err = err
	}
	return n, err
}

// removeStaleTempFiles deletes temp files a previous pull of this data file left behind, for example after
// the process was killed mid-download; otherwise every interrupted pull keeps a copy of the data file on disk.
func removeStaleTempFiles(dataFile string, logger *LogWrapper) {
	stale, _ := filepath.Glob(filepath.Join(filepath.Dir(dataFile), tempFilePattern(dataFile)))
	for _, path := range stale {
		if err := os.Remove(path); err != nil {
			logger.Printf("failed to remove stale temp file %s: %v", path, err)
		} else {
			logger.Printf("removed stale temp file %s", path)
		}
	}
}

// isGzip checks if the given content type corresponds to a Gzip-compressed format. Returns true if it matches.
func isGzip(contentType string) bool {
	return contentType == "application/gzip" || contentType == "application/x-gzip"
}

// validateMd5 compares a given MD5 hash for a byte slice and returns true if they match or an error if hashing fails.
func validateMd5(val []byte, hash string) (bool, error) {
	h := md5.New()
	_, err := h.Write(val)
	if err != nil {
		return false, err
	}

	strVal := hex.EncodeToString(h.Sum(nil))

	return strVal == hash, nil
}
