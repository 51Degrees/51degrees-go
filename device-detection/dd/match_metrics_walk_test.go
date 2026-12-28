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

package dd

import (
	"os"
	"path/filepath"
	"testing"
)

// walkTestFileBytes is the length the copy of the data file is cut to once
// the first graphs have been walked, so that walking any other graph fails.
const walkTestFileBytes = 512

// uaWithDriftAndDifference is a User-Agent from the evidence the tests use
// whose hardware and platform results together, with the drift and the
// difference below allowed, can have a drift and a difference that are not
// zero, depending on the data file.
const uaWithDriftAndDifference = "Test Certificate Info"

// walkTestAllowedDriftAndDifference is the drift and the difference allowed
// when matching uaWithDriftAndDifference.
const walkTestAllowedDriftAndDifference = 10

// walkFailsAfterHardware gives results that have walked the hardware graph
// alone, read from a copy of the data file that is then cut short, so that
// walking any other graph fails. The results and the manager are freed when
// the test ends.
func walkFailsAfterHardware(t *testing.T) *ResultsHash {
	t.Helper()
	return walkFailsAfter(t, NewConfigHash(LowMemory), uaMobile, "IsMobile")
}

// walkFailsAfter gives results for the User-Agent that have walked the
// graphs of the properties named, read from a copy of the data file that is
// then cut short, so that walking any other graph fails. The results and the
// manager are freed when the test ends.
func walkFailsAfter(t *testing.T, config *ConfigHash, userAgent string,
	properties ...string) *ResultsHash {
	t.Helper()
	data, err := os.ReadFile(testDataFilePath(t))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "data.hash")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	// With no properties named, a graph is walked when a property of its
	// component is first read. The low memory profile reads the graphs from
	// the file each time.
	manager := NewResourceManager()
	if err := InitManagerFromFile(manager, *config, "", path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Free)
	results := NewResultsHash(manager, 1, 0)
	t.Cleanup(results.Free)
	if err := results.MatchUserAgent(userAgent); err != nil {
		t.Fatal(err)
	}
	for _, property := range properties {
		if _, err := results.HasValues(property); err != nil {
			t.Fatal(err)
		}
	}
	if results.Count() <= len(properties) {
		t.Fatalf("the results hold %d results, want one for each component",
			results.Count())
	}
	if err := os.Truncate(path, walkTestFileBytes); err != nil {
		t.Fatal(err)
	}
	return results
}

// The totals have no error to return, so the read whose walk fails adds up
// the metrics of the graphs walked before it. Here the hardware and platform
// graphs are walked and every other graph fails, so that read gives the
// totals a later read gives once no graph is left to walk, being those of the
// hardware and platform graphs. Iterations, MatchedNodes and Method are never
// 0 for graphs that matched. Drift and Difference depend on the data file, so
// their cases are skipped when it gives 0 for them, as 0 cannot tell the two
// answers apart.
// See https://github.com/51Degrees/specifications/blob/6570727d2af6967390d3c4fbec77b9cf0540d3f3/device-detection-specification/pipeline-elements/device-detection-on-premise.md?plain=1#L248-L262
func TestMatchMetricsWhenAWalkFails(t *testing.T) {
	config := NewConfigHash(LowMemory)
	config.SetDrift(walkTestAllowedDriftAndDifference)
	config.SetDifference(walkTestAllowedDriftAndDifference)
	for name, read := range map[string]func(*ResultsHash) int32{
		"Iterations":   (*ResultsHash).Iterations,
		"Drift":        (*ResultsHash).Drift,
		"Difference":   (*ResultsHash).Difference,
		"MatchedNodes": (*ResultsHash).MatchedNodes,
		"Method": func(r *ResultsHash) int32 {
			return int32(r.Method())
		},
	} {
		t.Run(name, func(t *testing.T) {
			results := walkFailsAfter(t, config, uaWithDriftAndDifference,
				"IsMobile", "PlatformName")
			got := read(results)
			// Each read walks graphs until one fails, so a read for each
			// result leaves no graph to walk.
			for i := 0; i < results.Count(); i++ {
				read(results)
			}
			want := read(results)
			if got != want {
				t.Errorf("%s is %d on the read whose walk fails, want %d, "+
					"the total of the hardware and platform graphs",
					name, got, want)
			}
			if want == 0 {
				if name == "Drift" || name == "Difference" {
					t.Skipf("the data file gives a %s of 0 for this "+
						"User-Agent", name)
				}
				t.Errorf("%s is 0 once no graph is left to walk, want the "+
					"total of the hardware and platform graphs", name)
			}
		})
	}
}

