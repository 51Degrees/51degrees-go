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
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testResource = "test-resource-key"
	testLicense  = "test-license-key"
)

// fakeCloud stands in for the cloud. It answers accessibleproperties with
// the properties it was given, and hc/redeem as the cloud does, keeping
// what each redeem request sent. A sealed result named sealed-<Value>
// redeems with that Value and the source Active, given the License Key and
// a transaction. sealed-expired and sealed-odd give those status words,
// sealed-unconfirmed a 503, sealed-error a 500, sealed-slow an answer only
// after the caller has given up, and anything else is unreadable.
type fakeCloud struct {
	server     *httptest.Server
	properties []string
	// propertiesStatus, where set, is the status accessibleproperties
	// answers with.
	propertiesStatus int

	mu      sync.Mutex
	redeems []url.Values
}

func newFakeCloud(t *testing.T, properties ...string) *fakeCloud {
	cloud := &fakeCloud{properties: properties}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/accessibleproperties", func(w http.ResponseWriter, r *http.Request) {
		if cloud.propertiesStatus != 0 {
			http.Error(w, "failed", cloud.propertiesStatus)
			return
		}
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
	mux.HandleFunc("POST /api/v4/hc/redeem", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		cloud.mu.Lock()
		cloud.redeems = append(cloud.redeems, r.PostForm)
		cloud.mu.Unlock()
		sealed := r.PostForm.Get("sealedResult")
		w.Header().Set("Content-Type", "application/json")
		switch sealed {
		case "sealed-unconfirmed":
			w.WriteHeader(http.StatusServiceUnavailable)
			io.WriteString(w, `{"status":"unconfirmed"}`)
			return
		case "sealed-error":
			// The answer repeats every input, so the test sees that none
			// reaches the log.
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":"failed for `+r.PostForm.Encode()+`"}`)
			return
		case "sealed-slow":
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
			return
		case "sealed-expired":
			io.WriteString(w, `{"status":"expired"}`)
			return
		case "sealed-odd":
			io.WriteString(w, `{"status":"odd"}`)
			return
		}
		level, ok := strings.CutPrefix(sealed, "sealed-")
		if !ok || r.PostForm.Get("license") != testLicense ||
			r.PostForm.Get("transaction") == "" ||
			(level != "High" && level != "Medium" && level != "Low") {
			io.WriteString(w, `{"status":"unreadable"}`)
			return
		}
		io.WriteString(w, `{"status":"success","humanConfidence":"`+level+
			`","humanConfidenceSource":"Active"}`)
	})
	cloud.server = httptest.NewServer(mux)
	t.Cleanup(cloud.server.Close)
	return cloud
}

// redeemCalls returns the forms the redeem requests sent.
func (c *fakeCloud) redeemCalls() []url.Values {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]url.Values(nil), c.redeems...)
}

func (c *fakeCloud) config() config {
	return config{
		API:      c.server.URL + "/api/v4/",
		Resource: testResource,
		License:  testLicense,
		Timeout:  2 * time.Second,
	}
}

// clock is a time the tests move on by hand.
type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// visitor is a browser that keeps its cookies and doesn't follow
// redirects, so the tests see where the gate sends it.
type visitor struct {
	t      *testing.T
	base   string
	client *http.Client
}

