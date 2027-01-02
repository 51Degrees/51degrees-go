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

// Human Confidence demo server.
//
// Human Confidence says how likely it is that a person is looking at the
// page. The browser only ever holds it as a sealed value, and this server
// redeems that value with its License Key and acts on the answer.
//
//  1. The page. The first request of a session gets a random transaction
//     value, kept in the session. The page loads the 51Degrees client script
//     with the Resource Key and that value in its address, and is sent with
//     Cache-Control: no-store, so no cache gives one visitor's value to
//     another.
//  2. The sealed value. When the script completes, the page posts
//     derived.humanconfidence, a sealed value it can't read, to this server
//     as humanconfidence.
//  3. The redeem. This server takes the session's transaction out of the
//     session, so it's used once, and posts it with the sealed value as
//     sealedResult to the cloud's hc/redeem, with the License Key in the
//     X-51D-License-Key header. A status of success gives High, Medium or
//     Low. Any other answer, or none, counts as Medium. The server then acts
//     on it, here by writing it to the console. Being a demo, it also shows
//     the answer in the page. Code you copy keeps it on the server.
//
// Nothing the visitor sends is passed on to the cloud by this server, so a
// visitor can't supply the JA4, HTTP/2 settings or IP address that Human
// Confidence is judged on. The cloud measures those on the browser's own
// connection when the client script calls it.
//
// The Pipeline API's Cloud Request Engine checks at start that the
// Resource Key includes HumanConfidence. Where it doesn't, the server makes
// one request for the Property, and the console and the page show the message
// that says why it has no value.
//
// Environment variables
//
//	_51DEGREES_RESOURCE_KEY    the Resource Key, required. With none, the
//	                           example says where to get one and ends
//	                           without an error
//	_51DEGREES_LICENSE_KEY     a License Key of the same account, needed
//	                           to redeem. It stays on this server
//	_51DEGREES_CLOUD_ENDPOINT  the API base including /api/v4/, defaults
//	                           to https://cloud.51degrees.com/api/v4/
//	PORT                       the port to listen on, defaults to 5151
//
// Run from examples/pipeline with
//
//	go run ./human_confidence
//
// then open http://localhost:5151/ in a browser.
package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/humanconfidence"
	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/derivedproperty"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// contactUs is where to ask for a Resource Key with HumanConfidence.
const contactUs = "https://51degrees.com/contact-us?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence&utm_term=contact-us"

// configuratorURL is where a Resource Key can be created for free.
const configuratorURL = "https://51degrees.com/configure/?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence&utm_term=resource-key-required"

// findOutMore gives the links the page ends with, for the console when there
// is no page to show them.
const findOutMore = `
Find out more
  Documentation: https://51degrees.com/documentation/?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence&utm_term=find-out-more
  Pricing: https://51degrees.com/pricing?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence&utm_term=find-out-more
  Contact us: https://51degrees.com/contact-us?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence&utm_term=find-out-more
  https://github.com/51Degrees/51degrees-go
`

// defaultEndpoint is the cloud API base used when none is set.
const defaultEndpoint = "https://cloud.51degrees.com/api/v4/"

//go:embed page.html
var page string

// sessionCookie names the cookie that holds the session id.
const sessionCookie = "hcsession"

// maxSealed is the longest sealed value the server sends to the cloud.
// Anything longer isn't one.
const maxSealed = 16384

// sessionLifetime is how long the demo keeps a session's transaction.
const sessionLifetime = 30 * time.Minute

// maxSessions caps the sessions the demo keeps in memory.
const maxSessions = 10000

// redeemTimeout limits the redeem call, so a slow cloud can't hold up the
// visitor. A call that runs out counts as Medium.
const redeemTimeout = 2 * time.Second

// config holds the settings the example reads from the environment.
type config struct {
	API      string
	Resource string
	License  string
}

// loadConfig reads the settings through getenv, which is os.Getenv outside
// the tests.
func loadConfig(getenv func(string) string) config {
	api := strings.TrimSpace(getenv("_51DEGREES_CLOUD_ENDPOINT"))
	if api == "" {
		api = defaultEndpoint
	}
	return config{
		API:      strings.TrimRight(api, "/") + "/",
		Resource: strings.TrimSpace(getenv("_51DEGREES_RESOURCE_KEY")),
		License:  strings.TrimSpace(getenv("_51DEGREES_LICENSE_KEY")),
	}
}

// listenPort gives the port to listen on, from PORT or 5151.
func listenPort(getenv func(string) string) string {
	if port := strings.TrimSpace(getenv("PORT")); port != "" {
		return port
	}
	return "5151"
}

// example serves the page and the call the page makes with its sealed value.
type example struct {
	http.Handler
	cfg     config
	client  *http.Client
	cre     *requestengine.CloudRequestEngine
	console io.Writer
	notice  string

	// mu guards sessions, which holds each session's transaction value by
	// the session id this server issued. It's a demo store, in memory and
	// in this process only. A real site keeps the transaction in its own
	// session store.
	mu       sync.Mutex
	sessions map[string]session
}

