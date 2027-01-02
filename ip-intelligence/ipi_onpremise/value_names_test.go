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

package ipi_onpremise

import (
	"reflect"
	"testing"
)

// Values gives the values of a Property by its name in any case.
// See https://github.com/51Degrees/specifications/blob/ab2583952447b325b29af1ebd6a87645e31e2e37/pipeline-specification/features/access-to-results.md?plain=1#L9-L11
func TestValuesOfANameInAnyCase(t *testing.T) {
	data, err := newTestPipelineEngine(t).Engine().ProcessData(compatibleAddress)
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	want, err := data.Values("AsnName")
	if err != nil || len(want) == 0 {
		t.Fatalf("AsnName is %v with error %v", want, err)
	}
	for _, name := range []string{"asnname", "ASNNAME"} {
		if got, err := data.Values(name); err != nil ||
			!reflect.DeepEqual(got, want) {
			t.Errorf("Values(%q) is %v with error %v, want the values of "+
				"AsnName", name, got, err)
		}
	}
	if _, err := data.Values("NoSuchProperty"); err == nil {
		t.Error("Values gave no error for a name that is no Property")
	}
}
