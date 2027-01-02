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

// Package ipi_cloud is the IP Intelligence and IP geolocation Cloud Aspect
// Engine for Go, an alternative to MaxMind, IP2Location, IPinfo, DB-IP and
// Digital Element. It reads the IP Intelligence section of the response a
// Cloud Request Engine gets from the 51Degrees cloud service, so a Pipeline
// gives IP Intelligence values from the cloud as ipi_onpremise gives them
// from a data file.
//
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/pipeline-elements/cloud-aspect-engine.md
package ipi_cloud

import (
	"encoding/json"
	"log/slog"
	"slices"
	"strings"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/aspectengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// DataKey is the key of the engine's Element Data, and the name of its
// section in the cloud response.
const DataKey = "ip"

// Engine is the IP Intelligence Cloud Aspect Engine. It must follow a Cloud
// Request Engine in the Pipeline, and gives the IP Intelligence Properties
// the Resource Key includes.
type Engine struct {
	*aspectengine.BaseCloudAspectEngine
}

// Data is the Element Data the engine adds to the Flow Data. Each Property is
// held under its name in lower case. A weighted Property holds an
// engines.AspectPropertyValue[[]core.WeightedValue[string]], and any other
// Property an engines.AspectPropertyValue[string]. WeightedValues gives any of
// them as weighted values.
type Data struct {
	*engines.BaseAspectData
	// lists holds the values of each Property the cloud gives as a list with
	// no weightings, under its name in lower case. Get gives the same list as
	// the text of its JSON.
	lists map[string]plainList
}

// plainList is a list of values with no weightings, with the text Get gives
// for it, which tells whether the Property still holds it.
type plainList struct {
	text  string
	items []string
}

// WeightedValues returns the values of a Property by its name, in any case,
// as weighted values, whether or not Get gives it as such. A value the cloud
// gives a weighting has that raw weighting. A value it gives none is the
// Property's only one, so it has all of the weighting, core.MaxRawWeighting.
// Each value is the one Get gives, but a list with no weightings is one value,
// given as a []string, where Get gives the text of its JSON. There is no
// value, with a message, where the address has none, and a name Get gives an
// error for gives that error.
// See https://github.com/51Degrees/specifications/blob/dbaf099c712e2bd3a2a80bfb4eaf284b079f05eb/ip-intelligence-specification/data-model.md?plain=1#L37
func (d *Data) WeightedValues(
	property string) (engines.AspectPropertyValue[[]core.WeightedValue[any]], error) {
	var none engines.AspectPropertyValue[[]core.WeightedValue[any]]
	value, err := d.Get(property)
	if err != nil {
		return none, err
	}
	if held, ok := value.(engines.PropertyValueAccessor); ok {
		if !held.HasValue() {
			return engines.NoValue[[]core.WeightedValue[any]](held.NoValueMessage()), nil
		}
		value = held.AsInterface()
	}
	if list, ok := d.lists[strings.ToLower(property)]; ok && value == any(list.text) {
		value = slices.Clone(list.items)
	}
	values, ok := value.([]core.WeightedValue[string])
	if !ok {
		return engines.NewAspectPropertyValue([]core.WeightedValue[any]{
			core.NewWeightedValue(value, core.MaxRawWeighting)}), nil
	}
	weighted := make([]core.WeightedValue[any], len(values))
	for i, v := range values {
		weighted[i] = core.NewWeightedValue[any](v.Value(), v.RawWeighting())
	}
	return engines.NewAspectPropertyValue(weighted), nil
}

// New creates the engine. A nil logger leaves the base engine's default.
func New(logger *slog.Logger) *Engine {
	return &Engine{
		BaseCloudAspectEngine: aspectengine.NewBaseCloudAspectEngine(DataKey, logger),
	}
}

// Factory builds the engine from configuration for core.BuilderRegistry, so
// a Pipeline holding it can be built from a configuration file. The engine
// has no options, so it takes no build parameters.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/features/pipeline-configuration.md?plain=1#L8-L10
func Factory(_ map[string]any, logger *slog.Logger) (core.FlowElement, error) {
	return New(logger), nil
}

// PackageName gives the path of the Go module this Flow Element is from.
func (e *Engine) PackageName() string { return core.ModulePath(e) }

// PackageVersion gives the version in use of the Go module this Flow Element
// is from.
func (e *Engine) PackageVersion() string { return core.ModuleVersion(e) }

// Process reads the IP Intelligence section of the cloud response into Data.
// Where the cloud request failed, the failure is already the Cloud Request
// Engine's error, so Process adds no Data and returns nil.
// See https://github.com/51Degrees/specifications/blob/d79bbe3b2aef86273570742f6b660f29bfe72816/pipeline-specification/pipeline-elements/cloud-aspect-engine.md?plain=1#L79-L85
func (e *Engine) Process(fd core.FlowData) error {
	aspect, err := aspectengine.ParseAspect(fd, DataKey)
	if err != nil {
		if e.CloudRequestFailed(fd) {
			return nil
		}
		return err
	}
	data := &Data{BaseAspectData: engines.NewBaseAspectData(),
		lists: map[string]plainList{}}
	properties, err := cloudProperties(fd)
	if err != nil || len(properties) == 0 {
		setInferredValues(data, aspect)
	}
	for _, p := range properties {
		name := strings.ToLower(p.Name)
		if strings.Contains(strings.ToLower(p.Type), "weighted") {
			data.Set(name, weightedValue(aspect, name))
		} else {
			data.setText(aspect, name)
		}
	}
	fd.GetOrAdd(DataKey, func(core.FlowData) core.ElementData { return data })
	return nil
}

// nullReasonSuffix ends the name of the member that gives the reason a
// Property has no value.
const nullReasonSuffix = "nullreason"

// setInferredValues sets every Property in the section with no Property
// metadata to go by, taking a list of values that each have a weighting as
// weighted and anything else as text. A reason member is read with the
// Property it explains, not set as a Property of its own.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/pipeline-elements/cloud-aspect-engine.md#start-up-activity
func setInferredValues(data *Data, aspect map[string]json.RawMessage) {
	for name, raw := range aspect {
		if explained, ok := strings.CutSuffix(name, nullReasonSuffix); ok {
			if _, ok := aspect[explained]; ok {
				continue
			}
		}
		if isWeighted(raw) {
			data.Set(strings.ToLower(name), weightedValue(aspect, name))
		} else {
			data.setText(aspect, name)
		}
	}
}

// isWeighted reports whether raw is a list of values that each have a
// weighting, the form the cloud gives a weighted Property in.
func isWeighted(raw json.RawMessage) bool {
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil || len(items) == 0 {
		return false
	}
	for _, item := range items {
		if !hasMember(item, "rawweighting") {
			return false
		}
	}
	return true
}

// hasMember reports whether object has a member named name, ignoring case,
// as encoding/json matches the weighting when it reads a weighted value.
func hasMember(object map[string]json.RawMessage, name string) bool {
	for member := range object {
		if strings.EqualFold(member, name) {
			return true
		}
	}
	return false
}

// cloudProperties gives the IP Intelligence Properties the Resource Key
// includes, from the Cloud Request Engine before this engine.
func cloudProperties(fd core.FlowData) ([]requestengine.PropertyMeta, error) {
	cre, ok := fd.Pipeline().GetElement(requestengine.DataKey).(*requestengine.CloudRequestEngine)
	if !ok {
		return nil, core.NewConfigurationError("no CloudRequestEngine found in the pipeline", nil)
	}
	products, err := cre.PublicProperties()
	if err != nil {
		return nil, err
	}
	return products[DataKey].Properties, nil
}

// setText sets a Property that is not weighted to its text, and keeps the
// values of one the cloud gives as a list for WeightedValues.
func (d *Data) setText(aspect map[string]json.RawMessage, name string) {
	value := textValue(aspect, name)
	d.Set(strings.ToLower(name), value)
	var items []json.RawMessage
	if json.Unmarshal(aspect[name], &items) != nil || items == nil {
		return
	}
	list := plainList{items: make([]string, len(items))}
	list.text, _ = value.Value()
	for i, item := range items {
		list.items[i] = jsonText(item)
	}
	d.lists[strings.ToLower(name)] = list
}

// textValue gives a Property that is not weighted as text, being a JSON
// string as it is and any other JSON value as the response writes it.
func textValue(aspect map[string]json.RawMessage, name string) engines.AspectPropertyValue[string] {
	raw := aspectengine.PropertyValue[json.RawMessage](aspect, name)
	value, err := raw.Value()
	if err != nil {
		return engines.NoValue[string](raw.NoValueMessage())
	}
	return engines.NewAspectPropertyValue(jsonText(value))
}

// weightedValue gives a weighted Property as its values, each with the raw
// weighting the response gives it.
func weightedValue(aspect map[string]json.RawMessage, name string) engines.AspectPropertyValue[[]core.WeightedValue[string]] {
	raw := aspectengine.PropertyValue[[]core.WeightedValue[json.RawMessage]](aspect, name)
	items, err := raw.Value()
	if err != nil {
		return engines.NoValue[[]core.WeightedValue[string]](raw.NoValueMessage())
	}
	values := make([]core.WeightedValue[string], 0, len(items))
	for _, item := range items {
		values = append(values, core.NewWeightedValue(jsonText(item.Value()), item.RawWeighting()))
	}
	return engines.NewAspectPropertyValue(values)
}

// jsonText gives a JSON string as it is, a WKT value written as an object with
// one member, value, as the WKT text it holds, and any other JSON value as it
// is written.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/features/value-types.md#wkt
func jsonText(raw json.RawMessage) string {
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text
	}
	var wkt map[string]json.RawMessage
	if err := json.Unmarshal(raw, &wkt); err == nil && len(wkt) == 1 {
		if value, ok := wkt["value"]; ok && json.Unmarshal(value, &text) == nil {
			return text
		}
	}
	return string(raw)
}