// After Free, the totals give 0 and the method none.
func TestMatchMetricsAfterFree(t *testing.T) {
	results := NewResultsHash(newManager(t, testDataFilePath(t)), 1, 0)
	t.Cleanup(results.Free)
	if err := results.MatchUserAgent(uaMobile); err != nil {
		t.Fatal(err)
	}
	results.Free()
	for name, got := range map[string]int32{
		"Iterations":   results.Iterations(),
		"Drift":        results.Drift(),
		"Difference":   results.Difference(),
		"MatchedNodes": results.MatchedNodes(),
	} {
		if got != 0 {
			t.Errorf("%s is %d after Free, want 0", name, got)
		}
	}
	if got := results.Method(); got != None {
		t.Errorf("Method is %d after Free, want None", got)
	}
}

// The read of one result's metrics or User-Agent that walks a graph that
// cannot be read gives an error, as the read that walks a graph reports a
// failure to read it.
// See https://github.com/51Degrees/specifications/blob/6570727d2af6967390d3c4fbec77b9cf0540d3f3/device-detection-specification/pipeline-elements/device-detection-on-premise.md?plain=1#L248-L256
func TestMatchMetricsOfOneResultWhenAWalkFails(t *testing.T) {
	for name, read := range map[string]func(*ResultsHash) error{
		"IterationsByIndex": func(r *ResultsHash) error {
			_, err := r.IterationsByIndex(0)
			return err
		},
		"DriftByIndex": func(r *ResultsHash) error {
			_, err := r.DriftByIndex(0)
			return err
		},
		"DifferenceByIndex": func(r *ResultsHash) error {
			_, err := r.DifferenceByIndex(0)
			return err
		},
		"MethodByIndex": func(r *ResultsHash) error {
			_, err := r.MethodByIndex(0)
			return err
		},
		"UserAgent": func(r *ResultsHash) error {
			_, err := r.UserAgent(0)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := read(walkFailsAfterHardware(t)); err == nil {
				t.Errorf("%s gave no error", name)
			}
		})
	}
}

// The C library does not walk a graph again once a walk of it has failed. So
// once every graph has been walked or has failed, the totals count the result
// of each failed graph as one that matched nothing, and the readers of one
// result give no error.
// See https://github.com/51Degrees/specifications/blob/6570727d2af6967390d3c4fbec77b9cf0540d3f3/device-detection-specification/pipeline-elements/device-detection-on-premise.md?plain=1#L253-L262
func TestMatchMetricsAfterEveryWalkHasFailed(t *testing.T) {
	results := walkFailsAfterHardware(t)
	// Each read walks graphs until one fails, so a read for each result
	// leaves no graph to walk.
	for i := 0; i < results.Count(); i++ {
		results.Iterations()
	}
	if got := results.Iterations(); got == 0 {
		t.Error("Iterations is 0, want the iterations of the hardware graph")
	}
	for i := 0; i < results.Count(); i++ {
		if _, err := results.IterationsByIndex(uint32(i)); err != nil {
			t.Errorf("IterationsByIndex(%d) gave %v", i, err)
		}
	}
}

// A negative index gives an error, as an index past the last result does.
func TestUserAgentWithANegativeIndex(t *testing.T) {
	results := NewResultsHash(newManager(t, testDataFilePath(t)), 1, 0)
	t.Cleanup(results.Free)
	if err := results.MatchUserAgent(uaMobile); err != nil {
		t.Fatal(err)
	}
	if _, err := results.UserAgent(-1); err == nil {
		t.Error("UserAgent(-1) gave no error")
	}
}
