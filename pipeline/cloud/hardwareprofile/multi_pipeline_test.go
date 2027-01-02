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
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// One engine in two Pipelines gives each profile the sub-properties that the
// Cloud Request Engine of the profile's own Pipeline lists.
// See https://github.com/51Degrees/specifications/blob/ab2583952/pipeline-specification/advanced-features/multi-pipeline-elements.md?plain=1#L16-L19
func TestOneEngineInTwoPipelines(t *testing.T) {
	response := `{"hardware":{"profiles":[{"hardwaremodel":"5217","releaseyear":2016}]}}`
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/accessibleproperties":
			io.WriteString(w, `{"Products":{"hardware":{"DataTier":"CloudV5Bespoke","Properties":[`+
				`{"Name":"Profiles","Type":"Array","Category":"Device","ItemProperties":[`+
				`{"Name":"ReleaseYear","Type":"Int32","Category":"Device"}]}]}}}`)
		case "/evidencekeys":
			io.WriteString(w, `["query.tac"]`)
		default:
			io.WriteString(w, response)
		}
	}))
	t.Cleanup(cloud.Close)
	other, err := requestengine.NewBuilder().SetResourceKey("test-resource-key").
		SetEndpoint(cloud.URL + "/").Build()
	if err != nil {
		t.Fatal(err)
	}
	engine := New(nil)
	for _, run := range []struct {
		requests *requestengine.CloudRequestEngine
		name     string
		want     string
	}{
		{newRequestEngine(t, response), "hardwaremodel", "5217"},
		{other, "releaseyear", "2016"},
	} {
		p, err := core.NewPipelineBuilder().AddFlowElement(run.requests).
			AddFlowElement(engine).Build()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { p.Close() })
		fd := p.CreateFlowData()
		fd.AddEvidence("query.tac", "35925406")
		if err := fd.Process(); err != nil {
			t.Fatal(err)
		}
		data, err := core.Get[*Data](fd)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := text(t, profiles(t, data)[0], run.name).Value(); err != nil || got != run.want {
			t.Errorf("%s is %q, %v, want %s", run.name, got, err, run.want)
		}
	}
}
