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
	"reflect"
	"strings"
	"testing"
)

// singleReaderElement is a Flow Element whose Element Data is read by one
// goroutine at a time.
type singleReaderElement struct{ *funcElement }

func (singleReaderElement) SingleReader() bool { return true }

// readingElement is a Flow Element that reads other Element Data.
type readingElement struct{ *funcElement }

func (readingElement) ReadsElementData() string { return "the test element" }

// ownGroup is a group of a type of its own.
type ownGroup struct{ *ParallelElements }

// A member of a parallel group that reads other Element Data runs after the
// group, with a warning, where an element whose Element Data is read by one
// goroutine at a time comes before the group or is in it. It stays in the group where no
// such element does, and where it is the only member.
func TestAReaderRunsAfterItsParallelGroup(t *testing.T) {
	none := func(FlowData) error { return nil }
	element := func(key string) *funcElement { return newFuncElement(key, nil, none) }
	reader := func(key string) FlowElement { return readingElement{element(key)} }
	single := singleReaderElement{element("single")}
	for _, c := range []struct {
		name  string
		added []FlowElement
		want  []string
		warns int
	}{
		{"after the group", []FlowElement{single, NewParallelElements(nil, reader("a"), element("b"), reader("c"))},
			[]string{"single", "parallel[b]", "a", "c"}, 2},
		{"from a group in a group", []FlowElement{single, NewParallelElements(nil, element("b"),
			NewParallelElements(nil, reader("a"), element("c")))},
			[]string{"single", "parallel[b+parallel[c]]", "a"}, 1},
		{"a group of readers", []FlowElement{single, NewParallelElements(nil, reader("a"), reader("c"))},
			[]string{"single", "a", "c"}, 2},
		{"the one before is in a group", []FlowElement{NewParallelElements(nil, single, element("b")),
			NewParallelElements(nil, reader("a"), element("c"))},
			[]string{"parallel[single+b]", "parallel[c]", "a"}, 1},
		{"the one read is in the same group", []FlowElement{NewParallelElements(nil, single, reader("a"), reader("c"))},
			[]string{"parallel[single]", "a", "c"}, 2},
		{"no such element before", []FlowElement{element("d"), NewParallelElements(nil, reader("a"), element("b"))},
			[]string{"d", "parallel[a+b]"}, 0},
		{"the only member", []FlowElement{single, NewParallelElements(nil, reader("a"))},
			[]string{"single", "parallel[a]"}, 0},
		{"no reader", []FlowElement{single, NewParallelElements(nil, element("a"), element("b"))},
			[]string{"single", "parallel[a+b]"}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			logger, log := recordingLogger()
			b := NewPipelineBuilder().SetLogger(logger)
			for _, e := range c.added {
				b.AddFlowElement(e)
			}
			p, err := b.Build()
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			var got []string
			for _, e := range p.(*pipeline).elements {
				got = append(got, e.DataKey())
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("the elements run as %v, want %v", got, c.want)
			}
			if n := strings.Count(log.String(), "It runs after its parallel group"); n != c.warns {
				t.Errorf("%d warnings, want %d", n, c.warns)
			}
		})
	}
}

// inTurn is a group of a type of its own that runs its members one after
// another.
type inTurn struct{ ownGroup }

func (inTurn) IsConcurrent() bool { return false }

// Build can't move a member out of a group of a type of its own, so it logs a
// warning, as it does where such a group is in a ParallelElements. It logs none
// where the group runs its members one after another.
func TestAReaderInAGroupOfAnotherTypeIsWarnedOf(t *testing.T) {
	none := func(FlowData) error { return nil }
	element := func(key string) *funcElement { return newFuncElement(key, nil, none) }
	alone := func(e ownGroup) FlowElement { return e }
	for _, c := range []struct {
		name  string
		wrap  func(ownGroup) FlowElement
		warns int
	}{
		{"on its own", alone, 1},
		{"in a group", func(e ownGroup) FlowElement { return NewParallelElements(nil, e, element("d")) }, 1},
		{"one after another", func(e ownGroup) FlowElement { return inTurn{e} }, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			logger, log := recordingLogger()
			group := c.wrap(ownGroup{NewParallelElements(nil, readingElement{element("a")}, element("b"))})
			p, err := NewPipelineBuilder().SetLogger(logger).
				AddFlowElement(singleReaderElement{element("single")}).AddFlowElement(group).Build()
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			if n := strings.Count(log.String(), "Add it after the group."); n != c.warns {
				t.Errorf("%d warnings, want %d: %s", n, c.warns, log)
			}
			if got := p.(*pipeline).elements[1]; got != group {
				t.Errorf("the group is %v, want the one added", got.DataKey())
			}
		})
	}
}
