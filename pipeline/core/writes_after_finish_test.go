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
	"log/slog"
	"strings"
	"testing"
)

// panicOf runs f and gives what it panicked with, or nil.
func panicOf(f func()) (r any) {
	defer func() { r = recover() }()
	f()
	return nil
}

// wantNoPanic fails t if f panics.
func wantNoPanic(t *testing.T, what string, f func()) {
	t.Helper()
	if r := panicOf(f); r != nil {
		t.Errorf("%s panicked with %v", what, r)
	}
}

// wantFinishedPanic fails t unless f panics with an error that wraps
// ErrFlowDataFinished.
func wantFinishedPanic(t *testing.T, what string, f func()) {
	t.Helper()
	r := panicOf(f)
	err, ok := r.(error)
	if !ok {
		t.Errorf("%s panicked with %v, want an error", what, r)
		return
	}
	if !errors.Is(err, ErrFlowDataFinished) {
		t.Errorf("%s panicked with %q, want an error that wraps %q",
			what, err, ErrFlowDataFinished)
	}
}

// wantLogged fails t unless log holds message exactly n times.
func wantLogged(t *testing.T, log *recordedLog, message string, n int) {
	t.Helper()
	if got := strings.Count(log.String(), message); got != n {
		t.Errorf("the log holds %q %d times, want %d. The log is:\n%s",
			message, got, n, log)
	}
}

// writerElement adds Element Data under its key and sets a value in it.
func writerElement(key string) *funcElement {
	return newFuncElement(key, nil, func(fd FlowData) error {
		fd.GetOrAdd(key, func(FlowData) ElementData {
			return NewBaseElementData()
		}).Set("value", key)
		return nil
	})
}

// build builds the Pipeline b holds, logging to the recordedLog it gives.
func build(t *testing.T, b *PipelineBuilder) (Pipeline, *recordedLog) {
	t.Helper()
	log := &recordedLog{}
	p, err := b.SetLogger(slog.New(slog.NewTextHandler(log, nil))).Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p, log
}

// processed processes a Flow Data of the Pipeline b holds, and gives it with
// what the Pipeline logged.
func processed(t *testing.T, b *PipelineBuilder) (FlowData, *recordedLog) {
	t.Helper()
	p, log := build(t, b)
	fd := p.CreateFlowData()
	fd.AddEvidence("query.month", "march")
	if err := fd.Process(); err != nil {
		t.Fatal(err)
	}
	return fd, log
}

// Evidence added to a finished Flow Data is ignored, and Element Data or an
// error added to it is kept, so code that adds them late keeps working. Each
// logs a warning, once however often it is done.
// See https://github.com/51Degrees/specifications/blob/a90ba516a3bfadc58dd7a51535d83af6bdaed291/pipeline-specification/features/thread-safety.md?plain=1#L115-L118
func TestAddingToAFinishedFlowDataLogsAWarning(t *testing.T) {
	fd, log := processed(t, NewPipelineBuilder().AddFlowElement(writerElement("a")))
	for i := 0; i < 3; i++ {
		wantNoPanic(t, "AddEvidence", func() {
			fd.AddEvidence("query.month", "april")
		})
		wantNoPanic(t, "AddEvidenceMap", func() {
			fd.AddEvidenceMap(map[string]any{"query.new": "value"})
		})
	}
	wantNoPanic(t, "GetOrAdd of a new key", func() {
		fd.GetOrAdd("b", func(FlowData) ElementData {
			return NewBaseElementData()
		}).Set("value", "b")
	})
	wantNoPanic(t, "AddError", func() {
		fd.AddError(errors.New("late"), nil)
	})
	if v, _ := fd.Evidence().Get("query.month"); v != "march" {
		t.Errorf("query.month = %v, want march", v)
	}
	if _, ok := fd.Evidence().Get("query.new"); ok {
		t.Error("Evidence added after processing was kept")
	}
	if d, err := fd.Get("b"); err != nil {
		t.Errorf("Element Data added after processing was not kept: %v", err)
	} else if v, _ := d.Get("value"); v != "b" {
		t.Errorf("Element Data added after processing holds %v, want b", v)
	}
	if errs := fd.Errors(); len(errs) != 1 || errs[0].Err.Error() != "late" {
		t.Errorf("the errors are %v, want the one added after processing", errs)
	}
	wantLogged(t, log, lateEvidenceMessage, 1)
	wantLogged(t, log, lateElementDataMessage, 1)
	wantLogged(t, log, lateErrorMessage, 1)
	// GetOrAdd of a key already held only reads it.
	wantNoPanic(t, "GetOrAdd of a key already held", func() {
		fd.GetOrAdd("a", func(FlowData) ElementData { return NewBaseElementData() })
	})
	wantLogged(t, log, lateElementDataMessage, 1)
}

// Adding to a closed Flow Data panics, because it has given its Element Data
// back.
func TestAddingToAClosedFlowDataPanics(t *testing.T) {
	fd, _ := processed(t, NewPipelineBuilder().AddFlowElement(writerElement("a")))
	fd.Close()
	wantFinishedPanic(t, "AddEvidence", func() {
		fd.AddEvidence("query.month", "april")
	})
	wantFinishedPanic(t, "GetOrAdd of a new key", func() {
		fd.GetOrAdd("b", func(FlowData) ElementData { return NewBaseElementData() })
	})
	wantFinishedPanic(t, "AddError", func() {
		fd.AddError(errors.New("late"), nil)
	})
}

