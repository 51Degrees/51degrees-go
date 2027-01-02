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

package onpremise

import (
	"cmp"
	"fmt"
	"log/slog"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/51Degrees/51degrees-go/device-detection/v4/dd"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines/cache"
)

// PipelineEngine is the on-premise Device Detection engine as an On-premise
// Aspect Engine, to add to a Pipeline. It reads the evidence it accepts from
// each Flow Data and adds the DeviceData ProcessData gives under DataKey.
// That DeviceData reads each Property from the native results only when it
// is requested, and holds them until it is released. Closing the Flow Data
// releases them at once, as does core.CloseResources, which the web
// middleware calls when a request ends, and so does Close on the
// DeviceData. A finalizer releases them once nothing holds the DeviceData,
// as a backstop. The engine takes no results cache, because a cached
// DeviceData would be read after its release. Its Property metadata lists
// the match metric Properties after the data file's. Closing the engine, or
// the Pipeline that holds it, stops the engine.
// See https://github.com/51Degrees/specifications/blob/dbaf099c712e2bd3a2a80bfb4eaf284b079f05eb/device-detection-specification/data-model.md?plain=1#L10-L12
// See https://github.com/51Degrees/specifications/blob/d79bbe3b2aef86273570742f6b660f29bfe72816/pipeline-specification/features/resource-cleanup.md?plain=1#L69-L70
type PipelineEngine struct {
	*engines.BaseOnPremiseAspectEngine
	engine    *Engine
	closeOnce sync.Once
	listed    atomic.Pointer[listedProperties]
}

// listedProperties is Property metadata, and the engine's count of loads when
// it was read.
type listedProperties struct {
	loads      uint64
	properties []core.PropertyMetadata
}

// NewPipelineEngine creates the engine with the options New takes, ready to
// add to a Pipeline.
func NewPipelineEngine(opts ...EngineOptions) (*PipelineEngine, error) {
	engine, err := New(opts...)
	if err != nil {
		return nil, err
	}
	return newPipelineEngine(engine, nil), nil
}

// newPipelineEngine makes engine an On-premise Aspect Engine that logs to
// logger, the default logger when it is nil.
func newPipelineEngine(engine *Engine, logger *slog.Logger) *PipelineEngine {
	p := &PipelineEngine{engine: engine}
	p.BaseOnPremiseAspectEngine = engines.NewBaseOnPremiseAspectEngine(
		DataKey,
		acceptedEvidence{core.NewFuncFilter(p.accepts), engine},
		logger,
		engine.GetDataFile(),
		p.refreshFromFile,
		nil,
	)
	p.Properties()
	// The interface has this module build with each version of the Pipeline
	// module.
	if base, ok := any(p.BaseAspectEngine).(interface{ RefuseCache() }); ok {
		base.RefuseCache()
	}
	return p
}

// Properties gives the Property metadata of the data file in use, or what
// SetProperties was given. Once the engine has stopped it gives the metadata
// it last gave.
func (p *PipelineEngine) Properties() []core.PropertyMetadata {
	if set := p.BaseOnPremiseAspectEngine.Properties(); set != nil {
		return set
	}
	listed := p.listed.Load()
	// The count is read before the metadata.
	loads := p.engine.loads.Load()
	if listed != nil && listed.loads == loads {
		return listed.properties
	}
	if properties := p.propertyMetadata(); properties != nil {
		p.listed.Store(&listedProperties{loads, properties})
		return properties
	}
	if listed != nil {
		return listed.properties
	}
	return nil
}

// Engine gives the engine the Pipeline engine runs, for the metadata and the
// data file updates it offers.
func (p *PipelineEngine) Engine() *Engine { return p.engine }

// PackageName gives the path of the Go module this Flow Element is from.
func (p *PipelineEngine) PackageName() string { return core.ModulePath(p) }

// PackageVersion gives the version in use of the Go module this Flow Element
// is from.
func (p *PipelineEngine) PackageVersion() string { return core.ModuleVersion(p) }

// Process detects the device from the evidence in the Flow Data that the
// engine accepts, and adds the results as DeviceData, which reads no value
// until one is requested.
func (p *PipelineEngine) Process(fd core.FlowData) error {
	return p.Execute(fd, func() (engines.AspectData, error) {
		data, err := p.engine.ProcessData(p.evidence(fd))
		if err != nil {
			return nil, err
		}
		runtime.SetFinalizer(data, (*DeviceData).Free)
		return data, nil
	})
}

// errCacheRefused is the error SetCache gives.
var errCacheRefused = core.NewConfigurationError("a results cache cannot be "+
	"added to the on-premise Device Detection engine, because its DeviceData "+
	"holds native results that are released when the caller has finished "+
	"with them, and a cached DeviceData would be read after that", nil)

// SetCache refuses a results cache and adds none, because the specification
// says "the system MUST NOT allow a cache to be added to Engines where the
// Element Data they produce requires cleanup beyond what normal garbage
// collection will achieve", and this engine's DeviceData does. A nil cache
// adds nothing and gives no error.
//
// Deprecated: this engine takes no results cache. SetCache is kept because
// the engine's base type offers it, and always refuses a cache.
// See https://github.com/51Degrees/specifications/blob/d79bbe3b2aef86273570742f6b660f29bfe72816/pipeline-specification/features/resource-cleanup.md?plain=1#L83-L85
func (p *PipelineEngine) SetCache(c cache.Cache) error {
	if c == nil {
		return nil
	}
	return errCacheRefused
}

