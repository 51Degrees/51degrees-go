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

// Package aspectengine provides the base for Cloud Aspect Engines, which take
// the raw JSON produced by the Cloud Request Engine and deserialize the portion
// relevant to their Aspect into typed Element Data.
//
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/pipeline-elements/cloud-aspect-engine.md
package aspectengine

import (
	"encoding/json"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines/cache"
)

// configuratorURL is where a Resource Key with the products needed is made.
const configuratorURL = "https://51degrees.com/configure/?utm_source=code&utm_medium=package&utm_campaign=51degrees-go&utm_content=pipeline-cloud-aspectengine-aspectengine.go&utm_term=missing-product"

// BaseCloudAspectEngine supplies the shared behavior for Cloud Aspect Engines.
// Concrete engines embed it, set their data key and properties, and implement
// Process using the parsing helpers provided here.
//
// Cloud Aspect Engines consume no Evidence, so there is no key to cache on,
// and a cache given to one is ignored with a warning (see SetCache).
type BaseCloudAspectEngine struct {
	*engines.BaseAspectEngine
	missingProductLogged sync.Once
	cacheIgnoredLogged   sync.Once

	// requestEngine is the Cloud Request Engine of the first Pipeline the
	// engine was added to, which Properties reads. PropertiesIn reads that of
	// the Pipeline it is given.
	requestEngine atomic.Pointer[requestengine.CloudRequestEngine]
	// noRequestEngine is set when that Pipeline has no Cloud Request Engine,
	// so there are no Properties to wait for.
	noRequestEngine atomic.Bool
	// cloudProperties is the Property metadata of the engine's product, as
	// []core.PropertyMetadata by Cloud Request Engine, kept once that engine
	// knows it.
	cloudProperties sync.Map
	// element is the engine that embeds this base, as the Pipeline holds it,
	// which each of the product's Properties names.
	element atomic.Pointer[core.FlowElement]
}

// OnPipelineAdded finds the engine that embeds this base and the Cloud
// Request Engine in the Pipeline, which the engine's Properties come from.
func (e *BaseCloudAspectEngine) OnPipelineAdded(p core.Pipeline) error {
	if err := e.BaseAspectEngine.OnPipelineAdded(p); err != nil {
		return err
	}
	if el := p.GetElement(e.DataKey()); el != nil {
		e.element.CompareAndSwap(nil, &el)
	}
	cre := requestEngineIn(p)
	if cre == nil {
		if e.requestEngine.Load() == nil {
			e.noRequestEngine.Store(true)
		}
		return nil
	}
	e.requestEngine.CompareAndSwap(nil, cre)
	// The Cloud Request Engine normally knows the products by now, so a
	// missing product is logged as the Pipeline is built.
	e.loadCloudProperties(cre)
	return nil
}

// Properties returns the Property metadata the engine was given, followed by
// that of its product as the Cloud Request Engine reports it. The product's
// Properties are absent until the Cloud Request Engine knows them, which is
// when it was built or, after a transient failure then, once a request has
// fetched them. An engine in several Pipelines gives the Properties it has in
// the first. PropertiesIn gives those it has in any of them.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/pipeline-elements/cloud-aspect-engine.md#start-up-activity
func (e *BaseCloudAspectEngine) Properties() []core.PropertyMetadata {
	cloud, _ := e.loadCloudProperties(e.requestEngine.Load())
	return e.withOwnProperties(cloud)
}

// withOwnProperties returns the Property metadata the engine was given,
// followed by cloud.
func (e *BaseCloudAspectEngine) withOwnProperties(
	cloud []core.PropertyMetadata) []core.PropertyMetadata {
	own := e.BaseAspectEngine.Properties()
	if len(cloud) == 0 {
		return own
	}
	out := make([]core.PropertyMetadata, 0, len(own)+len(cloud))
	return append(append(out, own...), cloud...)
}

