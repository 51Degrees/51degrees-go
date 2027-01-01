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
	"reflect"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// recordsEngine writes a Property whose value is a list of records, each
// with Property names in mixed case, beside values that are set but nil.
type recordsEngine struct{ *core.BaseElement }

func newRecordsEngine() *recordsEngine {
	return &recordsEngine{BaseElement: core.NewBaseElement("devices",
		core.NewWhitelistFilter(), nil)}
}

func (e *recordsEngine) Process(fd core.FlowData) error {
	d := fd.GetOrAdd("devices", func(core.FlowData) core.ElementData {
		return core.NewBaseElementData()
	})
	record := core.NewBaseElementData()
	record.Set("HardwareModel", engines.NewAspectPropertyValue("X1"))
	record.Set("HardwareVendor", engines.NoValue[string]("no vendor"))
	record.Set("SetButNil", engines.NewAspectPropertyValue[any](nil))
	record.Set("NilList", engines.NewAspectPropertyValue[[]string](nil))
	d.Set("Profiles", []core.ElementData{record})
	d.Set("SetButNil", engines.NewAspectPropertyValue[any](nil))
	d.Set("NilList", []string(nil))
	return nil
}

// A record's Property names are written in lower case, as the top-level keys
// are, and a value that is set but nil has no entry and no nullreason, at
// the top level and in a record, while a Property assigned no value is
// written as null with its nullreason. The .NET JSON Builder does the same.
// See https://github.com/51Degrees/specifications/blob/e89679e/pipeline-specification/pipeline-elements/json-builder.md#process
func TestJSONBuilderRecordsAndNilValues(t *testing.T) {
	result := buildJSON(t, newRecordsEngine())
	devices, ok := result["devices"].(map[string]any)
	if !ok {
		t.Fatalf("no devices entry in %v", result)
	}
	for _, key := range []string{"setbutnil", "setbutnilnullreason",
		"nillist", "nillistnullreason"} {
		if v, present := devices[key]; present {
			t.Errorf("devices has %q as %v, want no entry", key, v)
		}
	}
	profiles, ok := devices["profiles"].([]any)
	if !ok || len(profiles) != 1 {
		t.Fatalf("profiles is %v, want one record", devices["profiles"])
	}
	want := map[string]any{
		"hardwaremodel":            "X1",
		"hardwarevendor":           nil,
		"hardwarevendornullreason": "no vendor",
	}
	if !reflect.DeepEqual(profiles[0], want) {
		t.Errorf("the record is %v, want %v", profiles[0], want)
	}
}

// nilEvidenceEngine writes a delayed JavaScript Property and, beside it,
// Properties that list it as Evidence and whose values are set but nil.
type nilEvidenceEngine struct{ *core.BaseElement }

// nilEvidenceValues are the values that are set but nil, by Property name.
var nilEvidenceValues = map[string]any{
	"plainnil":   nil,
	"nillist":    []string(nil),
	"nilmap":     map[string]string(nil),
	"nilpointer": (*string)(nil),
	"setbutnil":  engines.NewAspectPropertyValue[any](nil),
}

func newNilEvidenceEngine() *nilEvidenceEngine {
	e := &nilEvidenceEngine{BaseElement: core.NewBaseElement("delayed",
		core.NewWhitelistFilter(), nil)}
	props := []core.PropertyMetadata{
		{Name: "javascript", Element: e, Available: true, DelayExecution: true},
		{Name: "nildelayed", Element: e, Available: true, DelayExecution: true},
	}
	for name := range nilEvidenceValues {
		props = append(props, core.PropertyMetadata{Name: name, Element: e,
			Available: true, EvidenceProperties: []string{"javascript"}})
	}
	e.SetProperties(props)
	return e
}

func (e *nilEvidenceEngine) Process(fd core.FlowData) error {
	d := fd.GetOrAdd("delayed", func(core.FlowData) core.ElementData {
		return core.NewBaseElementData()
	})
	d.Set("javascript", core.JavaScript("navigator.geolocation"))
	d.Set("nildelayed", nil)
	for name, value := range nilEvidenceValues {
		d.Set(name, value)
	}
	return nil
}

// A Property whose value is set but nil has no entry and no nullreason, but
// still lists the delayed Properties that are its Evidence, so the page can
// run them. It gets no delayexecution. The .NET and Java JSON Builders do the
// same.
// See https://github.com/51Degrees/specifications/blob/e89679e/pipeline-specification/pipeline-elements/json-builder.md#process
func TestJSONBuilderNilValueKeepsEvidenceProperties(t *testing.T) {
	result := buildJSON(t, newNilEvidenceEngine())
	delayed, ok := result["delayed"].(map[string]any)
	if !ok {
		t.Fatalf("no delayed entry in %v", result)
	}
	for name := range nilEvidenceValues {
		for _, key := range []string{name, name + "nullreason",
			name + "delayexecution"} {
			if v, present := delayed[key]; present {
				t.Errorf("delayed has %q as %v, want no entry", key, v)
			}
		}
		got := delayed[name+"evidenceproperties"]
		if !reflect.DeepEqual(got, []any{"delayed.javascript"}) {
			t.Errorf("%sevidenceproperties is %v, want [delayed.javascript]",
				name, got)
		}
	}
	for _, key := range []string{"nildelayed", "nildelayeddelayexecution",
		"nildelayednullreason"} {
		if v, present := delayed[key]; present {
			t.Errorf("delayed has %q as %v, want no entry", key, v)
		}
	}
	if delayed["javascriptdelayexecution"] != true {
		t.Errorf("javascriptdelayexecution is %v, want true",
			delayed["javascriptdelayexecution"])
	}
}

