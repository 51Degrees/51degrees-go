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
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/derivedproperty"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

const (
	testResource = "test-resource-key"
	testLicense  = "test-license-key"
)

// fakeCloud stands in for the cloud. It answers the calls the Cloud Request
// Engine makes and keeps what it was sent. Its JSON call answers a sealed
// result as the cloud does: 200 for every status. On success it gives
// HumanConfidence the sealed Value and HumanConfidenceSource the source the
// sealed result carries, Passive where its name ends in -passive and Active
// otherwise. On any other status it gives HumanConfidence Medium and
// HumanConfidenceSource null, with a null reason that names the status. A
// sealed result named sealed-<Value> redeems once and is replayed after that.
// sealed-expired and sealed-unconfirmed give those statuses, and anything
// else is unreadable. A sealed result redeems only with the transaction it
// was made with, which is the one in the address the page loaded the client
// script from.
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
	// madeWith is the transaction each sealed result was made with.
	madeWith map[string]string
	// jsonCalls counts the JSON calls, and sealedSends those that held a
	// sealed result.
	jsonCalls, sealedSends int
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
		madeWith:    map[string]string{},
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
		cloud.jsonCalls++
		if r.PostForm.Has("humanconfidence") {
			cloud.sealedSends++
		}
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
		io.WriteString(w, cloud.redeem(sealed, r.PostForm.Get("license"),
			r.PostForm.Get("transaction")))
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

// redeem gives the cloud's answer for sealed, which needs the License Key and
// the transaction the sealed result was made with.
func (c *fakeCloud) redeem(sealed, license, transaction string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	failed := func(status string) string {
		return `{"derived":{"humanconfidence":"Medium","humanconfidencesource":null,` +
			`"humanconfidencesourcenullreason":"` + nullReason(status) + `"}}`
	}
	name, ok := strings.CutPrefix(sealed, "sealed-")
	if !ok || license != testLicense || transaction != c.madeWith[sealed] {
		return failed("unreadable")
	}
	level, passive := strings.CutSuffix(name, "-passive")
	switch level {
	case "High", "Medium", "Low":
		if c.redeemed[sealed] {
			return failed("replayed")
		}
		c.redeemed[sealed] = true
		source := "Active"
		if passive {
			source = "Passive"
		}
		return `{"derived":{"humanconfidencesource":"` + source +
			`","humanconfidence":"` + level + `"}}`
	case "expired", "unconfirmed":
		return failed(level)
	}
	return failed("unreadable")
}

// nullReasons are the null reasons the cloud gives for a sealed result that
// did not redeem, by status, recorded from its answers. The example never
// holds this text, as it is the cloud's own.
var nullReasons = map[string]string{
	"expired":     "No value: the sealed result expired. Redeem it within 10 seconds of it being made.",
	"replayed":    "No value: the sealed result was replayed. Each one redeems once, so get a new one from the page.",
	"unreadable":  "No value: the sealed result was unreadable. Send it exactly as the page received it, with its transaction.",
	"unconfirmed": "No value: the redemption was unconfirmed. Try again.",
}

// nullReason is the null reason the fake cloud gives for a sealed result that
// did not redeem with status.
func nullReason(status string) string { return nullReasons[status] }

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
	script, page := pageValues(t, body)
	if !strings.HasPrefix(script, cloud.config().API+testResource+".js?transaction=") {
		t.Errorf("the client script address is %q", script)
	}
	if page == "" || strings.Contains(script, page) {
		t.Errorf("the page id is %q, or the script address holds it", page)
	}
	if strings.Contains(body, "__SCRIPT__") || strings.Contains(body, "__PAGE__") {
		t.Error("the page still has a placeholder")
	}
	if strings.Contains(body, testLicense) {
		t.Error("the page holds the License Key")
	}
	if strings.Contains(body, "contact-us") {
		t.Error("the page says the key lacks HumanConfidence when it has it")
	}
}

