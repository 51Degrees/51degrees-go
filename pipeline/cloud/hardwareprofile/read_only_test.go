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

package hardwareprofile

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// A write to the Hardware Profile Lookup Cloud Engine's data once it has
// processed goes ahead, and logs a warning.
func TestEngineDataWrittenLate(t *testing.T) {
	log := lateWriteDefaultLogger(t)
	p, engine := newPipeline(t, tacResponse)
	fd := p.CreateFlowData()
	fd.AddEvidence("query.tac", "35925406")
	wantLateWriteWarningOnceProcessed(t, fd, engine.DataKey(), log)
}

// lateWriteDefaultLogger makes the default logger write to the lateWriteLog
// it gives until t ends, for a Pipeline built with no logger of its own.
func lateWriteDefaultLogger(t *testing.T) *lateWriteLog {
	t.Helper()
	logger, log := lateWriteLogger()
	previous := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(previous) })
	return log
}

// wantLateWriteWarningOnceProcessed processes fd, then fails t unless a
// write to the Element Data under key goes ahead with no panic, stores the
// value and logs a warning to log. It skips when the pipeline module in use
// logs no warning for a late write, which Element Data the caller adds
// before processing shows.
func wantLateWriteWarningOnceProcessed(t *testing.T, fd core.FlowData,
	key string, log *lateWriteLog) {
	t.Helper()
	probe := fd.GetOrAdd("late-write-probe", func(core.FlowData) core.ElementData {
		return core.NewBaseElementData()
	})
	if err := fd.Process(); err != nil {
		t.Fatalf("process: %v", err)
	}
	if panicOf(func() { probe.Set("probe", true) }) != nil ||
		!strings.Contains(log.String(), lateWriteWarning) {
		t.Skip("the pipeline module in use logs no warning for a write " +
			"after processing")
	}
	d, err := fd.Get(key)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if r := panicOf(func() { d.Set("written-after-processing", true) }); r != nil {
		t.Errorf("a write after processing panicked with %v", r)
	}
	if v, err := d.Get("written-after-processing"); err != nil || v != true {
		t.Errorf("the value written after processing reads back as %v with "+
			"error %v, want true", v, err)
	}
	if n := strings.Count(log.String(), lateWriteWarning); n != 2 {
		t.Errorf("the probe and the write after processing logged %d "+
			"warnings, want 2. The log is:\n%s", n, log)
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
