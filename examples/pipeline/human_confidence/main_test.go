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
package main

import (
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testResource = "test-resource-key"
	testLicense  = "test-license-key"
)

// fakeCloud stands in for the cloud. It answers the calls the example makes
// and keeps what hc/redeem was sent. A sealed value named sealed-<Value>
// redeems for the License Key and a transaction, sealed-expired gives that
// status, and anything else is unreadable. Every answer is 200, as the
// cloud's are.
type fakeCloud struct {
	server     *httptest.Server
	properties []string
	// redeemStatus and redeemBody, where set, replace the hc/redeem answer.
	redeemStatus int
	redeemBody   string

	mu          sync.Mutex
	redeemForm  url.Values
	redeemHead  http.Header
	redeemCalls int
	// jsonCalls counts calls to the JSON path, which the example makes only
	// where the key has no HumanConfidence. jsonBody, where set, is the
	// answer.
	jsonCalls int
	jsonBody  string
}

func newFakeCloud(t *testing.T, properties ...string) *fakeCloud {
	cloud := &fakeCloud{properties: properties}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/evidencekeys", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]string{
			"header.user-agent", "header.ja4", "header.h2", "header.client-ip",
			"query.client-ip"})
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
		cloud.mu.Lock()
		cloud.jsonCalls++
		cloud.mu.Unlock()
		if cloud.jsonBody != "" {
			io.WriteString(w, cloud.jsonBody)
			return
		}
		http.Error(w, "not expected", http.StatusTeapot)
	})
	mux.HandleFunc("/api/v4/hc/redeem", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		cloud.mu.Lock()
		cloud.redeemCalls++
		cloud.redeemForm = r.PostForm
		cloud.redeemHead = r.Header.Clone()
		status, body := cloud.redeemStatus, cloud.redeemBody
		cloud.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if status != 0 {
			w.WriteHeader(status)
			io.WriteString(w, body)
			return
		}
		level, outcome := "Medium", "unreadable"
		sealed := r.PostForm.Get("sealedResult")
		if r.Header.Get("X-51D-License-Key") == testLicense &&
			r.PostForm.Get("transaction") != "" {
			switch value, _ := strings.CutPrefix(sealed, "sealed-"); value {
			case "High", "Medium", "Low":
				level, outcome = value, "success"
			case "expired":
				outcome = "expired"
			}
		}
		json.NewEncoder(w).Encode(map[string]string{
			"humanConfidence": level, "status": outcome})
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

// visitor is a browser with its own cookies.
func visitor(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar}
}

// transactionIn finds the transaction value in the page's script address.
var transactionIn = regexp.MustCompile(`\.js\?transaction=([0-9a-f]+)"`)

