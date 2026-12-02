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

// walkFailsAfterHardware gives results that have walked the hardware graph
// alone, read from a copy of the data file that is then cut short, so that
// walking any other graph fails. The results and the manager are freed when
// the test ends.
func walkFailsAfterHardware(t *testing.T) *ResultsHash {
	t.Helper()
	data, err := os.ReadFile(testDataFilePath)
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
	if err := InitManagerFromFile(manager, *NewConfigHash(LowMemory), "",
		path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Free)
	results := NewResultsHash(manager, 1, 0)
	t.Cleanup(results.Free)
	if err := results.MatchUserAgent(uaMobile); err != nil {
		t.Fatal(err)
	}
	if _, err := results.HasValues("IsMobile"); err != nil {
		t.Fatal(err)
	}
	if results.Count() < 2 {
		t.Fatalf("the results hold %d results, want one for each component",
			results.Count())
	}
	if err := os.Truncate(path, headerDateBytes); err != nil {
		t.Fatal(err)
	}
	return results
}

// The totals have no error to return, so the read whose walk fails adds up
// the metrics of the graphs walked before it. Here every graph but the
// hardware one fails, so that read gives the totals a later read gives once
// no graph is left to walk, being those of the hardware graph.
// See https://github.com/51Degrees/specifications/blob/6570727d2af6967390d3c4fbec77b9cf0540d3f3/device-detection-specification/pipeline-elements/device-detection-on-premise.md?plain=1#L248-L262
func TestMatchMetricsWhenAWalkFails(t *testing.T) {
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
			results := walkFailsAfterHardware(t)
			got := read(results)
			// Each read walks graphs until one fails, so a read for each
			// result leaves no graph to walk.
			for i := 0; i < results.Count(); i++ {
				read(results)
			}
			if want := read(results); got != want {
				t.Errorf("%s is %d on the read whose walk fails, want %d, "+
					"the total of the hardware graph", name, got, want)
			}
			// The hardware graph matched this User-Agent, so these are not
			// zero. Drift and Difference can be.
			if got == 0 && name != "Drift" && name != "Difference" {
				t.Errorf("%s is 0 on the read whose walk fails, want the "+
					"total of the hardware graph", name)
			}
		})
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
	results := NewResultsHash(newManager(t, testDataFilePath), 1, 0)
	t.Cleanup(results.Free)
	if err := results.MatchUserAgent(uaMobile); err != nil {
		t.Fatal(err)
	}
	if _, err := results.UserAgent(-1); err == nil {
		t.Error("UserAgent(-1) gave no error")
	}
}
