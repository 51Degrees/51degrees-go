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

// Package derivedproperty implements the Derived Property Element, which
// produces new Property values from Property values other Flow Elements have
// already produced, following rules written in a script, and writes them into
// the Element Data under the key derived. Every Derived Property Element in a
// Pipeline writes the same Element Data, so two of them MUST NOT be members of
// the same parallel group.
//
// See https://github.com/51Degrees/specifications/blob/6570727d2af6967390d3c4fbec77b9cf0540d3f3/pipeline-specification/pipeline-elements/derived-property-element.md
package derivedproperty

import (
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core/typedmap"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// DataKey is the Element Data key every Derived Property Element in a
// Pipeline writes under.
const DataKey = "derived"

// SealedHumanConfidence is the HumanConfidence of a request whose sealed
// Human Confidence result was not redeemed. Human Confidence can't be worked
// out from a sealed result that didn't redeem, so it is never High or Low.
// See https://github.com/51Degrees/specifications/blob/81c1e4df5c7eb923d88ec3b1926d562b0a754ad3/pipeline-specification/features/human-confidence.md#where-the-sealed-result-is-not-redeemed
const SealedHumanConfidence = "Medium"

// The messages HumanConfidenceSource gives where a sealed Human Confidence
// result was not redeemed, one for each case. HumanConfidenceSource then has
// no value and HumanConfidence is SealedHumanConfidence. Where the cloud
// service's answer holds humanconfidencesource as null, its null reason is
// the message in place of these. Where more than one case applies, the
// message is for the first of them in this list.
// See https://github.com/51Degrees/specifications/blob/47d65cb/pipeline-specification/features/human-confidence.md#where-the-sealed-result-is-not-redeemed
const (
	NotRedeemedNothingRedeems = "No value: nothing in the Pipeline redeems the sealed result. " +
		"Add a Cloud Request Engine with a License Key valid for Human Confidence, " +
		"as the package documentation shows."
	NotRedeemedNoLicenseKey = "No value: the Cloud Request Engine has no License Key. " +
		"Give it a License Key valid for Human Confidence."
	NotRedeemedNoTransaction = "No value: no transaction is kept for this page. " +
		"Send the sealed result once, with its page id, to the server that served the page."
	NotRedeemedNoRequest = "No value: the Cloud Request Engine made no request, " +
		"because it is in a recovery period. Try again later."
	NotRedeemedRequestFailed = "No value: the request to the remote server failed or timed out. " +
		"Check the connection to the remote server and try again."
	NotRedeemedNotCovered = "No value: the License Key does not cover HumanConfidence. " +
		"Use a License Key valid for Human Confidence."
	NotRedeemedNoLevel = "No value: the remote server returned no HumanConfidence. " +
		"Check that the cloud endpoint supports Human Confidence."
	NotRedeemedNotALevel = "No value: the remote server returned a HumanConfidence " +
		"this package does not know. Update the package."
	NotRedeemedNoSource = "No value: the remote server returned a HumanConfidenceSource " +
		"this package does not know. Update the package."
)

// humanConfidenceSource is the name of the Property that says how
// HumanConfidence was worked out.
const humanConfidenceSource = "HumanConfidenceSource"

// Data is the Element Data of the Derived Property Elements, holding one
// engines.AspectPropertyValue per script, keyed by the script's output
// Property name. Every Derived Property Element in a Pipeline writes this one
// instance, one after another, so two Derived Property Elements MUST NOT be
// members of the same parallel group, and it takes no lock.
// See https://github.com/51Degrees/specifications/blob/d79bbe3b2aef86273570742f6b660f29bfe72816/pipeline-specification/pipeline-elements/derived-property-element.md#key-considerations
type Data struct {
	core.WriteGuard
	values typedmap.Map
}

func newData() *Data { return &Data{values: typedmap.NewMap()} }

// NewData returns empty Element Data of the Derived Property Elements, for
// another Flow Element that writes Properties under DataKey, as the Human
// Confidence Engine does, to add when no Derived Property Element has.
func NewData() *Data { return newData() }

// Get returns a derived Property value by name.
func (d *Data) Get(name string) (any, error) {
	v, ok := d.values.GetString(name)
	if !ok {
		return nil, core.NewDataError("derived property '" + name + "' is not present")
	}
	return v, nil
}

// Set stores a derived Property value. It panics with
// core.ErrElementDataFinished once the elements that write the instance have
// finished processing.
func (d *Data) Set(name string, value any) {
	d.CheckWrite(name)
	d.values.AddString(name, value)
}

// AsMap returns every derived Property value.
func (d *Data) AsMap() map[string]any { return d.values.AsMap() }

// GetAs returns a derived Property value as T, which is
// engines.AspectPropertyValue of the script's value type: string, bool, int
// or float64 for double.
func GetAs[T any](d *Data, name string) (T, error) {
	var zero T
	raw, err := d.Get(name)
	if err != nil {
		return zero, err
	}
	v, ok := raw.(T)
	if !ok {
		return zero, core.NewDataError("derived property '" + name + "' is not of the requested type")
	}
	return v, nil
}

// Element is a Derived Property Element. Everything it holds is fixed when it
// is built, so concurrent requests need nothing further.
type Element struct {
	*core.BaseElement
	// scripts holds the scripts in the order they were added, which is the
	// order of the metadata.
	scripts []*compiledScript
	// run holds the same scripts in the order they are evaluated, each
	// after the scripts whose derived properties it reads.
	run      []*compiledScript
	reads    []sourceRead
	keys     []string
	metadata []ScriptMetaData
	// writesHumanConfidence is whether a script produces HumanConfidence as
	// text, which a request with a sealed result replaces.
	writesHumanConfidence bool
}

// compiledScript is a script with each of its source properties resolved to
// one of the element's reads.
type compiledScript struct {
	model *scriptModel
	reads []int
	// logged records, without a lock, that the error for a request with no
	// Element Data under a key the script reads has been logged.
	logged atomic.Bool
}

// sourceRead is one source property, read once per request as one type.
type sourceRead struct {
	property sourceProperty
	// key is the index of the Element Data key in Element.keys, or -1 for a
	// derived property, which is read when the script that names it runs.
	key int
}

// Scripts returns the metadata of every script the element holds.
func (e *Element) Scripts() []ScriptMetaData {
	out := make([]ScriptMetaData, len(e.metadata))
	copy(out, e.metadata)
	return out
}

// Process evaluates every script and writes one value, or one value with no
// value carrying a message, per script. On a request that carries a sealed
// Human Confidence result, which this element can't redeem, an element that
// writes HumanConfidence gives SealedHumanConfidence, with
// HumanConfidenceSource no value and a message that says why, in place of the
// value its script works out. The Human Confidence Engine, where the Pipeline
// has one, replaces both with what the redemption gave.
// See https://github.com/51Degrees/specifications/blob/81c1e4df5c7eb923d88ec3b1926d562b0a754ad3/pipeline-specification/features/human-confidence.md#where-the-sealed-result-is-not-redeemed
func (e *Element) Process(fd core.FlowData) error {
	stored := fd.GetOrAdd(DataKey, func(core.FlowData) core.ElementData { return newData() })
	out, ok := stored.(*Data)
	if !ok {
		return fmt.Errorf("the element data under '%s' is %T, not the Derived Property Element's", DataKey, stored)
	}
	sources := make([]core.ElementData, len(e.keys))
	found := make([]bool, len(e.keys))
	for i, key := range e.keys {
		data, err := fd.Get(key)
		sources[i], found[i] = data, err == nil
	}
	slots := make([]slot, len(e.reads))
	for i, r := range e.reads {
		if r.key >= 0 {
			slots[i] = readSource(sources[r.key], found[r.key], r.property)
		}
	}
	for _, s := range e.run {
		e.processScript(s, slots, found, out)
	}
	if e.writesHumanConfidence && requestengine.CarriesSealedResult(fd) {
		// This element redeems nothing, so the message is that nothing in the
		// Pipeline redeems the sealed result, whether or not it has a Cloud
		// Request Engine. That case comes first, so it holds with or without
		// a License Key.
		out.Set(string(HumanConfidence), engines.NewAspectPropertyValue(SealedHumanConfidence))
		out.Set(humanConfidenceSource, engines.NoValue[string](NotRedeemedNothingRedeems))
	}
	return nil
}

func (e *Element) processScript(s *compiledScript, slots []slot, found []bool, out *Data) {
	scriptSlots := make([]slot, len(s.reads))
	var missing []sourceProperty
	var reasons []string
	var noData *sourceRead
	for i, index := range s.reads {
		r := &e.reads[index]
		if r.key < 0 {
			scriptSlots[i] = readSource(out, true, r.property)
		} else {
			scriptSlots[i] = slots[index]
			if !found[r.key] && noData == nil {
				noData = r
			}
		}
		if !scriptSlots[i].available {
			missing = append(missing, s.model.properties[i])
			reasons = append(reasons, scriptSlots[i].reason)
		}
	}
	output := s.model.output
	if len(missing) > 0 {
		if noData != nil && s.logged.CompareAndSwap(false, true) {
			key := noData.property.elementKey()
			e.Logger().Error(fmt.Sprintf("Derived property script '%s' reads '%s', and a request carried no "+
				"element data under '%s'. Add this element to the pipeline after the element that supplies "+
				"'%s'. This error is reported once for this script.", s.model.name, noData.property.name, key, key))
		}
		out.Set(output.name, noValue(output.valueType, missingMessage(output.name, missing, reasons)))
		return
	}
	out.Set(output.name, valueOf(output.valueType, s.model.evaluate(scriptSlots)))
}

func valueOf(t valueType, l literal) any {
	switch t {
	case typeBool:
		return engines.NewAspectPropertyValue(l.b)
	case typeInt:
		return engines.NewAspectPropertyValue(int(l.num))
	case typeDouble:
		return engines.NewAspectPropertyValue(l.num)
	}
	return engines.NewAspectPropertyValue(l.str)
}

func noValue(t valueType, message string) any {
	switch t {
	case typeBool:
		return engines.NoValue[bool](message)
	case typeInt:
		return engines.NoValue[int](message)
	case typeDouble:
		return engines.NoValue[float64](message)
	}
	return engines.NoValue[string](message)
}

// goType is the Go type of a script's value, inside the
// engines.AspectPropertyValue the element writes.
func goType(t valueType) reflect.Type {
	switch t {
	case typeBool:
		return reflect.TypeOf(engines.AspectPropertyValue[bool]{})
	case typeInt:
		return reflect.TypeOf(engines.AspectPropertyValue[int]{})
	case typeDouble:
		return reflect.TypeOf(engines.AspectPropertyValue[float64]{})
	}
	return reflect.TypeOf(engines.AspectPropertyValue[string]{})
}

// childLister is a group of elements that run in parallel.
type childLister interface {
	Children() []core.FlowElement
}

// OnPipelineAdded checks that some element in the Pipeline supplies every
// source property a script names, and that no two Derived Property Elements
// produce the same Property. Where an element sits is not judged, because a
// Pipeline lists the members of a parallel group after the elements at the
// top level, so a position does not say what ran first.
// See https://github.com/51Degrees/specifications/blob/6570727d2af6967390d3c4fbec77b9cf0540d3f3/pipeline-specification/pipeline-elements/derived-property-element.md#the-pipeline-check
func (e *Element) OnPipelineAdded(p core.Pipeline) error {
	elements := flatten(p.FlowElements())
	var problems []string
	for _, s := range e.scripts {
		for _, sp := range s.model.properties {
			if problem := e.checkSupplied(elements, s.model.name, sp); problem != "" {
				problems = append(problems, problem)
			}
		}
	}
	// Each name counts the distinct Derived Property Elements producing it.
	producers := map[string]int{}
	counted := map[*Element]bool{}
	for _, element := range elements {
		other, ok := element.(*Element)
		if !ok || counted[other] {
			continue
		}
		counted[other] = true
		for _, s := range other.scripts {
			producers[strings.ToLower(s.model.output.name)]++
		}
	}
	for _, s := range e.scripts {
		if producers[strings.ToLower(s.model.output.name)] > 1 {
			problems = append(problems, fmt.Sprintf("two Derived Property Elements in the pipeline produce "+
				"the derived property '%s'", s.model.output.name))
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s", strings.Join(problems, ". "))
	}
	return e.BaseElement.OnPipelineAdded(p)
}

// checkSupplied returns why no element supplies a source property, or empty
// where one does. An element whose Properties are not known yet, such as a
// cloud engine that could not reach the service, is taken to supply the
// properties under its key, with a warning, so that a passing failure does not
// stop the Pipeline being built.
func (e *Element) checkSupplied(elements []core.FlowElement, script string, sp sourceProperty) string {
	key, name := sp.elementKey(), sp.propertyName()
	keyFound := false
	for _, element := range elements {
		if !strings.EqualFold(element.DataKey(), key) {
			continue
		}
		keyFound = true
		for _, metadata := range element.Properties() {
			if strings.EqualFold(metadata.Name, name) {
				return ""
			}
		}
		if loader, ok := element.(core.PropertiesLoader); ok && !loader.PropertiesLoaded() {
			e.Logger().Warn(fmt.Sprintf("Derived property script '%s' reads '%s', and the element under "+
				"'%s' has not loaded its properties yet, so whether it supplies '%s' cannot be checked.",
				script, sp.name, key, name))
			return ""
		}
	}
	if !keyFound {
		return fmt.Sprintf("derived property script '%s' reads '%s', and no element in the pipeline has "+
			"the element data key '%s'", script, sp.name, key)
	}
	return fmt.Sprintf("derived property script '%s' reads '%s', and no element under '%s' lists the "+
		"property '%s'", script, sp.name, key, name)
}

// flatten lists the elements of a Pipeline with the members of every parallel
// group.
func flatten(elements []core.FlowElement) []core.FlowElement {
	var out []core.FlowElement
	for _, element := range elements {
		out = append(out, element)
		if group, ok := element.(childLister); ok {
			out = append(out, flatten(group.Children())...)
		}
	}
	return out
}
