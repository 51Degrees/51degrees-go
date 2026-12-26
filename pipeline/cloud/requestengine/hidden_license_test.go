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

package requestengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// These tests keep every part of a License Key out of the answer the engine
// keeps, its errors and its log entries.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/human-confidence.md#what-a-package-never-exposes

// hiddenKeyCase is a License Key setting and a text a cloud answer can repeat
// it, or one key of it, as.
type hiddenKeyCase struct{ name, setting, repeated string }

var hiddenKeyCases = []hiddenKeyCase{
	{"as written", "SECRET+KEY123", "SECRET+KEY123"},
	{"lower case", "SECRET+KEY123", "secret+key123"},
	{"JSON escaped", "SECRET+KEY123", `SECRET\u002BKEY123`},
	{"percent encoded", "SECRET+KEY123", "SECRET%2BKEY123"},
	{"percent encoded in lower case", "SECRET+KEY123", "SECRET%2bKEY123"},
	{"one key of two", "SECRET+KEY123|OTHER/KEY456", "OTHER%2FKEY456"},
	{"one key of a list", "SECRET+KEY123, OTHER/KEY456", "other/key456"},
}

// hidesKey fails the test where text holds a run of letters or digits of one
// of the keys the cases use.
func hidesKey(t *testing.T, where, text string) {
	t.Helper()
	text = strings.ToLower(text)
	for _, part := range []string{"secret", "key123", "other", "key456"} {
		if strings.Contains(text, part) {
			t.Errorf("%s holds %q: %s", where, part, text)
		}
	}
}

// answerFor gives the response kept for a data request the cloud answers with
// body, by an engine with the License Key.
func answerFor(t *testing.T, license, body string) string {
	t.Helper()
	cloud := newCredentialCloud()
	cloud.jsonBody = body
	e, err := credentialBuilder(cloud.serve(t), &logRecorder{}).
		SetResourceKey(testResourceKey).
		SetLicenseKey(license).
		Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	fd, err := process(pipelineOf(t, e, false))
	if err != nil {
		t.Fatalf("process: %v", err)
	}
	return responseOf(t, fd).(*CloudRequestData).JSONResponse()
}

