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

package examples

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// The two Human Confidence gates are each started as a process of their
// own, with _51DEGREES_CLOUD_ENDPOINT pointing at a stand-in cloud on
// 127.0.0.1, so no real cloud is called.

const (
	testLicense  = "test-license-key"
	testResource = "test-resource-key"
	ja4Value     = "t13d1516h2_8daaf6152771_02713d6af862"
	h2Value      = "1:65536;2:0;4:6291456;6:262144|15663105|0|m,a,s,p"
)

// cloudCall is one request the stand-in cloud was sent. gaveUp is closed when
// the gate stops waiting for the answer.
type cloudCall struct {
	method, path, license, body, contentType string
	gaveUp                                   <-chan struct{}
}

// standIn is a stand-in cloud. answer writes the answer to each call.
type standIn struct {
	*httptest.Server
	mu     sync.Mutex
	calls  []cloudCall
	answer func(w http.ResponseWriter, call cloudCall)
}

func newStandIn(t *testing.T, answer func(w http.ResponseWriter, call cloudCall)) *standIn {
	s := &standIn{answer: answer}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		call := cloudCall{r.Method, r.URL.RequestURI(),
			r.Header.Get("X-51D-License-Key"), string(body),
			r.Header.Get("Content-Type"), r.Context().Done()}
		s.mu.Lock()
		s.calls = append(s.calls, call)
		s.mu.Unlock()
		s.answer(w, call)
	}))
	t.Cleanup(s.Close)
	return s
}

// endpoint is the stand-in's API base.
func (s *standIn) endpoint() string { return s.URL + "/api/v4/" }

// callsTo returns the calls made to a path after the API base.
func (s *standIn) callsTo(path string) []cloudCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found []cloudCall
	for _, call := range s.calls {
		if strings.HasPrefix(call.path, "/api/v4/"+path) {
			found = append(found, call)
		}
	}
	return found
}

// redeemAnswer answers hc/redeem with a status code and body.
func redeemAnswer(status int, body string) func(http.ResponseWriter, cloudCall) {
	return func(w http.ResponseWriter, _ cloudCall) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}
}

// ja4Answer lists the evidence keys and answers json with a status code and
// body.
func ja4Answer(status int, body string) func(http.ResponseWriter, cloudCall) {
	return func(w http.ResponseWriter, call cloudCall) {
		if strings.HasSuffix(call.path, "/evidencekeys") {
			io.WriteString(w, `["header.user-agent","header.accept-language",`+
				`"header.client-ip","header.protocol","header.request-method",`+
				`"header.signature",`+
				`"header.signature-input","header.ja4","header.h2",`+
				`"header.referer","header.cookie","header.authorization",`+
				`"header.proxy-authorization","query.ja4","cookie.x"]`)
			return
		}
		w.WriteHeader(status)
		io.WriteString(w, body)
	}
}

// closedEndpoint is an API base on a port nothing listens on.
func closedEndpoint(t *testing.T) string {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	return "http://" + address + "/api/v4/"
}

// gate is a running gate and what it has written.
type gate struct {
	base   string
	mu     sync.Mutex
	output strings.Builder
}

func (g *gate) written() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.output.String()
}

// waitFor returns whether the gate writes text within 5 seconds.
func (g *gate) waitFor(text string) bool {
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if strings.Contains(g.written(), text) {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

// buildGate builds the example in folder, and returns the program's path.
func buildGate(t *testing.T, folder string) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), folder)
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	if output, err := exec.Command("go", "build", "-o", binary, "./"+folder).CombinedOutput(); err != nil {
		t.Fatalf("building %s: %v\n%s", folder, err, output)
	}
	return binary
}

// withoutVariables returns the environment without _51DEGREES_ variables.
func withoutVariables() []string {
	var kept []string
	for _, variable := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(variable), "_51DEGREES_") {
			kept = append(kept, variable)
		}
	}
	return kept
}

