/* *********************************************************************
 * This Original Work is copyright of 51 Degrees Mobile Experts Limited.
 * Copyright 2026 51 Degrees Mobile Experts Limited, Davidson House,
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

package ipi_onpremise

// An application can ask an engine to check for a newer data file.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/features/data-updates.md#programmatic-update

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	common_go "github.com/51Degrees/51degrees-go/common/v4"
)

// newCheckEngine starts an engine with automatic updates and the file watcher
// off, so the only checks are those the test asks for.
func newCheckEngine(t *testing.T, reports *reportLog, opts ...EngineOptions) (*reloadTestEngine, *reloadTestLog) {
	t.Helper()
	logs := &reloadTestLog{}
	return newReloadTestEngine(t, append([]EngineOptions{
		WithAutoUpdate(false),
		WithFileWatch(false),
		WithCustomLogger(logs),
		WithUpdateCallback(reports.add)}, opts...)...), logs
}

// wantReport fails unless the one check so far ended with the status given.
func wantReport(t *testing.T, reports *reportLog, want common_go.UpdateStatus) {
	t.Helper()
	if got := reports.statuses(); len(got) != 1 || got[0] != want {
		t.Errorf("the check was reported as %v, want [%s]", got, want)
	}
}

// With a data update URL, a check asks it and loads a later file, whether or
// not automatic updates are on.
func TestCheckForUpdateLoadsALaterFileFromTheURL(t *testing.T) {
	good := readGoodFile(t)
	published := readPublished(t, good)
	later := published.AddDate(0, 0, 1)
	server := newCountingServer(datedGoodFile(t, good, published, later))
	defer server.Close()
	reports := &reportLog{}
	data := writeDataFile(t, good)
	e, _ := newCheckEngine(t, reports, WithDataFile(data), WithDataUpdateUrl(server.URL))

	if err := e.CheckForUpdate(); err != nil {
		t.Fatal(err)
	}

	wantReport(t, reports, common_go.UpdateSuccess)
	if !e.published().Equal(later) {
		t.Errorf("the engine holds data published %v, want %v", e.published(), later)
	}
	if n := server.requests.Load(); n != 1 {
		t.Errorf("the check made %d requests, want 1", n)
	}
}

// A check loads the file it downloads with the file watcher on too, which is the
// default. The watcher can then report a check of its own.
func TestCheckForUpdateLoadsALaterFileWithTheFileWatcherOn(t *testing.T) {
	good := readGoodFile(t)
	published := readPublished(t, good)
	later := published.AddDate(0, 0, 1)
	server := newCountingServer(datedGoodFile(t, good, published, later))
	defer server.Close()
	reports := &reportLog{}
	data := writeDataFile(t, good)
	e, _ := newCheckEngine(t, reports, WithDataFile(data), WithDataUpdateUrl(server.URL), WithFileWatch(true))

	if err := e.CheckForUpdate(); err != nil {
		t.Fatal(err)
	}

	if got := reports.statuses(); len(got) == 0 || !slices.Contains(got, common_go.UpdateSuccess) {
		t.Errorf("the checks were reported as %v, want one %s", got, common_go.UpdateSuccess)
	}
	if !e.published().Equal(later) {
		t.Errorf("the engine holds data published %v, want %v", e.published(), later)
	}
	if n := server.requests.Load(); n != 1 {
		t.Errorf("the check made %d requests, want 1", n)
	}
}

// A 304 (Not modified) response is a check that was not needed, and a newer
// file put in place of the data file is not looked at. The request has the
// published date of the loaded data.
func TestCheckForUpdateAsksTheURLAndNotTheFile(t *testing.T) {
	good := readGoodFile(t)
	server, requests := recordingServer(http.StatusNotModified, nil)
	defer server.Close()
	reports := &reportLog{}
	data := writeDataFile(t, good)
	e, _ := newCheckEngine(t, reports, WithDataFile(data), WithDataUpdateUrl(server.URL))
	published := e.published()
	renameIn(t, data, datedGoodFile(t, good, published, published.AddDate(0, 0, 1)),
		time.Now().Add(time.Hour))

	if err := e.CheckForUpdate(); err != nil {
		t.Fatal(err)
	}

	wantReport(t, reports, common_go.UpdateNotNeeded)
	if got := requests(); len(got) != 1 || got[0] != published.Format(http.TimeFormat) {
		t.Errorf("If-Modified-Since = %q, want one request with %q", got,
			published.Format(http.TimeFormat))
	}
	if !e.published().Equal(published) {
		t.Errorf("the engine holds data published %v, want %v", e.published(), published)
	}
}

// With no data update URL, a check looks at the data file, and loads it when
// it was published later. The default URL with no license key counts as none.
func TestCheckForUpdateWithNoURLChecksTheDataFile(t *testing.T) {
	good := readGoodFile(t)
	published := readPublished(t, good)
	for name, c := range map[string]struct {
		put  time.Time
		want common_go.UpdateStatus
	}{
		"the file loaded": {time.Time{}, common_go.UpdateNotNeeded},
		"the same date":   {published, common_go.UpdateNotNeeded},
		"an earlier date": {published.AddDate(0, 0, -1), common_go.UpdateNotNeeded},
		"a later date":    {published.AddDate(0, 0, 1), common_go.UpdateSuccess},
	} {
		t.Run(name, func(t *testing.T) {
			reports := &reportLog{}
			data := writeDataFile(t, good)
			e, _ := newCheckEngine(t, reports, WithDataFile(data))
			if !c.put.IsZero() {
				renameIn(t, data, datedGoodFile(t, good, published, c.put), time.Now().Add(time.Hour))
			}

			if err := e.CheckForUpdate(); err != nil {
				t.Fatal(err)
			}

			wantReport(t, reports, c.want)
			want := published
			if c.want == common_go.UpdateSuccess {
				want = c.put
			}
			if !e.published().Equal(want) {
				t.Errorf("the engine holds data published %v, want %v", e.published(), want)
			}
		})
	}
}

// A check that fails is reported, and its error goes to the caller and not to
// the log. The engine and the data file stay as they were.
func TestCheckForUpdateGivesTheCallerTheError(t *testing.T) {
	good := readGoodFile(t)
	for name, c := range map[string]struct {
		status  int
		body    []byte
		put     []byte
		want    common_go.UpdateStatus
		message string
	}{
		"a refused request": {http.StatusForbidden, nil, nil, common_go.UpdateForbidden,
			"Access denied to data update service at '"},
		"a download that is not a data file": {http.StatusOK, []byte("Bad data"), nil, common_go.UpdateUnknownError,
			"An error occurred when reading the header of a new data file for engine '" + engineTypeName + "' after 10 tries."},
		"a data file that cannot be loaded": {0, nil, []byte("Bad data"), common_go.UpdateRefreshFailed,
			"An error occurred when applying a data update to engine '" + engineTypeName + "' after 10 tries."},
	} {
		t.Run(name, func(t *testing.T) {
			reports := &reportLog{}
			data := writeDataFile(t, good)
			opts := []EngineOptions{WithDataFile(data)}
			if c.status != 0 {
				server, _ := recordingServer(c.status, c.body)
				defer server.Close()
				opts = append(opts, WithDataUpdateUrl(server.URL))
			}
			e, logs := newCheckEngine(t, reports, opts...)
			published := e.published()
			kept := good
			if c.put != nil {
				renameIn(t, data, c.put, time.Now().Add(time.Hour))
				kept = c.put
			}

			err := e.CheckForUpdate()

			if err == nil || !strings.HasPrefix(err.Error(), c.message) {
				t.Errorf("CheckForUpdate gave %v, want an error starting %q", err, c.message)
			}
			wantReport(t, reports, c.want)
			if logs.has("rror during check for data update") || logs.has("An unhandled error occurred") {
				t.Error("the error was logged, and the caller has it")
			}
			if !e.published().Equal(published) {
				t.Errorf("the engine holds data published %v, want %v", e.published(), published)
			}
			if got, err := os.ReadFile(data); err != nil || !bytes.Equal(got, kept) {
				t.Errorf("the data file was changed by the check (error %v)", err)
			}
		})
	}
}

// The error of a callback goes to the caller of the check it heard.
func TestCheckForUpdateGivesTheCallerTheErrorOfACallback(t *testing.T) {
	e, _ := newCheckEngine(t, &reportLog{}, WithDataFile(writeDataFile(t, readGoodFile(t))),
		WithUpdateCallback(func(common_go.UpdateComplete) { panic("the callback failed") }))

	err := e.CheckForUpdate()

	var raised *common_go.UpdateCallbackPanic
	if !errors.As(err, &raised) || raised.Value != "the callback failed" {
		t.Errorf("CheckForUpdate gave %v, want the error of the callback", err)
	}
}

// The default URL is asked once the engine has a license key, with the product
// where one is set. The key and the product are not asked for otherwise.
func TestUpdateURL(t *testing.T) {
	const own = "https://example.com/data"
	for name, c := range map[string]struct {
		opts []EngineOptions
		want string
	}{
		"the default URL":               {nil, ""},
		"the default URL and a product": {[]EngineOptions{WithProduct("V4TAC")}, ""},
		"the default URL with a key":    {[]EngineOptions{WithLicenseKey("ABC")}, "LicenseKeys=ABC"},
		"a key and a product":           {[]EngineOptions{WithLicenseKey("ABC"), WithProduct("V4TAC")}, "Product=V4TAC"},
		"an application's own URL":      {[]EngineOptions{WithDataUpdateUrl(own)}, own},
		"an application's own and a product": {[]EngineOptions{WithDataUpdateUrl(own), WithProduct("V4TAC")},
			own + "?Product=V4TAC"},
	} {
		t.Run(name, func(t *testing.T) {
			e := &Engine{FileUpdater: common_go.NewFileUpdater(defaultDataFileUrl)}
			for _, opt := range c.opts {
				if err := opt(e); err != nil {
					t.Fatal(err)
				}
			}
			before := e.GetDataFileUrl()

			got, err := e.updateURL()

			if err != nil {
				t.Fatal(err)
			}
			if (got == "") != (c.want == "") || !strings.Contains(got, c.want) {
				t.Errorf("the URL is %q, want one with %q", got, c.want)
			}
			if e.GetDataFileUrl() != before {
				t.Error("the engine's data file URL was changed")
			}
		})
	}
}

// Stop ends the request of a check that is running, and the check and any
// later one say that the engine has stopped and report nothing.
func TestStopEndsACheckForUpdate(t *testing.T) {
	asked := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(asked)
		<-r.Context().Done()
	}))
	defer server.Close()
	reports := &reportLog{}
	e, _ := newCheckEngine(t, reports, WithDataFile(writeDataFile(t, readGoodFile(t))),
		WithDataUpdateUrl(server.URL))
	ended := make(chan error, 1)
	go func() { ended <- e.CheckForUpdate() }()
	<-asked

	e.stop(t)

	if err := <-ended; !errors.Is(err, errStopped) {
		t.Errorf("the check gave %v, want %v", err, errStopped)
	}
	if err := e.CheckForUpdate(); !errors.Is(err, errStopped) {
		t.Errorf("a check after Stop gave %v, want %v", err, errStopped)
	}
	if got := reports.statuses(); len(got) != 0 {
		t.Errorf("the checks were reported as %v, want no report", got)
	}
}
