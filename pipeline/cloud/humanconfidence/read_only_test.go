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

package humanconfidence_test

import (
	"errors"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/humanconfidence"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// The engine's data, the derived Element Data, cannot be written once it has
// processed. A late write panics, as it does for the Derived Property
// Element, because the data holds its values in a map that takes no lock.
// See https://github.com/51Degrees/specifications/blob/a90ba516a3bfadc58dd7a51535d83af6bdaed291/pipeline-specification/features/thread-safety.md?plain=1#L156-L158
func TestEngineDataWrittenLate(t *testing.T) {
	p, err := core.NewPipelineBuilder().AddFlowElement(humanconfidence.New(nil)).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer p.Close()
	fd := p.CreateFlowData()
	fd.AddEvidence("query.humanconfidence", "sealed")
	if err := fd.Process(); err != nil {
		t.Fatalf("process: %v", err)
	}
	data, err := fd.Get("derived")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer func() {
		r := recover()
		if err, ok := r.(error); !ok || !errors.Is(err, core.ErrElementDataFinished) {
			t.Errorf("a write after processing panicked with %v, want an "+
				"error that wraps %q", r, core.ErrElementDataFinished)
		}
	}()
	data.Set("written-after-processing", true)
}