// openPage loads the page as browser does and gives the transaction value
// the page carries.
func openPage(t *testing.T, browser *http.Client, example *httptest.Server) string {
	t.Helper()
	response, err := browser.Get(example.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	match := transactionIn.FindStringSubmatch(readBody(t, response))
	if match == nil {
		t.Fatal("the page has no transaction in its script address")
	}
	return match[1]
}

// humanCheck posts a sealed value as the page does, with the extra headers,
// and gives the answer.
func humanCheck(t *testing.T, browser *http.Client, example *httptest.Server,
	sealed string, headers map[string]string) answer {
	t.Helper()
	request, _ := http.NewRequest(http.MethodPost, example.URL+"/human-check",
		strings.NewReader(url.Values{"humanconfidence": {sealed}}.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response, err := browser.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	var got answer
	if err := json.Unmarshal([]byte(readBody(t, response)), &got); err != nil {
		t.Fatal(err)
	}
	return got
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
	if strings.Contains(body, "__SCRIPT__") || strings.Contains(body, "__NOTICE__") {
		t.Error("the page still has a placeholder")
	}
	if strings.Contains(body, testLicense) {
		t.Error("the page holds the License Key")
	}
	if strings.Contains(body, contactUs) {
		t.Error("the page says the key lacks HumanConfidence when it has it")
	}
}

// A session keeps its transaction value until it's used, and two sessions
// get different values.
func TestEachSessionHasItsOwnTransaction(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	example := startExample(t, cloud)
	first := visitor(t)
	a := openPage(t, first, example)
	if again := openPage(t, first, example); again != a {
		t.Error("a reload changed the session's transaction")
	}
	if b := openPage(t, visitor(t), example); b == a {
		t.Error("two sessions have the same transaction")
	}
}

// A session id the visitor makes up isn't used. The server issues its own.
func TestAClientMadeSessionIDIsNotUsed(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	example := startExample(t, cloud)
	request, _ := http.NewRequest(http.MethodGet, example.URL+"/", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: "chosen-by-visitor"})
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	readBody(t, response)
	issued := ""
	for _, cookie := range response.Cookies() {
		if cookie.Name == sessionCookie {
			issued = cookie.Value
		}
	}
	if issued == "" || issued == "chosen-by-visitor" {
		t.Errorf("the server kept the visitor's session id, issued %q", issued)
	}
}

// Sessions older than the lifetime are dropped, and a full store makes room.
func TestSessionsExpireAndAreCapped(t *testing.T) {
	now := time.Now()
	e := &example{sessions: map[string]session{
		"old": {transaction: "a", created: now.Add(-sessionLifetime - time.Minute)},
		"new": {transaction: "b", created: now},
	}}
	e.pruneLocked(now)
	if _, ok := e.sessions["old"]; ok {
		t.Error("an expired session was kept")
	}
	if _, ok := e.sessions["new"]; !ok {
		t.Error("a current session was dropped")
	}
	for i := 0; i < maxSessions+5; i++ {
		e.sessions[strconv.Itoa(i)] = session{
			created: now.Add(time.Duration(i+1) * time.Millisecond)}
	}
	e.pruneLocked(now)
	if len(e.sessions) != maxSessions-1 {
		t.Errorf("the store holds %d sessions after pruning", len(e.sessions))
	}
	// The one named new and the first six of the loop are the oldest.
	for i := 0; i < maxSessions+5; i++ {
		if _, ok := e.sessions[strconv.Itoa(i)]; ok != (i > 5) {
			t.Fatalf("session %d kept is %t", i, ok)
		}
	}
}

// The server posts the sealed value as sealedResult and the session's
// transaction to hc/redeem, with the License Key in the header and never
// in the form, and gives the level for success.
func TestRedeemSendsSealedResultTransactionAndLicenseHeader(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	example := startExample(t, cloud)
	browser := visitor(t)
	transaction := openPage(t, browser, example)
	got := humanCheck(t, browser, example, "sealed-High", nil)
	if got != (answer{"High", "success"}) {
		t.Errorf("the answer is %+v", got)
	}
	cloud.mu.Lock()
	defer cloud.mu.Unlock()
	if cloud.redeemForm.Get("sealedResult") != "sealed-High" {
		t.Errorf("sealedResult was %q", cloud.redeemForm.Get("sealedResult"))
	}
	if cloud.redeemForm.Get("transaction") != transaction {
		t.Error("the transaction sent is not the page's")
	}
	if cloud.redeemHead.Get("X-51D-License-Key") != testLicense {
		t.Error("the License Key was not in the X-51D-License-Key header")
	}
	if cloud.redeemForm.Has("license") || cloud.redeemForm.Has("resource") {
		t.Errorf("the form has more than it needs, %v", cloud.redeemForm)
	}
	if cloud.jsonCalls != 0 {
		t.Errorf("the example called the JSON path %d times", cloud.jsonCalls)
	}
}

// What the visitor sends never reaches the cloud, so a visitor can't
// supply the JA4, HTTP/2 settings or IP address Human Confidence is judged
// on.
func TestVisitorValuesNeverReachTheCloud(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	example := startExample(t, cloud)
	browser := visitor(t)
	openPage(t, browser, example)
	humanCheck(t, browser, example, "sealed-Low", map[string]string{
		"Ja4": "t13d1516h2_8daaf6152771_02713d6af862", "H2": "1:65536",
		"Client-Ip": "203.0.113.7", "X-Forwarded-For": "203.0.113.7"})
	cloud.mu.Lock()
	defer cloud.mu.Unlock()
	for _, name := range []string{"Ja4", "H2", "Client-Ip", "X-Forwarded-For"} {
		if cloud.redeemHead.Get(name) != "" {
			t.Errorf("the visitor's %s header reached the cloud", name)
		}
	}
	for name := range cloud.redeemForm {
		if name != "sealedResult" && name != "transaction" {
			t.Errorf("the form carried %s", name)
		}
	}
}

// Any status but success counts as Medium, with the status shown.
func TestNotRedeemedGivesMedium(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	example := startExample(t, cloud)
	browser := visitor(t)
	openPage(t, browser, example)
	if got := humanCheck(t, browser, example, "sealed-expired", nil); got != (answer{"Medium", "expired"}) {
		t.Errorf("an expired value gives %+v", got)
	}
	openPage(t, browser, example)
	if got := humanCheck(t, browser, example, "not-a-sealed-value", nil); got != (answer{"Medium", "unreadable"}) {
		t.Errorf("an unreadable value gives %+v", got)
	}
}

// The transaction is taken out of the session when it's used, so a post
// without a page load first has none, and isn't sent to the cloud.
func TestTheTransactionIsUsedOnce(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	example := startExample(t, cloud)
	browser := visitor(t)
	openPage(t, browser, example)
	humanCheck(t, browser, example, "sealed-High", nil)
	got := humanCheck(t, browser, example, "sealed-Low", nil)
	if got.HumanConfidence != "Medium" || !strings.Contains(got.Status, "no transaction") {
		t.Errorf("a post with no transaction gives %+v", got)
	}
	cloud.mu.Lock()
	defer cloud.mu.Unlock()
	if cloud.redeemCalls != 1 {
		t.Errorf("hc/redeem was called %d times", cloud.redeemCalls)
	}
}

func TestRedeemWithoutALicenseKeyGivesMedium(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	cfg := cloud.config()
	cfg.License = ""
	example := startExampleWith(t, cloud, cfg)
	browser := visitor(t)
	openPage(t, browser, example)
	got := humanCheck(t, browser, example, "sealed-High", nil)
	if got.HumanConfidence != "Medium" || !strings.Contains(got.Status, "no License Key") {
		t.Errorf("no License Key gives %+v", got)
	}
	cloud.mu.Lock()
	defer cloud.mu.Unlock()
	if cloud.redeemCalls != 0 {
		t.Error("hc/redeem was called with no License Key")
	}
}

func TestRedeemWhenTheCloudFailsGivesMedium(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	cloud.mu.Lock()
	cloud.redeemStatus, cloud.redeemBody = http.StatusInternalServerError, "oops"
	cloud.mu.Unlock()
	example := startExample(t, cloud)
	browser := visitor(t)
	openPage(t, browser, example)
	if got := humanCheck(t, browser, example, "sealed-High", nil); got != (answer{"Medium", "HTTP 500"}) {
		t.Errorf("a failed call gives %+v", got)
	}
	cloud.mu.Lock()
	cloud.redeemStatus, cloud.redeemBody = http.StatusOK, `{"status":"success"}`
	cloud.mu.Unlock()
	openPage(t, browser, example)
	if got := humanCheck(t, browser, example, "sealed-High", nil); got.HumanConfidence != "Medium" {
		t.Errorf("success with no level gives %+v", got)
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

// Where the key has no HumanConfidence, the console and the page give the
// message the Property has in place of a value, being the cloud's own reason
// where the answer gives one.
func TestMissingPropertyShowsWhyItHasNoValue(t *testing.T) {
	for _, test := range []struct{ name, body, message string }{
		{"the answer holds it as null", `{"derived":{"humanconfidence":null,` +
			`"humanconfidencenullreason":"Not with <this> key."}}`,
			"Not with <this> key."},
		{"the answer leaves it out", `{"device":{"ismobile":true}}`,
			"your resource key does not include access to this property"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cloud := newFakeCloud(t, "BrowserName")
			cloud.jsonBody = test.body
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
			if !strings.Contains(console.String(), test.message) {
				t.Errorf("the console does not give the message:\n%s", console.String())
			}
			if body := readBody(t, response); !strings.Contains(body,
				html.EscapeString(test.message)) {
				t.Error("the page does not give the message")
			}
			cloud.mu.Lock()
			defer cloud.mu.Unlock()
			if cloud.jsonCalls != 1 {
				t.Errorf("the example called the JSON path %d times, want once",
					cloud.jsonCalls)
			}
		})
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