// startGate starts the example in folder as startGateWithOptions does, with
// no options.
func startGate(t *testing.T, folder string, environment ...string) *gate {
	t.Helper()
	return startGateWithOptions(t, folder, nil, environment...)
}

// startGateWithOptions builds the example in folder and starts it with the
// options and the environment given, and no other _51DEGREES_ variables. It
// stops it when the test ends, and fails the test if it wrote an unhandled
// error.
func startGateWithOptions(t *testing.T, folder string, options []string, environment ...string) *gate {
	t.Helper()
	binary := buildGate(t, folder)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	listener.Close()
	cmd := exec.Command(binary, options...)
	cmd.Env = append(withoutVariables(), "_51DEGREES_EXAMPLE_HTTP_PORTS="+port)
	cmd.Env = append(cmd.Env, environment...)
	reader, writer := io.Pipe()
	cmd.Stdout, cmd.Stderr = writer, writer
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	g := &gate{base: "http://127.0.0.1:" + port}
	open := make(chan struct{})
	go func() {
		scanner := bufio.NewScanner(reader)
		for scanner.Scan() {
			g.mu.Lock()
			g.output.WriteString(scanner.Text() + "\n")
			g.mu.Unlock()
			if scanner.Text() == "Open http://localhost:"+port+"/products/1" {
				close(open)
			}
		}
	}()
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
		writer.Close()
		text := g.written()
		for _, unhandled := range []string{"panic", "http: ", "DATA RACE"} {
			if strings.Contains(text, unhandled) {
				t.Errorf("%s wrote an unhandled error:\n%s", folder, text)
			}
		}
	})
	select {
	case <-open:
	case <-time.After(60 * time.Second):
		t.Fatalf("%s did not start:\n%s", folder, g.written())
	}
	return g
}

// visitor is a browser with its own cookie jar, which doesn't follow
// redirects.
type visitor struct {
	t      *testing.T
	gate   *gate
	client *http.Client
	header http.Header
}

func newVisitor(t *testing.T, g *gate) *visitor {
	jar, _ := cookiejar.New(nil)
	return &visitor{t: t, gate: g, header: http.Header{}, client: &http.Client{
		Jar:     jar,
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}}
}

