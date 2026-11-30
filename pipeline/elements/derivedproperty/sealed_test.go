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

package derivedproperty

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

const sealedValue = "sealed-result-0123456789"

// processSealed runs one request through a Pipeline of e and its sources,
// with the Evidence key and value where key is not empty, and gives the
// derived Element Data.
func processSealed(t *testing.T, e *Element, values map[string]map[string]any, key, value string) *Data {
	t.Helper()
	b := core.NewPipelineBuilder()
	for _, source := range sourcesFor(e, values) {
		b.AddFlowElement(source)
	}
	p, err := b.AddFlowElement(e).Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	fd := p.CreateFlowData()
	if key != "" {
		fd.AddEvidence(key, value)
	}
	if err := fd.Process(); err != nil {
		t.Fatal(err)
	}
	data, err := core.Get[*Data](fd)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// textOf gives a derived Property's text, failing where it has no value.
func textOf(t *testing.T, data *Data, name string) string {
	t.Helper()
	value, err := GetAs[engines.AspectPropertyValue[string]](data, name)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	got, err := value.Value()
	if err != nil {
		t.Fatalf("%s has no value: %v", name, err)
	}
	return got
}

// wantNothingRedeems fails the test unless HumanConfidence is Medium and
// HumanConfidenceSource has no value, with the message that nothing in the
// Pipeline redeems the sealed result.
func wantNothingRedeems(t *testing.T, data *Data, name string) {
	t.Helper()
	if got := textOf(t, data, "HumanConfidence"); got != "Medium" {
		t.Errorf("%s: HumanConfidence is %q, want Medium", name, got)
	}
	source, err := GetAs[engines.AspectPropertyValue[string]](data, "HumanConfidenceSource")
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if source.HasValue() || source.NoValueMessage() != NotRedeemedNothingRedeems {
		got, _ := source.Value()
		t.Errorf("%s: HumanConfidenceSource is %q with message %q, want no value and %q",
			name, got, source.NoValueMessage(), NotRedeemedNothingRedeems)
	}
}

// A request with a sealed result gives HumanConfidence Medium, never the High
// the script works out, and HumanConfidenceSource no value, with the message
// that nothing in the Pipeline redeems the sealed result. The element never
// gives a source word itself. The Evidence key's letter case does not matter.
func TestASealedResultGivesMediumAndNoSource(t *testing.T) {
	for _, key := range []string{"query.humanconfidence", "query.HumanConfidence"} {
		wantNothingRedeems(t, processSealed(t, humanConfidence(t), humanValues, key, sealedValue), key)
	}
}

// Beside a Cloud Request Engine, with or without a License Key, the element
// still redeems nothing, so the message is that nothing in the Pipeline
// redeems the sealed result.
func TestBesideACloudRequestEngineNothingRedeems(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"device":{}}`)
	}))
	t.Cleanup(server.Close)
	for name, license := range map[string]string{
		"with a License Key": "made-up-license", "with no License Key": "",
	} {
		cre, err := requestengine.NewBuilder().
			SetResourceKey("made-up-resource").SetLicenseKey(license).
			SetDataEndpoint(server.URL + "/json").SetHTTPClient(server.Client()).
			SetDiscoveryState(&requestengine.DiscoveryState{
				EvidenceKeys: []string{"header.user-agent", requestengine.HumanConfidenceEvidence},
				Products:     map[string]requestengine.ProductMeta{},
			}).
			Build()
		if err != nil {
			t.Fatal(err)
		}
		e := humanConfidence(t)
		b := core.NewPipelineBuilder().AddFlowElement(cre)
		for _, source := range sourcesFor(e, humanValues) {
			b.AddFlowElement(source)
		}
		p, err := b.AddFlowElement(e).Build()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { p.Close() })
		fd := p.CreateFlowData()
		fd.AddEvidence("query.humanconfidence", sealedValue)
		if err := fd.Process(); err != nil {
			t.Fatal(err)
		}
		data, err := core.Get[*Data](fd)
		if err != nil {
			t.Fatal(err)
		}
		wantNothingRedeems(t, data, name)
	}
}

// With no sealed result, a query.humanconfidence that is empty or only white
// space, or a value named humanconfidence under another key, the script's
// value stands and no HumanConfidenceSource is written.
func TestWithoutASealedResultTheScriptsValueStands(t *testing.T) {
	for _, request := range [][2]string{
		{"", ""},
		{"query.humanconfidence", ""},
		{"query.humanconfidence", " "},
		{"query.humanconfidence", "\t "},
		{"query.HumanConfidence", " 　"},
		{"header.humanconfidence", sealedValue},
	} {
		data := processSealed(t, humanConfidence(t), humanValues, request[0], request[1])
		if got := textOf(t, data, "HumanConfidence"); got != "High" {
			t.Errorf("%q: HumanConfidence is %q, want High", request, got)
		}
		if _, err := data.Get("HumanConfidenceSource"); err == nil {
			t.Errorf("%q: HumanConfidenceSource was written", request)
		}
	}
}

// An element that does not write HumanConfidence is unchanged by a sealed
// result, and writes neither Property.
func TestAnElementWithoutHumanConfidenceIsUnchanged(t *testing.T) {
	e, err := NewBuilder().AddScript("Mobile", mobileYAML).Build()
	if err != nil {
		t.Fatal(err)
	}
	data := processSealed(t, e, map[string]map[string]any{"device": {"IsMobile": true}},
		"query.humanconfidence", sealedValue)
	value, err := GetAs[engines.AspectPropertyValue[bool]](data, "Mobile")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := value.Value(); err != nil || !got {
		t.Errorf("Mobile is %v, %v, want true", got, err)
	}
	for _, name := range []string{"HumanConfidence", "HumanConfidenceSource"} {
		if _, err := data.Get(name); err == nil {
			t.Errorf("%s was written", name)
		}
	}
}
