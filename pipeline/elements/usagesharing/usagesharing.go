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

// Package usagesharing implements the Usage Sharing Element, which shares
// anonymized request data with 51Degrees to help improve its products.
//
// Processing is fast: each request's data is placed on a bounded queue and a
// background goroutine batches entries into a GZip-compressed XML payload and
// sends it, pausing after repeated failed sends. Identical Evidence is shared
// at most once in each repeat Evidence interval, and all errors are logged
// without disrupting the Pipeline. Every record carries the element's process
// identifier, and the values that do not change while the element lives are
// written to its first record and again once each hour after that.
//
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/pipeline-elements/usage-sharing-element.md
package usagesharing

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/xml"
	"fmt"
	"hash/fnv"
	"io"
	"math/rand"
	"net"
	"net/http"
	"reflect"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/sequence"
)

// DataKey is the identifier for the Usage Sharing Element. It produces no
// Element Data.
const DataKey = "share-usage"

// Defaults from the usage-sharing specification.
const (
	DefaultShareURL        = "https://devices-v4.51degrees.com/new.ashx"
	DefaultMinEntries      = 50
	DefaultMaxQueueSize    = 1000
	DefaultAddTimeout      = 5 * time.Millisecond
	DefaultTakeTimeout     = 100 * time.Millisecond
	DefaultSharePercentage = 1.0
	DefaultRepeatInterval  = 20 * time.Minute
	apiVersion             = "4.0" // fallback when the build version is unavailable
	productName            = "Pipeline"
	maxValueLength         = 10000
)

type config struct {
	shareAllEvidence  bool
	blockedHeaders    map[string]struct{}
	sharePercentage   float64
	minEntries        int
	maxQueueSize      int
	addTimeout        time.Duration
	takeTimeout       time.Duration
	shareURL          string
	repeatInterval    time.Duration
	recovery          recoveryConfig
	trackSession      bool
	sessionCookieName string
	// err refuses a configuration that cannot work, when the element is
	// added to a Pipeline.
	err error
}

// Element is the Usage Sharing Element.
type Element struct {
	*core.BaseElement
	cfg        config
	httpClient *http.Client

	queue chan *record
	stop  chan struct{}
	wg    sync.WaitGroup

	tracker  *tracker
	rngMu    sync.Mutex
	rng      *rand.Rand
	startOne sync.Once

	staticMu  sync.Mutex
	staticSet bool
	flowNames []string
	// packages are the 51Degrees modules in use, read once when the element
	// is built, as they do not change while the program runs.
	packages []packageVersion

	closeOnce sync.Once

	// ready wakes the sending goroutine when the queue may hold enough
	// entries to start a message.
	ready chan struct{}
	// discarded counts the entries discarded since the queue was last found
	// full, so the log has one entry for each time it fills.
	discarded atomic.Int64
	// clock times the back-off and the waits of the sending goroutine.
	clock clock
	// sendCtx is the context of every send, which Close cancels once the
	// cleanup limit has passed.
	sendCtx     context.Context
	cancelSends context.CancelFunc
	// cut is the number of entries in a message whose send Close stopped. Only
	// the sending goroutine uses it.
	cut int

	// processID is the process identifier, created when the element is
	// built and written to every record.
	// See https://github.com/51Degrees/specifications/blob/07e1fcedc2/pipeline-specification/pipeline-elements/usage-sharing-element.md?plain=1#L113-L131
	processID string
	// invariantsWritten is whether a record has carried the invariant
	// values, and invariantsAt is when the last one was written. Only the
	// sending goroutine, which writes the records, uses them.
	invariantsWritten bool
	invariantsAt      time.Time
}

// invariantInterval is how long after the invariant values were last
// written to a record they are written again.
const invariantInterval = time.Hour

type record struct {
	sessionID string
	sequence  int
	dateSent  time.Time
	clientIP  string
	evidence  map[string]string // key: full evidence key, value: raw value
}