func newVisitor(t *testing.T, base string) *visitor {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &visitor{t: t, base: base, client: &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

// get asks for path and returns the answer and its body.
func (v *visitor) get(path string) (*http.Response, string) {
	v.t.Helper()
	response, err := v.client.Get(v.base + path)
	if err != nil {
		v.t.Fatal(err)
	}
	return response, readBody(v.t, response)
}

// post sends a sealed result to /human-check as the holding page does.
func (v *visitor) post(sealed string) {
	v.t.Helper()
	response, err := v.client.PostForm(v.base+"/human-check",
		url.Values{"humanconfidence": {sealed}})
	if err != nil {
		v.t.Fatal(err)
	}
	readBody(v.t, response)
	if response.StatusCode != http.StatusNoContent {
		v.t.Fatalf("/human-check gave %d", response.StatusCode)
	}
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

// startExample starts the example with cfg, with a clock the test moves.
func startExample(t *testing.T, cfg config) (*clock, *httptest.Server) {
	t.Helper()
	e, err := newExample(cfg, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{at: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	e.now = c.now
	server := httptest.NewServer(e)
	t.Cleanup(server.Close)
	return c, server
}

var transactionIn = regexp.MustCompile(`\.js\?transaction=([0-9a-f]+)"`)

// transactionOf returns the transaction in a holding page.
func transactionOf(t *testing.T, body string) string {
	t.Helper()
	match := transactionIn.FindStringSubmatch(body)
	if match == nil {
		t.Fatal("the page has no client script address with a transaction")
	}
	return match[1]
}

func TestHoldingPageHasTransactionAndNoStore(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence", "HumanConfidenceSource")
	_, example := startExample(t, cloud.config())
	response, body := newVisitor(t, example.URL).get("/")
	if response.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control is %q", response.Header.Get("Cache-Control"))
	}
	if !strings.Contains(body, `var VIEW = "holding"`) {
		t.Error("the page does not show the holding view")
	}
	if !strings.Contains(body, `"`+cloud.config().API+testResource+".js?transaction=") {
		t.Error("the page lacks the client script address")
	}
	if got := len(transactionOf(t, body)); got != 2*transactionBytes {
		t.Errorf("the transaction has %d hex digits", got)
	}
	for _, placeholder := range []string{"__SCRIPT__", "__VIEW__", "__ANSWER__", "__NOTICE__"} {
		if strings.Contains(body, placeholder) {
			t.Errorf("the page still has %s", placeholder)
		}
	}
	if strings.Contains(body, testLicense) {
		t.Error("the page holds the License Key")
	}
	if strings.Contains(body, contactUs) {
		t.Error("the page says the key lacks HumanConfidence when it has it")
	}
}

func TestEachSessionHasItsOwnTransaction(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	_, example := startExample(t, cloud.config())
	first := newVisitor(t, example.URL)
	_, a := first.get("/")
	_, again := first.get("/")
	_, b := newVisitor(t, example.URL).get("/")
	if transactionOf(t, a) != transactionOf(t, again) {
		t.Error("one session got two transactions before it posted")
	}
	if transactionOf(t, a) == transactionOf(t, b) {
		t.Error("two sessions got the same transaction")
	}
}

func TestGateActsOnTheRedeemedValue(t *testing.T) {
	for _, test := range []struct {
		value, location, view string
	}{
		{"High", "", "High"},
		{"Medium", "/challenge", "Medium"},
		{"Low", "/automated-access", "Low"},
	} {
		t.Run(test.value, func(t *testing.T) {
			cloud := newFakeCloud(t, "HumanConfidence")
			_, example := startExample(t, cloud.config())
			v := newVisitor(t, example.URL)
			_, holding := v.get("/")
			transaction := transactionOf(t, holding)
			v.post("sealed-" + test.value)

			calls := cloud.redeemCalls()
			if len(calls) != 1 {
				t.Fatalf("%d redeem requests, want 1", len(calls))
			}
			if calls[0].Get("transaction") != transaction {
				t.Error("the redeem did not carry the session's transaction")
			}
			if calls[0].Get("license") != testLicense {
				t.Error("the redeem did not carry the License Key")
			}

			response, body := v.get("/")
			if test.location != "" {
				if response.StatusCode != http.StatusSeeOther ||
					response.Header.Get("Location") != test.location {
					t.Fatalf("gave %d to %q, want %s", response.StatusCode,
						response.Header.Get("Location"), test.location)
				}
				response, body = v.get(test.location)
			}
			if response.Header.Get("Cache-Control") != "no-store" {
				t.Error("a view may come from a cache")
			}
			if !strings.Contains(body, `var VIEW = "`+test.view+`"`) {
				t.Errorf("the page does not show the %s view", test.view)
			}
			want := "HumanConfidence " + test.value +
				", with HumanConfidenceSource Active."
			if !strings.Contains(body, want) {
				t.Errorf("the page does not say %q", want)
			}
		})
	}
}

// Every outcome but success, and an answer that is an error, counts as
// Medium with no source.
func TestEveryOtherOutcomeCountsAsMedium(t *testing.T) {
	for _, sealed := range []string{
		"sealed-expired", "sealed-odd", "sealed-unconfirmed", "sealed-error",
		"not-sealed",
	} {
		t.Run(sealed, func(t *testing.T) {
			cloud := newFakeCloud(t, "HumanConfidence")
			_, example := startExample(t, cloud.config())
			assertMediumAfter(t, example.URL, sealed)
			if len(cloud.redeemCalls()) != 1 {
				t.Error("the sealed result was not sent")
			}
		})
	}
}

// assertMediumAfter posts sealed for a fresh visitor that has the holding
// page, and checks the gate then sends it to /challenge as Medium with no
// source.
func assertMediumAfter(t *testing.T, base, sealed string) {
	t.Helper()
	v := newVisitor(t, base)
	v.get("/")
	v.post(sealed)
	assertSentToChallenge(t, v)
}

func assertSentToChallenge(t *testing.T, v *visitor) {
	t.Helper()
	response, _ := v.get("/")
	if response.Header.Get("Location") != "/challenge" {
		t.Fatalf("sent to %q, want /challenge", response.Header.Get("Location"))
	}
	_, body := v.get("/challenge")
	if !strings.Contains(body, "HumanConfidence Medium, with no HumanConfidenceSource.") {
		t.Error("the challenge page does not say Medium with no source")
	}
}

// An empty sealed result, one over maxSealedBytes, and one from a session
// with no transaction are never sent, and count as Medium.
func TestNothingSentForUnusableInput(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	_, example := startExample(t, cloud.config())
	assertMediumAfter(t, example.URL, "")
	assertMediumAfter(t, example.URL, "sealed-High"+strings.Repeat("x", maxSealedBytes))

	noTransaction := newVisitor(t, example.URL)
	noTransaction.post("sealed-High")
	assertSentToChallenge(t, noTransaction)

	if calls := cloud.redeemCalls(); len(calls) != 0 {
		t.Errorf("%d redeem requests, want none", len(calls))
	}
}

// A sealed result of exactly maxSealedBytes is sent.
func TestLargestSealedResultIsSent(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	_, example := startExample(t, cloud.config())
	v := newVisitor(t, example.URL)
	v.get("/")
	v.post(strings.Repeat("x", maxSealedBytes))
	if calls := cloud.redeemCalls(); len(calls) != 1 {
		t.Errorf("%d redeem requests, want 1", len(calls))
	}
}

func TestUnreachableCloudCountsAsMedium(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	cfg := cloud.config()
	_, example := startExample(t, cfg)
	cloud.server.Close()
	assertMediumAfter(t, example.URL, "sealed-High")
}

func TestSlowCloudCountsAsMedium(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	cfg := cloud.config()
	cfg.Timeout = 200 * time.Millisecond
	_, example := startExample(t, cfg)
	started := time.Now()
	assertMediumAfter(t, example.URL, "sealed-slow")
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Errorf("the gate waited %v for a slow cloud", elapsed)
	}
}

func TestNoLicenseKeyCountsAsMedium(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	cfg := cloud.config()
	cfg.License = ""
	_, example := startExample(t, cfg)
	assertMediumAfter(t, example.URL, "sealed-High")
	if calls := cloud.redeemCalls(); len(calls) != 0 {
		t.Errorf("%d redeem requests with no License Key", len(calls))
	}
}

// The Value is kept for keepMinutes, and the page checks again after that.
func TestValueKeptForThirtyMinutes(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	c, example := startExample(t, cloud.config())
	v := newVisitor(t, example.URL)
	v.get("/")
	v.post("sealed-High")

	c.add(keepMinutes*time.Minute - time.Second)
	if _, body := v.get("/"); !strings.Contains(body, `var VIEW = "High"`) {
		t.Error("the Value was not kept for 30 minutes")
	}
	c.add(2 * time.Second)
	if _, body := v.get("/"); !strings.Contains(body, `var VIEW = "holding"`) {
		t.Error("the Value was kept after 30 minutes")
	}
	if calls := cloud.redeemCalls(); len(calls) != 1 {
		t.Errorf("%d redeem requests, want 1", len(calls))
	}
}

func TestKeyWithoutHumanConfidenceIsReported(t *testing.T) {
	cloud := newFakeCloud(t, "IsMobile")
	var console bytes.Buffer
	e, err := newExample(cloud.config(), &console)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(console.String(), "does not include HumanConfidence") ||
		!strings.Contains(console.String(), contactUs) {
		t.Errorf("the console does not say the key lacks HumanConfidence: %q",
			console.String())
	}
	server := httptest.NewServer(e)
	t.Cleanup(server.Close)
	if _, body := newVisitor(t, server.URL).get("/"); !strings.Contains(body, contactUs) {
		t.Error("the page does not say the key lacks HumanConfidence")
	}
}

// A failed check of the key says so, and shows neither key.
func TestFailedKeyCheckShowsNoKey(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	cloud.propertiesStatus = http.StatusInternalServerError
	var console bytes.Buffer
	if _, err := newExample(cloud.config(), &console); err != nil {
		t.Fatal(err)
	}
	cloud.server.Close()
	if _, err := newExample(cloud.config(), &console); err != nil {
		t.Fatal(err)
	}
	text := console.String()
	if strings.Count(text, "Could not check the Resource Key") != 2 {
		t.Errorf("the console does not say the check failed: %q", text)
	}
	if strings.Contains(text, testResource) || strings.Contains(text, testLicense) {
		t.Error("the console shows a key")
	}
}

// What the server logs when a redeem fails holds no key, sealed result or
// transaction.
func TestRedeemFailureLogShowsNoSecret(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(io.Discard) })
	cloud := newFakeCloud(t, "HumanConfidence")
	_, example := startExample(t, cloud.config())
	v := newVisitor(t, example.URL)
	_, holding := v.get("/")
	v.post("sealed-error")
	text := logged.String()
	if !strings.Contains(text, "counts as Medium") {
		t.Errorf("nothing was logged: %q", text)
	}
	for _, secret := range []string{testLicense, testResource, "sealed-error",
		transactionOf(t, holding)} {
		if strings.Contains(text, secret) {
			t.Errorf("the log holds %q", secret)
		}
	}
}

func TestNoResourceKeyMessage(t *testing.T) {
	var console bytes.Buffer
	writeNoResourceKey(&console)
	text := console.String()
	for _, want := range []string{"_51DEGREES_RESOURCE_KEY", configuratorURL, contactUs} {
		if !strings.Contains(text, want) {
			t.Errorf("the message lacks %q", want)
		}
	}
	at := strings.LastIndex(text, "Find out more")
	if at < 0 || !strings.Contains(text[at:], "https://github.com/51Degrees/51degrees-go") {
		t.Error("the message does not end with a Find out more section")
	}
}

func TestLoadConfig(t *testing.T) {
	cfg := loadConfig(func(name string) string {
		return map[string]string{
			"_51DEGREES_CLOUD_ENDPOINT": " https://example.test/api/v4 ",
			"_51DEGREES_RESOURCE_KEY":   " r ",
			"_51DEGREES_LICENSE_KEY":    " l ",
		}[name]
	})
	if cfg.API != "https://example.test/api/v4/" || cfg.Resource != "r" ||
		cfg.License != "l" || cfg.Timeout != cloudTimeoutSeconds*time.Second {
		t.Errorf("got %+v", cfg)
	}
	if got := loadConfig(func(string) string { return "" }).API; got != defaultEndpoint {
		t.Errorf("the default endpoint is %q", got)
	}
}

// Requests that send no cookie never keep more than maxSessions sessions,
// and the least recently used one makes room.
func TestSessionsAreCapped(t *testing.T) {
	cloud := newFakeCloud(t, "HumanConfidence")
	e, err := newExample(cloud.config(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{at: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)}
	e.now = c.now
	first := httptest.NewRecorder()
	e.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/", nil))
	for i := 1; i <= maxSessions; i++ {
		c.add(time.Millisecond)
		e.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	}
	e.mu.Lock()
	kept := len(e.sessions)
	_, firstKept := e.sessions[first.Result().Cookies()[0].Value]
	e.mu.Unlock()
	if kept != maxSessions {
		t.Errorf("%d sessions kept, want %d", kept, maxSessions)
	}
	if firstKept {
		t.Error("the least recently used session was kept")
	}
}
