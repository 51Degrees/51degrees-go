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

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
)

const (
	testResource = "test-resource-key"
	testLicense  = "test-license-key"
)

// fakeCloud stands in for the cloud. It answers the four calls the example
// makes and keeps what it was sent.
type fakeCloud struct {
	server       *httptest.Server
	properties   []string
	passiveBody  string
	redeemStatus int
	redeemBody   string

	mu       sync.Mutex
	evidence url.Values
	redeemed url.Values
	// keysFailures is how many more times evidencekeys answers 503.
	keysFailures int
}

func newFakeCloud(t *testing.T, properties ...string) *fakeCloud {
	cloud := &fakeCloud{
		properties:   properties,
		passiveBody:  `{"derived":{"humanconfidencesource":"Passive","humanconfidence":"Medium"}}`,
		redeemStatus: http.StatusOK,
		redeemBody:   redeemAnswers[0].body,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/evidencekeys", func(w http.ResponseWriter, r *http.Request) {
		cloud.mu.Lock()
		fail := cloud.keysFailures > 0
		if fail {
			cloud.keysFailures--
		}
		cloud.mu.Unlock()
		if fail {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			io.WriteString(w, `{"error":"unavailable"}`)
			return
		}
		json.NewEncoder(w).Encode([]string{
			"header.user-agent", "header.Sec-CH-UA", "query.fod", "cookie.x"})
	})
	mux.HandleFunc("/api/v4/accessibleproperties", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("resource") != testResource {
			http.Error(w, "unknown key", http.StatusBadRequest)
			return
		}
		list := make([]map[string]string, 0)
		for _, name := range cloud.properties {
			list = append(list, map[string]string{"Name": name})
		}
		json.NewEncoder(w).Encode(map[string]any{"Products": map[string]any{
			"device": map[string]any{"Properties": list}}})
	})
	mux.HandleFunc("/api/v4/"+testResource+".json", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		cloud.mu.Lock()
		cloud.evidence = r.PostForm
		cloud.mu.Unlock()
		io.WriteString(w, cloud.passiveBody)
	})
	mux.HandleFunc("/api/v4/hc/redeem", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		cloud.mu.Lock()
		cloud.redeemed = r.PostForm
		cloud.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(cloud.redeemStatus)
		io.WriteString(w, cloud.redeemBody)
	})
	cloud.server = httptest.NewServer(mux)
	t.Cleanup(cloud.server.Close)
	return cloud
}

func (c *fakeCloud) config() config {
	return config{
		API:      c.server.URL + "/api/v4/",
		Resource: testResource,
		License:  testLicense,
	}
}

