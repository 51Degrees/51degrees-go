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
	"sync"
	"sync/atomic"
)

// Pipeline is an immutable container that groups multiple Flow Elements into a
// single process. Elements are executed sequentially in the order they were
// added (unless a ParallelElements grouping is used). A Pipeline can create many
// Flow Data instances and is expected to be used as a singleton.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/conceptual-overview.md#pipeline
type Pipeline interface {
	// CreateFlowData creates a new Flow Data bound to this Pipeline.
	CreateFlowData() FlowData
	// FlowElements returns the elements in flow order (a copy).
	FlowElements() []FlowElement
	// GetElement returns the element with the given data key, or nil.
	GetElement(dataKey string) FlowElement
	// Properties returns the aggregated Property metadata for all elements.
	Properties() []PropertyMetadata
	// EvidenceKeyFilter returns a filter that includes the Evidence keys of every
	// element in the Pipeline.
	EvidenceKeyFilter() EvidenceKeyFilter
	// IsConcurrent reports whether Flow Data created by this Pipeline adds
	// Element Data with a compare and swap, as parallel processing needs.
	IsConcurrent() bool
	// IsSuppressProcessExceptions reports whether processing errors are logged
	// rather than returned. Exposed so wrappers such as the web integration can
	// make the same decision.
	// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/exception-handling.md
	IsSuppressProcessExceptions() bool
	// Close stops the Pipeline and releases the resources held by its
	// elements, unless the builder's SetAutoCloseElements(false) left them for
	// the caller to close.
	Close() error
}

type pipeline struct {
	elements []FlowElement
	// writes gives, for each element, the keys in lower case of the Element
	// Data it writes, being its own and those of a group's members.
	writes                    [][]string
	logger                    *slog.Logger
	concurrent                bool
	suppressProcessExceptions bool
	closeElements             bool
	filter                    EvidenceKeyFilter
	// lateWrites records the late writes logged for this Pipeline.
	lateWrites lateWarnings

	// properties is the elements' Property metadata, gathered on first use
	// and again until every element has loaded its Properties, after which
	// it is kept.
	properties       []PropertyMetadata
	propertiesMu     sync.Mutex
	propertiesLoaded atomic.Bool

	closeOnce sync.Once
	closeErr  error
	closed    bool
	mu        sync.Mutex
	inFlight  sync.WaitGroup
}

func (p *pipeline) CreateFlowData() FlowData { return newFlowData(p) }

// isClosed reports whether the Pipeline has been closed.
func (p *pipeline) isClosed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}

func (p *pipeline) FlowElements() []FlowElement {
	out := make([]FlowElement, len(p.elements))
	copy(out, p.elements)
	return out
}

func (p *pipeline) GetElement(dataKey string) FlowElement {
	return findElement(p.elements, dataKey)
}

// childLister is implemented by container elements (e.g. ParallelElements) so
// their children can be located by key.
type childLister interface {
	Children() []FlowElement
}

// findElement locates an element by data key, recursing into parallel groups so
// a child element can be found by key even though it is wrapped.
func findElement(elements []FlowElement, dataKey string) FlowElement {
	for _, e := range elements {
		if lower(e.DataKey()) == lower(dataKey) {
			return e
		}
		if group, ok := e.(childLister); ok {
			if child := findElement(group.Children(), dataKey); child != nil {
				return child
			}
		}
	}
	return nil
}

// Properties returns the Property metadata of every element. An element
// whose Properties arrive after the Pipeline is built, such as a Cloud Aspect
// Engine after a transient failure, is asked again on each call until it has
// loaded them, so a consumer that reads the metadata then sees them.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/pipeline-elements/cloud-request-engine.md#consequences-for-consumers-of-the-engine
func (p *pipeline) Properties() []PropertyMetadata {
	props := p.currentProperties()
	out := make([]PropertyMetadata, len(props))
	copy(out, props)
	return out
}

func (p *pipeline) currentProperties() []PropertyMetadata {
	if p.propertiesLoaded.Load() {
		return p.properties
	}
	p.propertiesMu.Lock()
	defer p.propertiesMu.Unlock()
	if !p.propertiesLoaded.Load() {
		var loaded bool
		p.properties, loaded = gatherProperties(p.elements, p)
		p.propertiesLoaded.Store(loaded)
	}
	return p.properties
}

// PropertiesLoader is implemented by a Flow Element whose Property metadata
// can arrive after it is built, such as a Cloud Aspect Engine whose
// Properties come from the cloud service. Until PropertiesLoaded is true, a
// Pipeline gathers the elements' Property metadata again each time it is
// asked for.
type PropertiesLoader interface {
	// PropertiesLoaded reports whether the element's Properties are known.
	PropertiesLoaded() bool
}

