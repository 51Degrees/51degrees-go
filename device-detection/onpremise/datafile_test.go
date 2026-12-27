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

package onpremise

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The data files the tests read. The build fetches both.
const (
	liteTestDataFile = "51Degrees-LiteV4.1.hash"
	tacTestDataFile  = "TAC-HashV41.hash"
)

// testDataFolders are where the tests look for a data file, in this order. The
// build puts it in the module folder, and the scripts of the data repository
// put it in the second.
var testDataFolders = []string{
	"..",
	filepath.Join("..", "..", "cxx", "data", "device-detection"),
}

// liteDataFile gives the path of the Lite data file, or skips the test with
// a message saying where to put it, as testDataPath does.
func liteDataFile(t *testing.T) string {
	t.Helper()
	return testDataPath(t, liteTestDataFile)
}

// testDataPath is the absolute path of the data file name in the first of
// testDataFolders that holds it. Without it the test is skipped, or fails where
// the environment variable CI is set, as it is on GitHub Actions. A build
// elsewhere sets CI to fail without the file.
func testDataPath(t *testing.T, name string) string {
	t.Helper()
	var missing []error
	for _, folder := range testDataFolders {
		path, err := filepath.EvalSymlinks(filepath.Join(folder, name))
		if err == nil {
			path, err = filepath.Abs(path)
		}
		if err == nil {
			return path
		}
		missing = append(missing, err)
	}
	const message = "put %s in device-detection or in " +
		"cxx/data/device-detection to run this test:\n%v"
	if os.Getenv("CI") != "" {
		t.Fatalf(message, name, errors.Join(missing...))
	}
	t.Skipf(message, name, errors.Join(missing...))
	return ""
}