// PropertiesIn gives the Property metadata the engine has in p, from the Cloud
// Request Engine of p, and whether it is known. It makes the engine a
// core.PipelineProperties. Where the engine that embeds this base has a
// Properties method of its own that gives another list, that list stands in
// every Pipeline.
// See https://github.com/51Degrees/specifications/blob/ab2583952/pipeline-specification/advanced-features/multi-pipeline-elements.md?plain=1#L16-L19
func (e *BaseCloudAspectEngine) PropertiesIn(p core.Pipeline,
	given []core.PropertyMetadata) (props []core.PropertyMetadata, loaded, differs bool) {
	cre := requestEngineIn(p)
	if cre == e.requestEngine.Load() || !sameNames(given, e.Properties()) {
		return nil, false, false
	}
	if cre == nil {
		return e.withOwnProperties(nil), true, true
	}
	cloud, loaded := e.loadCloudProperties(cre)
	return e.withOwnProperties(cloud), loaded, true
}

// requestEngineIn returns the Cloud Request Engine of p, or nil.
func requestEngineIn(p core.Pipeline) *requestengine.CloudRequestEngine {
	cre, _ := p.GetElement(requestengine.DataKey).(*requestengine.CloudRequestEngine)
	return cre
}

// sameNames reports whether a and b hold Properties of the same names in the
// same order.
func sameNames(a, b []core.PropertyMetadata) bool {
	return slices.EqualFunc(a, b, func(a, b core.PropertyMetadata) bool {
		return a.Name == b.Name
	})
}

// PropertiesLoaded reports whether the product's Properties are known, or
// there is no Cloud Request Engine to give them, so a Pipeline stops
// gathering the metadata again.
func (e *BaseCloudAspectEngine) PropertiesLoaded() bool {
	_, loaded := e.loadCloudProperties(e.requestEngine.Load())
	return loaded || e.noRequestEngine.Load()
}

// PropertyListRequestFailed reports whether the Cloud Request Engine's
// request for the engine's property list failed, leaving the product's
// Properties unknown. Having it marks the engine as a Cloud Engine when the
// reason for a missing Property is decided.
func (e *BaseCloudAspectEngine) PropertyListRequestFailed() bool {
	cre := e.requestEngine.Load()
	return cre != nil && cre.PublicPropertiesRequestFailed()
}

// CloudRequestFailed reports whether the Cloud Request Engine has no
// response for fd, because its request to the cloud service failed or
// wasn't sent.
func (e *BaseCloudAspectEngine) CloudRequestFailed(fd core.FlowData) bool {
	data, err := fd.Get(requestengine.DataKey)
	if err != nil {
		return false
	}
	crd, ok := data.(*requestengine.CloudRequestData)
	return ok && crd.Failed()
}

// loadCloudProperties returns the product's Property metadata, building it
// once cre knows the Properties, and whether it is known. It logs the missing
// product when the Resource Key includes none for this engine.
func (e *BaseCloudAspectEngine) loadCloudProperties(
	cre *requestengine.CloudRequestEngine) ([]core.PropertyMetadata, bool) {
	el := e.element.Load()
	if cre == nil || el == nil {
		return nil, false
	}
	if props, ok := e.cloudProperties.Load(cre); ok {
		return props.([]core.PropertyMetadata), true
	}
	products, ok := cre.KnownPublicProperties()
	if !ok {
		return nil, false
	}
	props := productMetadata(products, *el, e.DataKey())
	if len(props) == 0 {
		e.logMissingProduct()
	}
	kept, _ := e.cloudProperties.LoadOrStore(cre, props)
	return kept.([]core.PropertyMetadata), true
}

// productMetadata returns the Property metadata of the product aspectKey in
// products, each naming element.
func productMetadata(products map[string]requestengine.ProductMeta,
	element core.FlowElement, aspectKey string) []core.PropertyMetadata {
	product := products[aspectKey]
	out := make([]core.PropertyMetadata, 0, len(product.Properties))
	for _, p := range product.Properties {
		out = append(out, propertyMetadata(p, product.DataTier, element))
	}
	return out
}

// javaScriptType is the type name of a JavaScript Property in the accessible
// Properties.
const javaScriptType = "JavaScript"