// do sends a request and returns the answer and its body.
func (v *visitor) do(method, path, form string) (*http.Response, string) {
	v.t.Helper()
	request, _ := http.NewRequest(method, v.gate.base+path, strings.NewReader(form))
	for name, values := range v.header {
		request.Header[name] = values
	}
	if method == http.MethodPost {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	response, err := v.client.Do(request)
	if err != nil {
		v.t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	return response, string(body)
}

func (v *visitor) get(path string) (*http.Response, string) {
	return v.do(http.MethodGet, path, "")
}

// expectRedirect checks the product page redirects to location, and the
// price API refuses.
func (v *visitor) expectRedirect(location string) {
	v.t.Helper()
	response, _ := v.get("/products/1")
	if response.StatusCode != http.StatusFound || response.Header.Get("Location") != location {
		v.t.Errorf("product page gave %d to %q, want 302 to %s",
			response.StatusCode, response.Header.Get("Location"), location)
	}
	if response, _ := v.get("/api/prices/1"); response.StatusCode != http.StatusForbidden {
		v.t.Errorf("price API gave %d, want 403", response.StatusCode)
	}
}

// expectServed checks the product page and the price API are served.
func (v *visitor) expectServed() {
	v.t.Helper()
	if response, body := v.get("/products/1"); response.StatusCode != http.StatusOK ||
		body != "Product page with prices" {
		v.t.Errorf("product page gave %d %q", response.StatusCode, body)
	}
	if response, body := v.get("/api/prices/1"); response.StatusCode != http.StatusOK ||
		body != `{"price":19.99}` {
		v.t.Errorf("price API gave %d %q", response.StatusCode, body)
	}
}

var transactionIn = regexp.MustCompile(`\.js\?transaction=([0-9a-f]{64})"`)

// holdingPage gets the holding page and returns its transaction.
func (v *visitor) holdingPage() string {
	v.t.Helper()
	response, body := v.get("/products/1")
	if response.StatusCode != http.StatusOK ||
		response.Header.Get("Cache-Control") != "no-store" {
		v.t.Fatalf("holding page gave %d with Cache-Control %q",
			response.StatusCode, response.Header.Get("Cache-Control"))
	}
	found := transactionIn.FindStringSubmatch(body)
	if found == nil {
		v.t.Fatalf("holding page has no transaction:\n%s", body)
	}
	return found[1]
}

// humanCheck posts a sealed value, and checks the answer is an empty 204.
func (v *visitor) humanCheck(sealed string) {
	v.t.Helper()
	response, body := v.do(http.MethodPost, "/human-check",
		url.Values{"humanconfidence": {sealed}}.Encode())
	if response.StatusCode != http.StatusNoContent || body != "" {
		v.t.Errorf("/human-check gave %d %q, want an empty 204", response.StatusCode, body)
	}
}

func startStepOne(t *testing.T, endpoint string) *gate {
	return startGate(t, "human_confidence_gate",
		"_51DEGREES_CLOUD_ENDPOINT="+endpoint,
		"_51DEGREES_RESOURCE_KEY="+testResource,
		"_51DEGREES_LICENSE_KEY="+testLicense)
}

func TestGateHoldingPageKeepsItsTransaction(t *testing.T) {
	cloud := newStandIn(t, redeemAnswer(200, `{"status":"success","humanConfidence":"High"}`))
	v := newVisitor(t, startStepOne(t, cloud.endpoint()))
	response, body := v.get("/products/1")
	cookie := response.Header.Get("Set-Cookie")
	if !regexp.MustCompile(`^sid=[0-9a-f]{64}; Path=/; HttpOnly; SameSite=Lax$`).MatchString(cookie) {
		t.Errorf("session cookie is %q", cookie)
	}
	if !strings.Contains(body, `<script src="`+cloud.endpoint()+testResource+".js?transaction=") {
		t.Errorf("holding page does not load the script:\n%s", body)
	}
	first := transactionIn.FindStringSubmatch(body)
	if first == nil || v.holdingPage() != first[1] {
		t.Error("the transaction is not kept across reloads")
	}
	if response, _ := v.get("/api/prices/1"); response.StatusCode != http.StatusForbidden {
		t.Errorf("price API gave %d to an unchecked session", response.StatusCode)
	}
	if other := newVisitor(t, v.gate).holdingPage(); other == first[1] {
		t.Error("two sessions have the same transaction")
	}
}

func TestGateRedeemsOnceWithTheLicenseKeyInAHeader(t *testing.T) {
	cloud := newStandIn(t, redeemAnswer(200, `{"status":"success","humanConfidence":"High"}`))
	v := newVisitor(t, startStepOne(t, cloud.endpoint()))
	transaction := v.holdingPage()
	v.humanCheck("sealed-value")
	v.expectServed()
	v.humanCheck("sealed-value")
	calls := cloud.callsTo("hc/redeem")
	if len(calls) != 1 {
		t.Fatalf("redeemed %d times, want once", len(calls))
	}
	call := calls[0]
	form, _ := url.ParseQuery(call.body)
	if call.method != http.MethodPost || call.path != "/api/v4/hc/redeem" ||
		call.license != testLicense || len(form) != 2 ||
		form.Get("sealedResult") != "sealed-value" || form.Get("transaction") != transaction {
		t.Errorf("redeem was %+v", call)
	}
}

func TestGateActsOnEachAnswer(t *testing.T) {
	for _, test := range []struct {
		name, body, location string
		status               int
	}{
		{"Low", `{"status":"success","humanConfidence":"Low"}`, "/automated-access", 200},
		{"Medium", `{"status":"success","humanConfidence":"Medium"}`, "/challenge", 200},
		{"not success", `{"status":"failure","humanConfidence":"High"}`, "/challenge", 200},
		{"error status", `{"status":"success","humanConfidence":"High"}`, "/challenge", 500},
		{"not JSON", `High`, "/challenge", 200},
	} {
		t.Run(test.name, func(t *testing.T) {
			cloud := newStandIn(t, redeemAnswer(test.status, test.body))
			g := startStepOne(t, cloud.endpoint())
			v := newVisitor(t, g)
			v.header.Set("User-Agent", "test-agent")
			v.holdingPage()
			v.humanCheck("sealed-value")
			v.expectRedirect(test.location)
			want := test.name == "Low"
			if logged := want && g.waitFor("Low: 127.0.0.1 test-agent") ||
				!want && strings.Contains(g.written(), "Low:"); logged != want {
				t.Errorf("Low logged %v", logged)
			}
		})
	}
}

func TestGateCountsAnUnreachableCloudAsMedium(t *testing.T) {
	v := newVisitor(t, startStepOne(t, closedEndpoint(t)))
	v.holdingPage()
	v.humanCheck("sealed-value")
	v.expectRedirect("/challenge")
}

func TestGateCountsASlowCloudAsMedium(t *testing.T) {
	// The cloud answers only once the gate has given up, so a gate that waits
	// for the answer never ends the request.
	cloud := newStandIn(t, func(_ http.ResponseWriter, call cloudCall) {
		<-call.gaveUp
	})
	v := newVisitor(t, startStepOne(t, cloud.endpoint()))
	v.holdingPage()
	v.humanCheck("sealed-value")
	v.expectRedirect("/challenge")
}

func TestGateNeverSendsAValueItCannotRedeem(t *testing.T) {
	for _, test := range []struct {
		name, sealed string
		page         bool
	}{
		{"empty", "", true},
		{"oversized", strings.Repeat("a", 16385), true},
		{"no transaction", "sealed-value", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			cloud := newStandIn(t, redeemAnswer(200, `{"status":"success","humanConfidence":"High"}`))
			v := newVisitor(t, startStepOne(t, cloud.endpoint()))
			if test.page {
				v.holdingPage()
			}
			v.humanCheck(test.sealed)
			v.expectRedirect("/challenge")
			if calls := cloud.callsTo("hc/redeem"); len(calls) != 0 {
				t.Errorf("sent %d redeems", len(calls))
			}
		})
	}
}

const ga4Secret = "NotARealGa4ApiSecret"

// ga4Answer answers /mp/collect as GA4 does, with no body, and the rest as
// answer does.
func ga4Answer(answer func(http.ResponseWriter, cloudCall)) func(http.ResponseWriter, cloudCall) {
	return func(w http.ResponseWriter, call cloudCall) {
		if strings.HasPrefix(call.path, "/mp/collect") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		answer(w, call)
	}
}

// ga4Calls returns the calls made to the stand-in for GA4.
func (s *standIn) ga4Calls() []cloudCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found []cloudCall
	for _, call := range s.calls {
		if strings.HasPrefix(call.path, "/mp/collect") {
			found = append(found, call)
		}
	}
	return found
}