// startExample starts the example's handler against the fake cloud.
func startExample(t *testing.T, cloud *fakeCloud) *httptest.Server {
	t.Helper()
	handler := newExample(cloud.config(), cloud.server.Client(), io.Discard)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

func readBody(t *testing.T, response *http.Response) string {
	t.Helper()
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestPageHasKeysAndNoStore(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence", "HumanConfidenceSource")
	example := startExample(t, cloud)
	response, err := http.Get(example.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body := readBody(t, response)
	if response.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control is %q", response.Header.Get("Cache-Control"))
	}
	if !strings.Contains(body, `"`+testResource+`"`) ||
		!strings.Contains(body, `"`+cloud.config().API+`"`) {
		t.Error("the page lacks the Resource Key or the API base")
	}
	if strings.Contains(body, "__RESOURCE__") || strings.Contains(body, "__API__") {
		t.Error("the page still has a placeholder")
	}
	if strings.Contains(body, testLicense) {
		t.Error("the page holds the License Key")
	}
	if strings.Contains(body, contactUs) {
		t.Error("the page says the key lacks HumanConfidence when it has it")
	}
}

func TestPassiveSendsOnlyCloudHeaders(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	example := startExample(t, cloud)
	request, _ := http.NewRequest(http.MethodGet, example.URL+"/passive", nil)
	request.Header.Set("User-Agent", "test agent")
	request.Header.Set("Sec-CH-UA", `"Test";v="1"`)
	request.Header.Set("Authorization", "Bearer not-a-real-token")
	request.Header.Set("X-Other", "other")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	var answer map[string]any
	if err := json.Unmarshal([]byte(readBody(t, response)), &answer); err != nil {
		t.Fatal(err)
	}
	if answer["source"] != "Passive" || answer["humanConfidence"] != "Medium" {
		t.Errorf("the passive answer is %v", answer)
	}
	cloud.mu.Lock()
	defer cloud.mu.Unlock()
	if cloud.evidence.Get("user-agent") != "test agent" ||
		cloud.evidence.Get("sec-ch-ua") != `"Test";v="1"` {
		t.Errorf("the cloud's headers were not passed on, got %v", cloud.evidence)
	}
	for name := range cloud.evidence {
		if name != "user-agent" && name != "sec-ch-ua" && name != "client-ip" {
			t.Errorf("%s was passed on but is not in the cloud's list", name)
		}
	}
	if cloud.evidence.Get("client-ip") != "127.0.0.1" {
		t.Errorf("client-ip is %q", cloud.evidence.Get("client-ip"))
	}
}

// passiveAnswer calls /passive and returns the decoded answer.
func passiveAnswer(t *testing.T, example *httptest.Server) map[string]any {
	t.Helper()
	response, err := http.Get(example.URL + "/passive")
	if err != nil {
		t.Fatal(err)
	}
	var answer map[string]any
	if err := json.Unmarshal([]byte(readBody(t, response)), &answer); err != nil {
		t.Fatal(err)
	}
	return answer
}

// The answer for a key without the properties has a null source and a null
// level, and the example reports neither rather than making one up.
func TestPassiveWithoutTheSourceReportsNone(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	cloud.passiveBody = `{"derived":{` +
		`"humanconfidence":null,"humanconfidencenullreason":"Not in this key.",` +
		`"humanconfidencesource":null,` +
		`"humanconfidencesourcenullreason":"Not in this key."}}`
	example := startExample(t, cloud)
	answer := passiveAnswer(t, example)
	if _, failed := answer["error"]; failed {
		t.Fatalf("the passive answer is an error, %v", answer)
	}
	if answer["source"] != nil || answer["humanConfidence"] != nil {
		t.Errorf("the passive answer is %v, want no source and no level", answer)
	}
}

func TestPassiveAsksForTheHeadersAgainAfterAFailure(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	cloud.keysFailures = 1
	example := startExample(t, cloud)
	first := passiveAnswer(t, example)
	if message, _ := first["error"].(string); !strings.Contains(message, "HTTP 503") {
		t.Errorf("the first answer is %v, want an error with HTTP 503", first)
	}
	second := passiveAnswer(t, example)
	if second["source"] != "Passive" || second["humanConfidence"] != "Medium" {
		t.Errorf("the second answer is %v", second)
	}
}

// redeemAnswers are the answers hc/redeem gives, one for each status. Each
// is HTTP 200 but unconfirmed, which is 503. humanConfidence is in every
// answer, and is Medium unless the status is success.
var redeemAnswers = []struct {
	status int
	body   string
}{
	{http.StatusOK, `{"humanConfidence":"High","status":"success",` +
		`"verifiedAt":"2026-11-28T09:00:00Z","secondsSinceVerified":2}`},
	{http.StatusOK, `{"humanConfidence":"Medium","status":"expired",` +
		`"verifiedAt":"2026-11-28T09:00:00Z","secondsSinceVerified":11}`},
	{http.StatusOK, `{"humanConfidence":"Medium","status":"replayed"}`},
	{http.StatusOK, `{"humanConfidence":"Medium","status":"unreadable"}`},
	{http.StatusServiceUnavailable,
		`{"humanConfidence":"Medium","status":"unconfirmed"}`},
}

// postRedeem posts form to the example's /redeem and returns the status
// code and body, with the fields the cloud was sent.
func postRedeem(t *testing.T, cloud *fakeCloud,
	form url.Values) (int, string, url.Values) {
	t.Helper()
	example := startExample(t, cloud)
	response, err := http.PostForm(example.URL+"/redeem", form)
	if err != nil {
		t.Fatal(err)
	}
	body := readBody(t, response)
	cloud.mu.Lock()
	defer cloud.mu.Unlock()
	return response.StatusCode, body, cloud.redeemed
}

// Each answer reaches the page with the cloud's status code and body
// unchanged, and the cloud is sent the sealed result under both names,
// with the License Key.
func TestRedeemPassesTheAnswerOn(t *testing.T) {
	for _, answer := range redeemAnswers {
		cloud := newFakeCloud(t, "HumanConfidence")
		cloud.redeemStatus = answer.status
		cloud.redeemBody = answer.body
		code, body, sent := postRedeem(t, cloud,
			url.Values{"sealedResult": {"sealed-result"}})
		if code != answer.status || body != answer.body {
			t.Errorf("redeem gave %d %q, want %d %q",
				code, body, answer.status, answer.body)
		}
		if sent.Get("sealedResult") != "sealed-result" ||
			sent.Get("value") != "sealed-result" ||
			sent.Get("license") != testLicense {
			t.Errorf("the cloud was not sent the sealed result under both "+
				"names and the License Key, got %v", fieldNames(sent))
		}
	}
}

// A page served before sealedResult sends value, and the cloud still gets
// the sealed result under both names.
func TestRedeemReadsValueFromAnEarlierPage(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	_, _, sent := postRedeem(t, cloud,
		url.Values{"value": {"sealed-result"}})
	if sent.Get("sealedResult") != "sealed-result" ||
		sent.Get("value") != "sealed-result" {
		t.Errorf("the cloud was not sent the sealed result under both "+
			"names, got %v", fieldNames(sent))
	}
}

// sealedResult wins when the page sends both names, and an empty
// sealedResult counts as not sent.
func TestRedeemPrefersSealedResult(t *testing.T) {
	for _, test := range []struct {
		form url.Values
		want string
	}{
		{url.Values{"sealedResult": {"current"}, "value": {"earlier"}},
			"current"},
		{url.Values{"sealedResult": {""}, "value": {"earlier"}},
			"earlier"},
	} {
		cloud := newFakeCloud(t, "HumanConfidence")
		_, _, sent := postRedeem(t, cloud, test.form)
		if sent.Get("sealedResult") != test.want ||
			sent.Get("value") != test.want {
			t.Errorf("a page sending %v gave the cloud %q and %q, want %q",
				fieldNames(test.form), sent.Get("sealedResult"),
				sent.Get("value"), test.want)
		}
	}
}

// fieldNames gives the names in form, without their values, for a failure
// message.
func fieldNames(form url.Values) []string {
	names := make([]string, 0, len(form))
	for name := range form {
		names = append(names, name)
	}
	return names
}

// The page posts the sealed result as sealedResult. Nothing else checks
// this, because the server also reads value.
func TestPagePostsSealedResult(t *testing.T) {
	if !strings.Contains(page, `body.set("sealedResult", sealedResult)`) {
		t.Error("the page does not post sealedResult")
	}
	if strings.Contains(page, `body.set("value"`) {
		t.Error("the page still posts value")
	}
}

// jsFunction gives the source of the named function in the page, from
// "function name(" to its closing brace. The functions it reads hold no
// brace in a string.
func jsFunction(t *testing.T, name string) string {
	t.Helper()
	start := strings.Index(page, "function "+name+"(")
	if start < 0 {
		t.Fatalf("the page has no function %s", name)
	}
	depth := 0
	for i := start; i < len(page); i++ {
		switch page[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return page[start : i+1]
			}
		}
	}
	t.Fatalf("the page's function %s has no closing brace", name)
	return ""
}

// shownRow is what the page's redeemShown gives for an answer.
type shownRow struct {
	Redeemed bool   `json:"redeemed"`
	Detail   string `json:"detail"`
	Level    string `json:"level"`
}

// pageScript runs the page's functions that decide the redeem row over
// each body read from standard input, a JSON array of strings, and writes
// what redeemShown gives for each as a JSON array.
const pageScript = `
var bodies = JSON.parse(require("fs").readFileSync(0, "utf8"));
process.stdout.write(JSON.stringify(bodies.map(function (body) {
  return redeemShown(parseAnswer(body));
})));
`

// The page shows a level only when the redeem succeeded. This runs the
// page's own functions under Node over every shape of answer: each status
// the cloud gives, the answers of earlier cloud releases, an answer with
// both status and result, the cloud's errors list, the example server's
// own error, and an answer that is empty or isn't a JSON object. Without
// node on the PATH the test skips.
func TestPageShowsALevelOnlyOnSuccess(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on the PATH, so the page's script can't run " +
			"and this test is skipped.")
	}
	noLevel := func(detail string) shownRow {
		return shownRow{false, detail, "no level"}
	}
	tests := []struct {
		body string
		want shownRow
	}{
		{redeemAnswers[0].body,
			shownRow{true, "redeemed 2 s after the check", "High"}},
		{redeemAnswers[1].body, noLevel("expired")},
		{redeemAnswers[2].body, noLevel("replayed")},
		{redeemAnswers[3].body, noLevel("unreadable")},
		{redeemAnswers[4].body, noLevel("unconfirmed")},
		{`{"humanConfidence":"Medium","status":"success"}`,
			shownRow{true, "redeemed", "Medium"}},
		// The answers of earlier cloud releases.
		{`{"humanConfidence":"Low","secondsSinceVerified":3}`,
			shownRow{true, "redeemed 3 s after the check", "Low"}},
		{`{"result":"replayed"}`, noLevel("replayed")},
		{`{"humanConfidence":"Medium","result":"expired"}`,
			noLevel("expired")},
		{`{"humanConfidence":"Medium","status":"unreadable",` +
			`"result":"unreadable"}`, noLevel("unreadable")},
		// Errors.
		{`{"errors":["No License Key."]}`, noLevel("No License Key.")},
		{`{"error":"The service doesn't redeem Human Confidence."}`,
			noLevel("The service doesn't redeem Human Confidence.")},
		// Answers that aren't a JSON object, or hold nothing.
		{``, noLevel("no answer")},
		{`<html><body>503 Service Unavailable</body></html>`,
			noLevel("no answer")},
		{`null`, noLevel("no answer")},
		{`"text"`, noLevel("no answer")},
		{`{}`, noLevel("no answer")},
	}
	script := `"use strict";` + "\n"
	for _, name := range []string{
		"parseAnswer", "outcome", "errorText", "redeemShown"} {
		script += jsFunction(t, name) + "\n"
	}
	bodies := make([]string, len(tests))
	for i, test := range tests {
		bodies[i] = test.body
	}
	input, err := json.Marshal(bodies)
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(node, "-e", script+pageScript)
	command.Stdin = bytes.NewReader(input)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		t.Fatalf("node failed, %v: %s", err, stderr.String())
	}
	var got []shownRow
	if err := json.Unmarshal(output, &got); err != nil {
		t.Fatalf("node gave %q, %v", output, err)
	}
	if len(got) != len(tests) {
		t.Fatalf("node gave %d rows for %d answers", len(got), len(tests))
	}
	for i, test := range tests {
		if got[i] != test.want {
			t.Errorf("the page shows %+v for %q, want %+v",
				got[i], test.body, test.want)
		}
	}
}

