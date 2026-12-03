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

package core_test

// These benchmarks and the test with them are outside the core package,
// because a late write is logged as made by the first code on the stack
// outside it.

import (
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// processedValueElement gives a Flow Data processed by a Pipeline that holds
// one valueElement, logging to w.
func processedValueElement(tb testing.TB, w io.Writer) core.FlowData {
	tb.Helper()
	p, err := core.NewPipelineBuilder().
		SetLogger(slog.New(slog.NewTextHandler(w, nil))).
		AddFlowElement(&valueElement{core.NewBaseElement("a", nil, nil)}).
		Build()
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { p.Close() })
	fd := p.CreateFlowData()
	if err := fd.Process(); err != nil {
		tb.Fatal(err)
	}
	return fd
}

// A late write from a place in the code already logged finds that place and
// allocates nothing, so code that writes late on every request pays little
// for the warning it has had once.
func TestALateWriteAlreadyLoggedAllocatesNothing(t *testing.T) {
	log := &lockedBuffer{}
	d, err := processedValueElement(t, log).Get("a")
	if err != nil {
		t.Fatal(err)
	}
	write := func() { d.Set("value", "late") }
	write()
	if n := testing.AllocsPerRun(100, write); n != 0 {
		t.Errorf("a late write already logged made %v allocations, want 0", n)
	}
	if n := strings.Count(log.String(), "level=WARN"); n != 1 {
		t.Errorf("the late writes logged %d warnings, want 1. The log "+
			"is:\n%s", n, log)
	}
}

// A write to Element Data while its Flow Element processes, for comparison
// with the late writes below.
func BenchmarkAWriteWhileProcessing(b *testing.B) {
	d := core.NewBaseElementData()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.Set("value", "on time")
	}
}

// A late write to Element Data from a place in the code whose warning has
// been logged already, which code that writes late on every request makes
// on each request after the first.
func BenchmarkALateWriteAlreadyLogged(b *testing.B) {
	d, err := processedValueElement(b, io.Discard).Get("a")
	if err != nil {
		b.Fatal(err)
	}
	write := func() { d.Set("value", "late") }
	write()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		write()
	}
}

// Evidence added to a Flow Data after processing, from a place in the code
// whose warning has been logged already.
func BenchmarkLateEvidenceAlreadyLogged(b *testing.B) {
	fd := processedValueElement(b, io.Discard)
	add := func() { fd.AddEvidence("query.late", "late") }
	add()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		add()
	}
}
