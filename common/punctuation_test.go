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

import (
	"bytes"
	"strings"
	"testing"
)

// longDash is the character the repository's own text does not use. A
// comma, a full stop or plain words do its job.
const longDash = string(rune(0x2014))

// writtenElsewhere reports whether a tracked file holds text this
// repository does not write, being the licence, the C sources generated
// from cxx, and the copies of the JavaScript templates and derived property
// scripts, which must match their submodules.
func writtenElsewhere(file string) bool {
	return file == "LICENSE" ||
		strings.HasSuffix(file, "-cxx.c") ||
		strings.HasSuffix(file, "-cxx.h") ||
		strings.HasPrefix(file,
			"pipeline/elements/javascriptbuilder/javascript-templates/") ||
		strings.HasPrefix(file, "pipeline/elements/derivedproperty/scripts/")
}

// No tracked text file this repository writes has a long dash, in prose,
// comments or strings. The submodules are not read.
func TestNoTrackedFileHasALongDash(t *testing.T) {
	root, files := trackedFiles(t)
	for _, file := range files {
		if writtenElsewhere(file) {
			continue
		}
		lines := bytes.Split(readTracked(t, root, file), []byte("\n"))
		for i, line := range lines {
			if bytes.Contains(line, []byte(longDash)) {
				t.Errorf("%s line %d has a long dash: %s", file, i+1,
					bytes.TrimSpace(line))
			}
		}
	}
}
