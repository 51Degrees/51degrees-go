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

package common_go

// These tests follow the rule that a downloaded data file is loaded only when
// the published date in its header is later than that of the data loaded.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/features/data-updates.md#newfileavailable-via-remote-or-file-watcher

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// publishedDateLayout is how a test data file holds its published date, in
// place of the header of a real data file.
const publishedDateLayout = "2006-01-02"

// headerDate reads the published date a test data file holds, as an engine
// reads it from the header of a real one.
func headerDate(path string) (time.Time, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return time.Time{}, err
	}
	return time.Parse(publishedDateLayout, strings.TrimSpace(string(data)))
}

// fileServer answers every request with body.
func fileServer(body string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write([]byte(body))
	}))
}

// newDatedUpdater returns an updater whose loaded data was published on
// loaded, with a data file that says so, and which reads the date of a new
// file with headerDate.
func newDatedUpdater(t *testing.T, url string, loaded time.Time) (*FileUpdater, string) {
	t.Helper()
	updater, _, dataFile := newRecordingUpdater(t, url)
	if err := os.WriteFile(dataFile, []byte(loaded.Format(publishedDateLayout)), 0644); err != nil {
		t.Fatal(err)
	}
	updater.SetPublishedDateFunc(func() time.Time { return loaded })
	updater.SetFilePublishedDateFunc(headerDate)
	return updater, dataFile
}

func readText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A downloaded file published after the loaded data replaces the data file.
func TestPull_LoadsAFileWithALaterPublishedDate(t *testing.T) {
	loaded := time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC)
	later := loaded.AddDate(0, 0, 1).Format(publishedDateLayout)
	server := fileServer(later)
	defer server.Close()
	updater, dataFile := newDatedUpdater(t, server.URL, loaded)

	_, downloaded, err := updater.pull(nil)

	if err != nil || !downloaded {
		t.Fatalf("pull gave downloaded %v and error %v, want a download", downloaded, err)
	}
	if got := readText(t, dataFile); got != later {
		t.Errorf("the data file holds %q, want the downloaded %q", got, later)
	}
}

// A downloaded file published on or before the date of the loaded data is
// not loaded, however new the file is, and the check is not needed.
func TestPull_DoesNotLoadAFileThatIsNotPublishedLater(t *testing.T) {
	loaded := time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC)
	for name, published := range map[string]time.Time{
		"same date":    loaded,
		"earlier date": loaded.AddDate(0, 0, -1),
	} {
		t.Run(name, func(t *testing.T) {
			server := fileServer(published.Format(publishedDateLayout))
			defer server.Close()
			updater, dataFile := newDatedUpdater(t, server.URL, loaded)
			reloads := make(chan struct{}, 1)

			_, downloaded, err := updater.pull(reloads)

			if downloaded {
				t.Error("pull downloaded a file that is not published later")
			}
			if !errors.Is(err, ErrDataNotNewer) {
				t.Errorf("pull gave error %v, want %v", err, ErrDataNotNewer)
			}
			if status := pullUpdateStatus(err); status != UpdateNotNeeded {
				t.Errorf("the check is reported as %s, want %s", status, UpdateNotNeeded)
			}
			if got, want := readText(t, dataFile), loaded.Format(publishedDateLayout); got != want {
				t.Errorf("the data file holds %q, want the loaded %q", got, want)
			}
			if len(reloads) != 0 {
				t.Error("the engine was asked to reload")
			}
			assertNoPartFile(t, dataFile)
		})
	}
}

// noHeaderWait has the header of a downloaded file read again at once, and
// puts the wait back at the end of the test.
func noHeaderWait(t *testing.T) {
	t.Helper()
	wait := headerReadWait
	headerReadWait = 0
	t.Cleanup(func() { headerReadWait = wait })
}

