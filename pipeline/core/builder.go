/* *********************************************************************
 * This Original Work is copyright of 51 Degrees Mobile Experts Limited.
 * Copyright 2027 51 Degrees Mobile Experts Limited, Davidson House,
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
)

// PipelineBuilder constructs immutable Pipeline instances. Flow Elements are
// added in flow order. This is the Go analogue of the fluent Pipeline builder
// used in the reference implementations.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/conceptual-overview.md#pipeline-builder
type PipelineBuilder struct {
	elements                  []FlowElement
	logger                    *slog.Logger
	concurrent                bool
	suppressProcessExceptions bool
	keepElementsOpen          bool
}

// NewPipelineBuilder creates an empty PipelineBuilder.
func NewPipelineBuilder() *PipelineBuilder { return &PipelineBuilder{} }

// AddFlowElement appends an element to the Pipeline. Elements are executed in
// the order they are added.
func (b *PipelineBuilder) AddFlowElement(e FlowElement) *PipelineBuilder {
	b.elements = append(b.elements, e)
	return b
}

// SetLogger sets the logger used by the Pipeline. If unset, slog.Default is used.
func (b *PipelineBuilder) SetLogger(l *slog.Logger) *PipelineBuilder {
	b.logger = l
	return b
}

// SetConcurrent configures whether Flow Data created by the Pipeline adds
// Element Data with a compare and swap, so that several goroutines can add at
// once. A Pipeline with a parallel group is concurrent whatever this says.
func (b *PipelineBuilder) SetConcurrent(v bool) *PipelineBuilder {
	b.concurrent = v
	return b
}

// SetSuppressProcessExceptions configures whether processing errors are logged
// rather than returned from Process.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/exception-handling.md
func (b *PipelineBuilder) SetSuppressProcessExceptions(v bool) *PipelineBuilder {
	b.suppressProcessExceptions = v
	return b
}

// SetAutoCloseElements configures whether closing the Pipeline also closes its
// elements, which it does by default. Pass false when an element is shared
// with other Pipelines, and close the element once every Pipeline using it has
// been closed.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/resource-cleanup.md#pipeline
func (b *PipelineBuilder) SetAutoCloseElements(v bool) *PipelineBuilder {
	b.keepElementsOpen = !v
	return b
}

// RunsLast is implemented by a Flow Element that must be the last Flow
// Element of a Pipeline and outside any parallel group, as the usage sharing
// element must. RunsLast names the element for the warning Build logs when
// it is anywhere else. Build moves it to the end of the Pipeline, out of any
// ParallelElements group, where the specification has a builder refuse the
// Pipeline, so that code that adds it elsewhere keeps working.
// See https://github.com/51Degrees/specifications/blob/a90ba516a3bfadc58dd7a51535d83af6bdaed291/pipeline-specification/pipeline-elements/usage-sharing-element.md?plain=1#L106-L112
type RunsLast interface {
	RunsLast() string
}

// warnMisplaced logs that an element that must run last is in a group
// Build cannot move it out of.
func warnMisplaced(logger *slog.Logger, r RunsLast, e FlowElement) {
	logger.Warn(fmt.Sprintf("%s '%s' must be the last Flow Element and "+
		"outside any parallel group, so that it reads the Evidence every "+
		"other Flow Element adds. The Pipeline is built with it where it "+
		"was added.", r.RunsLast(), e.DataKey()))
}

// warnMoved logs that an element that must run last was added before
// another element, and has been moved to the end of the Pipeline.
func warnMoved(logger *slog.Logger, r RunsLast, e FlowElement) {
	logger.Warn(fmt.Sprintf("%s '%s' must be the last Flow Element and "+
		"outside any parallel group, so that it reads the Evidence every "+
		"other Flow Element adds. It is moved to the end of the Pipeline.",
		r.RunsLast(), e.DataKey()))
}

// warnMovedOutOfGroup logs that an element that must run last was in a
// parallel group, and has been moved to the end of the Pipeline.
func warnMovedOutOfGroup(logger *slog.Logger, r RunsLast, e FlowElement) {
	logger.Warn(fmt.Sprintf("%s '%s' must be the last Flow Element and "+
		"outside any parallel group, so that it reads the Evidence every "+
		"other Flow Element adds, and no other member of a group writes "+
		"what it reads while it reads it. It is moved out of its parallel "+
		"group to the end of the Pipeline.", r.RunsLast(), e.DataKey()))
}

// SingleReader is implemented by a Flow Element whose Element Data is read by
// one goroutine at a time, as that of an on-premise Engine is, because it
// reads its values from native results.
type SingleReader interface {
	SingleReader() bool
}

// ReadsElementData is implemented by a Flow Element that reads the Element
// Data of the Flow Elements before it and takes no lock to do so. Build runs
// it after its ParallelElements group, not in it, where a SingleReader comes
// before the group or is in it. ReadsElementData names the element for the
// warning Build logs then. A Flow Element that holds one of these in a field
// has the methods only if it declares them itself.
type ReadsElementData interface {
	ReadsElementData() string
}

// readersAfterGroups gives elements with each member of a group, at any
// depth, that is a ReadsElementData moved to just after the group, in the
// order they were added, where a SingleReader comes before the group or is in
// it. It logs one warning for each one moved, and one for each in a group of
// another type that IsConcurrent, which it can't change. A group of one member is left as it is,
// as is any group with no SingleReader before or in it.
func readersAfterGroups(logger *slog.Logger, elements []FlowElement) []FlowElement {
	out := make([]FlowElement, 0, len(elements))
	single := false
	for _, e := range elements {
		single = single || isSingleReader(e)
		if lister, ok := e.(childLister); !ok || !single || membersOf(lister) < 2 {
			out = append(out, e)
			continue
		}
		var moved []FlowElement
		if group, ok := e.(*ParallelElements); ok {
			var rest *ParallelElements
			rest, moved = without(group, isReader)
			e = nil
			if rest != nil {
				e = rest
			}
			for _, m := range moved {
				logger.Warn(fmt.Sprintf("%s '%s' reads Element Data, and that "+
					"of '%s' is read by one goroutine at a time. It runs after "+
					"its parallel group, not in it.", readerName(m), m.DataKey(),
					singleReaderKey(elements)))
			}
		}
		if e != nil {
			out = append(out, e)
		}
		if lister, ok := e.(childLister); ok && membersOf(lister) > 1 {
			for _, m := range readersIn(e, false) {
				logger.Warn(fmt.Sprintf("%s '%s' reads Element Data, and that "+
					"of '%s' is read by one goroutine at a time. It is in a "+
					"concurrent group that is not a ParallelElements, so it is "+
					"built where it was added. Add it after the group.", readerName(m),
					m.DataKey(), singleReaderKey(elements)))
			}
		}
		out = append(out, moved...)
	}
	return out
}

// isReader reports whether e is a ReadsElementData.
func isReader(e FlowElement) bool {
	_, reads := e.(ReadsElementData)
	return reads
}

// readerName gives the name e has in a warning.
func readerName(e FlowElement) string {
	return e.(ReadsElementData).ReadsElementData()
}

// readersIn gives the members of group, at any depth, that are a
// ReadsElementData, where group or a group in it runs its members at the same
// time, which its IsConcurrent says.
func readersIn(group FlowElement, concurrent bool) []FlowElement {
	lister, ok := group.(childLister)
	if !ok {
		return nil
	}
	concurrent = concurrent || group.IsConcurrent()
	var readers []FlowElement
	for _, c := range lister.Children() {
		if isReader(c) {
			if concurrent {
				readers = append(readers, c)
			}
		} else {
			readers = append(readers, readersIn(c, concurrent)...)
		}
	}
	return readers
}

// singleReaderKey gives the data key of the first of elements that is, or has
// a member that is, a SingleReader.
func singleReaderKey(elements []FlowElement) string {
	for _, e := range elements {
		if s, ok := e.(SingleReader); ok && s.SingleReader() {
			return e.DataKey()
		}
		if group, ok := e.(childLister); ok {
			if key := singleReaderKey(group.Children()); key != "" {
				return key
			}
		}
	}
	return ""
}

// isSingleReader reports whether e, or a member of it where it is a group, is
// a SingleReader.
func isSingleReader(e FlowElement) bool {
	if s, ok := e.(SingleReader); ok && s.SingleReader() {
		return true
	}
	if group, ok := e.(childLister); ok {
		for _, c := range group.Children() {
			if isSingleReader(c) {
				return true
			}
		}
	}
	return false
}

// membersOf counts the members of group at any depth, a group not being one.
func membersOf(group childLister) int {
	count := 0
	for _, c := range group.Children() {
		if inner, ok := c.(childLister); ok {
			count += membersOf(inner)
		} else {
			count++
		}
	}
	return count
}

// moveToEnd gives elements with each element that must run last, whether
// added before another element or to a ParallelElements group at any depth,
// moved to the end in the order it was added, and logs one warning for each
// one moved. A group left with no members is left out.
func moveToEnd(logger *slog.Logger, elements []FlowElement) []FlowElement {
	var kept, moved []FlowElement
	for i, e := range elements {
		if r, ok := e.(RunsLast); ok {
			if i != len(elements)-1 {
				warnMoved(logger, r, e)
			}
			moved = append(moved, e)
			continue
		}
		group, ok := e.(*ParallelElements)
		if !ok {
			kept = append(kept, e)
			continue
		}
		rest, out := without(group, func(m FlowElement) bool {
			_, last := m.(RunsLast)
			return last
		})
		for _, m := range out {
			warnMovedOutOfGroup(logger, m.(RunsLast), m)
		}
		if rest != nil {
			kept = append(kept, rest)
		}
		moved = append(moved, out...)
	}
	return append(kept, moved...)
}

// without gives group without its members, at any depth, that move is true of,
// and those members. It gives group itself when it has none, and no group when
// it has no other members.
func without(group *ParallelElements, move func(FlowElement) bool) (
	*ParallelElements, []FlowElement) {
	var kept, moved []FlowElement
	for _, c := range group.children {
		if move(c) {
			moved = append(moved, c)
			continue
		}
		if inner, ok := c.(*ParallelElements); ok {
			rest, out := without(inner, move)
			moved = append(moved, out...)
			if rest != nil {
				kept = append(kept, rest)
			}
			continue
		}
		kept = append(kept, c)
	}
	switch {
	case len(moved) == 0:
		return group, nil
	case len(kept) == 0:
		return nil, moved
	}
	return NewParallelElements(group.Logger(), kept...), moved
}

// Build creates the immutable Pipeline. It aggregates the Evidence key filter
// across all elements, then notifies each element that it has been added to
// the Pipeline. The Pipeline gathers the elements' Property metadata when it
// is first asked for, once every element knows the Pipeline it is in.
func (b *PipelineBuilder) Build() (Pipeline, error) {
	logger := b.logger
	if logger == nil {
		logger = slog.Default()
	}

	elements := readersAfterGroups(logger, moveToEnd(logger, b.elements))

	filters := make([]EvidenceKeyFilter, 0, len(elements))
	// Flow Data adds Element Data with a compare and swap if that was asked
	// for or if any element processes concurrently (e.g. ParallelElements).
	// Deriving this from the elements means adding parallel work needs no
	// other setting.
	concurrent := b.concurrent
	for _, e := range elements {
		filters = append(filters, e.EvidenceKeyFilter())
		if e.IsConcurrent() {
			concurrent = true
		}
		// Parallel children share one Flow Data and each writes its own Element
		// Data, so duplicate keys within a group would race a non-synchronized
		// map. Reject that at build time rather than crash at run time.
		if group, ok := e.(childLister); ok {
			if r, c := runsLastWithin(group); r != nil {
				warnMisplaced(logger, r, c)
			}
			seen := make(map[string]struct{})
			for _, c := range group.Children() {
				if _, dup := seen[c.DataKey()]; dup {
					return nil, NewConfigurationError("parallel element '"+e.DataKey()+
						"' has children with duplicate data key '"+c.DataKey()+
						"'; parallel children must write distinct keys", nil)
				}
				seen[c.DataKey()] = struct{}{}
			}
		}
	}

	writes := make([][]string, len(elements))
	for i, e := range elements {
		writes[i] = writtenKeys(e)
	}

	p := &pipeline{
		elements:                  elements,
		writes:                    writes,
		logger:                    logger,
		concurrent:                concurrent,
		suppressProcessExceptions: b.suppressProcessExceptions,
		closeElements:             !b.keepElementsOpen,
		filter:                    NewAggregateFilter(filters...),
	}
	p.lateWrites.logger = logger

	for i, e := range elements {
		if err := e.OnPipelineAdded(p); err != nil {
			// Roll back membership recorded so far, so a shared element does not
			// track this discarded pipeline. The failing element is included:
			// a parallel group may have registered itself and some children
			// before a later child rejected. removePipeline is a no-op for an
			// element that never registered.
			for _, prev := range elements[:i+1] {
				if r, ok := prev.(interface{ removePipeline(Pipeline) }); ok {
					r.removePipeline(p)
				}
			}
			return nil, NewConfigurationError("element '"+e.DataKey()+"' could not be added to the pipeline", err)
		}
	}
	return p, nil
}

// runsLastWithin gives the first member of group, at any depth, that must run
// last, so that a group inside a group cannot hold one.
func runsLastWithin(group childLister) (RunsLast, FlowElement) {
	for _, c := range group.Children() {
		if r, ok := c.(RunsLast); ok {
			return r, c
		}
		if inner, ok := c.(childLister); ok {
			if r, e := runsLastWithin(inner); r != nil {
				return r, e
			}
		}
	}
	return nil, nil
}

// writtenKeys gives the keys, in lower case, of the Element Data e writes,
// being its own and those of the members of a group.
func writtenKeys(e FlowElement) []string {
	keys := []string{lower(e.DataKey())}
	if group, ok := e.(childLister); ok {
		for _, c := range group.Children() {
			keys = append(keys, writtenKeys(c)...)
		}
	}
	return keys
}
