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

package hardwareprofile

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/jsonbuilder"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/sequence"
)

// Each profile is written to the JSON as an object with the value of each of
// its Properties, and a Property with no value is null with its nullreason.
// See https://github.com/51Degrees/specifications/blob/ab2583952/pipeline-specification/pipeline-elements/json-builder.md?plain=1#L75-L79
func TestProfilesInTheJSON(t *testing.T) {
	p, err := core.NewPipelineBuilder().
		AddFlowElement(newRequestEngine(t, tacResponse)).
		AddFlowElement(New(nil)).
		AddFlowElement(sequence.New(nil)).
		AddFlowElement(jsonbuilder.New(nil, nil)).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	fd := p.CreateFlowData()
	fd.AddEvidence("query.tac", "35925406")
	if err := fd.Process(); err != nil {
		t.Fatal(err)
	}
	data, err := core.Get[*jsonbuilder.Data](fd)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Hardware struct {
			Profiles []map[string]any
		}
	}
	if err := json.Unmarshal([]byte(data.JSON()), &got); err != nil {
		t.Fatalf("the JSON cannot be read: %v", err)
	}
	profile := func(model string) map[string]any {
		return map[string]any{"hardwaremodel": model,
			"hardwarename": []any{model}, "hardwarevendor": "Coolpad"}
	}
	want := []map[string]any{profile("5217"), profile("5200"), profile("5310"),
		{"hardwaremodel": nil, "hardwaremodelnullreason": noModelReason,
			"hardwarename": []any{"Unknown"}, "hardwarevendor": "Coolpad"}}
	if !reflect.DeepEqual(got.Hardware.Profiles, want) {
		t.Errorf("the profiles are %v, want %v", got.Hardware.Profiles, want)
	}
}
