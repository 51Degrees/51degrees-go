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

package derivedproperty

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// The Derived Property Element's data cannot be written once it has
// processed. A late write panics, as core.WriteGuard.CheckWrite does,
// because the data holds its values in a map that takes no lock, so a write
// could race a reader in a parallel group.
func TestElementDataWrittenLate(t *testing.T) {
	fd := processedBand(t)
	data, err := fd.Get(DataKey)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	wantWriteToPanic(t, data)
	if _, err := data.Get("written-after-processing"); err == nil {
		t.Error("the value written after processing was stored")
	}
}

// processedBand processes a Flow Data through a Pipeline that ends with the
// Band script's element, followed by more, and gives the Flow Data.
func processedBand(t *testing.T, more ...core.FlowElement) core.FlowData {
	t.Helper()
	e, err := NewBuilder().AddScript("Band", bandYAML).Build()
	if err != nil {
		t.Fatalf("build element: %v", err)
	}
	b := core.NewPipelineBuilder()
	for _, stub := range sourcesFor(e, nil) {
		b.AddFlowElement(stub)
	}
	b.AddFlowElement(e)
	if len(more) > 0 {
		b.AddParallel(more...)
	}
	p, err := b.Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	t.Cleanup(func() { p.Close() })
	fd := p.CreateFlowData()
	if err := fd.Process(); err != nil && len(more) == 0 {
		t.Fatalf("process: %v", err)
	}
	return fd
}

// wantWriteToPanic fails t unless a write to d panics with an error that
// wraps core.ErrElementDataFinished.
func wantWriteToPanic(t *testing.T, d core.ElementData) {
	t.Helper()
	defer func() {
		r := recover()
		if err, ok := r.(error); !ok || !errors.Is(err, core.ErrElementDataFinished) {
			t.Errorf("a write after processing panicked with %v, want an "+
				"error that wraps %q", r, core.ErrElementDataFinished)
		}
	}()
	d.Set("written-after-processing", true)
}

// groupMember is a member of a parallel group that runs process.
type groupMember struct {
	*core.BaseElement
	process func(core.FlowData) error
}

func (m *groupMember) Process(fd core.FlowData) error { return m.process(fd) }

// lateWriteRounds is how many times each member of the group below reads or
// writes the Derived Property Element's data.
const lateWriteRounds = 500

// A member of a parallel group that writes the Derived Property Element's
// data late, while another member reads it, is stopped by the panic before
// the value reaches the data, which takes no lock. So the race detector
// finds no race, the program does not end with a concurrent map read and map
// write, and the panic is recorded as the writer's error.
func TestALateWriteRacingAReaderInAGroupIsRefused(t *testing.T) {
	reads := 0
	reader := &groupMember{core.NewBaseElement("reader", nil, nil),
		func(fd core.FlowData) error {
			d, err := fd.Get(DataKey)
			if err != nil {
				return err
			}
			for i := 0; i < lateWriteRounds; i++ {
				d.Get("Band")
				d.AsMap()
				reads++
			}
			return nil
		}}
	writer := &groupMember{core.NewBaseElement("writer", nil, nil),
		func(fd core.FlowData) error {
			d, err := fd.Get(DataKey)
			if err != nil {
				return err
			}
			for i := 0; i < lateWriteRounds; i++ {
				d.Set(fmt.Sprint("late", i), i)
			}
			return nil
		}}
	fd := processedBand(t, reader, writer)
	if reads != lateWriteRounds {
		t.Errorf("the reader read %d times, want %d", reads, lateWriteRounds)
	}
	var refused bool
	for _, err := range fd.Errors() {
		refused = refused ||
			strings.Contains(err.Error(), core.ErrElementDataFinished.Error())
	}
	if !refused {
		t.Errorf("the Flow Data holds the errors %v, want one saying %q",
			fd.Errors(), core.ErrElementDataFinished)
	}
	d, _ := fd.Get(DataKey)
	if v, err := d.Get("late0"); err == nil {
		t.Errorf("a value written late was stored as %v", v)
	}
}
