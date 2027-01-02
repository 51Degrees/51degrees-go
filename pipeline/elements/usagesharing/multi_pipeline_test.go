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

package usagesharing

import (
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/sequence"
)

// One usage sharing element in two Pipelines writes to each record the names
// of the Flow Elements in the Pipeline the record comes from.
// See https://github.com/51Degrees/specifications/blob/ab2583952/pipeline-specification/advanced-features/multi-pipeline-elements.md?plain=1#L16-L19
func TestOneElementInTwoPipelines(t *testing.T) {
	c := &capture{}
	srv := c.server()
	defer srv.Close()
	clk := newFakeClock()
	e := withClock(NewBuilder().SetShareUsageURL(srv.URL).
		SetMinimumEntriesPerMessage(1).SetTakeTimeout(0), clk).Build()
	build := func(elements ...core.FlowElement) core.Pipeline {
		b := core.NewPipelineBuilder()
		for _, el := range elements {
			b.AddFlowElement(el)
		}
		p, err := b.AddFlowElement(e).Build()
		if err != nil {
			t.Fatalf("build: %v", err)
		}
		t.Cleanup(func() { p.Close() })
		return p
	}
	alone := build()
	withSequence := build(sequence.New(nil))
	const name = "sequence.Element</FlowElement>"
	for i, run := range []struct {
		p    core.Pipeline
		want bool
	}{{alone, false}, {withSequence, true}, {alone, false}} {
		share(t, run.p, i)
		c.waitFor(t, i+1)
		record := devices(c)[i]
		if !strings.Contains(record, "usagesharing.Element</FlowElement>") {
			t.Errorf("record %d does not name the usage sharing element: %s",
				i+1, record)
		}
		if got := strings.Contains(record, name); got != run.want {
			t.Errorf("record %d names the Sequence Element is %v, want %v",
				i+1, got, run.want)
		}
		clk.advance(invariantInterval)
	}
}