// propertyMetadata returns the metadata of a cloud Property, naming element,
// with what the cloud service gives for it, as the .NET Cloud Aspect Engine
// does. Its one data tier is tier, the tier of its product, and it has none
// where tier is empty. Type is JavaScript for a Property the cloud service
// gives that type, so the JSON Builder lists it as a script to run. It is nil,
// meaning unknown, for any other, because the cloud service names its types in
// its own terms, not as Go types.
func propertyMetadata(p requestengine.PropertyMeta, tier string,
	element core.FlowElement) core.PropertyMetadata {
	pm := core.PropertyMetadata{
		Name:               p.Name,
		Element:            element,
		Category:           p.Category,
		Available:          true,
		DelayExecution:     p.DelayExecution,
		EvidenceProperties: p.EvidenceProperties,
	}
	if tier != "" {
		pm.DataTiersWherePresent = []string{tier}
	}
	if strings.EqualFold(p.Type, javaScriptType) {
		pm.Type = reflect.TypeOf(core.JavaScript(""))
	}
	for _, item := range p.ItemProperties {
		pm.ItemProperties = append(pm.ItemProperties,
			propertyMetadata(item, tier, element))
	}
	return pm
}

// productLogger is a Cloud Aspect Engine built on BaseCloudAspectEngine, so
// ParseAspect can find the engine in the Pipeline and log through it.
type productLogger interface {
	logMissingProduct()
}

// logMissingProduct logs, once for this engine and at warning level, that
// the Resource Key includes no product for it.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/pipeline-elements/cloud-aspect-engine.md#start-up-activity
func (e *BaseCloudAspectEngine) logMissingProduct() {
	e.missingProductLogged.Do(func() {
		e.Logger().Warn("the Resource Key includes no product for this "+
			"Cloud Aspect Engine, so it gives no Properties",
			"product", e.DataKey(), "configurator", configuratorURL)
	})
}

// SetCache keeps no cache and logs one warning, however often it is called.
// The engine reads the Cloud Request Engine's answer for each request and
// uses no Evidence, so a cache would have no key and would give every request
// the first request's values. Code that sets a cache still builds and runs.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/pipeline-elements/cloud-aspect-engine.md#configuration-options
func (e *BaseCloudAspectEngine) SetCache(c cache.Cache) {
	if c == nil {
		return
	}
	e.cacheIgnoredLogged.Do(func() {
		e.Logger().Warn("the cache given to this Cloud Aspect Engine is "+
			"ignored, because the engine uses no Evidence and each request "+
			"gets the values the cloud service returned for it",
			"engine", e.DataKey())
	})
}

// NewBaseCloudAspectEngine creates a Cloud Aspect Engine base with the given
// data key. The evidence filter is empty because these engines use no Evidence.
func NewBaseCloudAspectEngine(dataKey string, logger *slog.Logger) *BaseCloudAspectEngine {
	e := &BaseCloudAspectEngine{
		BaseAspectEngine: engines.NewBaseAspectEngine(dataKey, core.NewWhitelistFilter(), logger),
	}
	e.SetDataSourceTier("cloud")
	return e
}

// ResponseJSON returns the raw JSON response produced by the Cloud Request
// Engine for this Flow Data.
func ResponseJSON(fd core.FlowData) (string, error) {
	data, err := fd.Get(requestengine.DataKey)
	if err != nil {
		return "", core.NewDataError("cloud response not found; a CloudRequestEngine must run before a CloudAspectEngine")
	}
	// Tell a Cloud Request Engine with no response (data present, marked
	// failed) from one that never ran (no data), so the message is accurate.
	if crd, ok := data.(*requestengine.CloudRequestData); ok && crd.Failed() {
		return "", core.NewDataError("cloud response not available; the cloud request failed or was not sent")
	}
	v, err := data.Get(requestengine.JSONResponseProperty)
	if err != nil {
		return "", err
	}
	s, ok := v.(string)
	if !ok {
		return "", core.NewDataError("cloud response is not a string")
	}
	return s, nil
}