// RunsLast names the element for the warning a Pipeline builder logs when
// it is anywhere but last, or in a parallel group. It runs last so that it
// shares the Evidence every other Flow Element has added, and outside any
// group so that nothing changes the Evidence while it reads it.
// See https://github.com/51Degrees/specifications/blob/a90ba516a3bfadc58dd7a51535d83af6bdaed291/pipeline-specification/pipeline-elements/usage-sharing-element.md?plain=1#L106-L119
func (e *Element) RunsLast() string { return "the usage sharing element" }

// Process samples and enqueues the request's shareable Evidence.
func (e *Element) Process(fd core.FlowData) error {
	if e.cfg.err != nil {
		return e.cfg.err
	}
	e.startOne.Do(e.startConsumer)

	if !e.sample() {
		return nil
	}

	ev := e.shareableEvidence(fd)
	if len(ev) == 0 {
		return nil
	}

	// Share identical Evidence at most once in each repeat Evidence interval.
	// The hash excludes values designed to make a request unique (e.g. the
	// sequence), and with track session on it covers the session cookie too.
	hash := hashEvidence(ev)
	if session, ok := e.trackedSession(fd); ok {
		hash = hashWithSession(hash, session)
	}
	shared, undo := e.tracker.share(hash)
	if !shared {
		return nil
	}

	rec := &record{
		dateSent: time.Now().UTC(),
		evidence: ev,
		clientIP: foundClientIP(fd),
	}
	if data, err := fd.Get(sequence.DataKey); err == nil {
		if v, err := data.Get(sequence.SessionIDProperty); err == nil {
			rec.sessionID, _ = v.(string)
		}
		if v, err := data.Get(sequence.SequenceProperty); err == nil {
			rec.sequence, _ = v.(int)
		}
	}

	// Evidence the full queue discards was not shared, so it is shared as
	// new when next seen.
	if !e.enqueue(rec) {
		undo()
	}
	return nil
}

func (e *Element) sample() bool {
	if e.cfg.sharePercentage >= 1.0 {
		return true
	}
	if e.cfg.sharePercentage <= 0 {
		return false
	}
	e.rngMu.Lock()
	defer e.rngMu.Unlock()
	return e.rng.Float64() < e.cfg.sharePercentage
}

// shareableEvidence returns the values the element finds that isSharedFor
// lets through, as core.PassedOnValue gives them, keyed by their Evidence key.
// It finds every Evidence value and, when the Evidence holds the web request
// as core.EvidenceHTTPRequest, the request's parts too. A key found in both
// keeps the Evidence value, and the request itself is never shared.
// See https://github.com/51Degrees/specifications/blob/e89679e/pipeline-specification/pipeline-elements/usage-sharing-element.md#accepted-evidence
func (e *Element) shareableEvidence(fd core.FlowData) map[string]string {
	out := map[string]string{}
	share := func(key, val string) {
		if val, ok := core.PassedOnValue(key, val); ok {
			out[key] = val
		}
	}
	all := fd.Evidence().AsMap()
	for key, val := range all {
		if key != core.EvidenceHTTPRequest && e.isSharedFor(fd, key) {
			share(key, fmt.Sprintf("%v", val))
		}
	}
	if w, ok := all[core.EvidenceHTTPRequest].(core.WebRequest); ok {
		for key, val := range requestEvidence(w) {
			if _, found := all[key]; !found && e.isSharedFor(fd, key) {
				share(key, val)
			}
		}
	}
	return out
}

// foundClientIP returns the client IP address the element finds, from the
// Evidence server.client-ip or else from the web request the Evidence holds
// as core.EvidenceHTTPRequest. A value in both places is taken from the
// Evidence, as for every value the element finds.
// See https://github.com/51Degrees/specifications/blob/6570727d2af6967390d3c4fbec77b9cf0540d3f3/pipeline-specification/pipeline-elements/usage-sharing-element.md#accepted-evidence
func foundClientIP(fd core.FlowData) string {
	ev := fd.Evidence()
	if ip, ok := ev.Get("server.client-ip"); ok {
		return fmt.Sprintf("%v", ip)
	}
	request, _ := ev.Get(core.EvidenceHTTPRequest)
	if w, ok := request.(core.WebRequest); ok {
		return w.ClientIP()
	}
	return ""
}

