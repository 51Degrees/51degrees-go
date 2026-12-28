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

	"github.com/51Degrees/51degrees-go/pipeline/v4/internal/errortext"
)

// ErrorLogTexter is implemented by a Flow Element that hides values in the text
// of a log entry, such as the Cloud Request Engine. It leaves them out of the
// text of every entry the Pipeline or the web integration logs about an error
// of any Flow Element, of the messages of ProcessError and FlowError, of the
// error the Pipeline makes from a panic, and of the errors the JSON Builder
// lists.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/human-confidence.md
type ErrorLogTexter interface {
	// ErrorLogText returns text as it is to be logged. data is the Flow Data
	// that was being processed. Where it panics, the text stays as it was.
	ErrorLogText(text string, data FlowData) string
}

// ErrorLogText returns text, which describes an error met while data was
// processed, as it is to be logged. Each Flow Element of data's Pipeline that
// is an ErrorLogTexter changes it in turn. Where data wasn't made by a
// Pipeline of this package, text is returned as it is.
func ErrorLogText(text string, data FlowData) string {
	fd := baseFlowData(data)
	if fd == nil || fd.pipeline == nil {
		return text
	}
	return errorLogText(fd.pipeline.elements, text, data)
}

func errorLogText(elements []FlowElement, text string, data FlowData) string {
	for _, e := range elements {
		if t, ok := e.(ErrorLogTexter); ok {
			text = textFrom(func(text string) string { return t.ErrorLogText(text, data) }, text)
		}
	}
	return text
}

func init() {
	errortext.Keeper = func(data any) func(string) string {
		d, _ := data.(FlowData)
		return keepForErrorLog(d)
	}
}

// keepForErrorLog gives ErrorLogText for data as it is now. A KeptTexter works
// out what it leaves out here, and another ErrorLogTexter is given a copy of
// data, which is never closed and which nothing else writes to.
func keepForErrorLog(data FlowData) func(text string) string {
	fd := baseFlowData(data)
	if fd == nil || fd.pipeline == nil {
		return func(text string) string { return text }
	}
	kept := &flowData{pipeline: fd.pipeline, evidence: &evidence{data: data.Evidence().AsMap()}}
	kept.head.Store(fd.head.Load())
	kept.started.Store(true)
	steps := keptSteps(fd.pipeline.elements, data, kept)
	return func(text string) string {
		for _, step := range steps {
			text = textFrom(step, text)
		}
		return text
	}
}

// keptSteps gives the step of each ErrorLogTexter among elements, and in any
// parallel group there, for data as it is now. kept is the copy of data.
func keptSteps(elements []FlowElement, data, kept FlowData) []func(string) string {
	var steps []func(string) string
	for _, e := range elements {
		if group, ok := e.(*ParallelElements); ok {
			steps = append(steps, keptSteps(group.Children(), data, kept)...)
		} else if t, ok := e.(ErrorLogTexter); ok {
			step := func(text string) string { return t.ErrorLogText(text, kept) }
			if k, ok := e.(errortext.KeptTexter); ok {
				step = keptStep(k, data, step)
			}
			steps = append(steps, step)
		}
	}
	return steps
}

// keptStep gives what k returns for data, or other where it panics.
func keptStep(k errortext.KeptTexter, data FlowData, other func(string) string) (step func(string) string) {
	defer func() {
		if recover() != nil {
			step = other
		}
	}()
	return k.KeepErrorLogText(errortext.Kept{}, data)
}

// textFrom gives what step makes of text, or text where it panics.
func textFrom(step func(string) string, text string) (changed string) {
	defer func() {
		if recover() != nil {
			changed = text
		}
	}()
	return step(text)
}

// panicError is the error recorded for a Flow Element that panicked with r.
func panicError(e FlowElement, r any, data FlowData) error {
	return fmt.Errorf("panic processing element '%s': %s", e.DataKey(),
		ErrorLogText(fmt.Sprint(r), data))
}
