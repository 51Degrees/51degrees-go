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
	"testing"
)

// "The Flow Elements that share an instance are those with the same Element
// Data key ... and a Flow Element whose specification says it writes named
// Properties of another Flow Element's instance ... A Flow Element of the
// second kind writes only the Properties its specification names."
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/features/thread-safety.md?plain=1#L145-L155

// newGuardedData gives Element Data that refuses a late write with a panic,
// as Element Data that calls CheckWrite does.
func newGuardedData() *guardedData { return &guardedData{values: map[string]any{}} }

// sharer writes one value into the Element Data another Flow Element adds
// under the key it shares.
type sharer struct {
	*BaseElement
	shared string
}

func newSharer(shared string) *sharer {
	return &sharer{BaseElement: NewBaseElement("sharer", nil, nil), shared: shared}
}

func (s *sharer) SharedDataKeys() []string { return []string{s.shared} }

func (s *sharer) Process(fd FlowData) error {
	if d, err := fd.Get(s.shared); err == nil {
		d.Set("written", true)
	}
	return nil
}

// provider adds the Element Data under key.
func provider(key string, data func() ElementData) *funcElement {
	return newFuncElement(key, nil, func(fd FlowData) error {
		fd.GetOrAdd(key, func(FlowData) ElementData { return data() })
		return nil
	})
}

// A Flow Element that shares another's Element Data writes it while it
// processes, as the Flow Element that provides it does, so neither a guard
// that refuses a late write nor one that warns of it is touched.
func TestAFlowElementWritesTheElementDataItShares(t *testing.T) {
	for _, c := range []struct {
		name string
		data func() ElementData
	}{
		{"guard that refuses", func() ElementData { return newGuardedData() }},
		{"guard that warns", func() ElementData { return NewBaseElementData() }},
	} {
		t.Run(c.name, func(t *testing.T) {
			fd, log := processed(t, NewPipelineBuilder().
				AddFlowElement(provider("device", c.data)).
				AddFlowElement(newSharer("device")))
			if fd.HasErrors() {
				t.Fatalf("processing gave the errors %v", fd.Errors())
			}
			d, err := fd.Get("device")
			if err != nil {
				t.Fatal(err)
			}
			if v, err := d.Get("written"); err != nil || v != true {
				t.Errorf("the shared Element Data holds %v (%v), want true", v, err)
			}
			wantLogged(t, log, lateSetMessage, 0)
		})
	}
}

// Once the Flow Element that shares the Element Data has finished, a write
// to it is a late write again.
func TestTheSharedElementDataIsFinishedAfterTheSharer(t *testing.T) {
	fd, _ := processed(t, NewPipelineBuilder().
		AddFlowElement(provider("device", func() ElementData { return newGuardedData() })).
		AddFlowElement(newSharer("device")))
	d, err := fd.Get("device")
	if err != nil {
		t.Fatal(err)
	}
	if r := panicOf(func() { d.Set("later", true) }); r == nil {
		t.Error("a write after the sharer finished went ahead, want a panic")
	}
}

// A Pipeline with a Flow Element that shares another's Element Data as a
// member of a parallel group, at any depth, is built.
func TestASharerInAParallelGroupIsBuilt(t *testing.T) {
	other := func(key string) FlowElement { return newFuncElement(key, nil, func(FlowData) error { return nil }) }
	for _, c := range []struct {
		name    string
		builder *PipelineBuilder
	}{
		{"in the group", NewPipelineBuilder().
			AddFlowElement(provider("device", newBaseData)).
			AddParallel(newSharer("device"), other("a"))},
		{"in a group inside the group", NewPipelineBuilder().
			AddFlowElement(provider("device", newBaseData)).
			AddParallel(other("b"), NewParallelElements(nil, newSharer("device"), other("c")))},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, err := c.builder.SetLogger(quietLogger()).Build()
			if err != nil {
				t.Fatalf("the Pipeline was not built: %v", err)
			}
			p.Close()
		})
	}
}

// newBaseData gives new BaseElementData as ElementData.
func newBaseData() ElementData { return NewBaseElementData() }

// countingSharer shares the keys it's given and counts how often its shared
// keys are read.
type countingSharer struct {
	*BaseElement
	shared string
	reads  int
}

func (s *countingSharer) SharedDataKeys() []string {
	s.reads++
	return []string{s.shared}
}

func (s *countingSharer) Process(FlowData) error { return nil }

// Build reads each Flow Element's shared keys once, so the keys the Pipeline
// opens for writing and the keys WriteRecorder gives come from one answer.
func TestBuildReadsTheSharedKeysOnce(t *testing.T) {
	for _, grouped := range []bool{false, true} {
		s := &countingSharer{BaseElement: NewBaseElement("counting", nil, nil), shared: "device"}
		builder := NewPipelineBuilder()
		if grouped {
			builder.AddParallel(s, provider("other", func() ElementData { return NewBaseElementData() }))
		} else {
			builder.AddFlowElement(s)
		}
		p, err := builder.Build()
		if err != nil {
			t.Fatal(err)
		}
		if s.reads != 1 {
			t.Errorf("in a group %v, the shared keys were read %d times at build, want 1",
				grouped, s.reads)
		}
		_ = p.Close()
	}
}