// startStepOneWithGA4 starts the step 1 gate with the GA4 settings, and the
// stand-in for GA4 at /mp/collect on cloud.
func startStepOneWithGA4(t *testing.T, cloud *standIn, endpoint string) *gate {
	return startGate(t, "human_confidence_gate",
		"_51DEGREES_CLOUD_ENDPOINT="+endpoint,
		"_51DEGREES_RESOURCE_KEY="+testResource,
		"_51DEGREES_LICENSE_KEY="+testLicense,
		"_51DEGREES_GA4_MEASUREMENT_ID=G-TEST123",
		"_51DEGREES_GA4_API_SECRET="+ga4Secret,
		"_51DEGREES_GA4_ENDPOINT="+cloud.URL+"/mp/collect")
}

// checkGA4Tag checks the holding page has the Google tag with no page view,
// and never the API secret.
func checkGA4Tag(t *testing.T, body string) {
	t.Helper()
	if !strings.Contains(body, "googletagmanager.com/gtag/js?id=G-TEST123") ||
		!strings.Contains(body, "send_page_view: false") {
		t.Errorf("holding page has no Google tag:\n%s", body)
	}
	if strings.Contains(body, ga4Secret) {
		t.Error("holding page has the API secret")
	}
}

func TestGateSendsTheLevelToGA4AsThePageEvent(t *testing.T) {
	for _, test := range []struct{ name, level string }{
		{"High", "High"},
		{"Medium when the cloud does not answer", "Medium"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cloud := newStandIn(t, ga4Answer(redeemAnswer(200,
				`{"status":"success","humanConfidence":"High"}`)))
			endpoint := cloud.endpoint()
			if test.level == "Medium" {
				endpoint = closedEndpoint(t)
			}
			v := newVisitor(t, startStepOneWithGA4(t, cloud, endpoint))
			_, body := v.get("/products/1")
			checkGA4Tag(t, body)
			v.do(http.MethodPost, "/human-check", "humanconfidence=sealed-value"+
				"&ga_client_id=1234567890.1765380000&ga_session_id=1765380000")
			sent := cloud.ga4Calls()
			if len(sent) != 1 {
				t.Fatalf("sent %d events to GA4, want 1", len(sent))
			}
			address, _ := url.Parse(sent[0].path)
			query := address.Query()
			if query.Get("measurement_id") != "G-TEST123" ||
				query.Get("api_secret") != ga4Secret {
				t.Errorf("sent to %s", sent[0].path)
			}
			if sent[0].method != http.MethodPost ||
				sent[0].contentType != "application/json" {
				t.Errorf("sent with %s and %q", sent[0].method, sent[0].contentType)
			}
			want := `{"client_id":"1234567890.1765380000","events":[{"name":"fod",` +
				`"params":{"derived_humanconfidence":"` + test.level +
				`","session_id":1765380000}}]}`
			if sent[0].body != want {
				t.Errorf("sent %s, want %s", sent[0].body, want)
			}
		})
	}
}