// typedRecord is Element Data of a type of its own, as the profiles of the
// hardware profile lookup are.
type typedRecord struct{ *core.BaseElementData }

// ownJSONRecord is Element Data that writes its own JSON.
type ownJSONRecord struct{ *core.BaseElementData }

func (ownJSONRecord) MarshalJSON() ([]byte, error) {
	return []byte(`"its own JSON"`), nil
}

// pointerJSONRecord is Element Data whose pointer writes its own JSON.
type pointerJSONRecord struct{ *core.BaseElementData }

func (*pointerJSONRecord) MarshalJSON() ([]byte, error) {
	return []byte(`"its pointer's JSON"`), nil
}

// valueEngine writes one Property, records, with the value it holds.
type valueEngine struct {
	*core.BaseElement
	value any
}

func newValueEngine(value any) *valueEngine {
	return &valueEngine{BaseElement: core.NewBaseElement("devices",
		core.NewWhitelistFilter(), nil), value: value}
}

func (e *valueEngine) Process(fd core.FlowData) error {
	fd.GetOrAdd("devices", func(core.FlowData) core.ElementData {
		return core.NewBaseElementData()
	}).Set("records", e.value)
	return nil
}

// A list whose items are Element Data of any type is written as a list of
// objects with the values of each item. An item that is nil is null, and an
// item that writes its own JSON keeps that form.
// See https://github.com/51Degrees/specifications/blob/ab2583952/pipeline-specification/pipeline-elements/json-builder.md?plain=1#L75-L79
func TestJSONBuilderListsOfElementData(t *testing.T) {
	record := func() *core.BaseElementData {
		d := core.NewBaseElementData()
		d.Set("Model", engines.NewAspectPropertyValue("X1"))
		return d
	}
	object := map[string]any{"model": "X1"}
	for _, test := range []struct {
		name  string
		value any
		want  []any
	}{
		{"pointers", []*typedRecord{{record()}, nil}, []any{object, nil}},
		{"structs", []typedRecord{{record()}}, []any{object}},
		{"Element Data", []core.ElementData{record(), nil}, []any{object, nil}},
		{"an Aspect Property Value", engines.NewAspectPropertyValue(
			[]*typedRecord{{record()}}), []any{object}},
		{"no items", []*typedRecord{}, []any{}},
		{"items with their own JSON", []ownJSONRecord{{record()}},
			[]any{"its own JSON"}},
		{"items whose pointer has its own JSON", []pointerJSONRecord{{record()}},
			[]any{"its pointer's JSON"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			devices, _ := buildJSON(t, newValueEngine(test.value))["devices"].(map[string]any)
			if got := devices["records"]; !reflect.DeepEqual(got, test.want) {
				t.Errorf("records is %v, want %v", got, test.want)
			}
		})
	}
}

// itemMetadataEngine writes a list of records whose Properties are described
// by the ItemProperties of the list's own metadata.
type itemMetadataEngine struct{ *core.BaseElement }

func newItemMetadataEngine() *itemMetadataEngine {
	e := &itemMetadataEngine{BaseElement: core.NewBaseElement("Hardware",
		core.NewWhitelistFilter(), nil)}
	e.SetProperties([]core.PropertyMetadata{
		{Name: "Script", Element: e, Available: true, DelayExecution: true},
		{Name: "Profiles", Element: e, Available: true,
			ItemProperties: []core.PropertyMetadata{
				{Name: "ItemScript", Element: e, Available: true,
					DelayExecution: true},
				{Name: "Delayed", Element: e, Available: true,
					DelayExecution: true},
				{Name: "Model", Element: e, Available: true,
					EvidenceProperties: []string{"Script", "Plain"}},
				{Name: "Vendor", Element: e, Available: true,
					EvidenceProperties: []string{"hardware.profiles.itemscript"}},
				{Name: "Plain", Element: e, Available: true},
			}},
	})
	return e
}

func (e *itemMetadataEngine) Process(fd core.FlowData) error {
	d := fd.GetOrAdd("Hardware", func(core.FlowData) core.ElementData {
		return core.NewBaseElementData()
	})
	record := core.NewBaseElementData()
	record.Set("ItemScript", core.JavaScript("item()"))
	record.Set("Delayed", engines.NoValue[string]("not gathered yet"))
	record.Set("Model", engines.NoValue[string]("no model"))
	record.Set("Vendor", nil)
	record.Set("Plain", "x")
	d.Set("Script", core.JavaScript("script()"))
	d.Set("Profiles", []core.ElementData{record})
	return nil
}

// A Property of a record has delayexecution and evidenceproperties from its
// own metadata, which is in the ItemProperties of the list, by the same rules
// as a top-level Property.
// See https://github.com/51Degrees/specifications/blob/ab2583952/pipeline-specification/pipeline-elements/json-builder.md?plain=1#L68-L79
func TestJSONBuilderRecordMetaProperties(t *testing.T) {
	hardware, _ := buildJSON(t, newItemMetadataEngine())["hardware"].(map[string]any)
	want := []any{map[string]any{
		"itemscript":               "item()",
		"itemscriptdelayexecution": true,
		"delayed":                  nil,
		"delayednullreason":        "not gathered yet",
		"model":                    nil,
		"modelnullreason":          "no model",
		"modelevidenceproperties":  []any{"hardware.script"},
		"vendorevidenceproperties": []any{"hardware.profiles.itemscript"},
		"plain":                    "x",
	}}
	if got := hardware["profiles"]; !reflect.DeepEqual(got, want) {
		t.Errorf("profiles is %v, want %v", got, want)
	}
}
