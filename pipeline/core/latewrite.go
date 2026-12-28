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
// than on every request. A late write finds its place from the program
// counters on the stack, whose places are described once and kept, so a late
// write from a place already logged formats no text and allocates nothing.
type lateWarnings struct {
	logger *slog.Logger
	mu     sync.RWMutex
	seen   map[lateWrite]struct{}
}

// lateWrite is a kind of late write, by its message, made at a place in the
// code, by its function, file and line.
type lateWrite struct {
	message string
	place   string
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

// first records a late write of the kind message names, and gives the place
// in the code outside this package that made it, and whether that is the
// first late write of that kind from that place.
func (w *lateWarnings) first(message string) (string, bool) {
	key := lateWrite{message: message, place: lateWriter()}
	w.mu.RLock()
	_, seen := w.seen[key]
	w.mu.RUnlock()
	if seen {
		return key.place, false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, seen := w.seen[key]; seen {
		return key.place, false
	}
	if w.seen == nil {
		w.seen = make(map[lateWrite]struct{})
	}
	w.seen[key] = struct{}{}
	return key.place, true
}

// log logs message with attrs, naming the place in the code that made the
// late write.
func (w *lateWarnings) log(message, place string, attrs ...any) {
	logger := w.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Warn(message, append(attrs, "caller", place)...)
}

// lateWriterFrames is how many calls lateWriter reads from the stack at a
// time, looking for one made outside this package. Each call read adds to
// the cost of a late write. At most four calls inside this package lead from
// a public method to lateWriter, so one read usually finds the caller.
const lateWriterFrames = 5

// call is what lateWriter knows of the call at a program counter.
type call struct {
	inCore bool   // the call is in this package
	place  string // its function, file and line
}

// calls keeps a call for each program counter lateWriter has looked at, so
// that the place of a late write is described once, the first time it is
// seen. There is one program counter for each call in the code, so it holds
// a bounded number.
var calls struct {
	sync.RWMutex
	m map[uintptr]call
}

// callAt gives the call at pc, describing it the first time pc is seen.
func callAt(pc uintptr) call {
	calls.RLock()
	c, ok := calls.m[pc]
	calls.RUnlock()
	if ok {
		return c
	}
	c = describeCall(pc)
	calls.Lock()
	defer calls.Unlock()
	if calls.m == nil {
		calls.m = make(map[uintptr]call)
	}
	calls.m[pc] = c
	return c
}

// describeCall gives the call at pc, as runtime.Callers gives it.
func describeCall(pc uintptr) call {
	f := runtime.FuncForPC(pc - 1)
	if f == nil {
		return call{place: "unknown"}
	}
	file, line := f.FileLine(pc - 1)
	return call{
		inCore: strings.HasPrefix(f.Name(), corePrefix),
		place:  fmt.Sprintf("%s (%s:%d)", f.Name(), file, line),
	}
}

// lateWriter gives the place of the first call on the stack made outside
// this package, which is the code that wrote late, or the last call on the
// stack when every call is in this package. It reads the stack into an array
// of its own, a few calls at a time.
func lateWriter() string {
	var pcs [lateWriterFrames]uintptr
	last := call{place: "unknown"}
	for skip := 2; ; skip += lateWriterFrames {
		n := runtime.Callers(skip, pcs[:])
		for _, pc := range pcs[:n] {
			if last = callAt(pc); !last.inCore {
				return last.place
			}
		}
		if n < lateWriterFrames {
			return last.place
		}
	}
}