// ParseAspect parses the cloud response and returns the JSON object for the
// given Aspect (for example "device"), as a map of raw JSON values keyed by
// Property name.
//
// When the Resource Key includes no product, or a product with no
// Properties, for the Aspect, the response has no section for it. That is
// not an error, so ParseAspect returns an empty map, and the engine built on
// BaseCloudAspectEngine whose data key is aspectKey logs the missing product
// once.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/pipeline-elements/cloud-aspect-engine.md#start-up-activity
func ParseAspect(fd core.FlowData, aspectKey string) (map[string]json.RawMessage, error) {
	raw, err := ResponseJSON(fd)
	if err != nil {
		return nil, err
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return nil, requestengine.NewCloudRequestError("could not parse cloud JSON response", err)
	}
	section, ok := doc[aspectKey]
	if !ok {
		if productMissing(fd, aspectKey) {
			if e, ok := fd.Pipeline().GetElement(aspectKey).(productLogger); ok {
				e.logMissingProduct()
			}
			return map[string]json.RawMessage{}, nil
		}
		return nil, core.NewDataError("cloud response does not contain aspect '" + aspectKey + "'")
	}
	var aspect map[string]json.RawMessage
	if err := json.Unmarshal(section, &aspect); err != nil {
		return nil, requestengine.NewCloudRequestError("could not parse aspect '"+aspectKey+"' from cloud response", err)
	}
	return aspect, nil
}

// productMissing reports whether the Resource Key includes no product, or a
// product with no Properties, for aspectKey, from the product list the Cloud
// Request Engine has fetched. It is false when the list cannot be read.
func productMissing(fd core.FlowData, aspectKey string) bool {
	cre, ok := fd.Pipeline().GetElement(requestengine.DataKey).(*requestengine.CloudRequestEngine)
	if !ok {
		return false
	}
	products, err := cre.PublicProperties()
	if err != nil {
		return false
	}
	p, ok := products[aspectKey]
	return !ok || len(p.Properties) == 0
}

// PropertyValue extracts a single Property from a parsed Aspect object as an
// AspectPropertyValue. If the JSON value is absent or null, the helper looks for
// a sibling Property suffixed with "nullreason" and uses it as the no-value
// message, implementing the Null Values feature.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/pipeline-elements/cloud-aspect-engine.md#processing
func PropertyValue[T any](aspect map[string]json.RawMessage, name string) engines.AspectPropertyValue[T] {
	raw, ok := aspect[name]
	if ok && !isJSONNull(raw) {
		var v T
		if err := json.Unmarshal(raw, &v); err == nil {
			return engines.NewAspectPropertyValue(v)
		}
	}
	msg := "This property has no value in the cloud response."
	if reasonRaw, ok := aspect[name+"nullreason"]; ok && !isJSONNull(reasonRaw) {
		var reason string
		if err := json.Unmarshal(reasonRaw, &reason); err == nil && reason != "" {
			msg = reason
		}
	}
	return engines.NoValue[T](msg)
}

func isJSONNull(raw json.RawMessage) bool {
	s := string(raw)
	return s == "" || s == "null"
}

// AspectProperties derives Property metadata for the given Aspect from the Cloud
// Request Engine that precedes this engine in the Pipeline. That engine
// normally fetched the Properties when it was built, but after a transient
// failure then it fetches them on first use, so the result is not cached and
// is derived again on each call.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/pipeline-elements/cloud-aspect-engine.md#start-up-activity
func AspectProperties(fd core.FlowData, element core.FlowElement, aspectKey string) ([]core.PropertyMetadata, error) {
	re := fd.Pipeline().GetElement(requestengine.DataKey)
	cre, ok := re.(*requestengine.CloudRequestEngine)
	if !ok {
		return nil, core.NewConfigurationError("no CloudRequestEngine found in the pipeline", nil)
	}
	products, err := cre.PublicProperties()
	if err != nil {
		return nil, err
	}
	if _, ok := products[aspectKey]; !ok {
		return nil, nil
	}
	return productMetadata(products, element, aspectKey), nil
}
