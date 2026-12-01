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
	"sync"
	"sync/atomic"
	"testing"
)

// visitorPipeline gives a Pipeline whose one Flow Element stores the user
// agent as the visitor Property of Element Data from the pool.
func visitorPipeline(t *testing.T) Pipeline {
	t.Helper()
	writer := newFuncElement("visitor", nil, func(fd FlowData) error {
		ua, _ := fd.Evidence().Get("header.user-agent")
		fd.GetOrAdd("visitor", func(FlowData) ElementData {
			return NewBaseElementData()
		}).Set("visitor", ua)
		return nil
	})
	p, err := NewPipelineBuilder().SetLogger(quietLogger()).
		AddFlowElement(writer).Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

// visitorRequest processes a request from ua and gives its Flow Data and
// Element Data.
func visitorRequest(t *testing.T, p Pipeline, ua string) (FlowData, ElementData) {
	t.Helper()
	fd := p.CreateFlowData()
	fd.AddEvidence("header.user-agent", ua)
	if err := fd.Process(); err != nil {
		t.Fatal(err)
	}
	d, err := fd.Get("visitor")
	if err != nil {
		t.Fatal(err)
	}
	return fd, d
}

// A reference to Element Data kept after its Flow Data is closed refuses
// every read, before and after the pool gives its values to another
// request, and that request reads its own values.
func TestKeptElementDataRefusesReadsAfterClose(t *testing.T) {
	p := visitorPipeline(t)
	fd, kept := visitorRequest(t, p, "alice")
	closeOf(t, fd).Close()

	wantClosed := func(when string) {
		t.Helper()
		if v, err := kept.Get("visitor"); !errors.Is(err, ErrElementDataClosed) {
			t.Errorf("%s: Get gave %v with error %v, want %v", when, v, err,
				ErrElementDataClosed)
		}
		if v, err := GetPropertyAs[string](kept, "visitor"); !errors.Is(err, ErrElementDataClosed) {
			t.Errorf("%s: GetPropertyAs gave %v with error %v, want %v",
				when, v, err, ErrElementDataClosed)
		}
		for name, f := range map[string]func(){
			"AsMap": func() { kept.AsMap() },
			"Set":   func() { kept.Set("visitor", "mallory") },
		} {
			r := recoverOf(f)
			if err, ok := r.(error); !ok || !errors.Is(err, ErrElementDataClosed) {
				t.Errorf("%s: %s panicked with %v, want %v", when, name, r,
					ErrElementDataClosed)
			}
		}
		if _, err := fd.Get("visitor"); !errors.Is(err, ErrElementDataClosed) {
			t.Errorf("%s: the closed Flow Data gave its Element Data with "+
				"error %v, want %v", when, err, ErrElementDataClosed)
		}
		if _, err := Get[*BaseElementData](fd); !errors.Is(err, ErrElementDataClosed) {
			t.Errorf("%s: Get on the closed Flow Data gave error %v, want %v",
				when, err, ErrElementDataClosed)
		}
	}
	wantClosed("before reuse")
	for i := 0; i < 20; i++ {
		next, d := visitorRequest(t, p, "bob")
		if v, err := d.Get("visitor"); err != nil || v != "bob" {
			t.Fatalf("the next request read %v with error %v, want bob", v, err)
		}
		if m := d.AsMap(); len(m) != 1 || m["visitor"] != "bob" {
			t.Fatalf("the next request's AsMap gave %v, want only bob", m)
		}
		wantClosed("while another request holds the values")
		closeOf(t, next).Close()
	}
}

// recoverOf runs f and gives what it panicked with, or nil.
func recoverOf(f func()) (r any) {
	defer func() { r = recover() }()
	f()
	return nil
}

// Goroutines that read kept Element Data while its Flow Data is closed and
// other requests take the pooled values each get the kept request's own
// value or ErrElementDataClosed, and never another request's value.
func TestKeptElementDataReadRacingTheCloseNeverGivesAnotherRequest(t *testing.T) {
	p := visitorPipeline(t)
	const rounds, readers = 200, 4
	for i := 0; i < rounds; i++ {
		fd, kept := visitorRequest(t, p, "alice")
		var wrong atomic.Int64
		var stop atomic.Bool
		var wg sync.WaitGroup
		for r := 0; r < readers; r++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for !stop.Load() {
					v, err := kept.Get("visitor")
					if err == nil && v != "alice" ||
						err != nil && !errors.Is(err, ErrElementDataClosed) {
						wrong.Add(1)
					}
				}
			}()
		}
		closeOf(t, fd).Close()
		for j := 0; j < 5; j++ {
			next, _ := visitorRequest(t, p, "bob")
			closeOf(t, next).Close()
		}
		stop.Store(true)
		wg.Wait()
		if n := wrong.Load(); n > 0 {
			t.Fatalf("round %d: %d reads gave another request's value or an "+
				"error other than %v", i, n, ErrElementDataClosed)
		}
	}
}

// Element Data a cache holds is shared, so closing a Flow Data that holds
// it leaves it open, and it still reads its values.
func TestSharedElementDataStaysOpenAfterClose(t *testing.T) {
	p := visitorPipeline(t)
	fd, kept := visitorRequest(t, p, "alice")
	MarkShared(kept)
	closeOf(t, fd).Close()
	visitorRequest(t, p, "bob")
	if v, err := kept.Get("visitor"); err != nil || v != "alice" {
		t.Errorf("shared Element Data gave %v with error %v, want alice", v, err)
	}
}
