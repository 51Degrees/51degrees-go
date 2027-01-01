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
	"flag"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// test User-Agents
// Chrome User-Agent with Client Hints supported
const chromeUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) " +
	"AppleWebKit/537.36 (KHTML, like Gecko) Chrome/95.0.4638.69 Safari/537.36"
const edgeUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
	"(KHTML, like Gecko) Chrome/95.0.4638.69 Safari/537.36 Edg/95.0.1020.44"
const safariUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:94.0) " +
	"Gecko/20100101 Firefox/94.0"

// Other User-Agents
const uaMobile = "Mozilla/5.0 (iPhone; CPU iPhone OS 7_1 like Mac OS X) " +
	"AppleWebKit/537.51.2 (KHTML, like Gecko) Version/7.0 Mobile/11D167 " +
	"Safari/9537.53"

// User-Agent string of Firefox Web browser version 41 on desktop.
const uaDesktop = "Mozilla/5.0 (Windows NT 6.3; WOW64; rv:41.0) " +
	"Gecko/20100101 Firefox/41.0"

// User-Agent string of a MediaHub device.
const uaMediaHub = "Mozilla/5.0 (Linux; Android 4.4.2; X7 Quad Core " +
	"Build/KOT49H) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 " +
	"Chrome/30.0.0.0 Safari/537.36"

// File constants
const testLiteDataFile = "51Degrees-LiteV4.1.hash"
const testEnterpriseDataFile = "Enterprise-HashV41.hash"

// Func to be iterated with different performance profiles
type PerfProfileFunc func(perf PerformanceProfile, t *testing.T)

// Test function to be executed by a test decorator method
type TestFunc func(manager *ResourceManager, t *testing.T)

// performMultiPerfProfiles executes input function with different
// performance profiles
func performMultiPerfProfiles(perfFunc PerfProfileFunc, t *testing.T) {
	data := []PerformanceProfile{
		Default,
		LowMemory,
		Balanced,
		BalancedTemp,
		HighPerformance,
		InMemory,
	}
	for _, perf := range data {
		perfFunc(perf, t)
	}
}

// This is a decorator method which take a test function and execute it with
// different performance profile
func testDifferentPerformanceProfiles(properties string, testFunc TestFunc, t *testing.T) {
	dataFile := testDataFilePath(t)
	f := func(perf PerformanceProfile, t *testing.T) {
		// The C library's memory tracking is on while the test runs, so
		// anything made from the manager that the test does not free fails
		// it.
		left := allocatedDuring(func() {
			// Setup a resource manager, freed even if the test function
			// stops early.
			manager := NewResourceManager()
			defer manager.Free()
			// Create config per performance
			config := NewConfigHash(perf)
			config.SetAllowUnmatched(false)
			err := InitManagerFromFile(
				manager,
				*config,
				properties,
				dataFile,
			)
			if err != nil {
				log.Fatalf("Failed to initialize resource manager from file \"%s\"\n.",
					dataFile)
			}
			// Run the test
			testFunc(manager, t)
		})
		if left != 0 {
			t.Errorf("%d bytes of native memory were not freed with "+
				"performance profile %d.", left, perf)
		}
	}
	performMultiPerfProfiles(f, t)
}

// testDataFolders are where the tests look for a data file, in this order. The
// first is searched with its subfolders, and the scripts of the data repository
// put the file in the second.
var testDataFolders = []string{
	"..",
	filepath.Join("..", "..", "cxx", "data", "device-detection"),
}

// foundTestDataFile is the path of the data file in the first of
// testDataFolders that holds one, or empty where none does. It is looked for
// once, when a test first asks for it.
var foundTestDataFile = sync.OnceValue(func() string {
	for _, folder := range testDataFolders {
		if _, err := os.Stat(folder); err != nil {
			continue
		}
		path, err := GetFilePath(folder,
			[]string{testLiteDataFile, testEnterpriseDataFile})
		if err == nil {
			return path
		}
	}
	return ""
})

// testDataFilePath is the path of the data file the tests read. Without one the
// test is skipped, or fails where the environment variable CI is set, as it is
// on GitHub Actions. A build elsewhere sets CI to fail without the file.
func testDataFilePath(t *testing.T) string {
	t.Helper()
	path := foundTestDataFile()
	if path != "" {
		return path
	}
	const message = "put %s, or %s, in device-detection or in " +
		"cxx/data/device-detection to run this test"
	if os.Getenv("CI") != "" {
		t.Fatalf(message, testLiteDataFile, testEnterpriseDataFile)
	}
	t.Skipf(message, testLiteDataFile, testEnterpriseDataFile)
	return ""
}

// Without the data file a test skips, and fails where CI is set. Each case is
// this test run again in a process of its own, since a test that fails fails
// the run it is in.
func TestAMissingDataFileSkipsTheTestOrFailsItInCI(t *testing.T) {
	const again = "with-no-data-file"
	if flag.Arg(0) == again {
		foundTestDataFile = func() string { return "" }
		testDataFilePath(t)
		t.Fatal("the test went on without its data file")
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for ci, want := range map[string]string{"": "--- SKIP: ", "true": "--- FAIL: "} {
		run := exec.Command(program, "-test.v", "-test.run=^"+t.Name()+"$", again)
		run.Env = append(os.Environ(), "CI="+ci)
		output, err := run.CombinedOutput()
		if failed := err != nil; failed != (ci != "") {
			t.Errorf("with CI=%q the run ended with %v", ci, err)
		}
		for _, text := range []string{want + t.Name(), "put " + testLiteDataFile + ", or " +
			testEnterpriseDataFile + ", in device-detection or in cxx/data/device-detection"} {
			if !strings.Contains(string(output), text) {
				t.Errorf("with CI=%q the run doesn't say %q:\n%s", ci, text, output)
			}
		}
	}
}