// PipelineProperties is implemented by a Flow Element whose Property metadata
// depends on the Pipeline it is in, such as a Cloud Aspect Engine, which has
// the Properties of the Cloud Request Engine before it.
type PipelineProperties interface {
	// PropertiesIn gives the element's Property metadata in p and whether it
	// is known yet. given is what the element's Properties gives. The last
	// result is false where that and PropertiesLoaded are right for p.
	PropertiesIn(p Pipeline, given []PropertyMetadata) (props []PropertyMetadata,
		loaded, differs bool)
}

// PropertiesIn returns the Property metadata that e, a Flow Element, has in p,
// and whether e has loaded it. An element that is not a PipelineProperties has
// the same metadata in every Pipeline.
// See https://github.com/51Degrees/specifications/blob/ab2583952/pipeline-specification/advanced-features/multi-pipeline-elements.md?plain=1#L16-L19
func PropertiesIn(e interface{ Properties() []PropertyMetadata },
	p Pipeline) ([]PropertyMetadata, bool) {
	if group, ok := e.(*ParallelElements); ok {
		return gatherProperties(group.children, p)
	}
	loaded := true
	if l, ok := e.(PropertiesLoader); ok {
		loaded = l.PropertiesLoaded()
	}
	given := e.Properties()
	if in, ok := e.(PipelineProperties); ok && p != nil {
		if props, known, differs := in.PropertiesIn(p, given); differs {
			return props, known
		}
	}
	return given, loaded
}

// gatherProperties returns the Property metadata elements have in p, and
// whether every element has loaded its Properties. With no p it is the
// metadata each element's Properties gives.
func gatherProperties(elements []FlowElement, p Pipeline) ([]PropertyMetadata, bool) {
	var props []PropertyMetadata
	loaded := true
	for _, e := range elements {
		in, known := PropertiesIn(e, p)
		props = append(props, in...)
		loaded = loaded && known
	}
	return props, loaded
}

func (p *pipeline) EvidenceKeyFilter() EvidenceKeyFilter { return p.filter }
func (p *pipeline) IsConcurrent() bool                   { return p.concurrent }
func (p *pipeline) IsSuppressProcessExceptions() bool    { return p.suppressProcessExceptions }

// process runs every element over the Flow Data, collecting errors, and decides
// whether to return them or log them based on the suppress setting. All elements
// are run even if an earlier element fails, so that the caller receives a
// complete picture of what went wrong.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/exception-handling.md#process-function
func (p *pipeline) process(fd *flowData) error {
	// Register as in-flight under the lock and before the closed check so that
	// Close, which sets closed under the same lock and then waits, cannot tear
	// down an element while this call is still using it.
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return ErrPipelineClosed
	}
	p.inFlight.Add(1)
	p.mu.Unlock()
	defer p.inFlight.Done()

	// Each element's Element Data is open for writing while it processes,
	// and a write once it has finished is a late write.
	for i, e := range p.elements {
		since := fd.head.Load()
		fd.openForWriting(p.writes[i])
		p.processElement(e, fd)
		fd.finishWriting(since, p.writes[i])
	}

	if !fd.HasErrors() {
		return nil
	}
	if p.suppressProcessExceptions {
		for _, fe := range fd.Errors() {
			key := ""
			if fe.Element != nil {
				key = fe.Element.DataKey()
			}
			p.logger.Error("error during flow element processing", "element", key, "error", ErrorLogText(fmt.Sprint(fe.Err), fd))
		}
		return nil
	}
	return newProcessError(fd.Errors(), fd)
}

// processElement runs a single element, converting any panic into a collected
// error so that one misbehaving element cannot crash the Pipeline.
func (p *pipeline) processElement(e FlowElement, fd *flowData) {
	defer func() {
		if r := recover(); r != nil {
			fd.AddError(panicError(e, r, fd), e)
		}
	}()
	if err := e.Process(fd); err != nil {
		fd.AddError(err, e)
	}
}

func (p *pipeline) Close() error {
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		p.mu.Unlock()
		// Wait for in-flight processing to finish so a stateful element is not
		// closed underneath a running Process.
		p.inFlight.Wait()
		if !p.closeElements {
			return
		}
		for _, e := range p.elements {
			if err := e.Close(); err != nil && p.closeErr == nil {
				p.closeErr = err
			}
		}
	})
	return p.closeErr
}