// trackedSession returns the session cookie to compare along with the
// Evidence when track session is on, whether or not all Evidence is shared,
// as a cookie whose name does not start 51D_ is never shared. It is read from
// the Evidence and from the web request, and the Evidence value counts when
// both hold it. Both are read by key, as Evidence keys are compared without
// regard to case, so the Evidence is not copied for each request.
// See https://github.com/51Degrees/specifications/blob/b6fae7fe24e0cde33c5b9d4dd12026c0e7727188/pipeline-specification/pipeline-elements/usage-sharing-element.md#session-tracking
func (e *Element) trackedSession(fd core.FlowData) (string, bool) {
	if !e.cfg.trackSession {
		return "", false
	}
	ev := fd.Evidence()
	if val, ok := ev.Get(core.PrefixCookie + "." + e.cfg.sessionCookieName); ok {
		return fmt.Sprintf("%v", val), true
	}
	request, _ := ev.Get(core.EvidenceHTTPRequest)
	if w, ok := request.(core.WebRequest); ok {
		for _, c := range w.Cookies() {
			if strings.EqualFold(c.Name, e.cfg.sessionCookieName) {
				return c.Value, true
			}
		}
	}
	return "", false
}

// requestEvidence returns the web request's parts under the keys the web
// integration gives them as Evidence. A header or query parameter with several
// values gives the first.
func requestEvidence(w core.WebRequest) map[string]string {
	out := map[string]string{}
	for name, values := range w.Headers() {
		if len(values) > 0 {
			out[strings.ToLower(core.PrefixHeader+"."+name)] = values[0]
		}
	}
	for _, c := range w.Cookies() {
		out[strings.ToLower(core.PrefixCookie+"."+c.Name)] = c.Value
	}
	for name, values := range w.Query() {
		if len(values) > 0 {
			out[strings.ToLower(core.PrefixQuery+"."+name)] = values[0]
		}
	}
	for name, value := range w.Session() {
		out[strings.ToLower(prefixSession+"."+name)] = value
	}
	setIfNotEmpty := func(key, value string) {
		if value != "" {
			out[key] = value
		}
	}
	setIfNotEmpty("server.client-ip", w.ClientIP())
	setIfNotEmpty("header.protocol", w.Protocol())
	setIfNotEmpty("server.request-method", w.Method())
	setIfNotEmpty("server.request-path", w.Path())
	return out
}

// enqueue adds rec to the queue, waiting up to the add timeout for room, and
// reports whether it was added. A full queue discards the entry. The log
// says when discarding starts and how many were discarded once there is room
// again, rather than once for each entry, which on a busy server would flood
// it.
func (e *Element) enqueue(rec *record) bool {
	if !e.add(rec) {
		if e.discarded.Add(1) == 1 {
			e.Logger().Warn("usage sharing queue is full, so entries are " +
				"discarded until there is room")
		}
		return false
	}
	if n := e.discarded.Swap(0); n > 0 {
		e.Logger().Info("usage sharing queue has room again", "discarded", n)
	}
	if len(e.queue) >= e.minimum() {
		select {
		case e.ready <- struct{}{}:
		default:
		}
	}
	return true
}

// add puts rec on the queue when it has room, and otherwise waits up to the
// add timeout for room. A select with an expired timer and a queue with room
// picks either at random, so the queue is tried first, and an add timeout of
// zero or less discards an entry only when the queue is full.
func (e *Element) add(rec *record) bool {
	select {
	case e.queue <- rec:
		return true
	default:
	}
	if e.cfg.addTimeout <= 0 {
		return false
	}
	timer := time.NewTimer(e.cfg.addTimeout)
	defer timer.Stop()
	select {
	case e.queue <- rec:
		return true
	case <-timer.C:
		return false
	}
}

