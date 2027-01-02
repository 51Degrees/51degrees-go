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

// A Human Confidence gate for a host whose TLS terminator or load balancer
// reports the visitor's JA4 and HTTP/2 settings, using only Go's standard
// library. There is no holding page. The server sends what it measures to
// the cloud, and Human Confidence comes straight back. Run it, then open
// http://localhost:5151/products/1
//
//	_51DEGREES_LICENSE_KEY=... _51DEGREES_JA4_HEADER=x-ja4 \
//	  _51DEGREES_H2_HEADER=x-h2 go run main.go
//
// Options:
//
//	-license-key  the License Key, used in place of its environment variable
//
// Environment variables:
//
//	_51DEGREES_LICENSE_KEY         stays on the server
//	_51DEGREES_JA4_HEADER          the request header holding the JA4
//	_51DEGREES_H2_HEADER           the request header holding the HTTP/2
//	                               settings
//	_51DEGREES_CLOUD_ENDPOINT      the API base, ending /api/v4/
//	_51DEGREES_EXAMPLE_HTTP_PORTS  the port, 5151 unless set
package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	endpoint = strings.TrimRight(env("_51DEGREES_CLOUD_ENDPOINT",
		"https://cloud.51degrees.com/api/v4/"), "/") + "/"
	licenseKey = os.Getenv("_51DEGREES_LICENSE_KEY") // stays on the server
	// The request headers your TLS terminator or load balancer puts the
	// visitor's JA4 and HTTP/2 settings in. Without them the answer has no
	// value.
	ja4Header = os.Getenv("_51DEGREES_JA4_HEADER")
	h2Header  = os.Getenv("_51DEGREES_H2_HEADER")
	port      = strings.TrimSpace(strings.Split(
		env("_51DEGREES_EXAMPLE_HTTP_PORTS", "5151"), ",")[0])
)

const (
	values  = "derived.humanconfidence,derived.humanconfidencesource"
	keepFor = 30 * time.Minute // ask the cloud again after 30 minutes
	timeout = 2 * time.Second  // a slow cloud can't hold up the website longer
	maxBody = 16384            // larger than any browser sends, never forwarded
)

// Headers on the cloud's list that a visitor can set to anything. They are
// never sent. protocol describes the connection, which only the server
// knows. Send the signature headers only if your server verifies Web Bot
// Auth. The last three are for your own server.
var dropped = map[string]bool{"protocol": true, "request-method": true, "id.usage": true,
	"id.email": true, "id.salt": true, "signature": true,
	"signature-input": true, "signature-agent": true,
	"cookie": true, "authorization": true, "proxy-authorization": true}

// client calls the cloud. Its limit covers the whole call, answer included.
var client = &http.Client{Timeout: timeout, CheckRedirect: checkRedirect}

// checkRedirect is the CheckRedirect setting of the example's client.
func checkRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// cloud calls the cloud, with a GET, or a POST of the form body when there
// is one. It returns the JSON answer, or nil for an error status or an
// answer that isn't JSON. It returns an error only when the cloud can't be
// reached or doesn't answer in 2 seconds.
func cloud(path, body string) (any, error) {
	var response *http.Response
	var err error
	if body == "" {
		response, err = client.Get(endpoint + path)
	} else {
		response, err = client.Post(endpoint+path,
			"application/x-www-form-urlencoded", strings.NewReader(body))
	}
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	text, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return nil, nil
	}
	var result any
	if json.Unmarshal(text, &result) != nil {
		return nil, nil
	}
	return result, nil
}

// The request headers the cloud uses, read on the first check and kept,
// guarded by mu.
var headerNames map[string]bool

// cloudHeaders returns the names of the request headers the cloud uses.
// Only these are sent. It returns nil when the cloud gave no list.
func cloudHeaders() (map[string]bool, error) {
	mu.Lock()
	names := headerNames
	mu.Unlock()
	if names == nil {
		keys, err := cloud("evidencekeys", "")
		list, ok := keys.([]any)
		if !ok {
			return nil, err
		}
		names = map[string]bool{}
		for _, key := range list {
			if name, ok := key.(string); ok && strings.HasPrefix(name, "header.") {
				names[strings.ToLower(name[7:])] = true
			}
		}
		mu.Lock()
		headerNames = names
		mu.Unlock()
	}
	return names, nil
}

// seen is the visitor's IP address, JA4 and HTTP/2 settings, as your server
// sees them. An empty value wasn't given.
type seen struct {
	ip, ja4, h2 string
}