// newExample builds the Cloud Request Engine, checks that the Resource Key
// has HumanConfidence, writing to console when it doesn't, and returns the
// example. Close it to close the engine.
func newExample(cfg config, client *http.Client, console io.Writer) (*example, error) {
	cre, err := requestengine.NewBuilder().
		SetEndpoint(cfg.API).
		SetResourceKey(cfg.Resource).
		SetHTTPClient(client).
		Build()
	if err != nil {
		return nil, err
	}
	e := &example{cfg: cfg, client: client, cre: cre, console: console,
		sessions: map[string]session{}}
	products, err := cre.PublicProperties()
	switch {
	case err != nil:
		fmt.Fprintf(console, "Could not check the Resource Key's properties. %v\n", err)
	case !hasHumanConfidence(products):
		fmt.Fprintf(console, "The Resource Key does not include HumanConfidence. "+
			"Contact us for a key that does, at %s\n", contactUs)
		e.notice = `<p class="notice">The Resource Key does not include ` +
			`HumanConfidence. <a href="` + contactUs +
			`">Contact us</a> for a key that does.</p>`
		if message := noValueMessage(cre); message != "" {
			fmt.Fprintf(console, "HumanConfidence has no value. %s\n", message)
			e.notice += `<p class="notice">HumanConfidence has no value. ` +
				html.EscapeString(message) + `</p>`
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", e.servePage)
	mux.HandleFunc("POST /human-check", e.humanCheck)
	e.Handler = mux
	return e, nil
}

// Close closes the Cloud Request Engine.
func (e *example) Close() error { return e.cre.Close() }

// hasHumanConfidence says whether any product holds HumanConfidence.
func hasHumanConfidence(products map[string]requestengine.ProductMeta) bool {
	for _, product := range products {
		for _, property := range product.Properties {
			if strings.EqualFold(property.Name, humanconfidence.HumanConfidence) {
				return true
			}
		}
	}
	return false
}

// noValueMessage reads HumanConfidence through a Pipeline, for a request with
// no Evidence, and gives the message that says why it has no value. That is
// the cloud's own reason where its answer gives one. It gives an empty
// message where there is a value, or where the Property can't be read. A
// website reads the message of any Property with no value in the same way.
func noValueMessage(cre *requestengine.CloudRequestEngine) string {
	// The example closes the Cloud Request Engine itself.
	pipeline, err := core.NewPipelineBuilder().
		SetAutoCloseElements(false).
		SetSuppressProcessExceptions(true).
		AddFlowElement(cre).
		AddFlowElement(humanconfidence.New(nil)).
		Build()
	if err != nil {
		return ""
	}
	defer pipeline.Close()
	flowData := pipeline.CreateFlowData()
	defer flowData.Close()
	if err := flowData.Process(); err != nil {
		return ""
	}
	derived, err := core.Get[*derivedproperty.Data](flowData)
	if err != nil {
		return ""
	}
	value, err := derivedproperty.GetAs[engines.AspectPropertyValue[string]](
		derived, humanconfidence.HumanConfidence)
	if err != nil || value.HasValue() {
		return ""
	}
	return value.NoValueMessage()
}

// randomValue gives 32 random bytes as hex, for a session id or a
// transaction value.
func randomValue() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// session is what the demo keeps for a session.
type session struct {
	transaction string
	created     time.Time
}

// pruneLocked drops sessions older than sessionLifetime, and when the store
// is still full, drops the oldest until there is room for one more. Call it
// with mu held.
func (e *example) pruneLocked(now time.Time) {
	for id, s := range e.sessions {
		if now.Sub(s.created) > sessionLifetime {
			delete(e.sessions, id)
		}
	}
	for len(e.sessions) >= maxSessions {
		oldest := ""
		for id, s := range e.sessions {
			if oldest == "" || s.created.Before(e.sessions[oldest].created) {
				oldest = id
			}
		}
		delete(e.sessions, oldest)
	}
}

// servePage serves the page with the session's transaction value in the
// client script's address. A request whose cookie names no session this
// server issued, or one that has expired, gets a new session and value, so
// a visitor can't choose the id.
func (e *example) servePage(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	e.mu.Lock()
	e.pruneLocked(now)
	var id string
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		if _, ok := e.sessions[cookie.Value]; ok {
			id = cookie.Value
		}
	}
	if id == "" {
		id = randomValue()
		e.sessions[id] = session{transaction: randomValue(), created: now}
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: id, Path: "/",
			HttpOnly: true, SameSite: http.SameSiteLaxMode})
	}
	transaction := e.sessions[id].transaction
	e.mu.Unlock()
	script := e.cfg.API + url.PathEscape(e.cfg.Resource) + ".js?transaction=" +
		url.QueryEscape(transaction)
	body := strings.NewReplacer(
		"__SCRIPT__", script,
		"__NOTICE__", e.notice).Replace(page)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, body)
}

