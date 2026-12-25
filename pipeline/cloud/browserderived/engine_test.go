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

package browserderived

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/jsonbuilder"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/sequence"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// Made-up names, which an engine built around one known name cannot pass.
// The first two are browser tests and have the JavaScript type in the
// accessible Properties. The third is text.
const (
	first  = "Q7Hx2bJavaScript"
	second = "K2Mz9P"
	label  = "W4tLabel"
)

// typed is the browserderived product of the accessible Properties. The two
// browser tests have the type JavaScript and the label has String.
const typed = `{"Products":{"browserderived":{"Properties":[` +
	`{"Name":"Q7Hx2bJavaScript","Type":"JavaScript"},` +
	`{"Name":"K2Mz9P","Type":"JavaScript"},` +
	`{"Name":"W4tLabel","Type":"String"}]}}}`

// response is the json answer. It holds the three Properties, plus a fourth
// that has no value and a reason.
const response = `{"browserderived":{` +
	`"q7hx2bjavascript":"window.q7=1;",` +
	`"k2mz9p":"window.k2=1;",` +
	`"w4tlabel":"plain text",` +
	`"x5flag":false,"x5count":3,"x5ratio":0.5,` +
	`"r8vnjavascript":null,"r8vnjavascriptnullreason":"Not in this Resource Key."}}`

// cloud stands in for the cloud service. It answers the accessible
// Properties with products and the json call with answer.
func cloud(t *testing.T, products, answer string) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/accessibleproperties", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, products)
	})
	mux.HandleFunc("/evidencekeys", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `["header.user-agent"]`)
	})
	mux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, answer)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// process sends a request through a Sequence Element, a Cloud Request
// Engine, the engine and a JSON Builder, using a stand-in cloud.
func process(t *testing.T, products, answer string) core.FlowData {
	t.Helper()
	srv := cloud(t, products, answer)
	cre, err := requestengine.NewBuilder().
		SetResourceKey("test-resource-key").
		SetEndpoint(srv.URL + "/").
		SetHTTPClient(srv.Client()).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	p, err := core.NewPipelineBuilder().
		AddFlowElement(sequence.New(nil)).
		AddFlowElement(cre).
		AddFlowElement(New(nil)).
		AddFlowElement(jsonbuilder.New(nil, nil)).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	fd := p.CreateFlowData()
	fd.AddEvidence("header.user-agent", "Mozilla/5.0")
	if err := fd.Process(); err != nil {
		t.Fatal(err)
	}
	return fd
}

// value gives the Property name from the engine's data, as the data holds
// it.
func value(t *testing.T, fd core.FlowData, name string) any {
	t.Helper()
	data, err := core.Get[*Data](fd)
	if err != nil {
		t.Fatal(err)
	}
	v, err := data.Get(strings.ToLower(name))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return v
}

// javaScriptProperties gives the JSON Builder's javascriptProperties list.
func javaScriptProperties(t *testing.T, fd core.FlowData) []string {
	t.Helper()
	data, err := fd.Get(jsonbuilder.DataKey)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := data.Get(jsonbuilder.JSONProperty)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		JavaScriptProperties []string `json:"javascriptProperties"`
	}
	if err := json.Unmarshal([]byte(raw.(string)), &doc); err != nil {
		t.Fatal(err)
	}
	return doc.JavaScriptProperties
}

// A Property with the JavaScript type in the accessible Properties holds
// its text as core.JavaScript. The JSON Builder lists the two browser tests
// and nothing else.
func TestEachJavaScriptPropertyIsListed(t *testing.T) {
	fd := process(t, typed, response)
	for name, script := range map[string]string{first: "window.q7=1;", second: "window.k2=1;"} {
		got, ok := value(t, fd, name).(engines.AspectPropertyValue[core.JavaScript])
		if !ok {
			t.Fatalf("%s is %T, not JavaScript", name, value(t, fd, name))
		}
		if v, err := got.Value(); err != nil || string(v) != script {
			t.Errorf("%s is %q, %v, want %q", name, v, err, script)
		}
	}
	if _, ok := value(t, fd, label).(engines.AspectPropertyValue[string]); !ok {
		t.Errorf("%s is %T, want text", label, value(t, fd, label))
	}
	listed := javaScriptProperties(t, fd)
	want := map[string]bool{
		"browserderived." + strings.ToLower(first):  true,
		"browserderived." + strings.ToLower(second): true,
	}
	if len(listed) != len(want) {
		t.Fatalf("javascriptProperties is %v, want the two browser tests", listed)
	}
	for _, path := range listed {
		if !want[path] {
			t.Errorf("javascriptProperties lists %s", path)
		}
	}
}