// OnPipelineAdded records the fully-qualified Flow Element names used in the
// invariant values, which a record carries only when invariantsDue says so.
func (e *Element) OnPipelineAdded(p core.Pipeline) error {
	if e.cfg.err != nil {
		return e.cfg.err
	}
	if err := e.BaseElement.OnPipelineAdded(p); err != nil {
		return err
	}
	e.staticMu.Lock()
	defer e.staticMu.Unlock()
	if e.staticSet {
		return nil
	}
	for _, el := range p.FlowElements() {
		e.flowNames = append(e.flowNames, typeName(el))
	}
	e.staticSet = true
	return nil
}

// --- background consumer -------------------------------------------------

func (e *Element) startConsumer() {
	e.ready = make(chan struct{}, 1)
	e.wg.Add(1)
	go e.consume()
}

// minimum returns the minimum entries per message, being at least 1.
func (e *Element) minimum() int {
	return max(1, e.cfg.minEntries)
}

// consume sends one message at a time until the element is closed. A
// message is started once the queue holds the minimum entries per message,
// and the queue is sent from until it holds fewer, so a queue that filled
// during a pause drains at once. Repeated failed sends pause sending, and
// processing goes on adding to the queue meanwhile.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/pipeline-elements/usage-sharing-element.md#error-handling
func (e *Element) consume() {
	defer e.wg.Done()
	b := &backOff{cfg: e.cfg.recovery}
	for {
		select {
		case <-e.stop:
			e.finish(b)
			return
		default:
		}
		if wait := b.remaining(e.clock.now()); wait > 0 {
			fired, stopTimer := e.clock.newTimer(wait)
			select {
			case <-e.stop:
				stopTimer()
				e.finish(b)
				return
			case <-fired:
			}
			continue
		}
		if len(e.queue) < e.minimum() {
			select {
			case <-e.stop:
				e.finish(b)
				return
			case <-e.ready:
			}
			continue
		}
		batch := e.takeMessage()
		ok := e.send(batch)
		if !ok && e.sendCtx.Err() != nil {
			// Close stopped the send at the cleanup limit.
			e.cut = len(batch)
			e.finish(b)
			return
		}
		switch b.record(ok, e.clock.now()) {
		case backOffPaused:
			e.Logger().Warn("usage sharing paused sending after failed sends",
				"delay", b.delay)
		case backOffLengthened:
			e.Logger().Warn("usage sharing paused sending again after the "+
				"trial send failed", "delay", b.delay)
		case backOffResumed:
			e.Logger().Info("usage sharing resumed sending")
		}
	}
}

// takeMessage takes the entries for one message, waiting up to the take
// timeout for each one, until a wait ends with no entry, the message holds
// twice the minimum entries per message or the element is closed. With a take
// timeout of zero it takes only the entries already queued.
func (e *Element) takeMessage() []*record {
	limit := 2 * e.minimum()
	batch := make([]*record, 0, limit)
	for len(batch) < limit {
		select {
		case rec := <-e.queue:
			batch = append(batch, rec)
			continue
		default:
		}
		if e.cfg.takeTimeout <= 0 {
			return batch
		}
		fired, stopTimer := e.clock.newTimer(e.cfg.takeTimeout)
		select {
		case rec := <-e.queue:
			stopTimer()
			batch = append(batch, rec)
		case <-fired:
			return batch
		case <-e.stop:
			// The element is closing, so the entries taken are sent now
			// rather than after a take timeout.
			stopTimer()
			return batch
		}
	}
	return batch
}

