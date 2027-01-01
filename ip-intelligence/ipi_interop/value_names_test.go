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

package ipi_interop

import "testing"

// A Property is found by its name in any case. A name given in the case the
// values have it in is found first.
// See https://github.com/51Degrees/specifications/blob/ab2583952447b325b29af1ebd6a87645e31e2e37/pipeline-specification/features/access-to-results.md?plain=1#L9-L11
func TestValuesAreFoundByNameInAnyCase(t *testing.T) {
	values := Values{}
	values.AppendWithWeight("AsnName", "exact", 0.5)
	values.AppendWithWeight("ASNNAME", "upper", 0.25)
	values.AppendWithWeight("Mcc", "234", 1)
	values.InitProperty("Empty")
	for _, c := range []struct {
		name   string
		value  any
		weight float64
		found  bool
	}{
		{"AsnName", "exact", 0.5, true},
		{"ASNNAME", "upper", 0.25, true},
		{"mcc", "234", 1, true},
		{"MCC", "234", 1, true},
		{"empty", "", 0, false},
		{"other", "", 0, false},
	} {
		if value, found := values.GetValueByProperty(c.name); value != c.value ||
			found != c.found {
			t.Errorf("GetValueByProperty(%q) is %v, %v, want %v, %v", c.name,
				value, found, c.value, c.found)
		}
		value, weight, found := values.GetValueWeightByProperty(c.name)
		if value != c.value || weight != c.weight || found != c.found {
			t.Errorf("GetValueWeightByProperty(%q) is %v, %v, %v, want %v, %v, "+
				"%v", c.name, value, weight, found, c.value, c.weight, c.found)
		}
	}
}