// A downloaded file whose header cannot be read does not replace the data
// file, whatever is known of the loaded data, and the check has failed.
func TestPull_KeepsTheDataFileWhenTheNewHeaderCannotBeRead(t *testing.T) {
	noHeaderWait(t)
	for name, loaded := range map[string]time.Time{
		"loaded data with a date": time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC),
		"loaded data without one": {},
	} {
		t.Run(name, func(t *testing.T) {
			server := fileServer("Bad data")
			defer server.Close()
			updater, log, dataFile := newRecordingUpdater(t, server.URL)
			if err := os.WriteFile(dataFile, []byte("current"), 0644); err != nil {
				t.Fatal(err)
			}
			updater.SetPublishedDateFunc(func() time.Time { return loaded })
			updater.SetFilePublishedDateFunc(headerDate)
			reloads := make(chan struct{}, 1)

			_, downloaded, err := updater.pull(reloads)

			if err == nil || downloaded {
				t.Fatalf("pull gave downloaded %v and error %v, want an error", downloaded, err)
			}
			if status := pullUpdateStatus(err); status != UpdateUnknownError {
				t.Errorf("the check is reported as %s, want %s", status, UpdateUnknownError)
			}
			if !strings.Contains(log.String(), "An error occurred when reading the header of a new data file for engine "+
				"'TestEngine' after 10 tries.") {
				t.Error("no message says that the header could not be read")
			}
			if got := readText(t, dataFile); got != "current" {
				t.Errorf("the data file holds %q, want it as it was", got)
			}
			if len(reloads) != 0 {
				t.Error("the engine was asked to reload")
			}
			assertNoPartFile(t, dataFile)
		})
	}
}

// A header that can be read after some tries is used as any other is.
func TestPull_ReadsTheNewHeaderAgain(t *testing.T) {
	noHeaderWait(t)
	loaded := time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC)
	server := fileServer(loaded.AddDate(0, 0, 1).Format(publishedDateLayout))
	defer server.Close()
	updater, _ := newDatedUpdater(t, server.URL, loaded)
	reads := 0
	updater.SetFilePublishedDateFunc(func(path string) (time.Time, error) {
		if reads++; reads < headerReadTries {
			return time.Time{}, errors.New("the file is held by another process")
		}
		return headerDate(path)
	})

	if _, downloaded, err := updater.pull(nil); err != nil || !downloaded {
		t.Errorf("pull gave downloaded %v and error %v, want a download", downloaded, err)
	}
	if reads != headerReadTries {
		t.Errorf("the header was read %d times, want %d", reads, headerReadTries)
	}
}

// A downloaded file is loaded when there is nothing to compare its date with.
func TestPull_LoadsAFileWhenTheLoadedDataHasNoDate(t *testing.T) {
	server := fileServer("2026-10-15")
	defer server.Close()
	updater, dataFile := newDatedUpdater(t, server.URL, time.Date(2026, 10, 16, 0, 0, 0, 0, time.UTC))
	updater.SetPublishedDateFunc(func() time.Time { return time.Time{} })

	if _, downloaded, err := updater.pull(nil); err != nil || !downloaded {
		t.Errorf("pull gave downloaded %v and error %v, want a download", downloaded, err)
	}
	if got := readText(t, dataFile); got != "2026-10-15" {
		t.Errorf("the data file holds %q, want the downloaded file", got)
	}
}