// answer is what the redeem gave, being the level and the status the cloud
// gave, or why there was no call or no status.
type answer struct {
	HumanConfidence string `json:"humanConfidence"`
	Status          string `json:"status"`
}

// humanCheck redeems the sealed value the page posted as humanconfidence,
// for the session's transaction, which it takes out of the session so it's
// used once. The server then acts on the answer.
func (e *example) humanCheck(w http.ResponseWriter, r *http.Request) {
	transaction := ""
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		e.mu.Lock()
		if s, ok := e.sessions[cookie.Value]; ok &&
			time.Since(s.created) <= sessionLifetime {
			transaction = s.transaction
		}
		delete(e.sessions, cookie.Value)
		e.mu.Unlock()
	}
	result := e.redeem(r.FormValue("humanconfidence"), transaction)
	// This is where a site acts on the answer, for example by serving the
	// page for High and a challenge for Medium. The demo writes it down.
	fmt.Fprintf(e.console, "Human Confidence %s, status %s\n",
		result.HumanConfidence, result.Status)
	writeJSON(w, result)
}

// redeem posts the sealed value and the transaction to the cloud's
// hc/redeem, with the License Key in the X-51D-License-Key header. Only a
// status of success gives the level the cloud returns. Anything else counts
// as Medium.
func (e *example) redeem(sealed, transaction string) answer {
	switch {
	case e.cfg.License == "":
		return answer{"Medium", "no License Key, so nothing was redeemed"}
	case transaction == "":
		return answer{"Medium", "no transaction for this session, so nothing was redeemed"}
	case sealed == "" || len(sealed) > maxSealed:
		return answer{"Medium", "no sealed value, so nothing was redeemed"}
	}
	request, err := http.NewRequest(http.MethodPost, e.cfg.API+"hc/redeem",
		strings.NewReader(url.Values{
			"sealedResult": {sealed},
			"transaction":  {transaction},
		}.Encode()))
	if err != nil {
		return answer{"Medium", err.Error()}
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("X-51D-License-Key", e.cfg.License)
	client := *e.client
	client.Timeout = redeemTimeout
	client.CheckRedirect = checkRedirect
	response, err := client.Do(request)
	if err != nil {
		return answer{"Medium", "the cloud could not be reached"}
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return answer{"Medium", fmt.Sprintf("HTTP %d", response.StatusCode)}
	}
	var result answer
	if err := json.NewDecoder(io.LimitReader(response.Body, 64*1024)).Decode(&result); err != nil {
		return answer{"Medium", fmt.Sprintf("HTTP %d with no JSON answer", response.StatusCode)}
	}
	if result.Status != "success" {
		return answer{"Medium", result.Status}
	}
	switch result.HumanConfidence {
	case "High", "Medium", "Low":
		return result
	}
	return answer{"Medium", "success with no level"}
}

// checkRedirect is the CheckRedirect setting of the example's client.
func checkRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// writeNoResourceKey writes to console that the example needs a Resource
// Key, where to create one, that HumanConfidence needs a key that includes
// it, and the links the page would have ended with.
func writeNoResourceKey(console io.Writer) {
	fmt.Fprintf(console, "No Resource Key was given, so the example does not "+
		"start its server. Put a Resource Key in the _51DEGREES_RESOURCE_KEY "+
		"environment variable. Create one for free at %s\n"+
		"HumanConfidence needs a Resource Key that includes it, so contact "+
		"us for one at %s\n",
		configuratorURL, contactUs)
	fmt.Fprint(console, findOutMore)
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(value)
}

func main() {
	cfg := loadConfig(os.Getenv)
	if cfg.Resource == "" {
		// With no Resource Key there is no page to serve, so the example
		// says how to get one and ends cleanly, which lets it run with no
		// settings.
		writeNoResourceKey(os.Stdout)
		return
	}
	if cfg.License == "" {
		fmt.Println("No _51DEGREES_LICENSE_KEY set. The page still runs the " +
			"browser tests, but redeeming needs a License Key, so every " +
			"answer is Medium.")
	}
	// A short limit, so a slow cloud can't hang the demo.
	client := &http.Client{Timeout: 10 * time.Second}
	e, err := newExample(cfg, client, os.Stdout)
	if err != nil {
		log.Fatal(err)
	}
	defer e.Close()
	port := listenPort(os.Getenv)
	fmt.Printf("Human Confidence demo on http://localhost:%s/, using %s\n", port, cfg.API)
	server := &http.Server{
		Addr:    "localhost:" + port,
		Handler: e,
		// A limit on reading the request headers, so a slow client can't
		// hold a connection open.
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Fatal(server.ListenAndServe())
}
