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

package agentsignature

import (
	"strings"
	"testing"
)

// A key directory nested 64 levels deep, counting its outermost object, is
// read, and one nested 65 levels deep is not. A bracket inside a string is
// not a level.
func TestADirectoryIsReadTo64Levels(t *testing.T) {
	nested := func(levels int) string {
		// The object itself is the first level.
		return strings.TrimSuffix(testDirectory(""), "}") + `,"extra":` +
			strings.Repeat("[", levels-1) + strings.Repeat("]", levels-1) + "}"
	}
	for _, c := range []struct {
		name, body, status, reason string
	}{
		{"64 levels", nested(64), StatusVerified, ReasonVerified},
		{"65 levels", nested(65), StatusUnverified, ReasonDirectoryUnavailable},
		{"brackets in a string", testDirectory(`a\"` + strings.Repeat("[{", 70)),
			StatusVerified, ReasonVerified},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, newFakeTransport().with(testDirectoryURL,
				directoryResponse(c.body)), nil)
			wantOutcome(t, h.process(t, newSigner().signRequest().evidence("header")),
				c.status, c.reason)
		})
	}
}
