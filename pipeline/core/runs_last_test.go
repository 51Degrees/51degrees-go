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

import (
	"log/slog"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// lastElement is a Flow Element that must be the last Flow Element of a
// Pipeline, outside any parallel group, as the usage sharing element must.
type lastElement struct{ *BaseElement }

func newLastElement() *lastElement {
	return &lastElement{NewBaseElement("last", nil, nil)}
}

func (e *lastElement) Process(FlowData) error { return nil }

func (e *lastElement) RunsLast() string { return "the test element" }

// warnsOfItsPlace reports whether log holds the warning that says an
// element must be last and outside any parallel group.
func warnsOfItsPlace(log *recordedLog) bool {
	text := log.String()
	return strings.Contains(text, "level=WARN") &&
		strings.Contains(text, "must be the last Flow Element") &&
		strings.Contains(text, "outside any parallel group")
}

// recordingLogger gives a logger that writes to the recordedLog it gives.
func recordingLogger() (*slog.Logger, *recordedLog) {
	log := &recordedLog{}
	return slog.New(slog.NewTextHandler(log, nil)), log
}

// A builder builds a Pipeline that puts an element that must run last
// anywhere but last, or in a parallel group, and logs a warning, so code
// that adds it elsewhere keeps working. One that puts it last builds with no
// warning. Where the builder puts the element is tested below.
// See https://github.com/51Degrees/specifications/blob/a90ba516a3bfadc58dd7a51535d83af6bdaed291/pipeline-specification/pipeline-elements/usage-sharing-element.md?plain=1#L106-L112
func TestAnElementThatMustRunLastAnywhereElseLogsAWarning(t *testing.T) {
	other := func() FlowElement {
		return newFuncElement("other", nil, func(FlowData) error { return nil })
	}
	for _, c := range []struct {
		name    string
		builder *PipelineBuilder
	}{
		{"first", NewPipelineBuilder().AddFlowElement(newLastElement()).
			AddFlowElement(other())},
		{"in a parallel group", NewPipelineBuilder().
			AddParallel(other(), newLastElement())},
		{"in a parallel group at the end", NewPipelineBuilder().
			AddFlowElement(other()).AddParallel(newLastElement())},
		{"in a group inside a parallel group", NewPipelineBuilder().
			AddFlowElement(other()).AddFlowElement(NewParallelElements(nil,
			NewParallelElements(nil, newLastElement())))},
	} {
		t.Run(c.name, func(t *testing.T) {
			logger, log := recordingLogger()
			p, err := c.builder.SetLogger(logger).Build()
			if err != nil {
				t.Fatalf("the Pipeline was refused: %v", err)
			}
			defer p.Close()
			if err := p.CreateFlowData().Process(); err != nil {
				t.Errorf("processing gave %v", err)
			}
			if !warnsOfItsPlace(log) {
				t.Errorf("the log does not warn that the element must be "+
					"the last Flow Element and outside any parallel group. "+
					"The log is:\n%s", log)
			}
		})
	}
	logger, log := recordingLogger()
	p, err := NewPipelineBuilder().SetLogger(logger).
		AddFlowElement(other()).AddFlowElement(newLastElement()).Build()
	if err != nil {
		t.Fatalf("a Pipeline with the element last was refused: %v", err)
	}
	p.Close()
	if warnsOfItsPlace(log) {
		t.Errorf("a Pipeline with the element last logged a warning:\n%s", log)
	}
}

// A Pipeline built from a configuration that puts the element first, or in
// a parallel group, is built in the same way, with the element moved to the
// end and the warning.
func TestAnElementThatMustRunLastAnywhereElseFromAConfigurationLogsAWarning(t *testing.T) {
	registry := NewBuilderRegistry()
	registry.Register("Last", func(map[string]any, *slog.Logger) (FlowElement, error) {
		return newLastElement(), nil
	})
	registry.Register("Other", func(map[string]any, *slog.Logger) (FlowElement, error) {
		return newFuncElement("other", nil, func(FlowData) error { return nil }), nil
	})
	for name, elements := range map[string][]ElementOptions{
		"first": {{BuilderName: "Last"}, {BuilderName: "Other"}},
		"in a group": {{BuilderName: "Other"},
			{SubElements: []ElementOptions{{BuilderName: "Last"}}}},
	} {
		t.Run(name, func(t *testing.T) {
			logger, log := recordingLogger()
			p, err := registry.BuildFromConfiguration(
				PipelineOptions{Elements: elements}, logger)
			if err != nil {
				t.Fatalf("the Pipeline was refused: %v", err)
			}
			defer p.Close()
			if !warnsOfItsPlace(log) {
				t.Errorf("the log does not warn that the element must be "+
					"the last Flow Element and outside any parallel group. "+
					"The log is:\n%s", log)
			}
			elements := p.FlowElements()
			if got := elements[len(elements)-1].DataKey(); got != "last" {
				t.Errorf("the last element is %s, want the element that "+
					"must run last", got)
			}
		})
	}
}

// sawElement must run last, and records the keys of the Element Data the
// Flow Data holds when it processes.
type sawElement struct {
	*lastElement
	saw []string
}

func (e *sawElement) Process(fd FlowData) error {
	for key := range fd.ElementDataAsMap() {
		e.saw = append(e.saw, key)
	}
	sort.Strings(e.saw)
	return nil
}

// A builder moves an element that must run last to the end of the
// Pipeline, wherever it was added, and logs one warning that says so. One
// added first or in the middle then reads what every other element added, and
// one in a parallel group, at any depth, runs once every member of the group
// has finished rather than while they write. A group left with no members is
// left out. One added last stays there with no warning.
// See https://github.com/51Degrees/specifications/blob/a90ba516a3bfadc58dd7a51535d83af6bdaed291/pipeline-specification/pipeline-elements/usage-sharing-element.md?plain=1#L106-L112
func TestAnElementThatMustRunLastIsMovedToTheEnd(t *testing.T) {
	for _, c := range []struct {
		name     string
		builder  func(last FlowElement) *PipelineBuilder
		elements int
		saw      []string
		warnings int
	}{
		{"first", func(last FlowElement) *PipelineBuilder {
			return NewPipelineBuilder().AddFlowElement(last).
				AddFlowElement(writerElement("a")).
				AddFlowElement(writerElement("b"))
		}, 3, []string{"a", "b"}, 1},
		{"in the middle", func(last FlowElement) *PipelineBuilder {
			return NewPipelineBuilder().AddFlowElement(writerElement("a")).
				AddFlowElement(last).AddFlowElement(writerElement("b"))
		}, 3, []string{"a", "b"}, 1},
		{"last", func(last FlowElement) *PipelineBuilder {
			return NewPipelineBuilder().AddFlowElement(writerElement("a")).
				AddFlowElement(writerElement("b")).AddFlowElement(last)
		}, 3, []string{"a", "b"}, 0},
		{"in a group with another member", func(last FlowElement) *PipelineBuilder {
			return NewPipelineBuilder().
				AddParallel(writerElement("a"), last).
				AddFlowElement(writerElement("b"))
		}, 3, []string{"a", "b"}, 1},
		{"alone in a group", func(last FlowElement) *PipelineBuilder {
			return NewPipelineBuilder().AddParallel(last).
				AddFlowElement(writerElement("b"))
		}, 2, []string{"b"}, 1},
		{"in a group inside a group", func(last FlowElement) *PipelineBuilder {
			return NewPipelineBuilder().AddFlowElement(NewParallelElements(nil,
				writerElement("a"), NewParallelElements(nil, last))).
				AddFlowElement(writerElement("b"))
		}, 3, []string{"a", "b"}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			last := &sawElement{lastElement: newLastElement()}
			logger, log := recordingLogger()
			p, err := c.builder(last).SetLogger(logger).Build()
			if err != nil {
				t.Fatalf("the Pipeline was refused: %v", err)
			}
			defer p.Close()
			warnings := strings.Count(log.String(),
				"must be the last Flow Element")
			if warnings != c.warnings {
				t.Errorf("the log holds %d warnings that the element must "+
					"be last, want %d. The log is:\n%s", warnings,
					c.warnings, log)
			}
			if c.warnings > 0 && !strings.Contains(log.String(),
				"to the end of the Pipeline") {
				t.Errorf("the warning does not say the element is moved to "+
					"the end of the Pipeline. The log is:\n%s", log)
			}
			elements := p.FlowElements()
			if len(elements) != c.elements {
				t.Errorf("the Pipeline holds %d elements, want %d",
					len(elements), c.elements)
			}
			if elements[len(elements)-1] != FlowElement(last) {
				t.Errorf("the last element is %s, want the element that "+
					"must run last", elements[len(elements)-1].DataKey())
			}
			if err := p.CreateFlowData().Process(); err != nil {
				t.Errorf("processing gave %v", err)
			}
			if !reflect.DeepEqual(last.saw, c.saw) {
				t.Errorf("the element that must run last saw %v, want %v",
					last.saw, c.saw)
			}
		})
	}
}