// A write to Element Data once the Flow Element that writes it has finished
// is stored, and logs a warning once however often it is made.
// See https://github.com/51Degrees/specifications/blob/a90ba516a3bfadc58dd7a51535d83af6bdaed291/pipeline-specification/features/thread-safety.md?plain=1#L141-L149
func TestWritingElementDataAfterItsElementFinishedLogsAWarning(t *testing.T) {
	fd, log := processed(t, NewPipelineBuilder().AddFlowElement(writerElement("a")))
	d, err := fd.Get("a")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		wantNoPanic(t, "Set", func() { d.Set("value", "late") })
	}
	if v, _ := d.Get("value"); v != "late" {
		t.Errorf("value = %v, want late", v)
	}
	wantLogged(t, log, lateSetMessage, 1)
}

// A later Flow Element that writes the Element Data of one that has finished
// writes it with no error, and the warning is logged once for the Pipeline,
// not once for each request.
func TestALaterElementWritingAnEarlierElementsDataLogsAWarning(t *testing.T) {
	later := newFuncElement("later", nil, func(fd FlowData) error {
		d, err := fd.Get("a")
		if err != nil {
			return err
		}
		d.Set("value", "from later")
		return nil
	})
	p, log := build(t, NewPipelineBuilder().
		AddFlowElement(writerElement("a")).AddFlowElement(later))
	for i := 0; i < 3; i++ {
		fd := p.CreateFlowData()
		if err := fd.Process(); err != nil {
			t.Fatalf("Process gave %v, want the later element's write to "+
				"go ahead", err)
		}
		d, _ := fd.Get("a")
		if v, _ := d.Get("value"); v != "from later" {
			t.Errorf("value = %v, want from later", v)
		}
	}
	wantLogged(t, log, lateSetMessage, 1)
}

// A late write to Element Data that a cache shares with other requests is
// not stored, so no other request reads it, and logs a warning.
func TestALateWriteToSharedElementDataIsIgnored(t *testing.T) {
	fd, log := processed(t, NewPipelineBuilder().AddFlowElement(writerElement("a")))
	d, _ := fd.Get("a")
	MarkShared(d)
	wantNoPanic(t, "Set", func() { d.Set("value", "late") })
	if v, _ := d.Get("value"); v != "a" {
		t.Errorf("value = %v, want a", v)
	}
	wantLogged(t, log, lateSharedSetMessage, 1)
	wantLogged(t, log, lateSetMessage, 0)
}

// A Flow Element writes its own Element Data as often as it likes while it
// processes, and a second Flow Element with the same key shares and writes
// it, with no warning. A write once both have finished logs one.
func TestElementsWriteTheirOwnDataWhileTheyProcess(t *testing.T) {
	first := newFuncElement("shared", nil, func(fd FlowData) error {
		d := fd.GetOrAdd("shared", func(FlowData) ElementData {
			return NewBaseElementData()
		})
		d.Set("one", 1)
		d.Set("one", 2)
		return nil
	})
	second := newFuncElement("shared", nil, func(fd FlowData) error {
		fd.GetOrAdd("shared", nil).Set("two", 2)
		return nil
	})
	fd, log := processed(t, NewPipelineBuilder().AddFlowElement(first).
		AddFlowElement(second))
	d, _ := fd.Get("shared")
	if got := d.AsMap(); got["one"] != 2 || got["two"] != 2 {
		t.Errorf("shared data = %v, want one and two both 2", got)
	}
	wantLogged(t, log, lateSetMessage, 0)
	d.Set("three", 3)
	wantLogged(t, log, lateSetMessage, 1)
}

// The members of a parallel group write their own Element Data while the
// group runs, and a write once processing has finished logs a warning.
func TestParallelElementsDataWrittenLateLogsAWarning(t *testing.T) {
	fd, log := processed(t, NewPipelineBuilder().
		AddParallel(writerElement("a"), writerElement("b"), writerElement("c")))
	wantLogged(t, log, lateSetMessage, 0)
	for _, key := range []string{"a", "b", "c"} {
		d, err := fd.Get(key)
		if err != nil {
			t.Fatal(err)
		}
		if v, _ := d.Get("value"); v != key {
			t.Errorf("%s value = %v, want %s", key, v, key)
		}
		wantNoPanic(t, key+" Set", func() { d.Set("value", "late") })
		if v, _ := d.Get("value"); v != "late" {
			t.Errorf("%s value = %v, want late", key, v)
		}
	}
	wantLogged(t, log, lateSetMessage, 1)
}

// Element Data the caller adds before processing is written with no warning
// until processing has finished, and with one after.
func TestElementDataTheCallerAddsLogsAWarningOnceProcessed(t *testing.T) {
	p, log := build(t, NewPipelineBuilder().AddFlowElement(writerElement("a")))
	fd := p.CreateFlowData()
	mine := fd.GetOrAdd("mine", func(FlowData) ElementData {
		return NewBaseElementData()
	})
	mine.Set("before", true)
	if err := fd.Process(); err != nil {
		t.Fatal(err)
	}
	wantLogged(t, log, lateSetMessage, 0)
	wantNoPanic(t, "Set", func() { mine.Set("after", true) })
	if v, _ := mine.Get("after"); v != true {
		t.Errorf("after = %v, want true", v)
	}
	wantLogged(t, log, lateSetMessage, 1)
}