// finish ends sending when the element is closed. While sending is paused it
// sends nothing and discards what is queued, logging how many. Otherwise it
// sends whatever is left in one final message. When the cleanup limit passes
// first, Close stops the send, and what was being sent and what is left are
// discarded with a warning.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/pipeline-elements/usage-sharing-element.md#cleanup
func (e *Element) finish(b *backOff) {
	var rest []*record
	for drained := false; !drained; {
		select {
		case rec := <-e.queue:
			rest = append(rest, rec)
		default:
			drained = true
		}
	}
	if e.sendCtx.Err() != nil {
		e.warnDiscarded(e.cut + len(rest))
		return
	}
	if len(rest) == 0 {
		return
	}
	if b.remaining(e.clock.now()) > 0 {
		e.Logger().Warn("usage sharing closed while sending was paused, so "+
			"the queued entries were discarded", "discarded", len(rest))
		return
	}
	if !e.send(rest) && e.sendCtx.Err() != nil {
		e.warnDiscarded(len(rest))
	}
}

// warnDiscarded logs that the cleanup limit passed before sending ended, and
// how many entries were discarded.
func (e *Element) warnDiscarded(discarded int) {
	e.Logger().Warn("usage sharing had not finished sending when the cleanup "+
		"limit passed, so the entries left were discarded",
		"discarded", discarded, "limit", cleanupLimitSeconds*time.Second)
}

// send sends one message and reports whether it succeeded. It fails when the
// request cannot be made, has no answer within the HTTP client's timeout or
// is answered with anything other than 200, whose status code and content are
// logged. A message or request that cannot be built is a request that cannot
// be made, so it is a failed send as well.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/pipeline-elements/usage-sharing-element.md#request-detail
func (e *Element) send(batch []*record) bool {
	xmlBytes, err := e.buildXML(batch)
	if err != nil {
		e.Logger().Error("usage sharing: failed to build XML", "error", err)
		return false
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(xmlBytes); err != nil {
		e.Logger().Error("usage sharing: failed to compress payload", "error", err)
		return false
	}
	if err := gz.Close(); err != nil {
		e.Logger().Error("usage sharing: failed to finalize payload", "error", err)
		return false
	}
	req, err := http.NewRequestWithContext(e.sendCtx, http.MethodPost,
		e.cfg.shareURL, &buf)
	if err != nil {
		e.Logger().Error("usage sharing: failed to create request", "error", err)
		return false
	}
	req.Header.Set("Content-Encoding", "gzip")
	req.Header.Set("Content-Type", "text/xml")
	resp, err := e.httpClient.Do(req)
	if err != nil {
		e.Logger().Warn("usage sharing: request failed", "error", err)
		return false
	}
	defer resp.Body.Close()
	if status := postStatus(resp); status != http.StatusOK {
		content, _ := io.ReadAll(io.LimitReader(resp.Body, maxLoggedResponseBytes))
		e.Logger().Warn("usage sharing: the service refused the message",
			"status", status, "content", string(content))
		return false
	}
	return true
}

// maxRedirects is the most redirects of one send.
const maxRedirects = 10

// sendingClient gives the HTTP client that makes the sends.
func sendingClient(client *http.Client) *http.Client {
	sending := *client
	sending.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return http.ErrUseLastResponse
		}
		if client.CheckRedirect != nil {
			return client.CheckRedirect(req, via)
		}
		if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		return nil
	}
	return &sending
}

// postStatus gives the status code that answers the POST of a send.
func postStatus(resp *http.Response) int {
	status := resp.StatusCode
	for req := resp.Request; req != nil && req.Method != http.MethodPost &&
		req.Response != nil; req = req.Response.Request {
		status = req.Response.StatusCode
	}
	return status
}

// maxLoggedResponseBytes limits how much of a refused message's response is
// read for the log.
const maxLoggedResponseBytes = 64 << 10

// cleanupLimitSeconds is how long Close waits for the data waiting to be
// sent before it stops sending.
const cleanupLimitSeconds = 5

