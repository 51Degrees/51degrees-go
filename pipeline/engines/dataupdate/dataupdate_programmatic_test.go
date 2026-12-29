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

package dataupdate

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A programmatic check with no update URL loads the data file only when it
// is newer than the file the Engine holds, which at first is the file it was
// registered with, and otherwise reports the check as not needed.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/features/data-updates.md?plain=1#L336-L350
func TestAProgrammaticCheckWithNoNewerFileIsNotNeeded(t *testing.T) {
	path := writeFile(t, "DATA")
	eng := &fakeEngine{}
	svc := New(nil, nil)
	defer svc.Close()
	got := newReports()
	if err := svc.Register(eng, "Eng", Config{Identifier: "a",
		DataFilePath: path, OnComplete: got.record}); err != nil {
		t.Fatal(err)
	}

	check := func(name string) {
		t.Helper()
		if err := svc.CheckForUpdate("a"); err != nil {
			t.Fatalf("the check %s gave %v", name, err)
		}
	}
	check("of the file the Engine was registered with")
	replace(t, path, "NEWER", time.Now().Add(time.Hour))
	check("of a newer file")
	check("of the file just loaded")

	list := got.list()
	want := []Status{StatusNotNeeded, StatusSuccess, StatusNotNeeded}
	if len(list) != len(want) {
		t.Fatalf("the three checks were reported as %v, want %v", list, want)
	}
	for i, report := range list {
		if report.Status != want[i] {
			t.Errorf("check %d was reported as %q, want %q", i+1,
				report.Status, want[i])
		}
	}
	if eng.fileCount() != 1 || eng.lastFile() != "NEWER" {
		t.Errorf("the Engine loaded %q after %d refreshes, want the newer "+
			"file loaded once", eng.lastFile(), eng.fileCount())
	}
}

// A programmatic check for a data file the service has no configuration for
// gives the caller the no configuration status and reports nothing.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/features/data-updates.md#programmatic-update
func TestAProgrammaticCheckOfAnUnknownDataFileGivesNoConfiguration(t *testing.T) {
	svc := New(nil, nil)
	defer svc.Close()
	got := newReports()
	if err := svc.Register(&fakeEngine{}, "Eng", Config{Identifier: "a",
		DataFilePath: writeFile(t, "DATA"), OnComplete: got.record}); err != nil {
		t.Fatal(err)
	}

	err := svc.CheckForUpdate("b")
	var status interface{ Status() Status }
	if !errors.As(err, &status) ||
		status.Status() != "AUTO_UPDATE_NO_CONFIGURATION" {
		t.Errorf("CheckForUpdate gave %v, want an error whose status is "+
			"AUTO_UPDATE_NO_CONFIGURATION", err)
	}
	if list := got.list(); len(list) != 0 {
		t.Errorf("the check was reported as %v, want no report", list)
	}
}

// countingClient answers every request with 304 (Not modified) and counts them,
// without leaving the process.
type countingClient struct{ requests atomic.Int32 }

func (c *countingClient) RoundTrip(r *http.Request) (*http.Response, error) {
	c.requests.Add(1)
	return &http.Response{StatusCode: http.StatusNotModified, Body: http.NoBody,
		Header: http.Header{}, Request: r}, nil
}

// A programmatic check asks the data update URL where one is set, with
// automatic updates off, and does not look at the data file. The Distributor's
// URL with no license key counts as none, so the data file is checked.
func TestAProgrammaticCheckAsksTheURLThatIsSet(t *testing.T) {
	const distributor = "https://distributor.51degrees.com/api/v2/download?Type=HashV41"
	for name, c := range map[string]struct {
		url       string
		formatter URLFormatter
		requests  int32
		status    Status
	}{
		"an application's own URL":      {"https://example.com/data", nil, 1, StatusNotNeeded},
		"the Distributor's with a key":  {distributor + "&LicenseKeys=ABC", nil, 1, StatusNotNeeded},
		"the Distributor's with no key": {distributor, nil, 0, StatusSuccess},
		"a key the formatter adds": {distributor, func(cfg Config) string {
			return cfg.DataUpdateURL + "&LicenseKeys=ABC"
		}, 1, StatusNotNeeded},
		"no URL": {"", nil, 0, StatusSuccess},
	} {
		t.Run(name, func(t *testing.T) {
			path := writeFile(t, "DATA")
			eng := &fakeEngine{}
			client := &countingClient{}
			svc := New(nil, &http.Client{Transport: client})
			defer svc.Close()
			got := newReports()
			if err := svc.Register(eng, "Eng", Config{Identifier: "a", DataFilePath: path,
				DataUpdateURL: c.url, URLFormatter: c.formatter, OnComplete: got.record}); err != nil {
				t.Fatal(err)
			}
			replace(t, path, "NEWER", time.Now().Add(time.Hour))

			if err := svc.CheckForUpdate("a"); err != nil {
				t.Fatal(err)
			}

			if n := client.requests.Load(); n != c.requests {
				t.Errorf("the check made %d requests, want %d", n, c.requests)
			}
			if list := got.list(); len(list) != 1 || list[0].Status != c.status {
				t.Errorf("the check was reported as %v, want %q", list, c.status)
			}
			if loaded := eng.fileCount() == 1; loaded != (c.requests == 0) {
				t.Errorf("the Engine loaded the file in place: %v, want %v", loaded, c.requests == 0)
			}
		})
	}
}

// A programmatic check that the server refuses gives the caller the error.
func TestAProgrammaticCheckGivesTheCallerTheErrorOfTheURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	svc := New(nil, srv.Client())
	defer svc.Close()
	got := newReports()
	if err := svc.Register(&fakeEngine{}, "Eng", Config{Identifier: "a",
		DataFilePath: writeFile(t, "DATA"), DataUpdateURL: srv.URL, OnComplete: got.record}); err != nil {
		t.Fatal(err)
	}

	err := svc.CheckForUpdate("a")

	if err == nil || !strings.HasPrefix(err.Error(), "HTTP status code '500' from data update service") {
		t.Errorf("CheckForUpdate gave %v, want the error of the 500", err)
	}
	if list := got.list(); len(list) != 1 || list[0].Status != StatusHTTPSError {
		t.Errorf("the check was reported as %v, want %q", list, StatusHTTPSError)
	}
}
