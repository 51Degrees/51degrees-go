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

// A Human Confidence gate in front of a retailer's product pages and price
// API, using only Go's standard library. Run it, then open
// http://localhost:5151/products/1
//
//	_51DEGREES_RESOURCE_KEY=... _51DEGREES_LICENSE_KEY=... go run main.go
//
// Options, each used in place of its environment variable:
//
//	-resource-key  the Resource Key
//	-license-key   the License Key
//
// Environment variables:
//
//	_51DEGREES_RESOURCE_KEY        goes in the holding page. With none, the
//	                               example says where to create one and ends
//	                               without an error
//	_51DEGREES_LICENSE_KEY         stays on the server, and redeems
//	_51DEGREES_CLOUD_ENDPOINT      the API base, ending /api/v4/
//	_51DEGREES_EXAMPLE_HTTP_PORTS  the port, 5151 unless set
//	_51DEGREES_GA4_MEASUREMENT_ID  your GA4 measurement ID, G-..., to send
//	                               Human Confidence to Google Analytics
//	_51DEGREES_GA4_API_SECRET      a Measurement Protocol API secret for
//	                               that stream, which stays on the server
//	_51DEGREES_GA4_ENDPOINT        GA4's collect address, unless set
package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	endpoint = strings.TrimRight(env("_51DEGREES_CLOUD_ENDPOINT",
		"https://cloud.51degrees.com/api/v4/"), "/") + "/"
	licenseKey = os.Getenv("_51DEGREES_LICENSE_KEY") // stays on the server
	// The Resource Key goes in the page.
	resourceKey = strings.TrimSpace(os.Getenv("_51DEGREES_RESOURCE_KEY"))
	port        = strings.TrimSpace(strings.Split(
		env("_51DEGREES_EXAMPLE_HTTP_PORTS", "5151"), ",")[0])
)

const (
	keepFor   = 30 * time.Minute // check again after 30 minutes
	timeout   = 2 * time.Second  // a slow cloud can't hold up the website longer
	maxSealed = 16384            // larger than any sealed value, never sent
)

var (
	ga4ID     = os.Getenv("_51DEGREES_GA4_MEASUREMENT_ID")
	ga4Secret = os.Getenv("_51DEGREES_GA4_API_SECRET") // server only
	// Google's validation server, /debug/mp/collect, answers with what is
	// wrong with an event and collects nothing.
	ga4Endpoint = env("_51DEGREES_GA4_ENDPOINT",
		"https://www.google-analytics.com/mp/collect")
)

// client makes the calls to the cloud and to GA4. Its limit covers the whole
// call, answer included.
var client = &http.Client{Timeout: timeout, CheckRedirect: checkRedirect}

// checkRedirect is the CheckRedirect setting of the example's client.
func checkRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// redeem redeems a sealed value with the cloud, for the session's
// transaction. It returns High, Medium or Low. Medium when the cloud can't
// be reached or doesn't answer in 2 seconds.
func redeem(sealed, transaction string) string {
	// An empty or oversized value is never sent, and counts as Medium. So is
	// a value from a session with no transaction, which can't be tied to it.
	if sealed == "" || len(sealed) > maxSealed || transaction == "" {
		return "Medium"
	}
	// The cloud redeems the value only for the transaction it was made for.
	body := url.Values{"sealedResult": {sealed}, "transaction": {transaction}}
	request, err := http.NewRequest(http.MethodPost, endpoint+"hc/redeem",
		strings.NewReader(body.Encode()))
	if err != nil {
		return "Medium"
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// The License Key goes in a header, never the URL or the page.
	request.Header.Set("X-51D-License-Key", licenseKey)
	response, err := client.Do(request)
	if err != nil {
		// The cloud couldn't be reached in time, so the value is Medium.
		return "Medium"
	}
	defer response.Body.Close()
	text, err := io.ReadAll(response.Body)
	if err != nil {
		// The answer didn't arrive in time, so the value is Medium.
		return "Medium"
	}
	// An error status counts as Medium.
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return "Medium"
	}
	var answer struct {
		Status          string `json:"status"`
		HumanConfidence string `json:"humanConfidence"`
	}
	if json.Unmarshal(text, &answer) != nil {
		// An answer that isn't JSON counts as Medium.
		return "Medium"
	}
	// Any status other than success counts as Medium.
	switch {
	case answer.Status != "success":
		return "Medium"
	case answer.HumanConfidence == "High", answer.HumanConfidence == "Medium",
		answer.HumanConfidence == "Low":
		return answer.HumanConfidence
	}
	return "Medium"
}

