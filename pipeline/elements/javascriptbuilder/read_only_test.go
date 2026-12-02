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

package javascriptbuilder

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/jsonbuilder"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/sequence"
)

// A write to the JavaScript Builder's data once it has processed goes ahead,
// and logs a warning.
func TestElementDataWrittenLate(t *testing.T) {
	logger, log := lateWriteLogger()
	p, err := core.NewPipelineBuilder().SetLogger(logger).
		AddFlowElement(sequence.New(nil)).
		AddFlowElement(jsonbuilder.New(nil, nil)).
		AddFlowElement(NewBuilder().Build()).
		Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer p.Close()
	fd := p.CreateFlowData()
	fd.AddEvidence("header.host", "example.com")
	fd.AddEvidence("header.protocol", "https")
	if err := fd.Process(); err != nil {
		t.Fatalf("process: %v", err)
	}
	data, err := fd.Get(DataKey)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	wantLateWriteWarning(t, data, log)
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
