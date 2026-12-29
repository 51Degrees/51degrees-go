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

package ipi_cloud

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// noTownReason is the reason the stand-in cloud gives for having no town.
const noTownReason = "The town is not known for this range."

// areasWkt is the WKT the stand-in cloud gives for Areas, written as the
// specification writes a WKT value in JSON, an object with one member, value.
const areasWkt = "POLYGON((1 2, 3 4, 5 6, 1 2))"

// mockCloud stands in for the cloud service. It gives a weighted Property
// with two values, a Property that is not weighted, a list with no weightings,
// a Property with no value and no reason, a weighted Property with no value
// and a reason, and Areas, a weighted WKT Property written as an object with
// one member, value.
func mockCloud() *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/accessibleproperties", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"Products":{"ip":{"DataTier":"CloudV5Bespoke","Properties":[` +
			`{"Name":"RegisteredCountry","Type":"IReadOnlyList<IWeightedValue<String>>","Category":"Network"},` +
			`{"Name":"AccuracyRadiusMin","Type":"Int32","Category":"Location"},` +
			`{"Name":"Hosts","Type":"IReadOnlyList<String>","Category":"Network"},` +
			`{"Name":"Region","Type":"String","Category":"Location"},` +
			`{"Name":"Town","Type":"IReadOnlyList<IWeightedValue<String>>","Category":"Location"},` +
			`{"Name":"Areas","Type":"IReadOnlyList<IWeightedValue<WktString>>","Category":"Location"}]}}}`))
	})
	mux.HandleFunc("/evidencekeys", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`["query.client-ip"]`))
	})
	mux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"ip":{` +
			`"registeredcountry":[{"value":"GB","rawweighting":49151},{"value":"IE","rawweighting":16384}],` +
			`"accuracyradiusmin":250,"hosts":["a.example","b.example"],"region":null,` +
			`"town":null,"townnullreason":"` + noTownReason + `",` +
			`"areas":[{"value":{"value":"` + areasWkt + `"},"rawweighting":65535}]}}`))
	})
	return httptest.NewServer(mux)
}

// process runs one IP address through a Pipeline of a Cloud Request Engine
// and the IP Intelligence Cloud Aspect Engine, against the stand-in cloud.
func process(t *testing.T) *Data {
	srv := mockCloud()
	t.Cleanup(srv.Close)
	requestEngine, err := requestengine.NewBuilder().
		SetResourceKey("test-resource-key").
		SetEndpoint(srv.URL + "/").
		SetHTTPClient(srv.Client()).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	pipeline, err := core.NewPipelineBuilder().
		AddFlowElement(requestEngine).
		AddFlowElement(New(nil)).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pipeline.Close() })
	fd := pipeline.CreateFlowData()
	fd.AddEvidence("query.client-ip", "192.0.2.1")
	if err := fd.Process(); err != nil {
		t.Fatal(err)
	}
	data, err := core.Get[*Data](fd)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// A weighted Property keeps each value with the raw weighting the cloud gave.
func TestWeightedValue(t *testing.T) {
	value, err := process(t).Get("registeredcountry")
	if err != nil {
		t.Fatal(err)
	}
	countries, err := value.(engines.AspectPropertyValue[[]core.WeightedValue[string]]).Value()
	if err != nil {
		t.Fatal(err)
	}
	if len(countries) != 2 ||
		countries[0].Value() != "GB" || countries[0].RawWeighting() != 49151 ||
		countries[1].Value() != "IE" || countries[1].RawWeighting() != 16384 {
		t.Errorf("registeredcountry is %v", countries)
	}
}

// A Property that is not weighted is given as the text of its JSON value.
func TestValueThatIsNotWeighted(t *testing.T) {
	value, err := process(t).Get("accuracyradiusmin")
	if err != nil {
		t.Fatal(err)
	}
	radius, err := value.(engines.AspectPropertyValue[string]).Value()
	if err != nil || radius != "250" {
		t.Errorf("accuracyradiusmin is %q, %v", radius, err)
	}
}

// A Property with no value has none, and gives the reason the cloud gave.
func TestNoValue(t *testing.T) {
	value, err := process(t).Get("town")
	if err != nil {
		t.Fatal(err)
	}
	town := value.(engines.AspectPropertyValue[[]core.WeightedValue[string]])
	if town.HasValue() {
		t.Error("town has a value")
	}
	if town.NoValueMessage() != noTownReason {
		t.Errorf("the reason for no town is %q", town.NoValueMessage())
	}
}

// A WKT value the cloud writes as an object with one member, value, is read
// as the WKT text it holds.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/features/value-types.md#wkt
func TestAWktValueWrittenAsAnObjectIsReadAsItsText(t *testing.T) {
	value, err := process(t).Get("areas")
	if err != nil {
		t.Fatal(err)
	}
	areas, err := value.(engines.AspectPropertyValue[[]core.WeightedValue[string]]).Value()
	if err != nil || len(areas) != 1 {
		t.Fatalf("areas is %v, %v, want one value", areas, err)
	}
	if got := areas[0].Value(); got != areasWkt {
		t.Errorf("areas is %q, want %q", got, areasWkt)
	}
}

// Every Property is also given as weighted values, one the cloud gives no
// weighting as the only value, with all of it.
// See https://github.com/51Degrees/specifications/blob/dbaf099c712e2bd3a2a80bfb4eaf284b079f05eb/ip-intelligence-specification/data-model.md?plain=1#L37
func TestAnyPropertyIsGivenAsWeightedValues(t *testing.T) {
	data := process(t)
	data.Set("added", 12)
	for name, want := range map[string][]core.WeightedValue[any]{
		"RegisteredCountry": {
			core.NewWeightedValue[any]("GB", 49151), core.NewWeightedValue[any]("IE", 16384)},
		"AccuracyRadiusMin": {core.NewWeightedValue[any]("250", core.MaxRawWeighting)},
		"Areas":             {core.NewWeightedValue[any](areasWkt, core.MaxRawWeighting)},
		"added":             {core.NewWeightedValue[any](12, core.MaxRawWeighting)},
	} {
		value, err := data.WeightedValues(name)
		if err != nil {
			t.Fatal(name, err)
		}
		if got, err := value.Value(); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s is %v, %v, want %v", name, got, err, want)
		}
	}
}

// A list the cloud gives no weightings is one value, the list, in a copy of
// its own for each call. Get gives it as text, and a value set in its place is
// given as it is.
func TestAListWithNoWeightingsIsOneValue(t *testing.T) {
	data := process(t)
	for range 2 {
		hosts, err := data.WeightedValues("Hosts")
		if err != nil {
			t.Fatal(err)
		}
		values, err := hosts.Value()
		if err != nil || len(values) != 1 {
			t.Fatalf("hosts is %v, %v, want one value", values, err)
		}
		list, ok := values[0].Value().([]string)
		if !ok || !slices.Equal(list, []string{"a.example", "b.example"}) ||
			values[0].RawWeighting() != core.MaxRawWeighting {
			t.Errorf("hosts is %v with the weighting %d", values[0].Value(),
				values[0].RawWeighting())
		}
		if ok {
			list[0] = "changed"
		}
	}
	data.Set("hosts", "other")
	hosts, err := data.WeightedValues("hosts")
	if err != nil {
		t.Fatal(err)
	}
	if values, _ := hosts.Value(); len(values) != 1 || values[0].Value() != "other" {
		t.Errorf("hosts is %v, want the value set", values)
	}
}

// A null with no reason beside it is no value, with a message all the same.
func TestWeightedValuesOfANullWithNoReason(t *testing.T) {
	region, err := process(t).WeightedValues("Region")
	if err != nil {
		t.Fatal(err)
	}
	if region.HasValue() || region.NoValueMessage() == "" {
		t.Errorf("region is %v, with the message %q", region.HasValue(),
			region.NoValueMessage())
	}
}

// A Property with no value gives its reason, and one that is missing gives
// the error Get gives.
func TestWeightedValuesOfAPropertyWithNoValue(t *testing.T) {
	data := process(t)
	town, err := data.WeightedValues("Town")
	if err != nil {
		t.Fatal(err)
	}
	if town.HasValue() || town.NoValueMessage() != noTownReason {
		t.Errorf("town is %v, with the reason %q", town.HasValue(), town.NoValueMessage())
	}
	_, want := data.Get("NotAProperty")
	_, err = data.WeightedValues("NotAProperty")
	if err == nil || want == nil || err.Error() != want.Error() {
		t.Errorf("the error is %v, want %v", err, want)
	}
}