// Without the JavaScript type in the accessible Properties, a Property is
// text and is not run.
func TestAPropertyWithNoTypeIsText(t *testing.T) {
	fd := process(t, `{"Products":{"browserderived":{"Properties":[`+
		`{"Name":"Q7Hx2bJavaScript","Type":"JavaScript"}]}}}`, response)
	if _, ok := value(t, fd, second).(engines.AspectPropertyValue[string]); !ok {
		t.Errorf("%s is %T, want text", second, value(t, fd, second))
	}
	listed := javaScriptProperties(t, fd)
	if len(listed) != 1 || listed[0] != "browserderived."+strings.ToLower(first) {
		t.Errorf("javascriptProperties is %v, want only %s", listed, first)
	}
}

// A null Property in the response gives the remote server's reason. The
// reason does not become a Property itself.
func TestANullPropertyGivesItsReason(t *testing.T) {
	fd := process(t, typed, response)
	data, err := core.Get[*Data](fd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := data.Get("r8vnjavascriptnullreason"); err == nil {
		t.Error("the reason is held as a Property")
	}
	v, err := data.Get("r8vnjavascript")
	if err != nil {
		t.Fatal(err)
	}
	got := v.(engines.AspectPropertyValue[string])
	if got.HasValue() || got.NoValueMessage() != "Not in this Resource Key." {
		t.Errorf("r8vnjavascript is %v, %q", got.HasValue(), got.NoValueMessage())
	}
}

// The engine refuses a Pipeline with no Cloud Request Engine ahead of it.
func TestTheEngineNeedsACloudRequestEngine(t *testing.T) {
	_, err := core.NewPipelineBuilder().AddFlowElement(New(nil)).Build()
	if err == nil || !strings.Contains(err.Error(), "needs a Cloud Request Engine") {
		t.Errorf("build gave %v", err)
	}
}

// After a failed request the engine's data has no Property values. Reading
// one gives the reason the request failed. The engine adds no error of its
// own.
func TestAFailedRequestGivesNoValues(t *testing.T) {
	srv := cloud(t, typed, response)
	cre, err := requestengine.NewBuilder().
		SetResourceKey("test-resource-key").
		SetEndpoint(srv.URL + "/").
		SetHTTPClient(srv.Client()).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	p, err := core.NewPipelineBuilder().
		AddFlowElement(cre).
		AddFlowElement(New(nil)).
		SetSuppressProcessExceptions(true).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	srv.Close()
	fd := p.CreateFlowData()
	fd.AddEvidence("header.user-agent", "Mozilla/5.0")
	_ = fd.Process()
	for _, fe := range fd.Errors() {
		if fe.Element != nil && fe.Element.DataKey() == DataKey {
			t.Errorf("the engine added an error of its own: %v", fe.Err)
		}
	}
	data, err := core.Get[*Data](fd)
	if err != nil {
		t.Fatalf("the engine added no data: %v", err)
	}
	_, err = data.Get(strings.ToLower(first))
	if err == nil {
		t.Fatalf("%s has a value after a failed request", first)
	}
	t.Logf("the read gives: %v", err)
}

// A response can lack a browserderived section, for example when the
// request doesn't name HumanConfidence. The data then has no Property
// values, and there is no error.
func TestAResponseWithNoSectionGivesNoValues(t *testing.T) {
	fd := process(t, typed, `{"device":{}}`)
	data, err := core.Get[*Data](fd)
	if err != nil {
		t.Fatalf("the engine added no data: %v", err)
	}
	if _, err := data.Get(strings.ToLower(first)); err == nil {
		t.Errorf("%s has a value", first)
	}
	for _, fe := range fd.Errors() {
		t.Errorf("an error was added: %v", fe.Err)
	}
}

// Until the Cloud Request Engine has the accessible Properties it answers
// no request, and no Property is JavaScript. The first request after that
// takes each type from them.
func TestOnceTheAccessiblePropertiesAreReadTheNextRequestTypesFromThem(t *testing.T) {
	var discoveries atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/accessibleproperties", func(w http.ResponseWriter, r *http.Request) {
		if discoveries.Add(1) <= 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		io.WriteString(w, typed)
	})
	mux.HandleFunc("/evidencekeys", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `["header.user-agent"]`)
	})
	mux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, response)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	cre, err := requestengine.NewBuilder().
		SetResourceKey("test-resource-key").
		SetEndpoint(srv.URL + "/").
		SetHTTPClient(srv.Client()).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	p, err := core.NewPipelineBuilder().
		AddFlowElement(cre).
		AddFlowElement(New(nil)).
		SetSuppressProcessExceptions(true).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	read := func() any {
		fd := p.CreateFlowData()
		fd.AddEvidence("header.user-agent", "Mozilla/5.0")
		_ = fd.Process()
		data, err := core.Get[*Data](fd)
		if err != nil {
			return nil
		}
		v, _ := data.Get(strings.ToLower(first))
		return v
	}
	if got := read(); got != nil {
		t.Errorf("%s is %T before the accessible Properties are read", first, got)
	}
	if _, ok := read().(engines.AspectPropertyValue[core.JavaScript]); !ok {
		t.Errorf("%s is not JavaScript once the accessible Properties are read", first)
	}
}