func TestGateSendsNothingToGA4(t *testing.T) {
	for _, test := range []struct {
		name, extra string
		settings    bool
	}{
		{"without the GA4 settings", "&ga_client_id=1.2", false},
		{"without a client ID", "", true},
		{"with a client ID that is not one", "&ga_client_id=" +
			url.QueryEscape(`x"><script>`), true},
	} {
		t.Run(test.name, func(t *testing.T) {
			cloud := newStandIn(t, ga4Answer(redeemAnswer(200,
				`{"status":"success","humanConfidence":"High"}`)))
			var g *gate
			if test.settings {
				g = startStepOneWithGA4(t, cloud, cloud.endpoint())
			} else {
				g = startStepOne(t, cloud.endpoint())
			}
			v := newVisitor(t, g)
			if _, body := v.get("/products/1"); !test.settings &&
				strings.Contains(body, "googletagmanager") {
				t.Error("holding page has the Google tag without the GA4 settings")
			}
			v.do(http.MethodPost, "/human-check", "humanconfidence=sealed-value"+test.extra)
			if sent := cloud.ga4Calls(); len(sent) != 0 {
				t.Errorf("sent %d events to GA4", len(sent))
			}
			if response, _ := v.get("/products/1"); response.StatusCode != http.StatusOK {
				t.Errorf("product page gave %d", response.StatusCode)
			}
		})
	}
}

