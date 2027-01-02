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

package jsonbuilder

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/sequence"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// deviceEngine is a fake engine producing a mix of value types for the JSON
// Builder to serialize.
type deviceEngine struct{ *core.BaseElement }

func newDeviceEngine() *deviceEngine {
	e := &deviceEngine{BaseElement: core.NewBaseElement("device", core.NewWhitelistFilter(), nil)}
	e.SetProperties([]core.PropertyMetadata{
		{Name: "ismobile", Element: e, Available: true},
		{Name: "zipcode", Element: e, Available: true},
		{Name: "javascript", Element: e, Available: true, DelayExecution: true},
	})
	return e
}

func (e *deviceEngine) Process(fd core.FlowData) error {
	d := fd.GetOrAdd("device", func(core.FlowData) core.ElementData { return core.NewBaseElementData() })
	d.Set("ismobile", true)
	d.Set("zipcode", engines.NoValue[string]("requires client-side evidence"))
	d.Set("javascript", core.JavaScript("navigator.geolocation"))
	return nil
}

// excludedEngine writes under an excluded data key.
type excludedEngine struct{ *core.BaseElement }

func newExcludedEngine() *excludedEngine {
	e := &excludedEngine{BaseElement: core.NewBaseElement("cloud-response", core.NewWhitelistFilter(), nil)}
	return e
}

func (e *excludedEngine) Process(fd core.FlowData) error {
	d := fd.GetOrAdd("cloud-response", func(core.FlowData) core.ElementData { return core.NewBaseElementData() })
	d.Set("secret", "should-not-appear")
	return nil
}

func buildJSON(t *testing.T, elements ...core.FlowElement) map[string]any {
	t.Helper()
	b := core.NewPipelineBuilder().AddFlowElement(sequence.New(nil))
	for _, e := range elements {
		b.AddFlowElement(e)
	}
	b.AddFlowElement(New(nil, nil))
	p, err := b.Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	t.Cleanup(func() { p.Close() })
	fd := p.CreateFlowData()
	if err := fd.Process(); err != nil {
		t.Fatalf("process: %v", err)
	}
	data, err := fd.Get(DataKey)
	if err != nil {
		t.Fatalf("get json: %v", err)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(data.(*Data).JSON()), &result); err != nil {
		t.Fatalf("invalid JSON produced: %v", err)
	}
	return result
}

func TestJSONBuilderBasic(t *testing.T) {
	result := buildJSON(t, newDeviceEngine())

	device, ok := result["device"].(map[string]any)
	if !ok {
		t.Fatalf("missing device object: %v", result)
	}
	if device["ismobile"] != true {
		t.Fatalf("ismobile = %v", device["ismobile"])
	}
	// Null value -> null plus nullreason.
	if device["zipcode"] != nil {
		t.Fatalf("zipcode should be null, got %v", device["zipcode"])
	}
	if device["zipcodenullreason"] != "requires client-side evidence" {
		t.Fatalf("zipcodenullreason = %v", device["zipcodenullreason"])
	}
	// Delay execution meta.
	if device["javascriptdelayexecution"] != true {
		t.Fatalf("expected javascriptdelayexecution true, got %v", device["javascriptdelayexecution"])
	}
	// JavaScript property listed.
	jsProps, ok := result["javascriptProperties"].([]any)
	if !ok {
		t.Fatalf("missing javascriptProperties: %v", result["javascriptProperties"])
	}
	found := false
	for _, p := range jsProps {
		if p == "device.javascript" {
			found = true
		}
	}
	if !found {
		t.Fatalf("device.javascript not listed: %v", jsProps)
	}
}

func TestJavaScriptPropertiesOmittedAtMaxSequence(t *testing.T) {
	// With query.sequence=9, the Sequence Element increments to 10, which is the
	// maximum, so javascriptProperties must be omitted to prevent infinite loops.
	b := core.NewPipelineBuilder().
		AddFlowElement(sequence.New(nil)).
		AddFlowElement(newDeviceEngine()).
		AddFlowElement(New(nil, nil))
	p, _ := b.Build()
	defer p.Close()
	fd := p.CreateFlowData()
	fd.AddEvidence("query.sequence", "9")
	_ = fd.Process()
	data, _ := fd.Get(DataKey)
	var result map[string]any
	if err := json.Unmarshal([]byte(data.(*Data).JSON()), &result); err != nil {
		t.Fatal(err)
	}
	if _, present := result["javascriptProperties"]; present {
		t.Fatal("javascriptProperties must be omitted at sequence >= 10")
	}
}

