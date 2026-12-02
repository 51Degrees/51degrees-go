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
	"fmt"
	"log/slog"
	"reflect"
	"runtime"
	"strings"
	"sync"
)

// Messages of the late write warnings.
const (
	lateEvidenceMessage = "Evidence was added to a Flow Data after " +
		"processing finished, so it is ignored. Add Evidence before " +
		"calling Process."
	lateElementDataMessage = "Element Data was added to a Flow Data " +
		"after processing finished. A Flow Element adds its Element Data " +
		"while it processes."
	lateErrorMessage = "An error was added to a Flow Data after " +
		"processing finished."
	lateSetMessage = "A value was written to Element Data after the Flow " +
		"Elements that write it finished processing. Element Data is " +
		"written only by the Flow Element that provides it, while it " +
		"processes."
	lateSharedSetMessage = "A value written to Element Data after the " +
		"Flow Elements that write it finished processing is ignored, " +
		"because a cache shares the Element Data with other requests."
)

// corePrefix starts the name of every function in this package, as the
// runtime gives it.
var corePrefix = reflect.TypeOf(pipeline{}).PkgPath() + "."

// lateWarnings logs the late writes of a Pipeline, being writes to a Flow
// Data once processing has finished, and writes to Element Data once the
// Flow Elements that write it have finished. A late write does not stop the
// program. Each kind is logged as a warning once for each place in the code
// that makes it, so a late write made on every request is logged once rather
// than on every request.
type lateWarnings struct {
	logger *slog.Logger
	seen   sync.Map // lateWrite to struct{}
}

// lateWrite is a kind of late write, by its message, made at a place in the
// code, by its program counter.
type lateWrite struct {
	message string
	pc      uintptr
}

// noPipelineWarnings is used for Element Data whose writers finished
// outside a Pipeline, which logs to the default logger.
var noPipelineWarnings lateWarnings

// warnings gives the late write warnings of p, or those for no Pipeline when
// p is nil.
func warnings(p *pipeline) *lateWarnings {
	if p == nil {
		return &noPipelineWarnings
	}
	return &p.lateWrites
}

// warn logs message with attrs, naming the place in the code outside this
// package that made the late write, unless a late write of the same kind
// from that place has been logged already.
func (w *lateWarnings) warn(message string, attrs ...any) {
	pc, where := lateWriter()
	key := lateWrite{message: message, pc: pc}
	if _, seen := w.seen.LoadOrStore(key, struct{}{}); seen {
		return
	}
	logger := w.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Warn(message, append(attrs, "caller", where)...)
}

// lateWriterFrames is how many calls lateWriter looks through for one made
// outside this package.
const lateWriterFrames = 32

// lateWriter gives the program counter and a description of the first call
// on the stack made outside this package, which is the code that wrote late.
func lateWriter() (uintptr, string) {
	pcs := make([]uintptr, lateWriterFrames)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		f, more := frames.Next()
		if !more || !strings.HasPrefix(f.Function, corePrefix) {
			return f.PC, fmt.Sprintf("%s (%s:%d)", f.Function, f.File, f.Line)
		}
	}
}
