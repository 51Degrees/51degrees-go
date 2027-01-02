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
	"log/slog"
	"strings"
	"sync"
)

// ParallelElements is a Flow Element that contains a set of child elements and
// executes them concurrently when processed. It is the mechanism behind the
// optional parallel-processing feature and the AddParallel builder method.
//
// A Pipeline that contains ParallelElements is concurrent, so its Flow Data
// adds Element Data with a compare and swap. Each child element MUST write to
// a distinct Element Data key, and MUST NOT add Evidence. Each child processes
// its own view of the Flow Data, so Evidence a child adds stays in that view,
// and the group drops it when it finishes, with no log and no error. A child
// that reads Element Data that reads its values from native results is
// responsible for thread-safe access to it, as ElementData describes.
// See https://github.com/51Degrees/specifications/blob/a90ba516a3bfadc58dd7a51535d83af6bdaed291/pipeline-specification/advanced-features/parallel-processing.md?plain=1#L14-L59
// See https://github.com/51Degrees/specifications/blob/d79bbe3b2aef86273570742f6b660f29bfe72816/pipeline-specification/advanced-features/parallel-processing.md?plain=1#L44-L47
type ParallelElements struct {
	*BaseElement
	children []FlowElement
}

// NewParallelElements groups children to be executed in parallel.
func NewParallelElements(logger *slog.Logger, children ...FlowElement) *ParallelElements {
	keys := make([]string, len(children))
	filters := make([]EvidenceKeyFilter, 0, len(children))
	for i, c := range children {
		keys[i] = c.DataKey()
		filters = append(filters, c.EvidenceKeyFilter())
	}
	base := NewBaseElement("parallel["+strings.Join(keys, "+")+"]", NewAggregateFilter(filters...), logger)
	return &ParallelElements{BaseElement: base, children: children}
}

// Properties returns the children's Property metadata as it is now, so a
// child whose Properties arrive later is seen once they have.
func (pe *ParallelElements) Properties() []PropertyMetadata {
	props, _ := gatherProperties(pe.children, nil)
	return props
}

// PropertiesLoaded reports whether every child has loaded its Properties.
func (pe *ParallelElements) PropertiesLoaded() bool {
	_, loaded := gatherProperties(pe.children, nil)
	return loaded
}

// IsConcurrent reports that this element processes its children on multiple
// goroutines, so a Pipeline containing it is concurrent.
func (pe *ParallelElements) IsConcurrent() bool { return true }

// Children returns the contained elements.
func (pe *ParallelElements) Children() []FlowElement {
	out := make([]FlowElement, len(pe.children))
	copy(out, pe.children)
	return out
}

// ErrorLogText gives each child that is an ErrorLogTexter the text in turn.
func (pe *ParallelElements) ErrorLogText(text string, data FlowData) string {
	return errorLogText(pe.children, text, data)
}

// PackageName gives the path of the Go module this Flow Element is from.
func (pe *ParallelElements) PackageName() string { return ModulePath(pe) }

// PackageVersion gives the version in use of the Go module this Flow Element
// is from.
func (pe *ParallelElements) PackageVersion() string { return ModuleVersion(pe) }

// Process runs all child elements concurrently and waits for them to complete.
// The errors children return, and their panics, are added to the Flow Data
// once every child has stopped, in the order the children were added, rather
// than aborting the others. Errors a child adds itself go in while it runs.
func (pe *ParallelElements) Process(data FlowData) error {
	// The children read Evidence at the same time, so each adds to its own
	// view, and they add their own errors under the errors lock.
	fd := baseFlowData(data)
	if fd != nil {
		fd.enterParallel()
	}
	errs := make([]error, len(pe.children))
	panics := make([]any, len(pe.children))
	views := make([]memberView, len(pe.children))
	var wg sync.WaitGroup
	for i, c := range pe.children {
		views[i].FlowData = data
		wg.Add(1)
		go func(i int, c FlowElement) {
			defer wg.Done()
			defer func() { panics[i] = recover() }()
			errs[i] = c.Process(&views[i])
		}(i, c)
	}
	wg.Wait()
	if fd != nil {
		fd.leaveParallel()
	}
	for i, err := range errs {
		if panics[i] != nil {
			// Made once every child has stopped, so that each has said what
			// it leaves out of the text.
			err = panicError(pe.children[i], panics[i], data)
		}
		if err != nil {
			data.AddError(err, pe.children[i])
		}
	}
	return nil
}

