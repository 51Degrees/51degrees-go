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

package requestengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/jsonbuilder"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/sequence"
)

// These tests check that a License Key is hidden in the answer the engine
// keeps, its errors, and its log entries.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/human-confidence.md

// hiddenKeyCase is a License Key setting and a way it, or one key of it, is
// written.
type hiddenKeyCase struct{ name, setting, form string }

var hiddenKeyCases = []hiddenKeyCase{
	{"as written", "SECRET+KEY123", "SECRET+KEY123"},
	{"lower case", "SECRET+KEY123", "secret+key123"},
	{"JSON escaped", "SECRET+KEY123", `SECRET\u002BKEY123`},
	{"percent encoded", "SECRET+KEY123", "SECRET%2BKEY123"},
	{"percent encoded in lower case", "SECRET+KEY123", "SECRET%2bKEY123"},
	{"one key of two", "SECRET+KEY123|OTHER/KEY456", "OTHER%2FKEY456"},
	{"a letter escaped", "SECRET+KEY123", `\u0053ECR\u0045T+KE\u0059123`},
	{"both kinds of escape", "SECRET+KEY123", `SECRET%2BK\u0045Y123`},
	{"one key of a list", "SECRET+KEY123, OTHER/KEY456", "other/key456"},
}

// hidesKey fails the test where text holds a run of letters or digits of one
// of the keys the cases use.
func hidesKey(t *testing.T, where, text string) {
	t.Helper()
	text = strings.ToLower(text)
	for _, part := range []string{"secret", "key123", "other", "key456"} {
		if strings.Contains(text, part) {
			t.Errorf("%s has %q: %s", where, part, text)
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

// The License Key is hidden in each value, reason, and name in the response
// kept, and every number stays as it was.
func TestAnAnswerHidesTheLicenseKey(t *testing.T) {
	const answer = `{ "device": {"a": null, "anullreason": "Not with %[1]s.",
		"name": "Is %[1]s", "list": [{"c": ["%[1]s"]}], "%[1]s": true,
		"big": 9007199254740993, "price": 51.50} }`
	for _, c := range hiddenKeyCases {
		t.Run(c.name, func(t *testing.T) {
			got := answerFor(t, c.setting, fmt.Sprintf(answer, c.form))
			hidesKey(t, "the response", got)
			var written string
			if err := json.Unmarshal([]byte(`"`+c.form+`"`), &written); err != nil {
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

// An answer with the Resource Key in it is kept as it came.
func TestAnAnswerWithTheResourceKeyIsUnchanged(t *testing.T) {
	const answer = `{"device":{"name":"` + testResourceKey + `"}}`
	if got := answerFor(t, "SECRET+KEY123", answer); got != answer {
		t.Errorf("the response is %s, want %s", got, answer)
	}
}

// The License Key is hidden in the property list.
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

// The License Key is hidden in the error of a failed answer, in the headers it
// carries, and in each log entry.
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
						w.Header().Set("X-Detail", c.form)
						w.WriteHeader(http.StatusUnauthorized)
						fmt.Fprintf(w, body, c.form)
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

// sealedKeys are the evidence keys of a cloud that accepts a sealed result.
var sealedKeys = []string{HumanConfidenceEvidence, "query.transaction"}

// sealedFailure gives the error of a data request that carries a sealed result,
// where the cloud answers with the status and body, and what was logged.
func sealedFailure(t *testing.T, license, sealed string, status int, body string) (
	*CloudRequestError, *logRecorder) {
	t.Helper()
	cloud := newCredentialCloud()
	cloud.jsonStatus, cloud.jsonBody = status, body
	cloud.moreKeys = `,"` + strings.Join(sealedKeys, `","`) + `"`
	log := &logRecorder{}
	e, err := credentialBuilder(cloud.serve(t), log).
		SetResourceKey(testResourceKey).
		SetLicenseKey(license).
		Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	page, err := e.HumanConfidencePage()
	if err != nil {
		t.Fatal(err)
	}
	err = processWith(t, pipelineOf(t, e, false), map[string]string{
		HumanConfidenceEvidence: sealed, PageEvidence: page.ID()})
	if sent, _ := cloud.last("json"); sent.form.Get(sealedResultField) != sealed {
		t.Fatal("the sealed result was not sent")
	}
	var cre *CloudRequestError
	if !errors.As(err, &cre) {
		t.Fatalf("the error is %v, want the answer's", err)
	}
	return cre, log
}

// The error and the log entry hide the License Key, and are the same for every
// sealed result that overlaps it.
func TestErrorsHideTheKeyAndLeaveOutWhatOverlapsIt(t *testing.T) {
	const license = "TESTKEYNOTREALABCDEFGH12WZ"
	const before = "Sorry, but this call was refused. The key is "
	const after = " for this account of yours, sorry"
	want := before + strings.Repeat("*", len(license)) + after
	for _, sealed := range []string{"Z" + after, "Y" + after, before + "T",
		before + "S", before + "TESTKEYNOT", before + "TESTKEYNOR",
		"TREALABC", "another sealed result"} {
		for status, body := range map[int]string{
			http.StatusBadRequest: `{"errors":["` + before + license + after +
				`"],"warnings":["` + before + license + after + `"]}`,
			http.StatusInternalServerError: before + license + after,
		} {
			failed, log := sealedFailure(t, license, sealed, status, body)
			texts := []string{failed.Error()}
			for _, r := range log.all() {
				texts = append(texts, recordText(r))
			}
			for i := 0; i+4 <= len(license); i++ {
				if part := license[i : i+4]; strings.Contains(strings.Join(texts, "\n"), part) {
					t.Errorf("%d with %q: %q, part of the key, is in %q",
						status, sealed, part, texts)
				}
			}
			if !strings.HasSuffix(failed.Message, want) {
				t.Errorf("%d with %q: the message is %q", status, sealed, failed.Message)
			}
			if status == http.StatusBadRequest && countWarnings(t, log, want) != 1 {
				t.Errorf("with %q: the log is %q", sealed, texts[1:])
			}
		}
	}
}

// What is written in place of the License Key is not searched, so a sealed
// result that is part of it changes nothing.
func TestErrorsDoNotSearchWhatReplacedTheLicenseKey(t *testing.T) {
	const license = "SECRET+KEY123"
	want := "Refused " + strings.Repeat("*", len(license)) + "."
	for _, sealed := range []string{"hidden", "***"} {
		for status, body := range map[int]string{
			http.StatusBadRequest:          `{"errors":["Refused ` + license + `."]}`,
			http.StatusInternalServerError: "Refused " + license + ".",
		} {
			failed, _ := sealedFailure(t, license, sealed, status, body)
			if !strings.HasSuffix(failed.Message, want) {
				t.Errorf("%d with %q: the message is %q", status, sealed, failed.Message)
			}
		}
	}
}

// The License Key and a sealed result are hidden in an answer that has other
// entries.
func TestErrorsAndLogsHideASealedResultAmongOtherEntries(t *testing.T) {
	const license = "SECRET+KEY123"
	sealed := strings.Repeat("b", 100)
	entries := make([]string, 20)
	for i := range entries {
		entries[i] = fmt.Sprintf("entry %d", i)
	}
	for _, member := range []string{"errors", "warnings"} {
		body, err := json.Marshal(map[string]any{
			member: append(entries, license, sealed)})
		if err != nil {
			t.Fatal(err)
		}
		failed, log := sealedFailure(t, license, sealed, http.StatusBadRequest, string(body))
		hidden := strings.Repeat("*", len(sealed))
		if member == "errors" && !strings.HasSuffix(failed.Message, hidden) ||
			member == "warnings" && countWarnings(t, log, hidden) != 1 {
			t.Errorf("%s: the sealed result was not hidden", member)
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

// The License Key is hidden in the error of a request that fails or panics, and
// in the error for an endpoint that has it.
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

// A License Key of digits only is hidden where the answer has it as a number.
func TestAnAnswerHidesALicenseKeySentAsANumber(t *testing.T) {
	got := answerFor(t, "123456789", `{"device":{"a":123456789,"b":[1234567890]}}`)
	if want := `{"device":{"a":"*********","b":[1234567890]}}`; got != want {
		t.Errorf("the response is %s, want %s", got, want)
	}
}

// answeringTransport gives an answer with a header, or fails with an error or a
// panic.
type answeringTransport struct {
	header http.Header
	err    error
}

func (a answeringTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if a.err != nil {
		return nil, a.err
	}
	return &http.Response{StatusCode: http.StatusUnauthorized, Header: a.header,
		Request: req, Body: http.NoBody}, nil
}

// failureWith gives the error of a data request, or of the discovery made at
// first use, sent through transport.
func failureWith(t *testing.T, transport http.RoundTripper, discovered bool) error {
	t.Helper()
	b := NewBuilder().
		SetResourceKey(testResourceKey).
		SetLicenseKey("SECRET+KEY123").
		SetHTTPClient(&http.Client{Transport: transport})
	if discovered {
		b.SetDiscoveryState(&DiscoveryState{EvidenceKeys: []string{},
			Products: map[string]ProductMeta{}})
	}
	e, err := b.Build()
	if err != nil {
		return err
	}
	if !discovered {
		_, err = e.PublicProperties()
		return err
	}
	_, err = process(pipelineOf(t, e, true))
	return err
}

// The License Key is hidden in a header's name and in its value.
func TestAnErrorsHeaderNamesHideTheLicenseKey(t *testing.T) {
	for _, discovered := range []bool{false, true} {
		err := failureWith(t, answeringTransport{header: http.Header{
			"X-SECRET+KEY123": {"one", "%53ECRET+KEY123"}, "X-Other": {"two"}}}, discovered)
		var cre *CloudRequestError
		if !errors.As(err, &cre) {
			t.Fatalf("the error is %v", err)
		}
		want := http.Header{"X-*************": {"one", "***************"}, "X-Other": {"two"}}
		if !reflect.DeepEqual(cre.Headers, want) {
			t.Errorf("the headers are %v, want %v", cre.Headers, want)
		}
	}
}

// sealedThrough gives the error of a data request that carries a sealed result
// and is sent through transport.
func sealedThrough(t *testing.T, transport http.RoundTripper, sealed string) error {
	t.Helper()
	e, err := NewBuilder().
		SetResourceKey(testResourceKey).
		SetLicenseKey("SECRET+KEY123").
		SetHTTPClient(&http.Client{Transport: transport}).
		SetDiscoveryState(&DiscoveryState{EvidenceKeys: sealedKeys,
			Products: map[string]ProductMeta{}}).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	page, err := e.HumanConfidencePage()
	if err != nil {
		t.Fatal(err)
	}
	return processWith(t, pipelineOf(t, e, false), map[string]string{
		HumanConfidenceEvidence: sealed, PageEvidence: page.ID()})
}

// Only the License Key is hidden in an error's headers.
func TestAnErrorsHeadersKeepEveryOtherValue(t *testing.T) {
	for _, sealed := range []string{"60", "e", "another sealed result"} {
		err := sealedThrough(t, answeringTransport{header: http.Header{
			"Retry-After": {"60"}, "X-Detail": {"SECRET+KEY123 60"}}}, sealed)
		var cre *CloudRequestError
		if !errors.As(err, &cre) {
			t.Fatalf("the error is %v", err)
		}
		want := http.Header{"Retry-After": {"60"}, "X-Detail": {"************* 60"}}
		if !reflect.DeepEqual(cre.Headers, want) {
			t.Errorf("with %q the headers are %v, want %v", sealed, cre.Headers, want)
		}
	}
}

// libraryError is an error as an HTTP library gives.
type libraryError struct {
	Status  int
	Code    string
	Message string
	Cause   error
}

func (e *libraryError) Error() string { return e.Code + ": " + e.Message }
func (e *libraryError) Unwrap() error { return e.Cause }

// errors.As finds the caller's own error, as it was, whatever the sealed result
// is.
func TestAFailedRequestKeepsTheCallersError(t *testing.T) {
	for _, sealed := range []string{"another sealed result", "o", "5"} {
		for _, message := range []string{"no route", "sent SECRET+KEY123"} {
			own := &libraryError{503, "ECONN5", message, context.Canceled}
			err := sealedThrough(t, answeringTransport{err: own}, sealed)
			hidesKey(t, "the error", err.Error())
			var got *libraryError
			if !errors.As(err, &got) || got != own || !errors.Is(err, context.Canceled) ||
				*got != (libraryError{503, "ECONN5", message, context.Canceled}) {
				t.Errorf("%q: the error is %#v", sealed, err)
			}
		}
	}
}

// The License Key is hidden in the message of a failed data request, and of a
// failed discovery, and a canceled request still says so.
func TestAFailedRequestStillSaysItWasCanceled(t *testing.T) {
	cause := fmt.Errorf("cannot send license=SECRET%%2BKEY123: %w", context.Canceled)
	for _, discovered := range []bool{false, true} {
		err := failureWith(t, answeringTransport{err: cause}, discovered)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%v is not a canceled request", err)
		}
		hidesKey(t, "the error", err.Error())
	}
}

// formTransport fails each request, as an error or a panic, with a text made
// from its form. Until it is ready it fails with a text of its own.
type formTransport struct{ ready, panics bool }

func (q *formTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if !q.ready {
		return nil, errors.New("no route")
	}
	sent := "sent SECRET+KEY123 to " + r.URL.String()
	if r.Body != nil {
		body, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(body))
		sent = fmt.Sprintf("sent %s and %v", body, form)
	}
	if q.panics {
		panic(sent)
	}
	return nil, errors.New(sent)
}

// The License Key, the sealed result, and the transaction are hidden in the
// message of a failed request, in each form fmt prints, for an error and for a
// panic. The entry the Pipeline logs for it is text with the same ones hidden.
func TestAFailedRequestHidesAllThatItSent(t *testing.T) {
	const sealed = "sealed/result+0123456789"
	for _, panics := range []bool{false, true} {
		for _, discovered := range []bool{true, false} {
			b := NewBuilder().
				SetResourceKey(testResourceKey).
				SetLicenseKey("SECRET+KEY123")
			transport := &formTransport{panics: panics}
			client := &http.Client{Transport: transport}
			if discovered {
				b.SetDiscoveryState(&DiscoveryState{EvidenceKeys: sealedKeys,
					Products: map[string]ProductMeta{}})
			}
			e, err := b.SetHTTPClient(client).SetLogger(slog.New(&logRecorder{})).Build()
			if err != nil {
				t.Fatal(err)
			}
			transport.ready = true
			page, err := e.HumanConfidencePage()
			if err != nil {
				t.Fatal(err)
			}
			script, err := url.Parse(page.ScriptURL("https://cloud.example/", testResourceKey))
			if err != nil {
				t.Fatal(err)
			}
			transaction := script.Query().Get("transaction")
			if transaction == "" {
				t.Fatal("the page has no transaction")
			}
			log := &logRecorder{}
			p, err := core.NewPipelineBuilder().
				SetLogger(slog.New(log)).
				SetSuppressProcessExceptions(true).
				AddFlowElement(e).
				AddFlowElement(newFailingReader("a")).
				Build()
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			fd := p.CreateFlowData()
			fd.AddEvidence(HumanConfidenceEvidence, sealed)
			fd.AddEvidence(PageEvidence, page.ID())
			if err := fd.Process(); err != nil {
				t.Fatal(err)
			}
			errs := fd.Errors()
			if len(errs) != 1 || !strings.Contains(errs[0].Err.Error(), "sent ") {
				t.Fatalf("the errors are %v, want the request's", errs)
			}
			texts := map[string]string{}
			for _, form := range []string{"%v", "%+v", "%#v", "%q"} {
				texts[form] = fmt.Sprintf(form, errs[0].Err)
			}
			logged := 0
			for _, r := range log.all() {
				texts["a log entry"] += recordText(r)
				r.Attrs(func(a slog.Attr) bool {
					if a.Key == "error" {
						logged++
						if a.Value.Kind() != slog.KindString {
							t.Errorf("the entry holds %T, want text", a.Value.Any())
						}
					}
					return true
				})
			}
			if logged != 1 {
				t.Errorf("%d entries hold the error, want 1", logged)
			}
			for what, text := range texts {
				hidesKey(t, what, text)
				for _, value := range []string{sealed, url.QueryEscape(sealed), transaction} {
					if strings.Contains(text, value) {
						t.Errorf("panics %v, discovered %v: %s has %q",
							panics, discovered, what, value)
					}
				}
			}
		}
	}
}

// failingElement fails with its text, or panics with it.
type failingElement struct {
	*core.BaseElement
	text   string
	panics bool
}

func (q *failingElement) Process(core.FlowData) error {
	if q.panics {
		panic(q.text)
	}
	return errors.New(q.text)
}

// The License Key, the sealed result, and the transaction are hidden in the
// entry the Pipeline logs for an error of another Flow Element, whether the
// engine is in the Pipeline itself or in a parallel group, and whichever of
// them comes first. The error in the Flow Data is the element's own, and for a
// panic it's the Pipeline's, with the same values left out.
func TestALogEntryAboutAnyElementsErrorHidesWhatIsSent(t *testing.T) {
	const sealed = "sealed/result+0123456789"
	for _, layout := range []string{"after", "before", "parallel"} {
		for _, kind := range []string{"error", "panic", "late"} {
			t.Run(layout+" "+kind, func(t *testing.T) {
				e, err := NewBuilder().
					SetResourceKey(testResourceKey).
					SetLicenseKey("SECRET+KEY123").
					SetDiscoveryState(&DiscoveryState{EvidenceKeys: sealedKeys,
						Products: map[string]ProductMeta{}}).
					SetHTTPClient(&http.Client{Transport: answeringTransport{err: errors.New("no route")}}).
					SetLogger(slog.New(&logRecorder{})).
					Build()
				if err != nil {
					t.Fatal(err)
				}
				page, err := e.HumanConfidencePage()
				if err != nil {
					t.Fatal(err)
				}
				script, err := url.Parse(page.ScriptURL("https://cloud.example/", testResourceKey))
				if err != nil {
					t.Fatal(err)
				}
				transaction := script.Query().Get("transaction")
				failure := "mine SECRET+KEY123, " + sealed + ", " +
					url.QueryEscape(sealed) + " and " + transaction
				other := &failingElement{core.NewBaseElement("failing", nil, nil), failure, kind == "panic"}
				log := &logRecorder{}
				b := core.NewPipelineBuilder().SetLogger(slog.New(log)).
					SetSuppressProcessExceptions(true)
				switch layout {
				case "after":
					b.AddFlowElement(e).AddFlowElement(other)
				case "before":
					b.AddFlowElement(other).AddFlowElement(e)
				default:
					b.AddParallel(e, other)
				}
				p, err := b.AddFlowElement(sequence.New(nil)).
					AddFlowElement(jsonbuilder.New(nil, nil)).Build()
				if err != nil {
					t.Fatal(err)
				}
				defer p.Close()
				fd := p.CreateFlowData()
				fd.AddEvidence(HumanConfidenceEvidence, sealed)
				fd.AddEvidence(PageEvidence, page.ID())
				if err := fd.Process(); err != nil {
					t.Fatal(err)
				}
				errs := fd.Errors()
				if len(errs) != 1 {
					t.Fatalf("the errors are %v, want one", errs)
				}
				message := errs[0].Err.Error()
				if kind == "panic" {
					hidesKey(t, "the panic's error", message)
					if strings.Contains(message, sealed) || strings.Contains(message, transaction) {
						t.Errorf("the panic's error is %q", message)
					}
				} else if message != failure {
					t.Errorf("the error is %q, want the element's own", message)
				}
				from := 0
				if kind == "late" {
					from = len(log.all())
					fd.AddError(errors.New(failure), other)
				}
				logged := ""
				for _, r := range log.all()[from:] {
					logged += recordText(r)
				}
				if !strings.Contains(logged, "mine ") {
					t.Fatalf("the log is %q, want the element's error in it", logged)
				}
				hidesKey(t, "the log", logged)
				for _, value := range []string{sealed, url.QueryEscape(sealed), transaction} {
					if strings.Contains(logged, value) {
						t.Errorf("the log has %q", value)
					}
				}
				built, err := fd.Get(jsonbuilder.DataKey)
				if err != nil {
					t.Fatal(err)
				}
				// Read before the Flow Data is closed, and the error after it,
				// when what the engine kept for the request is gone.
				texts := map[string]string{"the JSON": built.(*jsonbuilder.Data).JSON()}
				if err := fd.Close(); err != nil {
					t.Fatal(err)
				}
				texts["the FlowError"] = errs[0].Error()
				for what, text := range texts {
					if !strings.Contains(text, "mine ") {
						t.Fatalf("%s is %q, want the element's error in it", what, text)
					}
					hidesKey(t, what, text)
					for _, value := range []string{sealed, url.QueryEscape(sealed), transaction} {
						if strings.Contains(text, value) {
							t.Errorf("%s has %q", what, value)
						}
					}
				}
			})
		}
	}
}

// A sealed result the engine doesn't send, as the page has no transaction kept,
// is hidden in an entry too, before the engine has processed and after.
func TestALogEntryHidesASealedResultThatIsNotSent(t *testing.T) {
	const sealed = "sealed/result+0123456789"
	for _, first := range []bool{true, false} {
		e, err := NewBuilder().
			SetResourceKey(testResourceKey).
			SetLicenseKey("SECRET+KEY123").
			SetDiscoveryState(&DiscoveryState{EvidenceKeys: sealedKeys,
				Products: map[string]ProductMeta{}}).
			SetHTTPClient(&http.Client{Transport: answeringTransport{err: errors.New("no route")}}).
			SetLogger(slog.New(&logRecorder{})).
			Build()
		if err != nil {
			t.Fatal(err)
		}
		failing := &failingElement{core.NewBaseElement("failing", nil, nil), "mine " + sealed, false}
		elements := []core.FlowElement{e, failing}
		if first {
			elements = []core.FlowElement{failing, e}
		}
		log := &logRecorder{}
		b := core.NewPipelineBuilder().SetLogger(slog.New(log)).
			SetSuppressProcessExceptions(true)
		for _, element := range elements {
			b.AddFlowElement(element)
		}
		p, err := b.Build()
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		fd := p.CreateFlowData()
		fd.AddEvidence(HumanConfidenceEvidence, sealed)
		if err := fd.Process(); err != nil {
			t.Fatal(err)
		}
		logged := ""
		for _, r := range log.all() {
			logged += recordText(r)
		}
		if !strings.Contains(logged, "mine ") || strings.Contains(logged, sealed) {
			t.Errorf("failing element first %v: the log is %q", first, logged)
		}
	}
}

// The transaction is hidden in an entry where the engine doesn't send it too:
// with no License Key, in the recovery period, and one the request came with.
func TestALogEntryHidesATransactionThatIsNotSent(t *testing.T) {
	for _, why := range []string{"no license key", "recovery", "evidence"} {
		for _, first := range []bool{true, false} {
			t.Run(fmt.Sprint(why, " ", first), func(t *testing.T) {
				b := NewBuilder().
					SetResourceKey(testResourceKey).
					SetDiscoveryState(&DiscoveryState{EvidenceKeys: sealedKeys,
						Products: map[string]ProductMeta{}}).
					SetHTTPClient(&http.Client{Transport: answeringTransport{err: errors.New("no route")}}).
					SetLogger(slog.New(&logRecorder{}))
				if why != "no license key" {
					b.SetLicenseKey("SECRET+KEY123")
				}
				e, err := b.Build()
				if err != nil {
					t.Fatal(err)
				}
				page, err := e.HumanConfidencePage()
				if err != nil {
					t.Fatal(err)
				}
				if why == "recovery" {
					for range 100 {
						e.recordFailure(errors.New("no route"))
					}
					if _, in := e.inRecovery(); !in {
						t.Fatal("the engine isn't in its recovery period")
					}
				}
				values := []string{page.transaction}
				if why == "evidence" {
					values = append(values, "sent-as-Transaction", "sent-as-challenge")
				}
				failing := &failingElement{core.NewBaseElement("failing", nil, nil),
					"mine " + strings.Join(values, " "), false}
				elements := []core.FlowElement{e, failing}
				if first {
					elements = []core.FlowElement{failing, e}
				}
				log := &logRecorder{}
				pb := core.NewPipelineBuilder().SetLogger(slog.New(log)).
					SetSuppressProcessExceptions(true)
				for _, element := range elements {
					pb.AddFlowElement(element)
				}
				p, err := pb.Build()
				if err != nil {
					t.Fatal(err)
				}
				defer p.Close()
				fd := p.CreateFlowData()
				fd.AddEvidence(HumanConfidenceEvidence, "sealed/result+0123456789")
				fd.AddEvidence(PageEvidence, page.ID())
				if why == "evidence" {
					fd.AddEvidence("query.Transaction", values[1])
					fd.AddEvidence("query.challenge", values[2])
				}
				if err := fd.Process(); err != nil {
					t.Fatal(err)
				}
				logged := ""
				for _, r := range log.all() {
					logged += recordText(r)
				}
				if !strings.Contains(logged, "mine ") {
					t.Fatalf("the log is %q, want the element's error in it", logged)
				}
				for _, value := range values {
					if strings.Contains(logged, value) || strings.Contains(logged, strings.ToLower(value)) {
						t.Errorf("the log has %q", value)
					}
				}
			})
		}
	}
}

// With two engines in the Pipeline, the transaction of each is hidden in an
// entry.
func TestALogEntryHidesTheTransactionOfEachEngine(t *testing.T) {
	for _, whose := range []int{0, 1} {
		var engines []*CloudRequestEngine
		log := &logRecorder{}
		b := core.NewPipelineBuilder().SetLogger(slog.New(log)).SetSuppressProcessExceptions(true)
		for range 2 {
			e, err := NewBuilder().
				SetResourceKey(testResourceKey).
				SetLicenseKey("SECRET+KEY123").
				SetDiscoveryState(&DiscoveryState{EvidenceKeys: sealedKeys,
					Products: map[string]ProductMeta{}}).
				SetHTTPClient(&http.Client{Transport: answeringTransport{err: errors.New("no route")}}).
				SetLogger(slog.New(&logRecorder{})).
				Build()
			if err != nil {
				t.Fatal(err)
			}
			engines = append(engines, e)
			b.AddFlowElement(e)
		}
		page, err := engines[whose].HumanConfidencePage()
		if err != nil {
			t.Fatal(err)
		}
		p, err := b.AddFlowElement(&failingElement{core.NewBaseElement("failing", nil, nil),
			"mine " + page.transaction, false}).Build()
		if err != nil {
			t.Fatal(err)
		}
		fd := p.CreateFlowData()
		fd.AddEvidence(HumanConfidenceEvidence, "sealed/result+0123456789")
		fd.AddEvidence(PageEvidence, page.ID())
		if err := fd.Process(); err != nil {
			t.Fatal(err)
		}
		logged := ""
		for _, r := range log.all() {
			logged += recordText(r)
		}
		if !strings.Contains(logged, "mine ") || strings.Contains(logged, page.transaction) {
			t.Errorf("engine %d: the log is %q", whose, logged)
		}
		p.Close()
	}
}

// With two engines in the Pipeline, the transaction either of them keeps for
// the page is hidden whole, though the request holds a piece of it, wherever
// the element that fails is, whether it returns an error or panics, and with a
// sealed result or without.
func TestALogEntryHidesAKeptTransactionWhole(t *testing.T) {
	for _, whose := range []int{0, 1} {
		for at := range 3 {
			for _, field := range []string{"query.transaction", "cookie.challenge"} {
				for kind := range 4 {
					sealed, panics := "", kind >= 2
					if kind%2 == 1 {
						sealed = "sealed/result+0123456789"
					}
					log := &logRecorder{}
					var engines []*CloudRequestEngine
					var elements []core.FlowElement
					for range 2 {
						e, err := NewBuilder().
							SetResourceKey(testResourceKey).
							SetLicenseKey("SECRET+KEY123").
							SetDiscoveryState(&DiscoveryState{EvidenceKeys: sealedKeys,
								Products: map[string]ProductMeta{}}).
							SetHTTPClient(&http.Client{Transport: answeringTransport{err: errors.New("no route")}}).
							SetLogger(slog.New(&logRecorder{})).
							Build()
						if err != nil {
							t.Fatal(err)
						}
						engines = append(engines, e)
						elements = append(elements, e)
					}
					page, err := engines[whose].HumanConfidencePage()
					if err != nil {
						t.Fatal(err)
					}
					elements = slices.Insert(elements, at, core.FlowElement(&failingElement{
						core.NewBaseElement("failing", nil, nil), "#: " + page.transaction, panics}))
					b := core.NewPipelineBuilder().SetLogger(slog.New(log)).SetSuppressProcessExceptions(true)
					for _, el := range elements {
						b.AddFlowElement(el)
					}
					p, err := b.Build()
					if err != nil {
						t.Fatal(err)
					}
					fd := p.CreateFlowData()
					fd.AddEvidence(PageEvidence, page.ID())
					fd.AddEvidence(field, page.transaction[5:7])
					if sealed != "" {
						fd.AddEvidence(HumanConfidenceEvidence, sealed)
					}
					if err := fd.Process(); err != nil {
						t.Fatal(err)
					}
					logged := ""
					for _, r := range log.all() {
						logged += recordText(r)
					}
					if !strings.Contains(logged, "#: "+strings.Repeat("*", len(page.transaction))) {
						t.Errorf("engine %d, element %d, %s, sealed %q, panics %t: the log is %q", whose, at, field, sealed, panics, logged)
					}
					p.Close()
				}
			}
		}
	}
}

// With two engines in the Pipeline, both License Keys are found before what the
// request holds, though that is a character of one of them.
func TestALogEntryHidesTheLicenseKeyOfEachEngine(t *testing.T) {
	const text = "mine OTHERKEY98765 and SECRET+KEY123"
	for _, keys := range [][]string{{"OTHERKEY98765", "SECRET+KEY123"}, {"SECRET+KEY123", "OTHERKEY98765"}} {
		for _, transaction := range []string{"9", "3", "K"} {
			log := &logRecorder{}
			b := core.NewPipelineBuilder().SetLogger(slog.New(log)).SetSuppressProcessExceptions(true)
			var engines []core.FlowElement
			for _, key := range keys {
				e, err := NewBuilder().
					SetResourceKey(testResourceKey).
					SetLicenseKey(key).
					SetDiscoveryState(&DiscoveryState{EvidenceKeys: sealedKeys,
						Products: map[string]ProductMeta{}}).
					SetHTTPClient(&http.Client{Transport: answeringTransport{err: errors.New("no route")}}).
					SetLogger(slog.New(&logRecorder{})).
					Build()
				if err != nil {
					t.Fatal(err)
				}
				engines = append(engines, e)
			}
			// The second is in a group of its own.
			p, err := b.AddFlowElement(engines[0]).
				AddParallel(engines[1], &failingElement{core.NewBaseElement("failing", nil, nil), text, false}).
				Build()
			if err != nil {
				t.Fatal(err)
			}
			fd := p.CreateFlowData()
			fd.AddEvidence("query.transaction", transaction)
			if err := fd.Process(); err != nil {
				t.Fatal(err)
			}
			logged := ""
			for _, r := range log.all() {
				logged += recordText(r)
			}
			if !strings.Contains(logged, "mine ************* and *************") {
				t.Errorf("keys %v, transaction %q: the log is %q", keys, transaction, logged)
			}
			p.Close()
		}
	}
}

// What is logged about a failed discovery is text, with the License Key hidden.
func TestAFailedDiscoveryIsLoggedAsText(t *testing.T) {
	log := &logRecorder{}
	own := &libraryError{503, "ECONN5", "sent SECRET+KEY123", nil}
	_, err := NewBuilder().
		SetResourceKey(testResourceKey).
		SetLicenseKey("SECRET+KEY123").
		SetHTTPClient(&http.Client{Transport: answeringTransport{err: own}}).
		SetLogger(slog.New(log)).
		Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	logged := 0
	for _, r := range log.all() {
		hidesKey(t, "a log entry", recordText(r))
		r.Attrs(func(a slog.Attr) bool {
			if a.Key == "error" {
				logged++
				if a.Value.Kind() != slog.KindString || !strings.Contains(a.Value.String(), "ECONN5") {
					t.Errorf("the entry holds %#v, want the error's text", a.Value.Any())
				}
			}
			return true
		})
	}
	if logged != 1 {
		t.Errorf("%d entries hold the error, want 1", logged)
	}
}

// Printing the engine or its builder hides the License Key.
func TestPrintingTheEngineHidesTheLicenseKey(t *testing.T) {
	b := NewBuilder().
		SetResourceKey(testResourceKey).
		SetLicenseKey("SECRET+KEY123").
		SetDiscoveryState(&DiscoveryState{EvidenceKeys: []string{},
			Products: map[string]ProductMeta{}})
	e, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{b, *b, e} {
		hidesKey(t, "the text", fmt.Sprintf("%v %+v %#v", value, value, value))
	}
}

// A value of the request is hidden in a null reason, and the Property beside it
// is as the cloud gave it.
func TestANullReasonHidesWhatTheRequestSent(t *testing.T) {
	const sealed = "q1Z-9_xK.sealed"
	for _, member := range []string{"humanconfidencesourcenullreason", "humanConfidenceSourceNullReason"} {
		r := newRedeemer(t, &cloudServer{jsonBody: `{"derived":{"humanconfidence":"High","humanconfidencesource":null,"` +
			member + `":"No value for ` + sealed + `."}}`}, "test-license", nil)
		fd := r.send(HumanConfidenceEvidence, sealed, PageEvidence, r.page().ID())
		wantSealed(t, fd, "Medium", "", "No value for "+strings.Repeat("*", len(sealed))+".")
	}
}

// A null reason leaves out a transaction the request has and didn't send, and
// everything outside the reason is as it came.
func TestANullReasonHidesWhatWasNotSent(t *testing.T) {
	for _, field := range []string{"query.transaction", "query.challenge", PageEvidence} {
		t.Run(field, func(t *testing.T) {
			server := &cloudServer{}
			r := newRedeemer(t, server, "test-license", nil)
			page := r.page()
			evidence := page.transaction
			if field == PageEvidence {
				evidence = page.ID()
			}
			server.jsonBody = fmt.Sprintf(`{"device":{"a":null,"anullreason":"Not with #%[1]s#.","b":"#%[1]s#"}}`,
				page.transaction)
			got := responseOf(t, r.send(field, evidence)).(*CloudRequestData).JSONResponse()
			want := fmt.Sprintf(`{"device":{"a":null,"anullreason":"Not with #%s#.","b":"#%s#"}}`,
				strings.Repeat("*", len(page.transaction)), page.transaction)
			if got != want {
				t.Errorf("got %s, want %s", got, want)
			}
		})
	}
}

// A null reason leaves out what another Cloud Request Engine of the Pipeline
// holds too, as a log entry does.
func TestANullReasonHidesWhatAnotherEngineHolds(t *testing.T) {
	server := &cloudServer{}
	first := newRedeemer(t, server, "test-license", nil)
	other := newRedeemer(t, &cloudServer{jsonBody: `{}`}, "OTHER+KEY123", nil)
	page := other.page()
	server.jsonBody = fmt.Sprintf(`{"device":{"a":null,"anullreason":"Not with #other+key123# or #%s#."}}`,
		page.transaction)
	p, err := core.NewPipelineBuilder().AddFlowElement(first.e).AddFlowElement(other.e).Build()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	fd := p.CreateFlowData()
	fd.AddEvidence(PageEvidence, page.ID())
	if err := processAndRead(fd); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf(`{"device":{"a":null,"anullreason":"Not with #%s# or #%s#."}}`,
		strings.Repeat("*", len("OTHER+KEY123")), strings.Repeat("*", len(page.transaction)))
	if got := responseOf(t, fd).(*CloudRequestData).JSONResponse(); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