// Close sends any remaining data, unless sending is paused, then stops the
// background goroutine. If sending has not ended within the cleanup limit,
// Close stops the send in progress, and the entries left are discarded with
// a warning, so that closing does not hold up the process that closes it.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/pipeline-elements/usage-sharing-element.md#cleanup
func (e *Element) Close() error {
	e.closeOnce.Do(func() {
		// Ensure the consumer was started so the final flush runs.
		e.startOne.Do(e.startConsumer)
		close(e.stop)
		finished := make(chan struct{})
		go func() {
			e.wg.Wait()
			close(finished)
		}()
		limit := time.NewTimer(cleanupLimitSeconds * time.Second)
		defer limit.Stop()
		select {
		case <-finished:
		case <-limit.C:
			e.cancelSends()
			<-finished
		}
		e.cancelSends()
	})
	return nil
}

// --- XML construction ----------------------------------------------------

func (e *Element) buildXML(batch []*record) ([]byte, error) {
	// Snapshot the flow names once under the lock: they are written during
	// pipeline setup and this runs on the background flush goroutine.
	flowNames := e.flowNamesSnapshot()
	var b strings.Builder
	b.WriteString("<Devices>")
	for _, rec := range batch {
		e.writeDevice(&b, rec, flowNames, e.invariantsDue())
	}
	b.WriteString("</Devices>")
	return []byte(b.String()), nil
}

// flowNamesSnapshot returns a copy of the flow names read under staticMu.
func (e *Element) flowNamesSnapshot() []string {
	e.staticMu.Lock()
	defer e.staticMu.Unlock()
	out := make([]string, len(e.flowNames))
	copy(out, e.flowNames)
	return out
}

// invariantsDue reports whether the next record is to carry the invariant
// values, being the first record the element writes and the first once an
// hour or more has passed since they were last written, and if so records
// that they are written now. The hour runs from when they were written,
// whether or not the record arrived.
// See https://github.com/51Degrees/specifications/blob/07e1fcedc2/pipeline-specification/pipeline-elements/usage-sharing-element.md?plain=1#L150-L160
func (e *Element) invariantsDue() bool {
	now := e.clock.now()
	if e.invariantsWritten && now.Sub(e.invariantsAt) < invariantInterval {
		return false
	}
	e.invariantsWritten = true
	e.invariantsAt = now
	return true
}

// writeDevice writes one record. Every record starts with the process
// identifier, and only a record for which invariants is true carries the
// invariant values.
func (e *Element) writeDevice(b *strings.Builder, rec *record, flowNames []string,
	invariants bool) {
	b.WriteString("<Device>")
	// Field order and always-present fields are fixed so the payload validates
	// against the server-side schema.
	writeElement(b, "ProcessId", e.processID)
	writeElement(b, "SessionId", rec.sessionID)
	writeElement(b, "Sequence", strconv.Itoa(rec.sequence))
	writeElement(b, "DateSent", rec.dateSent.Format("2006-01-02T15:04:05"))
	writeElement(b, "ClientIP", rec.clientIP)
	if invariants {
		writeElement(b, "Version", coreVersion())
		writeElement(b, "Product", productName)
		for _, name := range flowNames {
			writeElement(b, "FlowElement", name)
		}
		for _, p := range e.packages {
			writePackage(b, p)
		}
		writeElement(b, "Language", "Go")
		writeElement(b, "LanguageVersion", runtime.Version())
		writeElement(b, "ServerIP", serverIP())
		writeElement(b, "Platform", platformName())
	}

	// Evidence entries, deterministically ordered.
	keys := make([]string, 0, len(rec.evidence))
	for k := range rec.evidence {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		writeEvidence(b, key, rec.evidence[key])
	}
	b.WriteString("</Device>")
}

func writeElement(b *strings.Builder, name, value string) {
	b.WriteByte('<')
	b.WriteString(name)
	b.WriteByte('>')
	xml.EscapeText(b, []byte(value))
	b.WriteString("</")
	b.WriteString(name)
	b.WriteByte('>')
}