// OnPipelineAdded notifies the ParallelElements and all its children.
func (pe *ParallelElements) OnPipelineAdded(p Pipeline) error {
	if err := pe.BaseElement.OnPipelineAdded(p); err != nil {
		return err
	}
	for _, c := range pe.children {
		if err := c.OnPipelineAdded(p); err != nil {
			return err
		}
	}
	return nil
}

// removePipeline undoes OnPipelineAdded for the group and every child,
// symmetric with the recursive registration above, so a build rollback also
// clears membership recorded on the children.
func (pe *ParallelElements) removePipeline(p Pipeline) {
	pe.BaseElement.removePipeline(p)
	for _, c := range pe.children {
		if r, ok := c.(interface{ removePipeline(Pipeline) }); ok {
			r.removePipeline(p)
		}
	}
}

// Close closes all child elements.
func (pe *ParallelElements) Close() error {
	var firstErr error
	for _, c := range pe.children {
		if err := c.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// AddParallel adds a group of elements to be executed in parallel, after any
// previously added elements complete.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/pipeline-configuration.md#pipelines
func (b *PipelineBuilder) AddParallel(elements ...FlowElement) *PipelineBuilder {
	logger := b.logger
	if logger == nil {
		logger = slog.Default()
	}
	return b.AddFlowElement(NewParallelElements(logger, elements...))
}

// memberView is the Flow Data a member of a parallel group processes. It
// passes every call to the group's Flow Data apart from Evidence the member
// adds, which stays in the view. The group adds nothing on its members'
// behalf, so that Evidence is dropped when the group finishes.
// See https://github.com/51Degrees/specifications/blob/a90ba516a3bfadc58dd7a51535d83af6bdaed291/pipeline-specification/features/thread-safety.md?plain=1#L133-L139
// and https://github.com/51Degrees/specifications/blob/a90ba516a3bfadc58dd7a51535d83af6bdaed291/pipeline-specification/advanced-features/parallel-processing.md?plain=1#L16-L18
type memberView struct {
	FlowData
	added map[string]any
}

func (v *memberView) AddEvidence(key string, value any) FlowData {
	if v.added == nil {
		v.added = make(map[string]any)
	}
	v.added[lower(key)] = value
	return v
}

func (v *memberView) AddEvidenceMap(values map[string]any) FlowData {
	for k, value := range values {
		v.AddEvidence(k, value)
	}
	return v
}

func (v *memberView) Evidence() Evidence {
	if v.added == nil {
		return v.FlowData.Evidence()
	}
	return memberEvidence{shared: v.FlowData.Evidence(), added: v.added}
}

// memberEvidence is the Evidence of the group's Flow Data with the values a
// member added on top.
type memberEvidence struct {
	shared Evidence
	added  map[string]any
}

func (e memberEvidence) Get(key string) (any, bool) {
	if v, ok := e.added[lower(key)]; ok {
		return v, true
	}
	return e.shared.Get(key)
}

func (e memberEvidence) AsMap() map[string]any {
	out := e.shared.AsMap()
	for k, v := range e.added {
		out[k] = v
	}
	return out
}

func (e memberEvidence) Keys() []string {
	all := e.AsMap()
	keys := make([]string, 0, len(all))
	for k := range all {
		keys = append(keys, k)
	}
	return keys
}

// baseFlowData gives the Flow Data a member's view is over, or the Flow Data
// itself, or nil for another implementation.
func baseFlowData(data FlowData) *flowData {
	for {
		switch d := data.(type) {
		case *flowData:
			return d
		case *memberView:
			data = d.FlowData
		default:
			return nil
		}
	}
}