// A Property that is not JavaScript in the accessible Properties keeps the
// type of its value. false stays false and is not turned into text.
func TestAPropertyThatIsNotJavaScriptIsTypedFromItsValue(t *testing.T) {
	fd := process(t, typed, response)
	if v, ok := value(t, fd, "x5flag").(engines.AspectPropertyValue[bool]); !ok {
		t.Errorf("x5flag is %T, want bool", value(t, fd, "x5flag"))
	} else if got, _ := v.Value(); got {
		t.Error("x5flag is true, want false")
	}
	if v, ok := value(t, fd, "x5count").(engines.AspectPropertyValue[int64]); !ok {
		t.Errorf("x5count is %T, want int64", value(t, fd, "x5count"))
	} else if got, _ := v.Value(); got != 3 {
		t.Errorf("x5count is %d, want 3", got)
	}
	if v, ok := value(t, fd, "x5ratio").(engines.AspectPropertyValue[float64]); !ok {
		t.Errorf("x5ratio is %T, want float64", value(t, fd, "x5ratio"))
	} else if got, _ := v.Value(); got != 0.5 {
		t.Errorf("x5ratio is %v, want 0.5", got)
	}
}

// A JavaScript Property that is null in the response gives the remote
// server's reason and is left off the list to run.
func TestANullJavaScriptPropertyGivesItsReason(t *testing.T) {
	fd := process(t, typed, `{"browserderived":{"q7hx2bjavascript":null,`+
		`"q7hx2bjavascriptnullreason":"Not in this Resource Key."}}`)
	got, ok := value(t, fd, first).(engines.AspectPropertyValue[core.JavaScript])
	if !ok {
		t.Fatalf("%s is %T, not JavaScript", first, value(t, fd, first))
	}
	if got.HasValue() || got.NoValueMessage() != "Not in this Resource Key." {
		t.Errorf("%s is %v, %q", first, got.HasValue(), got.NoValueMessage())
	}
	if listed := javaScriptProperties(t, fd); len(listed) != 0 {
		t.Errorf("javascriptProperties is %v, want none", listed)
	}
}
