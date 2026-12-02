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

package translation

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// A write to the Translation Engine's data once it has processed goes ahead,
// and logs a warning.
func TestEngineDataWrittenLate(t *testing.T) {
	logger, log := lateWriteLogger()
	p, err := core.NewPipelineBuilder().SetLogger(logger).
		AddFlowElement(newIPEngine()).
		AddFlowElement(frEngine(t, MissingBehavior(0), "fr_FR")).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer p.Close()
	fd := p.CreateFlowData()
	if err := fd.Process(); err != nil {
		t.Fatalf("process: %v", err)
	}
	data, err := fd.Get(DataKey)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	wantLateWriteWarning(t, data, log)
}

// groupMember is a member of a parallel group that runs process.
type groupMember struct {
	*core.BaseElement
	process func(core.FlowData) error
}

func (m *groupMember) Process(fd core.FlowData) error { return m.process(fd) }

// lateWriteRounds is how many times each member of the group below reads or
// writes the Translation Engine's data.
const lateWriteRounds = 500

// A member of a parallel group that writes the Translation Engine's data
// late, while another member reads it, stores each value and logs one
// warning, and the race detector finds no race, because the data holds its
// values in a map that takes a lock.
func TestALateWriteRacingAReaderInAGroupIsStored(t *testing.T) {
	member := func(key string, f func(core.ElementData)) core.FlowElement {
		return &groupMember{core.NewBaseElement(key, nil, nil),
			func(fd core.FlowData) error {
				d, err := fd.Get(DataKey)
				if err != nil {
					return err
				}
				f(d)
				return nil
			}}
	}
	reader := member("reader", func(d core.ElementData) {
		for i := 0; i < lateWriteRounds; i++ {
			d.Get("country")
			d.AsMap()
		}
	})
	writer := member("writer", func(d core.ElementData) {
		for i := 0; i < lateWriteRounds; i++ {
			d.Set(fmt.Sprint("late", i), i)
		}
	})
	logger, log := lateWriteLogger()
	p, err := core.NewPipelineBuilder().SetLogger(logger).
		AddFlowElement(newIPEngine()).
		AddFlowElement(frEngine(t, MissingBehavior(0), "fr_FR")).
		AddParallel(reader, writer).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer p.Close()
	fd := p.CreateFlowData()
	if err := fd.Process(); err != nil {
		t.Fatalf("process: %v", err)
	}
	d, err := fd.Get(DataKey)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if v, err := d.Get(fmt.Sprint("late", lateWriteRounds-1)); err != nil ||
		v != lateWriteRounds-1 {
		t.Errorf("the last value written late is %v with error %v, want %d",
			v, err, lateWriteRounds-1)
	}
	if n := strings.Count(log.String(), lateWriteWarning); n != 1 {
		t.Errorf("the late writes logged %d warnings, want 1. The log "+
			"is:\n%s", n, log)
	}
}

// lateWriteLog keeps what a logger writes.
type lateWriteLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lateWriteLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lateWriteLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// lateWriteLogger gives a logger that writes to the lateWriteLog it gives.
func lateWriteLogger() (*slog.Logger, *lateWriteLog) {
	log := &lateWriteLog{}
	return slog.New(slog.NewTextHandler(log, nil)), log
}

// lateWriteWarning is part of the warning a late write to Element Data
// logs when the value is stored.
const lateWriteWarning = "A value was written to Element Data after the " +
	"Flow Elements that write it finished processing"

// wantLateWriteWarning fails t unless a write to d once processing has
// finished goes ahead with no panic, stores the value, and logs a
// warning to log.
func wantLateWriteWarning(t *testing.T, d core.ElementData, log *lateWriteLog) {
	t.Helper()
	if r := panicOf(func() { d.Set("written-after-processing", true) }); r != nil {
		t.Errorf("a write after processing panicked with %v", r)
	}
	if v, err := d.Get("written-after-processing"); err != nil || v != true {
		t.Errorf("the value written after processing reads back as %v with "+
			"error %v, want true", v, err)
	}
	if !strings.Contains(log.String(), lateWriteWarning) {
		t.Errorf("a write after processing logged no warning. The log "+
			"is:\n%s", log)
	}
}

// panicOf runs f and gives what it panicked with, or nil.
func panicOf(f func()) (r any) {
	defer func() { r = recover() }()
	f()
	return nil
}
