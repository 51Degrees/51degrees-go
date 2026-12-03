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

package main

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// A write to the example engine's data once it has processed does not
// panic, and logs a warning.
func TestCloudStarSignEngineDataWrittenLate(t *testing.T) {
	srv := mockCloud()
	defer srv.Close()
	requestEngine, err := requestengine.NewBuilder().
		SetResourceKey("example-resource-key").
		SetEndpoint(srv.URL + "/").
		SetHTTPClient(srv.Client()).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	logger, log := lateWriteLogger()
	wantLateWriteWarning(t, processOnce(t, logger, requestEngine,
		NewCloudStarSignEngine()), aspectKey, log)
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

// wantLateWriteWarning fails t unless a write to the Element Data under key
// does not panic, stores the value, and logs a warning to log.
func wantLateWriteWarning(t *testing.T, fd core.FlowData, key string,
	log *lateWriteLog) {
	t.Helper()
	d, err := fd.Get(key)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	var r any
	func() {
		defer func() { r = recover() }()
		d.Set("written-after-processing", true)
	}()
	if r != nil {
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

// processOnce builds a Pipeline of the elements, logging to logger,
// processes one date of birth and gives the Flow Data.
func processOnce(t *testing.T, logger *slog.Logger,
	elements ...core.FlowElement) core.FlowData {
	t.Helper()
	b := core.NewPipelineBuilder().SetLogger(logger)
	for _, e := range elements {
		b.AddFlowElement(e)
	}
	p, err := b.Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	t.Cleanup(func() { p.Close() })
	fd := p.CreateFlowData()
	fd.AddEvidence("query.date-of-birth", "1992-04-15")
	if err := fd.Process(); err != nil {
		t.Fatalf("process: %v", err)
	}
	return fd
}
