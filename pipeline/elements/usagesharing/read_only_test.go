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

package usagesharing

import (
	"testing"
)

// Every Flow Element has a test of a write to its Element Data once it has
// processed, as TestEveryFlowElementHasALateWriteTest in the core package
// checks. The usage sharing element adds no Element Data, so nothing can be
// written late, and this test checks that it adds none. If it ever adds
// some, this test fails, and is replaced by one that writes that Element
// Data late.
func TestElementDataWrittenLate(t *testing.T) {
	p, e := newSharingPipeline(t, NewBuilder())
	fd := p.CreateFlowData()
	fd.AddEvidence("header.user-agent", "agent")
	if err := fd.Process(); err != nil {
		t.Fatalf("process: %v", err)
	}
	if d, err := fd.Get(e.DataKey()); err == nil {
		t.Errorf("the usage sharing element added %T", d)
	}
}