func TestJSONBuilderIncludesErrors(t *testing.T) {
	// A failing element's error should appear in the errors array (suppressed so
	// the JSON Builder still runs).
	b := core.NewPipelineBuilder().
		SetSuppressProcessExceptions(true).
		AddFlowElement(sequence.New(nil)).
		AddFlowElement(&erroringElement{core.NewBaseElement("boom", core.NewWhitelistFilter(), nil)}).
		AddFlowElement(New(nil, nil))
	p, _ := b.Build()
	defer p.Close()
	fd := p.CreateFlowData()
	_ = fd.Process()
	data, _ := fd.Get(DataKey)
	var result map[string]any
	_ = json.Unmarshal([]byte(data.(*Data).JSON()), &result)
	errs, ok := result["errors"].([]any)
	if !ok || len(errs) == 0 {
		t.Fatalf("expected errors array, got %v", result["errors"])
	}
}

type erroringElement struct{ *core.BaseElement }

func (e *erroringElement) Process(fd core.FlowData) error {
	return core.NewDataError("deliberate failure")
}

func TestJSONBuilderExclusion(t *testing.T) {
	result := buildJSON(t, newDeviceEngine(), newExcludedEngine())
	if _, present := result["cloud-response"]; present {
		t.Fatal("cloud-response element should be excluded from JSON")
	}
}

func TestJSONBuilderSetProperties(t *testing.T) {
	// Restrict to ismobile only; javascript must still be included.
	b := core.NewPipelineBuilder().
		AddFlowElement(sequence.New(nil)).
		AddFlowElement(newDeviceEngine()).
		AddFlowElement(New(nil, []string{"device.ismobile"}))
	p, _ := b.Build()
	defer p.Close()
	fd := p.CreateFlowData()
	_ = fd.Process()
	data, _ := fd.Get(DataKey)
	var result map[string]any
	_ = json.Unmarshal([]byte(data.(*Data).JSON()), &result)
	device := result["device"].(map[string]any)
	if _, ok := device["ismobile"]; !ok {
		t.Fatal("ismobile should be included")
	}
	if _, ok := device["zipcode"]; ok {
		t.Fatal("zipcode should be excluded by SetProperties")
	}
	if _, ok := device["javascript"]; !ok {
		t.Fatal("javascript must always be included")
	}
}

// nestedEngine produces a nested list of Element Data plus a raw nil property.
type nestedEngine struct{ *core.BaseElement }

func newNestedEngine() *nestedEngine {
	return &nestedEngine{BaseElement: core.NewBaseElement("hardware", core.NewWhitelistFilter(), nil)}
}

func (e *nestedEngine) Process(fd core.FlowData) error {
	d := fd.GetOrAdd("hardware", func(core.FlowData) core.ElementData { return core.NewBaseElementData() })
	profile := core.NewBaseElementData()
	profile.Set("model", "X1")
	d.Set("profiles", []core.ElementData{profile})
	d.Set("missing", nil) // raw nil, must be omitted
	return nil
}

// TestJSONBuilderNestedAndRawNull verifies nested Element Data lists are recursed
// and a raw nil property is omitted (no key, no nullreason).
func TestJSONBuilderNestedAndRawNull(t *testing.T) {
	result := buildJSON(t, newNestedEngine())
	hw, ok := result["hardware"].(map[string]any)
	if !ok {
		t.Fatalf("hardware object missing: %v", result)
	}
	if _, present := hw["missing"]; present {
		t.Fatalf("raw nil property should be omitted: %v", hw)
	}
	if _, present := hw["missingnullreason"]; present {
		t.Fatalf("raw nil property should not emit a nullreason: %v", hw)
	}
	profiles, ok := hw["profiles"].([]any)
	if !ok || len(profiles) != 1 {
		t.Fatalf("expected 1 nested profile, got %v", hw["profiles"])
	}
	if first, ok := profiles[0].(map[string]any); !ok || first["model"] != "X1" {
		t.Fatalf("nested profile not recursed: %v", profiles[0])
	}
}

// The JSON holds no entry for the JSON Builder Element itself, and two JSON
// Builders in one Pipeline write the values that one does.
// See https://github.com/51Degrees/specifications/blob/ab2583952/pipeline-specification/pipeline-elements/json-builder.md?plain=1#L80-L87
func TestJSONBuilderLeavesItselfOut(t *testing.T) {
	one := buildJSON(t, newDeviceEngine())
	two := buildJSON(t, newDeviceEngine(), New(nil, nil))
	if v, present := two[DataKey]; present {
		t.Errorf("the JSON has the entry %q as %v, want none", DataKey, v)
	}
	for _, key := range []string{"device", "javascriptProperties"} {
		if !reflect.DeepEqual(one[key], two[key]) {
			t.Errorf("two JSON Builders write %s as %v, want %v", key,
				two[key], one[key])
		}
	}
}
