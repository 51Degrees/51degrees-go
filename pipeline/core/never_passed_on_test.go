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

package core

import "testing"

// The eight keys are given in any letter case and as whole keys.
// See https://github.com/51Degrees/specifications/blob/4f84037bbbeaa2253681e3f3c0b913b42c244755/pipeline-specification/features/advertize-accepted-evidence.md#passing-evidence-on
func TestTheEightKeysAreNeverPassedOn(t *testing.T) {
	names := []string{"signature", "signature-input", "signature-agent",
		"host", "protocol", "request-method", "request-path", "request-query"}
	if len(neverPassedOn) != len(names) {
		t.Errorf("the list holds %d keys, want %d", len(neverPassedOn), len(names))
	}
	for _, name := range names {
		for key, want := range map[string]bool{
			"query." + name:   true,
			"QUERY." + name:   true,
			name:              false,
			"header." + name:  false,
			"server." + name:  false,
			"query.x." + name: false,
			"x.query." + name: false,
		} {
			if got := IsNeverPassedOn(key); got != want {
				t.Errorf("IsNeverPassedOn(%q) = %v, want %v", key, got, want)
			}
		}
	}
	if !IsNeverPassedOn("Query.Signature-INPUT") {
		t.Error("the letter case of the name counts")
	}
}