// visitor returns what the server sees of the visitor. Behind a load
// balancer or CDN, take the address from the header yours sets instead.
func visitor(r *http.Request) seen {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	return seen{ip: ip, ja4: header(r, ja4Header), h2: header(r, h2Header)}
}

// header returns a request header's value, or empty when the name is.
func header(r *http.Request, name string) string {
	if name == "" {
		return ""
	}
	return r.Header.Get(name)
}

// humanCheck asks the cloud for the visitor's Human Confidence. It returns
// the answer to keep in the session. Medium when the cloud can't be reached
// or doesn't answer in time.
func humanCheck(r *http.Request) *human {
	v := visitor(r)
	answer := "Medium" // for an error status or an answer that isn't JSON
	headers, err := cloudHeaders()
	if headers != nil {
		var evidence []string
		add := func(name, value string) {
			evidence = append(evidence, url.QueryEscape(name)+"="+url.QueryEscape(value))
		}
		for name, value := range r.Header {
			name = strings.ToLower(name)
			// Only your TLS terminator's values count for ja4 and h2, and
			// the connection's address for client-ip, never ones the
			// visitor sends.
			if headers[name] && !dropped[name] && name != "ja4" &&
				name != "h2" && name != "client-ip" {
				text := strings.Join(value, ", ")
				if name == "referer" {
					// The Referer goes without its query string.
					text, _, _ = strings.Cut(text, "?")
				}
				add(name, text)
			}
		}
		sort.Strings(evidence)
		if v.ja4 != "" {
			add("ja4", v.ja4)
		}
		if v.h2 != "" {
			add("h2", v.h2)
		}
		// The License Key goes in the body, never the URL.
		add("license", licenseKey)
		add("values", values)
		add("client-ip", v.ip) // set last, from the connection
		body := strings.Join(evidence, "&")
		// Larger than any browser sends. Never forwarded, treated as Medium.
		var result any
		if len(body) <= maxBody {
			result, err = cloud("json", body)
		}
		object, _ := result.(map[string]any)
		derived, _ := object["derived"].(map[string]any)
		if value, ok := derived["humanconfidence"].(string); ok && value != "" {
			answer = value
		}
	}
	if err != nil {
		// The cloud couldn't be reached in time, so the value is Medium.
		fmt.Fprintln(os.Stderr, "51Degrees:", err)
		answer = "Medium"
	}
	if answer == "Low" {
		fmt.Println("Low:", v.ip, r.UserAgent())
	}
	return &human{answer: answer, until: time.Now().Add(keepFor), seen: v}
}

// session is what the server keeps for each session.
type session struct {
	human *human // the answer, once the session has been checked
}

// human is an answer, kept until a time, for the IP address, JA4 and HTTP/2
// settings it was given for.
type human struct {
	answer string
	until  time.Time
	seen   seen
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

// checked returns the session's answer, if it's still fresh and was given
// for this IP address, JA4 and HTTP/2 settings. Otherwise nil, and the
// session counts as unchecked.
func checked(s *session, r *http.Request) *human {
	mu.Lock()
	defer mu.Unlock()
	h := s.human
	if h != nil && time.Now().Before(h.until) && h.seen == visitor(r) {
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

// Printed when the server starts, with links to follow up.
const findOutMore = `Find out more:
	The Pipeline API: https://github.com/51Degrees/51degrees-go/tree/main/pipeline
	This gate, explained: https://51degrees.com/documentation/_services__cloud__human_confidence.html?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-ja4-gate&utm_term=find-out-more-guide
	Human Confidence quick start: https://51degrees.com/documentation/_human_confidence__quickstart.html?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-ja4-gate&utm_term=find-out-more-quickstart
	Contact us: https://51degrees.com/contact-us?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-ja4-gate&utm_term=find-out-more-contact`

var (
	productPath = regexp.MustCompile(`^/products/[^/]+$`)
	pricePath   = regexp.MustCompile(`^/api/prices/[^/]+$`)
)

// handle answers one request.
func handle(w http.ResponseWriter, r *http.Request) {
	s := sessionOf(w, r)
	path := r.URL.Path

	// Pages for people. Unchecked sessions are checked first.
	if r.Method == http.MethodGet && productPath.MatchString(path) {
		h := checked(s, r)
		if h == nil {
			h = humanCheck(r)
			mu.Lock()
			s.human = h
			mu.Unlock()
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

// readOptions takes the License Key from the command line, where it is given there.
// An option wins over its environment variable. It describes the options and
// ends the program when asked to, or when it can't read them.
func readOptions(arguments []string) {
	options := flag.NewFlagSet("human_confidence_ja4_gate", flag.ContinueOnError)
	// The message below is printed in place of the package's own.
	options.SetOutput(io.Discard)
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