// writeEvidence writes a single Evidence value as the usage sharing element
// page describes. A prefixed key becomes <prefix Name="field">value</prefix>
// with the prefix as it is in the key, and a bare key becomes
// <field>value</field>. A value or field with characters that XML does not
// allow has them replaced with \xNNNN escapes and the element gets
// escaped="true". A value over maxValueLength characters is cut to that
// length and the element gets truncated="true".
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/pipeline-elements/usage-sharing-element.md#processing
func writeEvidence(b *strings.Builder, key, value string) {
	prefix, field := core.SplitEvidenceKey(key)

	truncated := false
	if r := []rune(value); len(r) > maxValueLength {
		value = string(r[:maxValueLength])
		truncated = true
	}
	encodedValue, badValue := encodeInvalidXMLChars(value)
	encodedField, badField := encodeInvalidXMLChars(field)

	name := prefix
	if prefix == "" {
		name = encodedField
	}
	b.WriteByte('<')
	b.WriteString(name)
	if badValue || badField {
		b.WriteString(` escaped="true"`)
	}
	if truncated {
		b.WriteString(` truncated="true"`)
	}
	if prefix != "" {
		b.WriteString(` Name="`)
		xml.EscapeText(b, []byte(encodedField))
		b.WriteByte('"')
	}
	b.WriteByte('>')
	xml.EscapeText(b, []byte(encodedValue))
	b.WriteString("</")
	b.WriteString(name)
	b.WriteByte('>')
}

// encodeInvalidXMLChars replaces characters not valid in XML with a \xNNNN
// escape and reports whether any were replaced.
func encodeInvalidXMLChars(text string) (string, bool) {
	valid := true
	for _, r := range text {
		if !isValidXMLChar(r) {
			valid = false
			break
		}
	}
	if valid {
		return text, false
	}
	var b strings.Builder
	for _, r := range text {
		if isValidXMLChar(r) {
			b.WriteRune(r)
		} else {
			fmt.Fprintf(&b, `\x%04x`, r)
		}
	}
	return b.String(), true
}

// isValidXMLChar reports whether r is permitted in XML 1.0 character data.
func isValidXMLChar(r rune) bool {
	return r == 0x9 || r == 0xA || r == 0xD ||
		(r >= 0x20 && r <= 0xD7FF) ||
		(r >= 0xE000 && r <= 0xFFFD) ||
		(r >= 0x10000 && r <= 0x10FFFF)
}

func typeName(v any) string {
	t := reflect.TypeOf(v)
	if t == nil {
		return ""
	}
	if t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t.PkgPath() != "" {
		return t.PkgPath() + "." + t.Name()
	}
	return t.Name()
}

var (
	serverIPOnce  sync.Once
	serverIPValue string
)

// serverIP returns this machine's non-loopback IP address, preferring IPv4, or
// "" if none can be determined. It is resolved once and cached.
func serverIP() string {
	serverIPOnce.Do(func() {
		addrs, err := net.InterfaceAddrs()
		if err != nil {
			return
		}
		var fallback string
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP.IsLoopback() {
				continue
			}
			if ip4 := ipNet.IP.To4(); ip4 != nil {
				serverIPValue = ip4.String()
				return
			}
			if fallback == "" {
				fallback = ipNet.IP.String()
			}
		}
		serverIPValue = fallback
	})
	return serverIPValue
}

// coreVersion returns the Pipeline module version from the build info, or the
// fallback apiVersion when it is unavailable (for example in tests or a dev
// build), so shared usage reports which Pipeline version produced it.
func coreVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, d := range info.Deps {
			if d.Path == "github.com/51Degrees/51degrees-go/pipeline/v4" && d.Version != "" {
				return d.Version
			}
		}
		if info.Main.Path == "github.com/51Degrees/51degrees-go/pipeline/v4" &&
			info.Main.Version != "" && info.Main.Version != "(devel)" {
			return info.Main.Version
		}
	}
	return apiVersion
}

