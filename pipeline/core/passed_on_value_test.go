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

package core

import "testing"

// The headers that hold credentials are left out, the Referer header is passed
// on up to its first "?", and every other value is unchanged.
func TestPassedOnValue(t *testing.T) {
	const page = "https://example.com/a"
	for _, tc := range []struct {
		key, value, want string
		ok               bool
	}{
		{"header.authorization", "Basic abc", "", false},
		{"Header.Authorization", "Basic abc", "", false},
		{"header.proxy-authorization", "Basic abc", "", false},
		{"server.header.authorization", "Basic abc", "", false},
		{"header.x-authorization", "value", "value", true},
		{"header.authorization-x", "value", "value", true},
		{"authorization", "value", "value", true},
		{"myheader.authorization", "value", "value", true},
		{"myheader.referer", page + "?q=1", page + "?q=1", true},
		{"header.referer", page + "?q=1", page, true},
		{"HEADER.Referer", page + "?q=1?r=2", page, true},
		{"server.header.referer", page + "?", page, true},
		{"header.referer", page, page, true},
		{"header.referer", "?q=1", "", true},
		{"header.referer", "", "", true},
		{"header.referer", page + "#b?q=1", page + "#b", true},
		{"header.x-referer", page + "?q=1", page + "?q=1", true},
		{"header.user-agent", "a?b", "a?b", true},
		{"", "a?b", "a?b", true},
	} {
		if got, ok := PassedOnValue(tc.key, tc.value); got != tc.want || ok != tc.ok {
			t.Errorf("PassedOnValue(%q, %q) = %q, %v, want %q, %v", tc.key,
				tc.value, got, ok, tc.want, tc.ok)
		}
	}
}