// Close stops the engine, freeing its data set. A second call does nothing.
func (p *PipelineEngine) Close() error {
	p.closeOnce.Do(p.engine.Stop)
	return nil
}

// refreshFromFile reloads the engine's data file, the only file it reads.
func (p *PipelineEngine) refreshFromFile(path string) error {
	if filepath.Clean(path) != filepath.Clean(p.engine.GetDataFile()) {
		return core.NewConfigurationError(fmt.Sprintf("the Device Detection "+
			"engine reads %s, so it cannot refresh from %s",
			p.engine.GetDataFile(), path), nil)
	}
	return p.engine.RefreshData()
}

// evidencePrefixes are the prefixes of the evidence the engine reads, with
// the native prefix of each.
var evidencePrefixes = map[string]dd.EvidencePrefix{
	"header": dd.HttpHeaderString,
	"query":  dd.HttpEvidenceQuery,
	"cookie": dd.HttpEvidenceCookie,
	"server": dd.HttpEvidenceServer,
}

// upperPrefix starts the name of each header the engine reads when it is
// configured to use upper prefixed headers, as the names in a CGI
// environment are. It reads the header given with or without it.
const upperPrefix = "http_"

// sameHeader reports whether name, a header name the engine reads, names the
// header field.
func sameHeader(name, field string) bool {
	if strings.EqualFold(name, field) {
		return true
	}
	if len(name) > len(upperPrefix) &&
		strings.EqualFold(name[:len(upperPrefix)], upperPrefix) {
		return strings.EqualFold(name[len(upperPrefix):], field)
	}
	return false
}

// accepts reports whether the data file in use reads the evidence key. A
// header it reads can also be given in the query string, which then takes
// precedence.
func (p *PipelineEngine) accepts(key string) bool {
	prefix, field := core.SplitEvidenceKey(strings.ToLower(key))
	native, ok := evidencePrefixes[prefix]
	if !ok {
		return false
	}
	for _, k := range p.engine.GetHttpHeaderKeys() {
		if !sameHeader(k.Key, field) {
			continue
		}
		if k.Prefix == native ||
			(k.Prefix == dd.HttpHeaderString && native == dd.HttpEvidenceQuery) {
			return true
		}
	}
	return false
}

// acceptedEvidence is the engine's evidence filter. It asks the data file in
// use about each key.
type acceptedEvidence struct {
	core.EvidenceKeyFilter
	engine *Engine
}

// UnlistedVaryKeys implements core.UnlistedVaryLister.
func (f acceptedEvidence) UnlistedVaryKeys() []string {
	var keys []string
	for _, k := range f.engine.GetHttpHeaderKeys() {
		if k.Prefix == dd.HttpHeaderString {
			name := strings.TrimPrefix(strings.ToLower(k.Key), upperPrefix)
			keys = append(keys, core.PrefixHeader+"."+name)
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// compareEvidenceKeys orders keys by prefix, with the highest precedence last,
// then by name.
func compareEvidenceKeys(a, b string) int {
	prefixA, _ := core.SplitEvidenceKey(a)
	prefixB, _ := core.SplitEvidenceKey(b)
	return cmp.Or(core.ComparePrefixes(prefixB, prefixA), cmp.Compare(a, b))
}

// evidence gives the evidence in the Flow Data that the engine accepts, in
// the order of compareEvidenceKeys.
func (p *PipelineEngine) evidence(fd core.FlowData) []Evidence {
	var list []Evidence
	keys := fd.Evidence().Keys()
	slices.SortFunc(keys, compareEvidenceKeys)
	for _, key := range keys {
		if !p.accepts(key) {
			continue
		}
		value, _ := fd.Evidence().Get(key)
		prefix, field := core.SplitEvidenceKey(strings.ToLower(key))
		text, ok := value.(string)
		if !ok {
			text = fmt.Sprint(value)
		}
		list = append(list, Evidence{
			Prefix: evidencePrefixes[prefix],
			Key:    field,
			Value:  text,
		})
	}
	return list
}

// propertyMetadata gives the metadata of each Property Engine.Properties
// gives, which ends with the match metric Properties, naming this engine as
// the element that populates it.
// See https://github.com/51Degrees/specifications/blob/d79bbe3b2aef86273570742f6b660f29bfe72816/device-detection-specification/pipeline-elements/device-detection-on-premise.md?plain=1#L448-L475
func (p *PipelineEngine) propertyMetadata() []core.PropertyMetadata {
	properties, err := p.engine.Properties()
	if err != nil {
		return nil
	}
	text, list := reflect.TypeOf(""), reflect.TypeOf([]string(nil))
	script := reflect.TypeOf(core.JavaScript(""))
	out := make([]core.PropertyMetadata, 0, len(properties))
	for _, property := range properties {
		valueType := text
		switch {
		case property.IsJavaScript:
			// The JSON Builder lists a Property of this type as a script
			// to run. The value itself is text.
			valueType = script
		case property.IsList:
			valueType = list
		}
		out = append(out, core.PropertyMetadata{
			Name:                  property.Name,
			Element:               p,
			Category:              property.Category,
			Type:                  valueType,
			Available:             property.Available,
			DataTiersWherePresent: property.DataTiers,
			Description:           property.Description,
		})
	}
	return out
}

// SingleReader reports that the engine's Element Data is read by one goroutine
// at a time, for core.SingleReader.
func (*PipelineEngine) SingleReader() bool { return true }