func TestRedeemNotFoundSaysServiceDoesNotRedeem(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	cloud.redeemStatus = http.StatusNotFound
	cloud.redeemBody = "not found"
	example := startExample(t, cloud)
	response, err := http.PostForm(example.URL+"/redeem",
		url.Values{"sealedResult": {"sealed-result"}})
	if err != nil {
		t.Fatal(err)
	}
	var answer map[string]string
	if err := json.Unmarshal([]byte(readBody(t, response)), &answer); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(answer["error"], "doesn't redeem Human Confidence") {
		t.Errorf("the error is %q", answer["error"])
	}
}

func TestMissingPropertyLinksToContactUs(t *testing.T) {
	cloud := newFakeCloud(t, "BrowserName")
	var console strings.Builder
	handler := newExample(cloud.config(), cloud.server.Client(), &console)
	example := httptest.NewServer(handler)
	defer example.Close()
	response, err := http.Get(example.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body := readBody(t, response)
	if !strings.Contains(body, contactUs) {
		t.Error("the page does not link to contact us")
	}
	if !strings.Contains(console.String(), contactUs) {
		t.Error("the console does not link to contact us")
	}
	if !strings.Contains(contactUs, "utm_campaign=51degrees-go") ||
		!strings.Contains(contactUs, "utm_content=human-confidence") {
		t.Errorf("the contact link is not tagged, %s", contactUs)
	}
}

// taggedLink is the form every link to the website takes. It has the five
// parameters in order, with the repository as the campaign and the example
// as the content.
var taggedLink = regexp.MustCompile(`^https://51degrees\.com/[^?]*` +
	`\?utm_source=(github|code)&utm_medium=(readme|example)` +
	`&utm_campaign=51degrees-go&utm_content=human-confidence` +
	`&utm_term=[a-z0-9][a-z0-9._-]*$`)

// websiteLink finds the links to the website in a file.
var websiteLink = regexp.MustCompile(`https://51degrees\.com[^\s"')>]*`)

func TestLinksAreTagged(t *testing.T) {
	for _, name := range []string{"README.md", "main.go", "page.html"} {
		text, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, link := range websiteLink.FindAllString(string(text), -1) {
			if !taggedLink.MatchString(link) {
				t.Errorf("%s has a link without the five tags, %s", name, link)
			}
		}
	}
}

func TestDefaultPort(t *testing.T) {
	none := func(string) string { return "" }
	if port := listenPort(none); port != "5151" {
		t.Errorf("the default port is %s", port)
	}
	set := func(name string) string {
		if name == "PORT" {
			return "6000"
		}
		return ""
	}
	if port := listenPort(set); port != "6000" {
		t.Errorf("PORT gave %s", port)
	}
}

func TestEndpoint(t *testing.T) {
	cfg := loadConfig(func(string) string { return "" })
	if cfg.API != "https://cloud.51degrees.com/api/v4/" {
		t.Errorf("the default endpoint is %s", cfg.API)
	}
	cfg = loadConfig(func(name string) string {
		if name == "_51DEGREES_CLOUD_ENDPOINT" {
			return "https://cloud.example.com/api/v4"
		}
		return ""
	})
	if cfg.API != "https://cloud.example.com/api/v4/" {
		t.Errorf("the endpoint is %s", cfg.API)
	}
}
