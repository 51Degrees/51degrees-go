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

// Package browserderived is the Cloud Aspect Engine for the browserderived
// Element.
//
// HumanConfidence comes with browser tests. They are the Properties of
// browserderived that have the JavaScript type in their metadata. The cloud
// service can return any number of them, under any names, and this package
// names none.
//
// Like every Cloud Aspect Engine, the engine reads its Element from the
// Cloud Request Engine's response. Types come from the Cloud Request
// Engine's accessible Properties. A JavaScript Property is held as a
// core.JavaScript value. The JSON Builder lists those and the client script
// runs them.
//
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/human-confidence.md#when-a-pages-results-complete
package browserderived

import (
	"encoding/json"
	"log/slog"
	"strings"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/aspectengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// DataKey is the key for the engine's Element Data. The engine's section of
// the cloud response has the same name.
const DataKey = "browserderived"

// javaScriptType is the type name of a JavaScript Property in the
// accessible Properties.
const javaScriptType = "JavaScript"

// nullReasonSuffix is the ending of a member name that holds the reason a
// Property has no value.
const nullReasonSuffix = "nullreason"

// Engine is the browserderived Cloud Aspect Engine. It has to come after a
// Cloud Request Engine in the Pipeline.
type Engine struct {
	*aspectengine.BaseCloudAspectEngine
}

// Data is the Element Data the engine adds to the Flow Data. Property names
// are held in lower case. A Property with the JavaScript type in the
// accessible Properties is an engines.AspectPropertyValue[core.JavaScript].
// The Go type of any other Property follows its value:
//
//   - a list of text is []string
//   - true or false is bool
//   - a whole number is int64
//   - any other number is float64
//   - anything else is string (text as it is, other JSON as the response
//     writes it)
type Data struct {
	*engines.BaseAspectData
}

// New creates the engine. Pass a nil logger to keep the base engine's
// default.
func New(logger *slog.Logger) *Engine {
	return &Engine{
		BaseCloudAspectEngine: aspectengine.NewBaseCloudAspectEngine(DataKey, logger),
	}
}

// Factory builds the engine from configuration, for core.BuilderRegistry.
// There are no build parameters because the engine has no options.
func Factory(_ map[string]any, logger *slog.Logger) (core.FlowElement, error) {
	return New(logger), nil
}

// OnPipelineAdded refuses a Pipeline that has no Cloud Request Engine ahead
// of this engine. The engine needs that engine's response and accessible
// Properties.
func (e *Engine) OnPipelineAdded(p core.Pipeline) error {
	if !requestEngineBefore(p.FlowElements(), e) {
		return core.NewConfigurationError("the browserderived Cloud Engine "+
			"needs a Cloud Request Engine added to the Pipeline before it", nil)
	}
	return e.BaseCloudAspectEngine.OnPipelineAdded(p)
}

// requestEngineBefore reports whether elements run a Cloud Request Engine
// before e. The Cloud Request Engine has to come before e itself, or before
// the group run in parallel that holds e.
func requestEngineBefore(elements []core.FlowElement, e *Engine) bool {
	seen := false
	for _, el := range elements {
		if holds(el, e) {
			return seen
		}
		if _, ok := el.(*requestengine.CloudRequestEngine); ok {
			seen = true
		}
	}
	return false
}

// holds reports whether el is e, or a group that holds e.
func holds(el core.FlowElement, e *Engine) bool {
	if el == core.FlowElement(e) {
		return true
	}
	if group, ok := el.(interface{ Children() []core.FlowElement }); ok {
		for _, child := range group.Children() {
			if holds(child, e) {
				return true
			}
		}
	}
	return false
}

// PackageName gives the path of the Go module this Flow Element is from.
func (e *Engine) PackageName() string { return core.ModulePath(e) }

// PackageVersion gives the version in use of the Go module this Flow Element
// is from.
func (e *Engine) PackageVersion() string { return core.ModuleVersion(e) }

// Process reads the browserderived section of the cloud response into Data.
// If the accessible Properties give a Property the JavaScript type, with
// the name matched in any letter case, its text is held as core.JavaScript.
// All other Properties take the type of their value and are not run. That
// includes every Property while the accessible Properties are not known.
//
// The request may have failed, or the response may have no browserderived
// section (a request that doesn't name HumanConfidence gets none). In both
// cases the engine adds Data with no Property values and no error of its
// own.
func (e *Engine) Process(fd core.FlowData) error {
	data := &Data{BaseAspectData: engines.NewBaseAspectData()}
	add := func() {
		fd.GetOrAdd(DataKey, func(core.FlowData) core.ElementData { return data })
	}
	if e.CloudRequestFailed(fd) {
		add()
		return nil
	}
	aspect, err := aspectengine.ParseAspect(fd, DataKey)
	if err != nil {
		if !hasSection(fd) {
			add()
			return nil
		}
		return err
	}
	javaScript := javaScriptNames(fd)
	for name, raw := range aspect {
		if explained, ok := strings.CutSuffix(name, nullReasonSuffix); ok {
			if _, ok := aspect[explained]; ok {
				continue
			}
		}
		key := strings.ToLower(name)
		switch {
		case javaScript[key]:
			data.Set(key, scriptValue(aspect, name))
		case isList(raw):
			data.Set(key, aspectengine.PropertyValue[[]string](aspect, name))
		default:
			data.Set(key, typedValue(aspect, name, raw))
		}
	}
	add()
	return nil
}

// hasSection reports whether the cloud response holds a browserderived
// section. It also returns true when the response can't be read, so that
// the error is given.
func hasSection(fd core.FlowData) bool {
	raw, err := aspectengine.ResponseJSON(fd)
	if err != nil {
		return true
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &doc) != nil {
		return true
	}
	_, ok := doc[DataKey]
	return ok
}

// javaScriptNames gives the lower case names of the browserderived
// Properties that have the JavaScript type in the Cloud Request Engine's
// accessible Properties. The result is empty while those are not known.
func javaScriptNames(fd core.FlowData) map[string]bool {
	names := map[string]bool{}
	cre, ok := fd.Pipeline().GetElement(requestengine.DataKey).(*requestengine.CloudRequestEngine)
	if !ok {
		return names
	}
	products, ok := cre.KnownPublicProperties()
	if !ok {
		return names
	}
	for product, meta := range products {
		if !strings.EqualFold(product, DataKey) {
			continue
		}
		for _, p := range meta.Properties {
			if strings.EqualFold(p.Type, javaScriptType) {
				names[strings.ToLower(p.Name)] = true
			}
		}
	}
	return names
}

// scriptValue gives a JavaScript Property as core.JavaScript. If the
// response holds nothing for it, or something other than text, the result
// is no value with the reason.
func scriptValue(aspect map[string]json.RawMessage, name string) engines.AspectPropertyValue[core.JavaScript] {
	text := aspectengine.PropertyValue[string](aspect, name)
	value, err := text.Value()
	if err != nil {
		return engines.NoValue[core.JavaScript](text.NoValueMessage())
	}
	return engines.NewAspectPropertyValue(core.JavaScript(value))
}

// isList reports whether raw is a JSON list of strings. JSON null is not a
// list, even though encoding/json will read it into one.
func isList(raw json.RawMessage) bool {
	var items []string
	trimmed := strings.TrimSpace(string(raw))
	return strings.HasPrefix(trimmed, "[") && json.Unmarshal(raw, &items) == nil
}

// typedValue handles a Property that is neither JavaScript nor a list. The
// value decides the type: bool, int64 for a whole number, float64 for any
// other number. Anything else goes to textValue as text.
func typedValue(aspect map[string]json.RawMessage, name string, raw json.RawMessage) any {
	var value any
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if decoder.Decode(&value) == nil {
		switch v := value.(type) {
		case bool:
			return engines.NewAspectPropertyValue(v)
		case json.Number:
			if whole, err := v.Int64(); err == nil {
				return engines.NewAspectPropertyValue(whole)
			}
			if fraction, err := v.Float64(); err == nil {
				return engines.NewAspectPropertyValue(fraction)
			}
		}
	}
	return textValue(aspect, name)
}

// textValue gives a Property that is not a list as text. A JSON string is
// used as it is. Any other JSON value is kept as the response writes it.
func textValue(aspect map[string]json.RawMessage, name string) engines.AspectPropertyValue[string] {
	raw := aspectengine.PropertyValue[json.RawMessage](aspect, name)
	value, err := raw.Value()
	if err != nil {
		return engines.NoValue[string](raw.NoValueMessage())
	}
	var text string
	if err := json.Unmarshal(value, &text); err == nil {
		return engines.NewAspectPropertyValue(text)
	}
	return engines.NewAspectPropertyValue(string(value))
}
