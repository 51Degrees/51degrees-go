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
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/derivedproperty"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

const (
	testResource = "test-resource-key"
	testLicense  = "test-license-key"
)

// fakeCloud stands in for the cloud. It answers the calls the Cloud Request
// Engine makes and keeps what it was sent. Its JSON call answers a sealed
// result as the cloud does: 200 for every status. On success it gives the
// sealed Value and HumanConfidenceSource Active. On any other status it
// gives Medium, and HumanConfidenceSource null with the reason for the
// status. A sealed result named sealed-<Value> redeems once, and only with
// the License Key and a transaction, and is replayed after that.
// sealed-expired and sealed-unconfirmed give those statuses, and anything
// else is unreadable.
type fakeCloud struct {
	server      *httptest.Server
	properties  []string
	passiveBody string
	// jsonStatus and jsonBody, where set, replace the JSON call's answer.
	jsonStatus int
	jsonBody   string

	mu       sync.Mutex
	evidence url.Values
	redeemed map[string]bool
	// hcRedeemCalls counts calls to hc/redeem, which the example never makes.
	hcRedeemCalls int
	// keysFailures is how many more times evidencekeys answers 503.
	keysFailures int
}

func newFakeCloud(t *testing.T, properties ...string) *fakeCloud {
	cloud := &fakeCloud{
		properties:  properties,
		passiveBody: `{"derived":{"humanconfidencesource":"Passive","humanconfidence":"Medium"}}`,
		redeemed:    map[string]bool{},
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
		if r.FormValue("resource") != testResource {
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
	mux.HandleFunc("/api/v4/json", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		cloud.mu.Lock()
		cloud.evidence = r.PostForm
		status, body := cloud.jsonStatus, cloud.jsonBody
		cloud.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if status != 0 {
			w.WriteHeader(status)
			io.WriteString(w, body)
			return
		}
		sealed := r.PostForm.Get("humanconfidence")
		if sealed == "" {
			io.WriteString(w, cloud.passiveBody)
			return
		}
		value, outcome := cloud.redeem(sealed, r.PostForm.Get("license"),
			r.PostForm.Get("transaction"))
		if outcome == "success" {
			io.WriteString(w, `{"derived":{"humanconfidencesource":"Active",`+
				`"humanconfidence":"`+value+`"}}`)
			return
		}
		io.WriteString(w, `{"derived":{"humanconfidence":"Medium",`+
			`"humanconfidencesource":null,"humanconfidencesourcenullreason":"`+
			statusReasons[outcome]+`"}}`)
	})
	mux.HandleFunc("/api/v4/hc/redeem", func(w http.ResponseWriter, r *http.Request) {
		cloud.mu.Lock()
		cloud.hcRedeemCalls++
		cloud.mu.Unlock()
		http.Error(w, "not expected", http.StatusTeapot)
	})
	cloud.server = httptest.NewServer(mux)
	t.Cleanup(cloud.server.Close)
	return cloud
}

// statusReasons are the cloud's null reasons for HumanConfidenceSource for
// each status but success.
var statusReasons = map[string]string{
	"expired":     "No value: the sealed result expired. Redeem it within 10 seconds of it being made.",
	"replayed":    "No value: the sealed result was replayed. Each one redeems once, so get a new one from the page.",
	"unreadable":  "No value: the sealed result was unreadable. Send it exactly as the page received it, with its transaction.",
	"unconfirmed": "No value: the redemption was unconfirmed. Try again.",
}

// redeem gives the Value and status the cloud gives for sealed, which needs
// the License Key and a transaction.
func (c *fakeCloud) redeem(sealed, license, transaction string) (string, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	level, ok := strings.CutPrefix(sealed, "sealed-")
	if !ok || license != testLicense || transaction == "" {
		return "Medium", "unreadable"
	}
	switch level {
	case "High", "Medium", "Low":
		if c.redeemed[sealed] {
			return "Medium", "replayed"
		}
		c.redeemed[sealed] = true
		return level, "success"
	case "expired", "unconfirmed":
		return "Medium", level
	}
	return "Medium", "unreadable"
}

func (c *fakeCloud) config() config {
	return config{
		API:      c.server.URL + "/api/v4/",
		Resource: testResource,
		License:  testLicense,
	}
}

// startExample starts the example against the fake cloud.
func startExample(t *testing.T, cloud *fakeCloud) *httptest.Server {
	t.Helper()
	return startExampleWith(t, cloud, cloud.config())
}

func startExampleWith(t *testing.T, cloud *fakeCloud, cfg config) *httptest.Server {
	t.Helper()
	e, err := newExample(cfg, cloud.server.Client(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	server := httptest.NewServer(e)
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
	if !strings.Contains(body, `"`+cloud.config().API+testResource+`.js?transaction=`) {
		t.Error("the page lacks the script address with its transaction")
	}
	if pageIDIn(t, body) == "" {
		t.Error("the page lacks its page id")
	}
	if strings.Contains(body, "__SCRIPT__") || strings.Contains(body, "__PAGE__") {
		t.Error("the page still has a placeholder")
	}
	if strings.Contains(body, testLicense) {
		t.Error("the page holds the License Key")
	}
	if strings.Contains(body, contactUs) {
		t.Error("the page says the key lacks HumanConfidence when it has it")
	}
}

// passiveAnswer calls /passive and returns the decoded answer.
func passiveAnswer(t *testing.T, example *httptest.Server) reading {
	t.Helper()
	response, err := http.Get(example.URL + "/passive")
	if err != nil {
		t.Fatal(err)
	}
	var answer reading
	if err := json.Unmarshal([]byte(readBody(t, response)), &answer); err != nil {
		t.Fatal(err)
	}
	return answer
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
	var answer reading
	if err := json.Unmarshal([]byte(readBody(t, response)), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Source.Text != "Passive" || answer.HumanConfidence != (cell{"Medium", "part"}) {
		t.Errorf("the passive answer is %+v", answer)
	}
	cloud.mu.Lock()
	defer cloud.mu.Unlock()
	if cloud.evidence.Get("user-agent") != "test agent" ||
		cloud.evidence.Get("sec-ch-ua") != `"Test";v="1"` {
		t.Errorf("the cloud's headers were not passed on, got %v", cloud.evidence)
	}
	for name := range cloud.evidence {
		switch name {
		case "user-agent", "sec-ch-ua", "client-ip", "resource", "license":
		default:
			t.Errorf("%s was passed on but is not in the cloud's list", name)
		}
	}
	if cloud.evidence.Get("client-ip") != "127.0.0.1" {
		t.Errorf("client-ip is %q", cloud.evidence.Get("client-ip"))
	}
}

// The answer for a key without the properties has a null source and a null
// level, each with a reason, and the page is given the reasons, as for any
// other Property with no value, rather than a value made up.
func TestPassiveWithoutTheSourceShowsTheReason(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	cloud.passiveBody = `{"derived":{` +
		`"humanconfidence":null,"humanconfidencenullreason":"Not in this key.",` +
		`"humanconfidencesource":null,` +
		`"humanconfidencesourcenullreason":"Nor this."}}`
	example := startExample(t, cloud)
	want := reading{cell{"Nor this.", "none"}, cell{"Not in this key.", "none"}}
	if answer := passiveAnswer(t, example); answer != want {
		t.Errorf("the passive answer is %+v, want %+v", answer, want)
	}
}

// The Evidence keys are asked for when the Pipeline is built, and again by
// the next request after a failure. While the cloud still fails, the two
// Properties have no value, and the page shows the reason the Pipeline gives.
func TestPassiveAsksForTheHeadersAgainAfterAFailure(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	cloud.keysFailures = 2
	example := startExample(t, cloud)
	first := passiveAnswer(t, example)
	if !strings.Contains(first.HumanConfidence.Text, "cloud request failed") {
		t.Errorf("the first answer is %+v, want the reason a failed request gives", first)
	}
	second := passiveAnswer(t, example)
	if second.Source.Text != "Passive" || second.HumanConfidence.Text != "Medium" {
		t.Errorf("the second answer is %+v", second)
	}
}

// pageIDRE finds the page id the server put in the page.
var pageIDRE = regexp.MustCompile(`var PAGE = "([A-Za-z0-9_-]*)";`)

// pageIDIn gives the page id in a page's body.
func pageIDIn(t *testing.T, body string) string {
	t.Helper()
	m := pageIDRE.FindStringSubmatch(body)
	if m == nil {
		t.Fatal("the page holds no page id")
	}
	return m[1]
}

// openPage loads the page, as the browser does, and gives its page id.
func openPage(t *testing.T, example *httptest.Server) string {
	t.Helper()
	response, err := http.Get(example.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	return pageIDIn(t, readBody(t, response))
}

// redeemAnswer opens a page, posts a sealed result with its page id to
// /redeem as the page does, and decodes what comes back.
func redeemAnswer(t *testing.T, example *httptest.Server, sealed string) reading {
	t.Helper()
	return redeemFrom(t, example, openPage(t, example), sealed)
}

// redeemFrom posts a sealed result with the page id to /redeem, and decodes
// what comes back.
func redeemFrom(t *testing.T, example *httptest.Server, pageID, sealed string) reading {
	t.Helper()
	response, err := http.PostForm(example.URL+"/redeem",
		url.Values{"humanconfidence": {sealed}, "humanconfidencepage": {pageID}})
	if err != nil {
		t.Fatal(err)
	}
	var got reading
	if err := json.Unmarshal([]byte(readBody(t, response)), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

var active = cell{"Active", "pass"}

// notRedeemed is what the page shows where a sealed result wasn't
// redeemed: the reason in the source cell, and Medium.
func notRedeemed(reason string) reading {
	return reading{cell{reason, "none"}, cell{"Medium", "part"}}
}

// The cloud answers every status with 200 through the JSON call, and with
// Medium for every one but success. The page is shown the two Properties.
func TestRedeemShowsTheTwoProperties(t *testing.T) {
	for _, test := range []struct {
		sealed string
		want   reading
	}{
		{"sealed-High", reading{active, cell{"High", "pass"}}},
		{"sealed-Low", reading{active, cell{"Low", "fail"}}},
		{"sealed-Medium", reading{active, cell{"Medium", "part"}}},
		{"sealed-expired", notRedeemed(statusReasons["expired"])},
		{"sealed-unconfirmed", notRedeemed(statusReasons["unconfirmed"])},
		{"not a sealed result", notRedeemed(statusReasons["unreadable"])},
	} {
		cloud := newFakeCloud(t, "HumanConfidence")
		example := startExample(t, cloud)
		want := test.want
		if got := redeemAnswer(t, example, test.sealed); got != want {
			t.Errorf("%s shows %+v, want %+v", test.sealed, got, want)
		}
	}
}

// The page's id works once, so sending the same sealed result again from
// the page gives Medium, and says no transaction is kept for the page.
func TestRedeemTwiceGivesMedium(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	example := startExample(t, cloud)
	pageID := openPage(t, example)
	if got := redeemFrom(t, example, pageID, "sealed-High"); got != (reading{active, cell{"High", "pass"}}) {
		t.Errorf("the first time shows %+v", got)
	}
	if got := redeemFrom(t, example, pageID, "sealed-High"); got != notRedeemed(msgNoTransaction) {
		t.Errorf("the second time shows %+v", got)
	}
}

const msgNoTransaction = "No value: no transaction is kept for this page. " +
	"Send the sealed result once, with its page id, to the server that served the page."

// The example never redeems a sealed result itself. It adds it to the Flow
// Data as Evidence, and the Cloud Request Engine sends it in the JSON call
// with the License Key and the transaction it kept for the page, so nothing
// calls hc/redeem. The page id is never sent to the cloud.
func TestTheCloudRequestEngineRedeems(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	example := startExample(t, cloud)
	redeemAnswer(t, example, "sealed-High")
	cloud.mu.Lock()
	defer cloud.mu.Unlock()
	if cloud.hcRedeemCalls != 0 {
		t.Errorf("hc/redeem was called %d times", cloud.hcRedeemCalls)
	}
	if cloud.evidence.Get("humanconfidence") != "sealed-High" ||
		cloud.evidence.Get("license") != testLicense {
		t.Errorf("the JSON call did not carry the sealed result and the License Key, %v",
			cloud.evidence)
	}
	if cloud.evidence.Get("transaction") == "" || cloud.evidence.Has("humanconfidencepage") {
		t.Errorf("the JSON call carried no transaction, or the page id, %v", cloud.evidence)
	}
}

func TestRedeemWithoutALicenseKeyGivesMedium(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	cfg := cloud.config()
	cfg.License = ""
	example := startExampleWith(t, cloud, cfg)
	if got := redeemAnswer(t, example, "sealed-High"); got != notRedeemed("No value: the Cloud "+
		"Request Engine has no License Key. Give it a License Key valid for Human Confidence.") {
		t.Errorf("redeeming with no License Key shows %+v", got)
	}
}

// A JSON call that fails still gives Medium, and the reason, as the Human
// Confidence Engine does for any sealed result that wasn't redeemed.
func TestRedeemWhenTheCloudFailsGivesMedium(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	cloud.jsonStatus, cloud.jsonBody = http.StatusInternalServerError, `{"error":"broken"}`
	example := startExample(t, cloud)
	if got := redeemAnswer(t, example, "sealed-High"); got != notRedeemed("No value: the request "+
		"to the remote server failed or timed out. Check the connection to the remote server and try again.") {
		t.Errorf("a failed call shows %+v", got)
	}
}

// Each cell shows the Property's value, or the reason it has none.
func TestShownProperty(t *testing.T) {
	data := derivedproperty.NewData()
	data.Set("HumanConfidence", engines.NewAspectPropertyValue("Low"))
	data.Set("HumanConfidenceSource", engines.NoValue[string]("Not in this key."))
	if got := shownProperty(data, "HumanConfidence", ""); got != (cell{"Low", "fail"}) {
		t.Errorf("a value shows %+v", got)
	}
	if got := shownProperty(data, "HumanConfidenceSource", ""); got != (cell{"Not in this key.", "none"}) {
		t.Errorf("no value shows %+v", got)
	}
	empty := derivedproperty.NewData()
	if got := shownProperty(empty, "HumanConfidence", ""); got != (cell{"not returned", "none"}) {
		t.Errorf("a missing Property shows %+v", got)
	}
	if got := shownProperty(empty, "HumanConfidence", "HTTP 500"); got != (cell{"HTTP 500", "fail"}) {
		t.Errorf("a missing Property after a failure shows %+v", got)
	}
	data.Set("HumanConfidenceSource", engines.NewAspectPropertyValue("Passive"))
	if got := shownProperty(data, "HumanConfidenceSource", ""); got != (cell{"Passive", "none"}) {
		t.Errorf("Passive shows %+v", got)
	}
}

func TestMissingPropertyLinksToContactUs(t *testing.T) {
	cloud := newFakeCloud(t, "BrowserName")
	var console strings.Builder
	e, err := newExample(cloud.config(), cloud.server.Client(), &console)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	example := httptest.NewServer(e)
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

// With no Resource Key, the console says a Resource Key is needed, names the
// variable to set, links to where one is created and to contact us, and ends
// with the page's Find out more links.
func TestNoResourceKeySaysWhereToGetOne(t *testing.T) {
	var console strings.Builder
	writeNoResourceKey(&console)
	output := console.String()
	for _, want := range []string{"_51DEGREES_RESOURCE_KEY", configuratorURL, contactUs} {
		if !strings.Contains(output, want) {
			t.Errorf("the console lacks %q:\n%s", want, output)
		}
	}
	at := strings.LastIndex(output, "Find out more")
	if at < 0 || !strings.Contains(output[at:], "https://github.com/51Degrees/51degrees-go") {
		t.Errorf("the console does not end with Find out more:\n%s", output)
	}
	for _, link := range websiteLink.FindAllString(output, -1) {
		if !taggedLink.MatchString(link) {
			t.Errorf("the console has a link without the five tags, %s", link)
		}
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