// hashEvidence builds a deterministic hash of Evidence for duplicate detection,
// excluding values that are designed to make a request unique.
func hashEvidence(ev map[string]string) uint64 {
	keys := make([]string, 0, len(ev))
	for k := range ev {
		if isUniquenessKey(k) {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := fnv.New64a()
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write([]byte{0x1f})
		h.Write([]byte(ev[k]))
		h.Write([]byte{0x1e})
	}
	return h.Sum64()
}

// hashWithSession combines an Evidence hash with the session cookie's
// value, so the same Evidence from another session has another hash.
func hashWithSession(evidence uint64, session string) uint64 {
	h := fnv.New64a()
	var b [8]byte
	for i := range b {
		b[i] = byte(evidence >> (8 * i))
	}
	h.Write(b[:])
	h.Write([]byte{0x1d})
	h.Write([]byte(session))
	return h.Sum64()
}

// isUniquenessKey reports whether a key is the session id or the sequence the
// Sequence Element adds, which make each request of a session unique, so the
// repeat comparison leaves them out whatever the sharing settings. A value of
// another prefix with the same name is compared like any other.
// See https://github.com/51Degrees/specifications/blob/6570727d2af6967390d3c4fbec77b9cf0540d3f3/pipeline-specification/pipeline-elements/usage-sharing-element.md?plain=1#L296-L299
func isUniquenessKey(key string) bool {
	return strings.EqualFold(key, sequence.EvidenceSessionID) ||
		strings.EqualFold(key, sequence.EvidenceSequence)
}

// --- duplicate tracker ---------------------------------------------------

// maximumTracked is the most Evidence hashes each of a tracker's two maps
// holds.
const maximumTracked = 100000

// tracker holds the time each Evidence hash was last shared. The hashes are in
// two maps. A new one goes in recent, and when recent has been filled for one
// interval, or is full, it takes the place of earlier, whose entries are
// dropped together. The specification lets an entry be removed early to limit
// memory, and its Evidence is then shared as new when next seen.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/pipeline-elements/usage-sharing-element.md#session-tracking
type tracker struct {
	mu       sync.Mutex
	interval time.Duration
	maximum  int
	recent   map[uint64]time.Time
	earlier  map[uint64]time.Time
	// started is when recent took its first entry.
	started time.Time
	clock   clock
}

func newTracker(interval time.Duration) *tracker {
	return &tracker{
		interval: interval,
		maximum:  maximumTracked,
		recent:   make(map[uint64]time.Time),
		clock:    systemClock{},
	}
}

// last gives when Evidence with hash h was last shared, and the map that has
// it, which is nil where neither does.
func (t *tracker) last(h uint64) (time.Time, map[uint64]time.Time) {
	for _, m := range []map[uint64]time.Time{t.recent, t.earlier} {
		if at, ok := m[h]; ok {
			return at, m
		}
	}
	return time.Time{}, nil
}

// share reports whether Evidence with hash h is to be shared now, being when
// it has not been shared within the interval, and records the time it is
// shared. Evidence seen again within the interval leaves the time as it is,
// so Evidence seen continuously is still shared once in each interval. undo
// restores the entry as it was, for Evidence that was then not shared.
func (t *tracker) share(h uint64) (shared bool, undo func()) {
	now := t.clock.now()
	t.mu.Lock()
	defer t.mu.Unlock()
	last, held := t.last(h)
	if held != nil && now.Sub(last) < t.interval {
		return false, func() {}
	}
	if len(t.recent) > 0 &&
		(now.Sub(t.started) >= t.interval || len(t.recent) >= t.maximum) {
		t.earlier, t.recent = t.recent, make(map[uint64]time.Time)
	}
	if len(t.recent) == 0 {
		t.started = now
	}
	t.recent[h] = now
	return true, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if current, m := t.last(h); m != nil && current.Equal(now) {
			if held != nil {
				m[h] = last
			} else {
				delete(m, h)
			}
		}
	}
}
