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

package dd

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// headerDateBytes is the length of the part of a data file that holds the
// header, where the dates are searched for.
const headerDateBytes = 512

// headerDate is a date as a data file header holds it, being a little
// endian year, then the month and the day. It need not be a calendar date.
type headerDate struct {
	year       uint16
	month, day byte
}

func (d headerDate) bytes() []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint16(b, d.year)
	b[2], b[3] = d.month, d.day
	return b
}

// managerWithHeaderDates makes a manager from a copy of the data file whose
// header gives published and nextUpdate, freed when the test ends.
func managerWithHeaderDates(t *testing.T, published, nextUpdate headerDate) *ResourceManager {
	t.Helper()
	data, err := os.ReadFile(testDataFilePath(t))
	if err != nil {
		t.Fatal(err)
	}
	original := newManager(t, testDataFilePath(t))
	was := GetPublishedDate(original)
	// The header holds the next update date straight after the published
	// date.
	at := bytes.Index(data[:headerDateBytes], headerDate{
		uint16(was.Year()), byte(was.Month()), byte(was.Day())}.bytes())
	if at < 0 {
		t.Fatalf("the published date %v is not in the header", was)
	}
	copy(data[at:], published.bytes())
	copy(data[at+4:], nextUpdate.bytes())
	path := filepath.Join(t.TempDir(), "data.hash")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return newManager(t, path)
}

// newManager makes a manager from the data file at path, freed when the test
// ends.
func newManager(t *testing.T, path string) *ResourceManager {
	t.Helper()
	manager := NewResourceManager()
	if err := InitManagerFromFile(manager, *NewConfigHash(InMemory), "",
		path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Free)
	return manager
}

// A date in the header that is not a day of the calendar gives the zero
// time, rather than a day that time.Date moves it to.
func TestHeaderDatesThatAreNotCalendarDates(t *testing.T) {
	for name, date := range map[string]headerDate{
		"30 February":      {2025, 2, 30},
		"29 February 2025": {2025, 2, 29},
		"month 13":         {2025, 13, 1},
		"month 0":          {2025, 0, 1},
		"day 0":            {2025, 1, 0},
		"day 32":           {2025, 1, 32},
		"year 0":           {0, 1, 1},
	} {
		t.Run(name, func(t *testing.T) {
			manager := managerWithHeaderDates(t, date, date)
			if got := GetPublishedDate(manager); !got.IsZero() {
				t.Errorf("the published date is %v, want the zero time", got)
			}
			if got := GetNextUpdateDate(manager); !got.IsZero() {
				t.Errorf("the next update date is %v, want the zero time", got)
			}
		})
	}
}

// A date in the header that is a day of the calendar is given as it is.
func TestHeaderDatesThatAreCalendarDates(t *testing.T) {
	published := headerDate{2024, 2, 29}
	nextUpdate := headerDate{2030, 12, 31}
	manager := managerWithHeaderDates(t, published, nextUpdate)
	want := time.Date(2024, time.February, 29, 0, 0, 0, 0, time.UTC)
	if got := GetPublishedDate(manager); !got.Equal(want) {
		t.Errorf("the published date is %v, want %v", got, want)
	}
	want = time.Date(2030, time.December, 31, 0, 0, 0, 0, time.UTC)
	if got := GetNextUpdateDate(manager); !got.Equal(want) {
		t.Errorf("the next update date is %v, want %v", got, want)
	}
}

// A manager with no data loaded, before it is initialized or after Free,
// gives the zero time, whether or not it had data loaded before Free.
func TestHeaderDatesWithNoDataLoaded(t *testing.T) {
	check := func(manager *ResourceManager, when string) {
		t.Helper()
		if got := GetPublishedDate(manager); !got.IsZero() {
			t.Errorf("%s, the published date is %v, want the zero time", when, got)
		}
		if got := GetNextUpdateDate(manager); !got.IsZero() {
			t.Errorf("%s, the next update date is %v, want the zero time", when, got)
		}
	}
	manager := NewResourceManager()
	check(manager, "before it is initialized")
	manager.Free()
	check(manager, "after Free with no data loaded")

	manager = newManager(t, testDataFilePath(t))
	if GetPublishedDate(manager).IsZero() {
		t.Fatal("the data file gave no published date")
	}
	manager.Free()
	check(manager, "after Free with data loaded")
}