var (
	ga4ClientID  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
	ga4SessionID = regexp.MustCompile(`^[0-9]{1,15}$`)
)

// sendToGa4 sends the level to GA4 as the page's own event, fod, through the
// Measurement Protocol, so it joins the visitor's visit. It sends only when
// both GA4 settings are set and the page sent its GA4 client ID. answer is
// High, Medium or Low, and clientID and sessionID the page's GA4 client ID
// and session ID.
func sendToGa4(answer, clientID, sessionID string) {
	if ga4ID == "" || ga4Secret == "" || !ga4ClientID.MatchString(clientID) {
		return
	}
	params := map[string]any{"derived_humanconfidence": answer}
	// The session ID joins the event to the visit the page's tag started.
	if ga4SessionID.MatchString(sessionID) {
		params["session_id"], _ = strconv.ParseInt(sessionID, 10, 64)
	}
	body, _ := json.Marshal(struct {
		ClientID string `json:"client_id"`
		Events   []any  `json:"events"`
	}{clientID, []any{map[string]any{"name": "fod", "params": params}}})
	request, err := http.NewRequest(http.MethodPost, ga4Endpoint+
		"?measurement_id="+url.QueryEscape(ga4ID)+
		"&api_secret="+url.QueryEscape(ga4Secret), strings.NewReader(string(body)))
	if err != nil {
		fmt.Fprintln(os.Stderr, "GA4: the endpoint is not a URL")
		return
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	var text []byte
	if err == nil {
		defer response.Body.Close()
		text, err = io.ReadAll(response.Body)
	}
	if err != nil {
		// The error's text holds the URL, and so the API secret, so only its
		// kind is logged.
		kind := "request failed"
		if e, ok := err.(net.Error); ok && e.Timeout() {
			kind = "timeout"
		}
		fmt.Fprintln(os.Stderr, "GA4:", kind)
		return
	}
	// GA4 answers with no body. Its validation server answers with what is
	// wrong with the event, if anything.
	if response.StatusCode < 200 || response.StatusCode > 299 || len(text) > 0 {
		fmt.Println("GA4:", response.StatusCode, string(text))
	}
}

// holdingPage is the page an unchecked session gets. It loads the 51Degrees
// script with the Resource Key and the session's transaction value, posts
// the sealed value to /human-check, with the page's GA4 client ID and
// session ID when GA4 is set up, and reloads.
func holdingPage(transaction string) string {
	script := endpoint + url.PathEscape(resourceKey) + ".js?transaction=" +
		url.QueryEscape(transaction)
	id, _ := json.Marshal(ga4ID)
	// Your Google tag, with no page view for this holding page.
	tag := ""
	if ga4ID != "" {
		tag = `<script async src="` + html.EscapeString(
			"https://www.googletagmanager.com/gtag/js?id="+url.QueryEscape(ga4ID)) + `"></script>
<script>
window.dataLayer = window.dataLayer || [];
function gtag() { dataLayer.push(arguments); }
gtag('js', new Date());
gtag('config', ` + string(id) + `, { send_page_view: false });
</script>
`
	}
	return `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>One moment</title></head>
<body><p>One moment, please.</p>
` + tag + `<script src="` + html.EscapeString(script) + `"></script>
<script>
var GA4 = ` + string(id) + `;
var sent = false;
function send(value) {
  if (sent) return;
  sent = true;
  var body = 'humanconfidence=' + encodeURIComponent(value || '');
  var posted = false;
  function post() {
    if (posted) return;
    posted = true;
    fetch('/human-check', {
      method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      body: body
    }).finally(function () { location.reload(); });
  }
  if (!GA4 || typeof gtag === 'undefined') return post();
  // The GA4 client ID and session ID go with the sealed value, so the
  // server's event joins this visit. A blocked tag never answers, so the
  // page posts without them after a second.
  var asked = 0;
  function got(name) {
    return function (id) {
      if (id) body += '&' + name + '=' + encodeURIComponent(id);
      if (++asked === 2) post();
    };
  }
  gtag('get', GA4, 'client_id', got('ga_client_id'));
  gtag('get', GA4, 'session_id', got('ga_session_id'));
  setTimeout(post, 1000);
}
// If the script hasn't completed after 10 seconds, carry on without it.
setTimeout(function () { send(''); }, 10000);
if (typeof fod !== 'undefined') {
  fod.complete(function (data) {
    send(data.derived && data.derived.humanconfidence);
  });
}
</script></body></html>`
}

// session is what the server keeps for each session.
type session struct {
	transaction string // the transaction value, until it's used
	human       *human // the answer, once the session has been checked
}

// human is an answer, kept until a time, for the IP address it was given
// for.
type human struct {
	answer string
	until  time.Time
	ip     string
}

// Each session is kept on the server, under a random id in its cookie. mu
// guards the sessions and what they hold.
var (
	mu       sync.Mutex
	sessions = map[string]*session{}
	// The ids of the sessions, the oldest first.
	sessionIDs []string
)

// maxSessions is the most sessions kept at once. The oldest goes first.
const maxSessions = 10000

// randomHex returns 32 random bytes as hex.
func randomHex() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// sessionOf returns the request's session, or a new one with a cookie set on
// the response.
func sessionOf(w http.ResponseWriter, r *http.Request) *session {
	mu.Lock()
	defer mu.Unlock()
	if cookie, err := r.Cookie("sid"); err == nil && sessions[cookie.Value] != nil {
		return sessions[cookie.Value]
	}
	fresh := randomHex()
	s := &session{}
	if len(sessionIDs) >= maxSessions {
		delete(sessions, sessionIDs[0])
		sessionIDs = sessionIDs[1:]
	}
	sessions[fresh] = s
	sessionIDs = append(sessionIDs, fresh)
	http.SetCookie(w, &http.Cookie{Name: "sid", Value: fresh, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteLaxMode})
	return s
}

// ipOf returns the visitor's IP address. Behind a load balancer or CDN, take
// it from the header yours sets instead.
func ipOf(r *http.Request) string {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	return ip
}

// checked returns the session's answer, if it's still fresh and was given
// for this IP address. Otherwise nil, and the session counts as unchecked.
func checked(s *session, r *http.Request) *human {
	mu.Lock()
	defer mu.Unlock()
	h := s.human
	if h != nil && time.Now().Before(h.until) && h.ip == ipOf(r) {
		return h
	}
	return nil
}

// send sends an answer, with more headers as name and value pairs.
func send(w http.ResponseWriter, status int, body string, headers ...string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	for i := 0; i+1 < len(headers); i += 2 {
		w.Header().Set(headers[i], headers[i+1])
	}
	w.WriteHeader(status)
	io.WriteString(w, body)
}

// env returns an environment variable, or a default when it's not set.
func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

// Printed when the example starts, with links to follow up.
const findOutMore = `Find out more:
	The Pipeline API: https://github.com/51Degrees/51degrees-go/tree/main/pipeline
	This gate, explained: https://51degrees.com/documentation/_services__cloud__human_confidence.html?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-gate&utm_term=find-out-more-guide
	Human Confidence quick start: https://51degrees.com/documentation/_human_confidence__quickstart.html?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-gate&utm_term=find-out-more-quickstart
	Contact us: https://51degrees.com/contact-us?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-gate&utm_term=find-out-more-contact`

// contactUs is where to ask for a Resource Key with HumanConfidence.
const contactUs = "https://51degrees.com/contact-us?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-gate&utm_term=contact-us"

// createKey is where a Resource Key can be created for free.
const createKey = "https://51degrees.com/configure/?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-gate&utm_term=resource-key-required"

var (
	productPath = regexp.MustCompile(`^/products/[^/]+$`)
	pricePath   = regexp.MustCompile(`^/api/prices/[^/]+$`)
)

// handle answers one request.
func handle(w http.ResponseWriter, r *http.Request) {
	s := sessionOf(w, r)
	path := r.URL.Path

	// The holding page posts the sealed value here.
	if r.Method == http.MethodPost && path == "/human-check" {
		r.Body = http.MaxBytesReader(w, r.Body, 65536)
		sealed := r.PostFormValue("humanconfidence")
		// Take the transaction value out of the session, so it's used once.
		mu.Lock()
		transaction := s.transaction
		s.transaction = ""
		mu.Unlock()
		answer := redeem(sealed, transaction)
		if answer == "Low" {
			fmt.Println("Low:", ipOf(r), r.UserAgent())
		}
		mu.Lock()
		s.human = &human{answer, time.Now().Add(keepFor), ipOf(r)}
		mu.Unlock()
		sendToGa4(answer, r.PostFormValue("ga_client_id"),
			r.PostFormValue("ga_session_id"))
		send(w, http.StatusNoContent, "")
		return
	}

	// Pages for people. Unchecked sessions get the holding page first.
	if r.Method == http.MethodGet && productPath.MatchString(path) {
		h := checked(s, r)
		if h == nil {
			// A random value ties the sealed value the page gets to this
			// session.
			mu.Lock()
			if s.transaction == "" {
				s.transaction = randomHex()
			}
			transaction := s.transaction
			mu.Unlock()
			send(w, http.StatusOK, holdingPage(transaction),
				"Cache-Control", "no-store")
			return
		}
		if h.answer == "High" {
			send(w, http.StatusOK, "Product page with prices")
			return
		}
		location := "/challenge"
		if h.answer == "Low" {
			location = "/automated-access"
		}
		send(w, http.StatusFound, "", "Location", location)
		return
	}

	// APIs answer only sessions the gate has let in.
	if r.Method == http.MethodGet && pricePath.MatchString(path) {
		if h := checked(s, r); h == nil || h.answer != "High" {
			send(w, http.StatusForbidden, "")
			return
		}
		send(w, http.StatusOK, `{"price":19.99}`, "Content-Type", "application/json")
		return
	}
	if r.Method == http.MethodGet && path == "/challenge" {
		send(w, http.StatusOK, "Your CAPTCHA, sign-in, or notice goes here.")
		return
	}
	if r.Method == http.MethodGet && path == "/automated-access" {
		send(w, http.StatusOK, "This page is for people. To use our prices in "+
			"software, ask us about a data license.")
		return
	}
	send(w, http.StatusNotFound, "Not found")
}

// readOptions takes the keys from the command line, where they are given there.
// An option wins over its environment variable. It describes the options and
// ends the program when asked to, or when it can't read them.
func readOptions(arguments []string) {
	options := flag.NewFlagSet("human_confidence_gate", flag.ContinueOnError)
	// The message below is printed in place of the package's own.
	options.SetOutput(io.Discard)
	options.Func("resource-key", "the Resource `Key`, in place of "+
		"_51DEGREES_RESOURCE_KEY", func(value string) error {
		resourceKey = strings.TrimSpace(value)
		return nil
	})
	options.Func("license-key", "the License `Key`, in place of "+
		"_51DEGREES_LICENSE_KEY", func(value string) error {
		licenseKey = value
		return nil
	})
	err := options.Parse(arguments)
	if err == nil {
		return
	}
	code := 0
	if err != flag.ErrHelp {
		code = 2
		fmt.Fprintln(os.Stderr, "The options could not be read.")
	}
	fmt.Fprintln(os.Stderr, "Options:")
	options.SetOutput(os.Stderr)
	options.PrintDefaults()
	os.Exit(code)
}

func main() {
	readOptions(os.Args[1:])
	if resourceKey == "" {
		// With no Resource Key there is no page to serve, so the example
		// says how to get one and ends.
		fmt.Printf("No Resource Key was given, so the example does not "+
			"start its server. Put a Resource Key in the "+
			"_51DEGREES_RESOURCE_KEY environment variable, or give it with "+
			"the -resource-key option. Create one for free at %s\nHumanConfidence needs a Resource Key that includes "+
			"it, so contact us for one at %s\n", createKey, contactUs)
		fmt.Println(findOutMore)
		return
	}
	listener, err := net.Listen("tcp", "localhost:"+port)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Open http://localhost:" + port + "/products/1")
	fmt.Println(findOutMore)
	server := &http.Server{
		Handler: http.HandlerFunc(handle),
		// A limit on reading the request headers, so a slow client can't
		// hold a connection open.
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Fatal(server.Serve(listener))
}