// CheckURL asks the URL it is given, loads a later file, and gives the caller
// the status and the error of the check, which it does not log.
func TestCheckURL(t *testing.T) {
	loaded := time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC)
	later := loaded.AddDate(0, 0, 1).Format(publishedDateLayout)
	loadFailed := errors.New("the engine refused the file")
	for name, c := range map[string]struct {
		status  int
		body    string
		loadErr error
		want    UpdateStatus
		message string
		loads   int
	}{
		"a later file":        {200, later, nil, UpdateSuccess, "", 1},
		"the same date":       {200, loaded.Format(publishedDateLayout), nil, UpdateNotNeeded, "", 0},
		"not modified":        {304, "", nil, UpdateNotNeeded, "", 0},
		"a file not loaded":   {200, later, loadFailed, UpdateRefreshFailed, "the engine refused the file", 1},
		"a forbidden request": {403, "", nil, UpdateForbidden, "Access denied to data update service at '", 0},
		"too many requests":   {429, "", nil, UpdateTooManyRequests, "Too many requests to '", 0},
		"another status":      {500, "", nil, UpdateHTTPSError, "HTTP status code '500' from data update", 0},
	} {
		t.Run(name, func(t *testing.T) {
			server, seen := headerServer(c.status, c.body)
			defer server.Close()
			updater, _ := newDatedUpdater(t, "http://not-asked.invalid", loaded)
			log := &recordedLog{}
			updater.SetCustomLogger(log)
			loads := 0

			status, err := updater.CheckURL(context.Background(), server.URL, func() (UpdateStatus, error) {
				loads++
				if c.loadErr != nil {
					return UpdateRefreshFailed, c.loadErr
				}
				return UpdateSuccess, nil
			})

			if status != c.want || loads != c.loads {
				t.Errorf("the check gave %s after %d loads, want %s after %d", status, loads, c.want, c.loads)
			}
			if (err != nil) != (c.message != "") || (err != nil && !strings.HasPrefix(err.Error(), c.message)) {
				t.Errorf("the check gave error %v, want one starting %q", err, c.message)
			}
			if strings.Contains(log.String(), "rror during check for data update") || strings.Contains(log.String(), "An unhandled error") {
				t.Error("the error was logged, and the caller has it")
			}
			if got := seen(); len(got) != 1 || got[0] != loaded.Format(http.TimeFormat) {
				t.Errorf("If-Modified-Since = %v, want one request with %q", got, loaded.Format(http.TimeFormat))
			}
		})
	}
}

// A check whose context has ended makes no request.
func TestCheckURL_EndsWithItsContext(t *testing.T) {
	server, seen := headerServer(http.StatusNotModified, "")
	defer server.Close()
	updater, _ := newDatedUpdater(t, "", time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := updater.CheckURL(ctx, server.URL, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("the check gave error %v, want %v", err, context.Canceled)
	}
	if got := seen(); len(got) != 0 {
		t.Errorf("the check made %d requests, want none", len(got))
	}
}

// Only the Distributor's own URL needs a license key to be asked.
func TestIsDistributorURLWithoutKey(t *testing.T) {
	for url, want := range map[string]bool{
		"https://distributor.51degrees.com/api/v2/download?Type=HashV41":                 true,
		"https://DISTRIBUTOR.51degrees.com/api/v2/download?LicenseKeys=":                 true,
		"https://distributor.51degrees.com/api/v2/download?LicenseKeys=ABC&Type=HashV41": false,
		"https://example.com/data.hash":                                                  false,
		"":                                                                               false,
	} {
		if got := IsDistributorURLWithoutKey(url); got != want {
			t.Errorf("%q gave %v, want %v", url, got, want)
		}
	}
}

// PublishedAfterLoaded decides from the dates alone, and says when it cannot.
func TestPublishedAfterLoaded(t *testing.T) {
	loaded := time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	later := write("later", "2026-10-16")
	same := write("same", "2026-10-15")
	bad := write("bad", "Bad data")

	updater := NewFileUpdater("")
	if _, known := updater.PublishedAfterLoaded(later); known {
		t.Error("the date was known with no way to read it")
	}
	updater.SetFilePublishedDateFunc(headerDate)
	if _, known := updater.PublishedAfterLoaded(later); known {
		t.Error("the date was known with no loaded data")
	}
	updater.SetPublishedDateFunc(func() time.Time { return loaded })
	for _, c := range []struct {
		path         string
		newer, known bool
	}{
		{later, true, true},
		{same, false, true},
		{bad, false, false},
	} {
		newer, known := updater.PublishedAfterLoaded(c.path)
		if newer != c.newer || known != c.known {
			t.Errorf("%s gave newer %v and known %v, want %v and %v",
				c.path, newer, known, c.newer, c.known)
		}
	}
}