// A value, a reason and a name that repeat the License Key hold no part of it
// in the response kept, and every number stays as it was.
func TestAnAnswerThatRepeatsTheLicenseKeyHidesIt(t *testing.T) {
	const answer = `{ "device": {"a": null, "anullreason": "Not with %[1]s.",
		"name": "Is %[1]s", "list": [{"c": ["%[1]s"]}], "%[1]s": true,
		"big": 9007199254740993, "price": 51.50} }`
	for _, c := range hiddenKeyCases {
		t.Run(c.name, func(t *testing.T) {
			got := answerFor(t, c.setting, fmt.Sprintf(answer, c.repeated))
			hidesKey(t, "the response", got)
			var written string
			if err := json.Unmarshal([]byte(`"`+c.repeated+`"`), &written); err != nil {
				t.Fatal(err)
			}
			want := fmt.Sprintf(answer, strings.Repeat("*", len(written)))
			if got != want {
				t.Errorf("the response is\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// An answer without the License Key is kept as it came, even where it has
// part of the key.
func TestAnAnswerWithoutTheLicenseKeyIsUnchanged(t *testing.T) {
	const answer = `{ "device": {"name": "SECRET \u002B \/", "price": 51.50,` +
		` "big": 9007199254740993, "price": 1e2} }`
	if got := answerFor(t, "SECRET+KEY123", answer); got != answer {
		t.Errorf("the response is %s, want %s", got, answer)
	}
}

// A Resource Key is public, so an answer that repeats it is kept as it came.
func TestAnAnswerThatRepeatsTheResourceKeyIsUnchanged(t *testing.T) {
	const answer = `{"device":{"name":"` + testResourceKey + `"}}`
	if got := answerFor(t, "SECRET+KEY123", answer); got != answer {
		t.Errorf("the response is %s, want %s", got, answer)
	}
}

// The property list is asked for with the License Key, so it is hidden there
// too.
func TestThePropertyListHidesTheLicenseKey(t *testing.T) {
	cloud := newCredentialCloud()
	cloud.propertiesBody = `{"Products":{"device":{"DataTier":"secret+key123",` +
		`"Properties":[{"Name":"ismobile","Category":"SECRET\u002BKEY123"}]}}}`
	e, err := credentialBuilder(cloud.serve(t), &logRecorder{}).
		SetResourceKey(testResourceKey).
		SetLicenseKey("SECRET+KEY123").
		Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	products, err := e.PublicProperties()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]ProductMeta{"device": {DataTier: "*************",
		Properties: []PropertyMeta{{Name: "ismobile", Category: "*************"}}}}
	if !reflect.DeepEqual(products, want) {
		t.Errorf("the products are %v, want %v", products, want)
	}
}

// No error of a failed answer, no header it carries, and no log entry holds
// any part of the License Key.
func TestErrorsAndLogsHideTheLicenseKeyInEveryForm(t *testing.T) {
	for _, c := range hiddenKeyCases {
		for shape, body := range map[string]string{
			"errors": `{"errors":["Bad %[1]s"],"warnings":["Old %[1]s"]}`,
			"other":  `{"detail":"Bad %[1]s","warnings":["Old %[1]s"]}`,
			"text":   `Bad %[1]s`,
		} {
			t.Run(c.name+" "+shape, func(t *testing.T) {
				cloud := newCredentialCloud()
				srv := cloud.serve(t)
				answering := httptest.NewServer(http.HandlerFunc(
					func(w http.ResponseWriter, r *http.Request) {
						w.Header().Set("X-Detail", c.repeated)
						w.WriteHeader(http.StatusUnauthorized)
						fmt.Fprintf(w, body, c.repeated)
					}))
				defer answering.Close()
				log := &logRecorder{}
				e, err := credentialBuilder(srv, log).
					SetResourceKey(testResourceKey).
					SetLicenseKey(c.setting).
					SetDataEndpoint(answering.URL).
					Build()
				if err != nil {
					t.Fatalf("build: %v", err)
				}
				_, err = process(pipelineOf(t, e, true))
				var cre *CloudRequestError
				if !errors.As(err, &cre) || !strings.Contains(cre.Message, "Bad ***") {
					t.Fatalf("the error is %v, want the answer's", err)
				}
				hidesKey(t, "the error", err.Error())
				hidesKey(t, "the error's headers", fmt.Sprint(cre.Headers))
				if shape != "text" && countWarnings(t, log, "Old ***") != 1 {
					t.Error("the warning was not logged once")
				}
				for _, r := range log.all() {
					hidesKey(t, "a log entry", recordText(r))
				}
			})
		}
	}
}

// failingTransport fails or panics with a text.
type failingTransport struct {
	text   string
	panics bool
}

func (f failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	if f.panics {
		panic(f.text)
	}
	return nil, errors.New(f.text)
}

// A request that fails or panics gives an error with no part of the License
// Key, and so does an endpoint that holds it.
func TestAFailedRequestHidesTheLicenseKey(t *testing.T) {
	for _, panics := range []bool{false, true} {
		e, err := NewBuilder().
			SetResourceKey(testResourceKey).
			SetLicenseKey("SECRET+KEY123|OTHER/KEY456").
			SetDataEndpoint("http://cloud.invalid/json?license=SECRET%2BKEY123").
			SetHTTPClient(&http.Client{Transport: failingTransport{
				"cannot send other%2fkey456", panics}}).
			SetDiscoveryState(&DiscoveryState{EvidenceKeys: []string{},
				Products: map[string]ProductMeta{}}).
			Build()
		if err != nil {
			t.Fatalf("build: %v", err)
		}
		_, err = process(pipelineOf(t, e, true))
		if err == nil || !strings.Contains(err.Error(), "cannot send ***") {
			t.Fatalf("the error is %v, want the transport's", err)
		}
		hidesKey(t, "the error", err.Error())
	}
}
