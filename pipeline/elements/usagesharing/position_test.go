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
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/sequence"
)

// A Pipeline that puts the usage sharing element anywhere but last, or in a
// parallel group, is built, so code that adds it elsewhere keeps working,
// and the builder logs one warning that says it must be the last Flow
// Element and outside any parallel group. The element is moved to the end of
// the Pipeline, so it reads the Evidence every other element adds.
// See https://github.com/51Degrees/specifications/blob/a90ba516a3bfadc58dd7a51535d83af6bdaed291/pipeline-specification/pipeline-elements/usage-sharing-element.md?plain=1#L106-L112
func TestTheUsageSharingElementAnywhereButLastLogsAWarning(t *testing.T) {
	sharing := func() *Element {
		return NewBuilder().SetSharePercentage(0).
			SetShareUsageURL("http://127.0.0.1:1/").Build()
	}
	engineKeyed := func(key string) core.FlowElement {
		return &userAgentEngine{BaseElement: core.NewBaseElement(key,
			core.NewWhitelistFilter("header.user-agent"), nil)}
	}
	engine := func() core.FlowElement { return engineKeyed("device") }
	for _, c := range []struct {
		name     string
		elements func(e *Element) *core.PipelineBuilder
	}{
		{"first", func(e *Element) *core.PipelineBuilder {
			return core.NewPipelineBuilder().AddFlowElement(e).
				AddFlowElement(engine())
		}},
		{"in the middle", func(e *Element) *core.PipelineBuilder {
			return core.NewPipelineBuilder().AddFlowElement(engine()).
				AddFlowElement(e).AddFlowElement(engineKeyed("location"))
		}},
		{"in a parallel group", func(e *Element) *core.PipelineBuilder {
			return core.NewPipelineBuilder().AddParallel(engine(), e)
		}},
		{"in a group inside a parallel group", func(e *Element) *core.PipelineBuilder {
			return core.NewPipelineBuilder().AddFlowElement(engine()).
				AddFlowElement(core.NewParallelElements(nil,
					core.NewParallelElements(nil, e)))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := sharing()
			defer e.Close()
			log := &usageLog{}
			p, err := c.elements(e).SetLogger(slog.New(log)).Build()
			if err != nil {
				t.Fatalf("the Pipeline was refused: %v", err)
			}
			defer p.Close()
			fd := p.CreateFlowData()
			fd.AddEvidence("header.user-agent", "agent")
			if err := fd.Process(); err != nil {
				t.Errorf("processing gave %v", err)
			}
			warnings := log.matching(slog.LevelWarn, "must be the last Flow Element")
			if len(warnings) != 1 {
				t.Fatalf("the builder logged %d warnings that the element "+
					"must be last, want 1: %v", len(warnings), warnings)
			}
			for _, want := range []string{"usage sharing element",
				"outside any parallel group", "to the end of the Pipeline"} {
				if !strings.Contains(warnings[0], want) {
					t.Errorf("the warning %q does not say %q", warnings[0], want)
				}
			}
			elements := p.FlowElements()
			if last := elements[len(elements)-1]; last != core.FlowElement(e) {
				t.Errorf("the last element is %s, want the usage sharing "+
					"element", last.DataKey())
			}
		})
	}
}

// groupRequests is how many requests the test below processes.
const groupRequests = 50

// The usage sharing element added to a parallel group with the Sequence
// Element is moved to the end of the Pipeline, with a warning. So it reads
// the session id and sequence once the Sequence Element has written them,
// never while it writes them, and shares the sequence of every request. Run
// with -race, a group that kept the element reads the Sequence Element's
// data while it is written.
func TestTheUsageSharingElementInAGroupWithTheSequenceElementRunsAfterIt(t *testing.T) {
	c := &capture{}
	srv := c.server()
	t.Cleanup(srv.Close)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	e, err := Factory(map[string]any{"ShareUsageUrl": srv.URL,
		"MinimumEntriesPerMessage": 1}, quiet)
	if err != nil {
		t.Fatalf("factory: %v", err)
	}
	log := &usageLog{}
	p, err := core.NewPipelineBuilder().SetLogger(slog.New(log)).
		AddParallel(sequence.New(quiet), e).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	t.Cleanup(func() { p.Close() })
	if moved := log.matching(slog.LevelWarn, "moved out of its parallel "+
		"group"); len(moved) != 1 {
		t.Errorf("the builder logged %d warnings that the element was "+
			"moved, want 1: %v", len(moved), moved)
	}
	for i := 0; i < groupRequests; i++ {
		fd := p.CreateFlowData()
		fd.AddEvidence("header.user-agent", fmt.Sprint("agent ", i))
		fd.AddEvidence(sequence.EvidenceSequence, "3")
		if err := fd.Process(); err != nil {
			t.Fatalf("process: %v", err)
		}
	}
	waitForEntries(t, c, groupRequests)
	for _, record := range devices(c) {
		if got := sequenceTag.FindStringSubmatch(record); got == nil ||
			got[1] != "4" {
			t.Errorf("a shared record holds the sequence %v, want 4, the "+
				"sequence the Sequence Element gave", got)
		}
	}
}
