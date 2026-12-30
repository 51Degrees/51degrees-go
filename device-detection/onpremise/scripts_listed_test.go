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

package onpremise

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/jsonbuilder"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/sequence"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// Each Property the data file gives the JavaScript type is listed in the JSON
// as a script to run where it has a value. No other Property is listed, and
// its value stays an AspectPropertyValue[string].
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/pipeline-elements/json-builder.md
func TestTheJSONListsTheScriptsOfTheDataFile(t *testing.T) {
	engine, err := NewPipelineEngine(WithDataFile(liteDataFile(t)), WithAutoUpdate(false))
	if err != nil {
		t.Fatal(err)
	}
	pipeline, err := core.NewPipelineBuilder().
		AddFlowElement(sequence.New(nil)).
		AddFlowElement(engine).
		AddFlowElement(jsonbuilder.New(nil, nil)).
		Build()
	if err != nil {
		engine.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { pipeline.Close() })
	properties, err := engine.engine.Properties()
	if err != nil {
		t.Fatal(err)
	}
	fd := pipeline.CreateFlowData()
	fd.AddEvidence("header.user-agent", aspectIPhone)
	if err := fd.Process(); err != nil {
		t.Fatal(err)
	}
	data, err := core.Get[*DeviceData](fd)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, p := range properties {
		if !p.IsJavaScript || !p.Available {
			continue
		}
		value, err := data.Get(p.Name)
		if err != nil {
			t.Fatal(err)
		}
		script, ok := value.(engines.AspectPropertyValue[string])
		if !ok {
			t.Errorf("%s is held as %T, want AspectPropertyValue[string]", p.Name, value)
		}
		if script.HasValue() {
			want = append(want, "device."+strings.ToLower(p.Name))
		}
	}
	if len(want) == 0 {
		t.Fatal("no JavaScript Property has a value for this device")
	}
	built, err := core.Get[*jsonbuilder.Data](fd)
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		Scripts []string `json:"javascriptProperties"`
	}
	if err := json.Unmarshal([]byte(built.JSON()), &page); err != nil {
		t.Fatal(err)
	}
	slices.Sort(page.Scripts)
	slices.Sort(want)
	if !slices.Equal(page.Scripts, want) {
		t.Errorf("javascriptProperties is %v, want %v", page.Scripts, want)
	}
}
