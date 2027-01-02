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

package dd_cloud

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/jsonbuilder"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/sequence"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// A Property the accessible Properties give the JavaScript type is listed in
// the JSON as a script to run, and its value stays an
// AspectPropertyValue[string].
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/pipeline-elements/json-builder.md
func TestTheJSONListsTheScriptsOfTheCloudEngine(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/accessibleproperties", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"Products":{"device":{"DataTier":"CloudV4","Properties":[`+
			`{"Name":"IsMobile","Type":"Boolean","Category":"Device"},`+
			`{"Name":"JavascriptHardwareProfile","Type":"JavaScript","Category":"Javascript"}]}}}`)
	})
	mux.HandleFunc("/evidencekeys", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `["header.user-agent"]`)
	})
	mux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"device":{"ismobile":true,"javascripthardwareprofile":"var a = 1;"}}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	pipeline, err := core.NewPipelineBuilder().
		AddFlowElement(sequence.New(nil)).
		AddFlowElement(requestEngine(t, srv)).
		AddFlowElement(New(nil)).
		AddFlowElement(jsonbuilder.New(nil, nil)).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pipeline.Close() })
	fd := pipeline.CreateFlowData()
	fd.AddEvidence("header.user-agent", iPhone)
	if err := fd.Process(); err != nil {
		t.Fatal(err)
	}
	data, err := core.Get[*Data](fd)
	if err != nil {
		t.Fatal(err)
	}
	value, err := data.Get("javascripthardwareprofile")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := value.(engines.AspectPropertyValue[string]); !ok {
		t.Errorf("the script is held as %T, want AspectPropertyValue[string]", value)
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
	if want := []string{"device.javascripthardwareprofile"}; !reflect.DeepEqual(page.Scripts, want) {
		t.Errorf("javascriptProperties is %v, want %v", page.Scripts, want)
	}
}