// The page's own code always sends humanconfidence and humanconfidencepage
// back to the server, and never reads HumanConfidenceSource to decide
// whether to.
// See https://github.com/51Degrees/specifications/blob/7a9ec10/pipeline-specification/features/human-confidence.md#when-humanconfidence-arrives-sealed
func TestPageAlwaysSendsTheSealedResultBack(t *testing.T) {
	for _, want := range []string{
		`body.set("humanconfidence", value);`,
		`body.set("humanconfidencepage", PAGE);`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not send %s", want)
		}
	}
	script := page[strings.Index(page, "<script>"):]
	// The source may be shown, but no condition reads it, nor is it kept to
	// read later.
	decides := regexp.MustCompile(`\b(if|while)\b[^;{]*humanconfidencesource|\?[^;{]*humanconfidencesource|` +
		`humanconfidencesource[^;{]*(===|!==|==|!=)|=\s*[\w.]*humanconfidencesource\s*;`)
	if found := decides.FindString(script); found != "" {
		t.Errorf("the page decides on HumanConfidenceSource: %s", found)
	}
	// The sealed result is sent once the client script completes, with no
	// return statement before it. Text such as "not returned" is not one.
	complete := script[strings.Index(script, "window.fod.complete("):]
	returns := regexp.MustCompile(`\breturn\b`)
	if before, _, ok := strings.Cut(complete, "redeem(value)"); !ok || returns.MatchString(before) {
		t.Error("the page's complete handler can return before it sends the sealed result")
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

var (
	scriptPattern = regexp.MustCompile(`var SCRIPT = "([^"]*)";`)
	pagePattern   = regexp.MustCompile(`var PAGE = "([^"]*)";`)
)

// pageValues gives the client script address and the page id a page holds.
func pageValues(t *testing.T, body string) (string, string) {
	t.Helper()
	script, page := scriptPattern.FindStringSubmatch(body), pagePattern.FindStringSubmatch(body)
	if script == nil || page == nil {
		t.Fatal("the page holds no client script address or page id")
	}
	return script[1], page[1]
}

// loadPage loads the page, and gives its page id and the transaction its
// client script address carries.
func loadPage(t *testing.T, example *httptest.Server) (string, string) {
	t.Helper()
	response, err := http.Get(example.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	script, page := pageValues(t, readBody(t, response))
	u, err := url.Parse(script)
	if err != nil {
		t.Fatal(err)
	}
	return page, u.Query().Get("transaction")
}

// redeemAnswer loads a page, has the cloud make sealed for it as the client
// script does, and posts it to /redeem as the page does.
func redeemAnswer(t *testing.T, cloud *fakeCloud, example *httptest.Server, sealed string) reading {
	t.Helper()
	page, transaction := loadPage(t, example)
	cloud.mu.Lock()
	cloud.madeWith[sealed] = transaction
	cloud.mu.Unlock()
	return redeemOnPage(t, example, sealed, page)
}

// redeemOnPage posts sealed to /redeem with the page id page, and decodes
// what comes back.
func redeemOnPage(t *testing.T, example *httptest.Server, sealed, page string) reading {
	t.Helper()
	response, err := http.PostForm(example.URL+"/redeem",
		url.Values{"humanconfidence": {sealed}, "humanconfidencepage": {page}})
	if err != nil {
		t.Fatal(err)
	}
	var got reading
	if err := json.Unmarshal([]byte(readBody(t, response)), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

var (
	active  = cell{"Active", "pass"}
	passive = cell{"Passive", "none"}
	medium  = cell{"Medium", "part"}
)

// notRedeemed is what the page shows for HumanConfidenceSource where the
// sealed result was not redeemed, being the message the Pipeline gives.
func notRedeemed(message string) cell { return cell{message, "none"} }

// The cloud answers every status with 200 through the JSON call. On success
// the page is shown the Value and the source the sealed result carries. On
// any other status it is shown Medium, and for the source the cloud's null
// reason for the status.
func TestRedeemShowsTheTwoProperties(t *testing.T) {
	for _, test := range []struct {
		sealed string
		want   reading
	}{
		{"sealed-High", reading{active, cell{"High", "pass"}}},
		{"sealed-Low-passive", reading{passive, cell{"Low", "fail"}}},
		{"sealed-Medium", reading{active, medium}},
		{"sealed-expired", reading{notRedeemed(nullReason("expired")), medium}},
		{"sealed-unconfirmed", reading{notRedeemed(nullReason("unconfirmed")), medium}},
		{"not a sealed result", reading{notRedeemed(nullReason("unreadable")), medium}},
	} {
		cloud := newFakeCloud(t, "HumanConfidence")
		example := startExample(t, cloud)
		if got := redeemAnswer(t, cloud, example, test.sealed); got != test.want {
			t.Errorf("%s shows %+v, want %+v", test.sealed, got, test.want)
		}
	}
}

// The second time a sealed result is sent it is replayed, so the Pipeline
// gives Medium, and the cloud's reason for the source.
func TestRedeemTwiceGivesMedium(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	example := startExample(t, cloud)
	if got := redeemAnswer(t, cloud, example, "sealed-High"); got != (reading{active, cell{"High", "pass"}}) {
		t.Errorf("the first time shows %+v", got)
	}
	want := reading{notRedeemed(nullReason("replayed")), medium}
	if got := redeemAnswer(t, cloud, example, "sealed-High"); got != want {
		t.Errorf("the second time shows %+v, want %+v", got, want)
	}
}

// The example never redeems a sealed result itself. It hands it and the page
// id to the Pipeline as Evidence, which sends the sealed result in the JSON
// call with the License Key and the transaction it kept for the page, and
// nothing calls hc/redeem. The page id stays on the server.
func TestRedeemIsThePipelines(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	example := startExample(t, cloud)
	page, transaction := loadPage(t, example)
	redeemOnPage(t, example, "sealed-High", page)
	cloud.mu.Lock()
	defer cloud.mu.Unlock()
	if cloud.hcRedeemCalls != 0 {
		t.Errorf("hc/redeem was called %d times", cloud.hcRedeemCalls)
	}
	if cloud.evidence.Get("humanconfidence") != "sealed-High" ||
		cloud.evidence.Get("license") != testLicense ||
		cloud.evidence.Get("transaction") != transaction {
		t.Errorf("the JSON call did not carry the sealed result, the License Key and the page's transaction, %v",
			cloud.evidence)
	}
	if cloud.evidence.Has("humanconfidencepage") {
		t.Error("the JSON call carried the page id")
	}
}

// Each page load is a new page, with a page id and a transaction of its own.
func TestEachPageLoadIsANewPage(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	example := startExample(t, cloud)
	firstPage, firstTransaction := loadPage(t, example)
	secondPage, secondTransaction := loadPage(t, example)
	if firstPage == secondPage || firstTransaction == secondTransaction || firstTransaction == "" {
		t.Error("two page loads share a page id or a transaction")
	}
}

// A sealed result sent again from the same page, or with no page id, has no
// transaction kept for it, so it is not sent and the page shows Medium.
func TestRedeemWithNoKeptTransactionGivesMedium(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	example := startExample(t, cloud)
	page, transaction := loadPage(t, example)
	cloud.madeWith["sealed-High"] = transaction
	if got := redeemOnPage(t, example, "sealed-High", page); got != (reading{active, cell{"High", "pass"}}) {
		t.Errorf("the first send shows %+v", got)
	}
	want := reading{notRedeemed(derivedproperty.NotRedeemedNoTransaction), medium}
	for name, id := range map[string]string{"the same page again": page, "no page id": ""} {
		if got := redeemOnPage(t, example, "sealed-High", id); got != want {
			t.Errorf("%s shows %+v, want %+v", name, got, want)
		}
	}
	// The JSON calls run on their own, so wait for all three to arrive.
	deadline := time.Now().Add(5 * time.Second)
	for {
		cloud.mu.Lock()
		calls, sends := cloud.jsonCalls, cloud.sealedSends
		cloud.mu.Unlock()
		if calls >= 3 || time.Now().After(deadline) {
			if calls != 3 || sends != 1 {
				t.Errorf("%d calls held the sealed result out of %d, want 1 of 3", sends, calls)
			}
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRedeemWithoutALicenseKeyGivesMedium(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	cfg := cloud.config()
	cfg.License = ""
	example := startExampleWith(t, cloud, cfg)
	want := reading{notRedeemed(derivedproperty.NotRedeemedNoLicenseKey), medium}
	if got := redeemAnswer(t, cloud, example, "sealed-High"); got != want {
		t.Errorf("redeeming with no License Key shows %+v, want %+v", got, want)
	}
}

// A JSON call that fails still gives Medium, and no source with the message
// that says why, as the Pipeline does for any sealed result it couldn't
// redeem.
func TestRedeemWhenTheCloudFailsGivesMedium(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	cloud.jsonStatus, cloud.jsonBody = http.StatusInternalServerError, `{"error":"broken"}`
	example := startExample(t, cloud)
	want := reading{notRedeemed(derivedproperty.NotRedeemedRequestFailed), medium}
	if got := redeemAnswer(t, cloud, example, "sealed-High"); got != want {
		t.Errorf("a failed call shows %+v, want %+v", got, want)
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