// keepsSessionsUpToTheLimit checks that a new session takes the place of the
// oldest one once 10,000 are kept, and that every session is kept until then.
func keepsSessionsUpToTheLimit(t *testing.T, g *gate) {
	client := &http.Client{Timeout: 10 * time.Second}
	// visit returns the session id the gate set, or empty when it knew the
	// one sent.
	visit := func(id string) string {
		request, _ := http.NewRequest(http.MethodGet, g.base+"/not-a-page", nil)
		if id != "" {
			request.AddCookie(&http.Cookie{Name: "sid", Value: id})
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		io.Copy(io.Discard, response.Body)
		for _, cookie := range response.Cookies() {
			return cookie.Value
		}
		return ""
	}
	oldest := visit("")
	for i := 1; i < 10000; i++ {
		visit("")
	}
	if visit(oldest) != "" {
		t.Error("the oldest session was dropped before the limit")
	}
	newest := visit("")
	if visit(newest) != "" {
		t.Error("the newest session was dropped")
	}
	if visit(oldest) == "" {
		t.Error("the oldest session was kept past the limit")
	}
}

func TestGateKeepsSessionsUpToTheLimit(t *testing.T) {
	keepsSessionsUpToTheLimit(t, startStepOne(t, closedEndpoint(t)))
}

func TestJA4GateKeepsSessionsUpToTheLimit(t *testing.T) {
	keepsSessionsUpToTheLimit(t, startJA4(t, closedEndpoint(t)))
}

func startJA4(t *testing.T, endpoint string) *gate {
	return startGate(t, "human_confidence_ja4_gate",
		"_51DEGREES_CLOUD_ENDPOINT="+endpoint,
		"_51DEGREES_LICENSE_KEY="+testLicense,
		"_51DEGREES_JA4_HEADER=x-ja4",
		"_51DEGREES_H2_HEADER=x-h2")
}

// newJA4Visitor is a visitor whose TLS terminator reports its JA4 and HTTP/2
// settings.
func newJA4Visitor(t *testing.T, g *gate) *visitor {
	v := newVisitor(t, g)
	v.header.Set("User-Agent", "test-agent")
	v.header.Set("x-ja4", ja4Value)
	v.header.Set("x-h2", h2Value)
	return v
}

var high = `{"derived":{"humanconfidence":"High","humanconfidencesource":"Passive"}}`

func TestJA4GateSendsOnlyListedHeadersAndClientIPLast(t *testing.T) {
	cloud := newStandIn(t, ja4Answer(200, high))
	v := newJA4Visitor(t, startJA4(t, cloud.endpoint()))
	v.header.Set("Accept-Language", "en-GB")
	v.header.Set("Authorization", "Bearer secret")
	v.header.Set("Proxy-Authorization", "Basic secret")
	v.header.Set("Cookie", "a=b")
	v.header.Set("Referer", "https://example.com/a?b=c?d")
	v.header.Set("Protocol", "HTTP/3")
	v.header.Set("Request-Method", "PUT")
	v.header.Set("Signature", "forged")
	v.header.Set("Signature-Input", "forged")
	v.header.Set("ja4", "forged")
	v.header.Set("h2", "forged")
	v.header.Set("Client-IP", "203.0.113.9")
	v.header.Set("X-Other", "other")
	v.expectServed()
	if keys := cloud.callsTo("evidencekeys"); len(keys) != 1 || keys[0].method != http.MethodGet {
		t.Errorf("evidence keys were read %d times", len(keys))
	}
	calls := cloud.callsTo("json")
	if len(calls) != 1 {
		t.Fatalf("asked the cloud %d times, want once", len(calls))
	}
	var names []string
	form := url.Values{}
	for _, pair := range strings.Split(calls[0].body, "&") {
		name, value, _ := strings.Cut(pair, "=")
		name, _ = url.QueryUnescape(name)
		value, _ = url.QueryUnescape(value)
		names = append(names, name)
		form.Add(name, value)
	}
	want := "accept-language,referer,user-agent,ja4,h2,license,values,client-ip"
	if got := strings.Join(names, ","); got != want {
		t.Errorf("sent %s, want %s", got, want)
	}
	for name, value := range map[string]string{
		"accept-language": "en-GB",
		"referer":         "https://example.com/a",
		"user-agent":      "test-agent",
		"ja4":             ja4Value,
		"h2":              h2Value,
		"license":         testLicense,
		"values":          "derived.humanconfidence,derived.humanconfidencesource",
		"client-ip":       "127.0.0.1",
	} {
		if got := form[name]; len(got) != 1 || got[0] != value {
			t.Errorf("sent %s as %q, want %q", name, got, value)
		}
	}
	if calls[0].method != http.MethodPost || calls[0].path != "/api/v4/json" ||
		calls[0].license != "" {
		t.Errorf("asked with %+v", calls[0])
	}
}

func TestJA4GateKeepsTheAnswerForTheSameVisitor(t *testing.T) {
	cloud := newStandIn(t, ja4Answer(200, high))
	v := newJA4Visitor(t, startJA4(t, cloud.endpoint()))
	v.expectServed()
	v.expectServed()
	if calls := cloud.callsTo("json"); len(calls) != 1 {
		t.Errorf("asked %d times for the same visitor, want once", len(calls))
	}
	v.header.Set("x-ja4", "t13d1516h2_000000000000_000000000000")
	v.expectServed()
	if calls := cloud.callsTo("json"); len(calls) != 2 {
		t.Errorf("asked %d times after a new JA4, want twice", len(calls))
	}
	v.header.Set("x-h2", "1:4096|0|0|m,s,a,p")
	v.expectServed()
	if calls := cloud.callsTo("json"); len(calls) != 3 {
		t.Errorf("asked %d times after new HTTP/2 settings, want 3", len(calls))
	}
	if keys := cloud.callsTo("evidencekeys"); len(keys) != 1 {
		t.Errorf("evidence keys were read %d times, want once", len(keys))
	}
}

func TestJA4GateActsOnEachAnswer(t *testing.T) {
	for _, test := range []struct {
		name, body, location string
		status               int
	}{
		{"Low", `{"derived":{"humanconfidence":"Low","humanconfidencesource":"Passive"}}`, "/automated-access", 200},
		{"no value", `{"derived":{}}`, "/challenge", 200},
		{"error status", high, "/challenge", 500},
		{"not JSON", "High", "/challenge", 200},
	} {
		t.Run(test.name, func(t *testing.T) {
			cloud := newStandIn(t, ja4Answer(test.status, test.body))
			g := startJA4(t, cloud.endpoint())
			newJA4Visitor(t, g).expectRedirect(test.location)
			want := test.name == "Low"
			if logged := want && g.waitFor("Low: 127.0.0.1 test-agent") ||
				!want && strings.Contains(g.written(), "Low:"); logged != want {
				t.Errorf("Low logged %v", logged)
			}
		})
	}
}

func TestJA4GateNeverSendsAnOversizedBody(t *testing.T) {
	cloud := newStandIn(t, ja4Answer(200, high))
	v := newJA4Visitor(t, startJA4(t, cloud.endpoint()))
	v.header.Set("User-Agent", strings.Repeat("a", 16384))
	v.expectRedirect("/challenge")
	if calls := cloud.callsTo("json"); len(calls) != 0 {
		t.Errorf("sent %d oversized bodies", len(calls))
	}
}

func TestJA4GateCountsAnUnreachableCloudAsMedium(t *testing.T) {
	g := startJA4(t, closedEndpoint(t))
	newJA4Visitor(t, g).expectRedirect("/challenge")
	if !g.waitFor("51Degrees: ") {
		t.Error("the unreachable cloud was not logged")
	}
}

func TestJA4GateCountsASlowCloudAsMedium(t *testing.T) {
	list := ja4Answer(200, high)
	cloud := newStandIn(t, func(w http.ResponseWriter, call cloudCall) {
		if strings.HasSuffix(call.path, "/json") {
			<-call.gaveUp
			return
		}
		list(w, call)
	})
	v := newJA4Visitor(t, startJA4(t, cloud.endpoint()))
	v.expectRedirect("/challenge")
	// The gate asks the cloud once.
	if calls := cloud.callsTo("json"); len(calls) != 1 {
		t.Errorf("the slow cloud was asked %d times, want once", len(calls))
	}
}
