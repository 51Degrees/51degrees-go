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
	"errors"
	"fmt"
	"sync"
	"testing"
)

// guardedData is Element Data that embeds a WriteGuard and holds its values
// in a map that takes a lock. It calls WarnLateWrite when warn is set, and
// CheckWrite otherwise.
type guardedData struct {
	WriteGuard
	warn   bool
	mu     sync.Mutex
	values map[string]any
}

func (d *guardedData) Get(name string) (any, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	v, ok := d.values[name]
	if !ok {
		return nil, NewDataError("no " + name)
	}
	return v, nil
}

func (d *guardedData) Set(name string, value any) {
	if d.warn {
		d.WarnLateWrite(name)
	} else {
		d.CheckWrite(name)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.values[name] = value
}

func (d *guardedData) AsMap() map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make(map[string]any, len(d.values))
	for k, v := range d.values {
		out[k] = v
	}
	return out
}

// guardedElement adds a guardedData under its key and sets a value in it.
func guardedElement(key string, warn bool) *funcElement {
	return newFuncElement(key, nil, func(fd FlowData) error {
		fd.GetOrAdd(key, func(FlowData) ElementData {
			return &guardedData{warn: warn, values: map[string]any{}}
		}).Set("value", key)
		return nil
	})
}

// Element Data that embeds a WriteGuard and calls CheckWrite refuses a late
// write with a panic that wraps ErrElementDataFinished, so the write never
// reaches a map that readers may be reading. One that calls WarnLateWrite
// stores the value and logs a warning.
func TestAWriteGuardPanicsOrWarnsOnALateWrite(t *testing.T) {
	fd, log := processed(t, NewPipelineBuilder().
		AddFlowElement(guardedElement("checked", false)).
		AddFlowElement(guardedElement("warned", true)))
	checked, _ := fd.Get("checked")
	r := panicOf(func() { checked.Set("value", "late") })
	if err, ok := r.(error); !ok || !errors.Is(err, ErrElementDataFinished) {
		t.Errorf("a late write through CheckWrite panicked with %v, want "+
			"an error that wraps %q", r, ErrElementDataFinished)
	}
	if v, _ := checked.Get("value"); v != "checked" {
		t.Errorf("value = %v, want checked", v)
	}
	warned, _ := fd.Get("warned")
	wantNoPanic(t, "a late write through WarnLateWrite", func() {
		warned.Set("value", "late")
	})
	if v, _ := warned.Get("value"); v != "late" {
		t.Errorf("value = %v, want late", v)
	}
	wantLogged(t, log, lateSetMessage, 1)
}

// lateWriteRounds is how many times each member of the group below reads or
// writes the Element Data.
const lateWriteRounds = 500

// A member of a parallel group that writes late to Element Data built on
// BaseElementData, while another member reads it, takes the Element Data's
// lock for writing. So the race detector finds no race, and the program does
// not end with a concurrent map read and map write.
func TestALateWriteRacingAReaderInAGroupIsSafe(t *testing.T) {
	reader := newFuncElement("reader", nil, func(fd FlowData) error {
		d, err := fd.Get("a")
		if err != nil {
			return err
		}
		for i := 0; i < lateWriteRounds; i++ {
			d.Get("value")
			d.AsMap()
		}
		return nil
	})
	writer := newFuncElement("writer", nil, func(fd FlowData) error {
		d, err := fd.Get("a")
		if err != nil {
			return err
		}
		for i := 0; i < lateWriteRounds; i++ {
			d.Set(fmt.Sprint("late", i), i)
		}
		return nil
	})
	p, log := build(t, NewPipelineBuilder().
		AddFlowElement(writerElement("a")).AddParallel(reader, writer))
	for i := 0; i < 10; i++ {
		fd := p.CreateFlowData()
		if err := fd.Process(); err != nil {
			t.Fatal(err)
		}
		d, _ := fd.Get("a")
		if v, _ := d.Get(fmt.Sprint("late", lateWriteRounds-1)); v != lateWriteRounds-1 {
			t.Errorf("the last value written late is %v, want %d",
				v, lateWriteRounds-1)
		}
	}
	wantLogged(t, log, lateSetMessage, 1)
}
