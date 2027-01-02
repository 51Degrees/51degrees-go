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

// Package jsonbuilder implements the JSON Builder Element, which creates a JSON
// representation of the values in a Flow Data for use by the JavaScript Builder
// and client-side features.
//
// See https://github.com/51Degrees/specifications/blob/e89679e/pipeline-specification/pipeline-elements/json-builder.md
package jsonbuilder

import (
	"encoding/json"
	"log/slog"
	"math"
	"reflect"
	"strings"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/sequence"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// DataKey is the Element Data key for the JSON Builder Element.
const DataKey = "json"

// JSONProperty is the Property holding the produced JSON string.
const JSONProperty = "json"

// MaxJavaScriptIterations is the sequence number at or above which the
// javascriptProperties list is omitted, to prevent infinite client-side loops.
const MaxJavaScriptIterations = 10

// excludedDataKeys are the Element data keys whose Properties are never included
// in the JSON output.
// See https://github.com/51Degrees/specifications/blob/e89679e/pipeline-specification/pipeline-elements/json-builder.md#process
var excludedDataKeys = map[string]struct{}{
	"set-headers":    {},
	"cloud-response": {}, // Cloud Request Engine
	"share-usage":    {}, // Usage Sharing Element
	DataKey:          {}, // JSON Builder Element
}

// Element is the JSON Builder Element.
type Element struct {
	*core.BaseElement
	includeProperties map[string]struct{} // fully-qualified, lower-case; empty = all
}

// New creates a JSON Builder Element. setProperties optionally restricts which
// Properties are included (fully-qualified names, e.g. "device.ismobile");
// JavaScript and meta Properties are always included. The specification gives
// the JSON Builder no configuration options, so this include list is specific
// to Go.
// See https://github.com/51Degrees/specifications/blob/e89679e/pipeline-specification/pipeline-elements/json-builder.md#configuration-options
func New(logger *slog.Logger, setProperties []string) *Element {
	e := &Element{BaseElement: core.NewBaseElement(DataKey, core.NewWhitelistFilter(), logger)}
	if len(setProperties) > 0 {
		e.includeProperties = make(map[string]struct{}, len(setProperties))
		for _, p := range setProperties {
			e.includeProperties[strings.ToLower(p)] = struct{}{}
		}
	}
	e.SetProperties([]core.PropertyMetadata{
		{Name: JSONProperty, Element: e, Category: "JSON", Available: true},
	})
	return e
}

// Data is the Element Data produced by the JSON Builder.
type Data struct {
	*core.BaseElementData
}

// JSON returns the produced JSON string.
func (d *Data) JSON() string {
	if v, err := d.Get(JSONProperty); err == nil {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// PackageName gives the path of the Go module this Flow Element is from.
func (e *Element) PackageName() string { return core.ModulePath(e) }

// PackageVersion gives the version in use of the Go module this Flow Element
// is from.
func (e *Element) PackageVersion() string { return core.ModuleVersion(e) }

// Process builds the JSON representation of the Flow Data. It fails and sets
// no JSON when the query.sequence Evidence holds no integer, which means no
// Sequence Element has run before it.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/pipeline-elements/json-builder.md#process
func (e *Element) Process(fd core.FlowData) error {
	seq, ok := sequenceNumber(fd)
	if !ok {
		return core.NewConfigurationError("The JSON Builder needs a sequence "+
			"number. Place a Sequence Element before the JSON Builder in the "+
			"Pipeline.", nil)
	}
	meta := buildMetaIndex(fd.Pipeline().Properties())
	result := map[string]any{}
	var jsProperties []string

	// Keys are written in lower case, and so are the names that
	// javascriptProperties and evidenceproperties list, so that each name finds
	// its key.
	// See https://github.com/51Degrees/specifications/blob/e89679e/pipeline-specification/pipeline-elements/json-builder.md#process
	for dataKey, data := range fd.ElementDataAsMap() {
		elementKey := strings.ToLower(dataKey)
		if _, excluded := excludedDataKeys[elementKey]; excluded {
			continue
		}
		obj := map[string]any{}
		for name, raw := range data.AsMap() {
			propName := strings.ToLower(name)
			fullName := elementKey + "." + propName
			pm, hasMeta := meta[fullName]
			isJS := isJavaScript(raw) || hasMeta && pm.Type == javaScriptType && isText(raw)

			// Apply the SetProperties include-list, always keeping JavaScript
			// Properties (meta Properties are emitted alongside their base).
			if e.includeProperties != nil && !isJS {
				if _, ok := e.includeProperties[fullName]; !ok {
					continue
				}
			}

			writeProperty(obj, elementKey, elementKey, propName, raw, meta)
			if isJS {
				jsProperties = append(jsProperties, fullName)
			}
		}
		result[elementKey] = obj
	}

	if seq < MaxJavaScriptIterations {
		if jsProperties == nil {
			jsProperties = []string{}
		}
		result["javascriptProperties"] = jsProperties
	}

	if errs := fd.Errors(); len(errs) > 0 {
		msgs := make([]string, 0, len(errs))
		for _, fe := range errs {
			msgs = append(msgs, core.ErrorLogText(fe.Err.Error(), fd))
		}
		result["errors"] = msgs
	}

	encoded, err := json.Marshal(result)
	if err != nil {
		return err
	}
	out := fd.GetOrAdd(DataKey, func(core.FlowData) core.ElementData {
		return &Data{BaseElementData: core.NewBaseElementData()}
	})
	out.Set(JSONProperty, string(encoded))
	return nil
}

// Factory builds a JSON Builder Element from configuration. Its
// SetProperties parameter is the include list New takes, which is specific to
// Go.
func Factory(params map[string]any, logger *slog.Logger) (core.FlowElement, error) {
	props, _ := core.StringListParam(params, "SetProperties")
	return New(logger, props), nil
}

// --- helpers -------------------------------------------------------------

// buildMetaIndex returns the metadata of each Property by its complete name in
// lower case, such as "device.ismobile". The Properties of a list's items are
// under the name of the list, such as "hardware.profiles.hardwaremodel".
func buildMetaIndex(props []core.PropertyMetadata) map[string]core.PropertyMetadata {
	index := make(map[string]core.PropertyMetadata, len(props))
	for _, pm := range props {
		if pm.Element == nil {
			continue
		}
		addToMetaIndex(index, strings.ToLower(pm.Element.DataKey()), pm)
	}
	return index
}

// addToMetaIndex adds pm, and the metadata of its items, to index under path.
func addToMetaIndex(index map[string]core.PropertyMetadata, path string,
	pm core.PropertyMetadata) {
	full := path + "." + strings.ToLower(pm.Name)
	index[full] = pm
	for _, item := range pm.ItemProperties {
		addToMetaIndex(index, full, item)
	}
}

// writeProperty writes the Property name, in lower case, and its
// meta-Properties to obj. path is the complete name of what holds the
// Property, being the elementKey, or the list a record is in.
//
// A value that is nil has no entry, and one assigned no value is written as
// null with its nullreason. Only a Property with a value gets delayexecution.
// Either way evidenceproperties is written, as the .NET and Java JSON Builders
// do, so the page can still run the JavaScript.
func writeProperty(obj map[string]any, elementKey, path, name string, raw any,
	meta map[string]core.PropertyMetadata) {
	fullName := path + "." + name
	value, isNull, nullReason, ok := normalizeValue(raw, elementKey, fullName, meta)
	if ok && isNull {
		obj[name] = nil
		obj[name+"nullreason"] = nullReason
	} else if ok {
		obj[name] = value
	}
	if pm, hasMeta := meta[fullName]; hasMeta {
		if ok && !isNull && pm.DelayExecution {
			obj[name+"delayexecution"] = true
		}
		if eps := delayedEvidenceProperties(pm, elementKey, meta); len(eps) > 0 {
			obj[name+"evidenceproperties"] = eps
		}
	}
}

// normalizeValue unwraps AspectPropertyValue values. It returns the value to
// write, or isNull and the message for a Property assigned no value, and ok
// false for a value that is nil, which has no entry and no nullreason.
// fullName is the Property's complete name.
func normalizeValue(raw any, elementKey, fullName string,
	meta map[string]core.PropertyMetadata) (value any, isNull bool, nullReason string, ok bool) {
	if apv, isAPV := raw.(engines.PropertyValueAccessor); isAPV {
		if !apv.HasValue() {
			return nil, true, apv.NoValueMessage(), true
		}
		raw = apv.AsInterface()
	}
	if isNil(raw) {
		return nil, false, "", false
	}
	// A list of sub-element data (e.g. multiple device profiles) is recursed so
	// each nested object carries its own properties and meta-Properties.
	if list, isList := elementDataList(raw); isList {
		out := make([]map[string]any, len(list))
		for i, d := range list {
			out[i] = normalizeElementData(d, elementKey, fullName, meta)
		}
		return out, false, "", true
	}
	return raw, false, "", true
}

var (
	elementDataType = reflect.TypeOf((*core.ElementData)(nil)).Elem()
	marshalerType   = reflect.TypeOf((*json.Marshaler)(nil)).Elem()
)

// elementDataList returns the items of raw when it is a slice whose items are
// Element Data, of any type that implements it. A slice that writes its own
// JSON, or whose items do, is not one, so it keeps the form it writes.
func elementDataList(raw any) ([]core.ElementData, bool) {
	if list, ok := raw.([]core.ElementData); ok {
		return list, true
	}
	t := reflect.TypeOf(raw)
	if t.Kind() != reflect.Slice || !t.Elem().Implements(elementDataType) ||
		t.Implements(marshalerType) || t.Elem().Implements(marshalerType) ||
		reflect.PointerTo(t.Elem()).Implements(marshalerType) {
		return nil, false
	}
	v := reflect.ValueOf(raw)
	list := make([]core.ElementData, v.Len())
	for i := range list {
		list[i], _ = v.Index(i).Interface().(core.ElementData)
	}
	return list, true
}

// isNil reports whether v is nil, or a nil pointer, slice, map, channel,
// function or interface, which JSON would write as null.
func isNil(v any) bool {
	if v == nil {
		return true
	}
	switch r := reflect.ValueOf(v); r.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Chan,
		reflect.Func, reflect.Interface:
		return r.IsNil()
	default:
		return false
	}
}

// normalizeElementData builds the JSON object for a record, being a nested
// Element Data, by the same rules as a top-level entry. Its keys are the
// names AsMap gives, which ElementData keeps in lower case. path is the
// complete name of the list that holds it. It is nil, which JSON writes as
// null, for a record that is nil.
func normalizeElementData(d core.ElementData, elementKey, path string,
	meta map[string]core.PropertyMetadata) map[string]any {
	if isNil(d) {
		return nil
	}
	obj := map[string]any{}
	for name, raw := range d.AsMap() {
		writeProperty(obj, elementKey, path, strings.ToLower(name), raw, meta)
	}
	return obj
}

// javaScriptType is the type the metadata of a JavaScript Property has.
var javaScriptType = reflect.TypeOf(core.JavaScript(""))

// isJavaScript reports whether the value is held as core.JavaScript.
func isJavaScript(raw any) bool {
	switch t := raw.(type) {
	case core.JavaScript:
		return true
	case engines.PropertyValueAccessor:
		_, ok := t.AsInterface().(core.JavaScript)
		return ok
	default:
		return false
	}
}

// isText reports whether the value is held as a string, which a Property with
// no value is not.
func isText(raw any) bool {
	if v, ok := raw.(engines.PropertyValueAccessor); ok {
		raw = v.AsInterface()
	}
	_, ok := raw.(string)
	return ok
}

// delayedEvidenceProperties returns the fully-qualified names of the Property's
// Evidence Properties that have the delay-execution flag set.
func delayedEvidenceProperties(pm core.PropertyMetadata, elementKey string, meta map[string]core.PropertyMetadata) []string {
	var out []string
	for _, ep := range pm.EvidenceProperties {
		full := ep
		if !strings.Contains(ep, ".") {
			full = elementKey + "." + ep
		}
		full = strings.ToLower(full)
		if m, ok := meta[full]; ok && m.DelayExecution {
			out = append(out, full)
		}
	}
	return out
}

// sequenceNumber returns the integer in the query.sequence Evidence, which
// the Sequence Element writes, and false when that holds no integer. Text,
// such as a query string gives, is the Sequence Element's input rather than
// a sequence number, so it does not count.
func sequenceNumber(fd core.FlowData) (int, bool) {
	raw, ok := fd.Evidence().Get(sequence.EvidenceSequence)
	if !ok {
		return 0, false
	}
	switch n := raw.(type) {
	case int:
		return n, true
	case int8:
		return int(n), true
	case int16:
		return int(n), true
	case int32:
		return int(n), true
	case int64:
		return int(n), int64(int(n)) == n
	case uint8:
		return int(n), true
	case uint16:
		return int(n), true
	case uint32:
		return int(n), int64(int(n)) == int64(n)
	case uint:
		return int(n), n <= math.MaxInt
	case uint64:
		return int(n), n <= math.MaxInt
	default:
		return 0, false
	}
}

var _ core.ReadsElementData = (*Element)(nil)

// ReadsElementData names the element for core.ReadsElementData, as it reads
// the Element Data of the Flow Elements before it.
func (*Element) ReadsElementData() string { return "JSON Builder Element" }
