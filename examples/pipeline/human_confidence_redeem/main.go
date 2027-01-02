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

// Human Confidence gate demo server, using the Human Confidence client.
//
// The server puts a gate in front of one page, as a website gates a product
// page, an article or a form.
//
//  1. The first time a session asks for the page, the server makes a random
//     transaction, keeps it in the session, and sends a holding page. The
//     holding page loads the 51Degrees client script with the Resource Key
//     and that transaction, and posts the sealed result the script gives to
//     /human-check. The browser can't read the sealed result.
//  2. /human-check takes the transaction out of the session and redeems the
//     sealed result with did.HumanConfidenceClient and the License Key,
//     which only this server holds. Only a redemption whose outcome is
//     success gives High, Medium or Low. Every other outcome counts as
//     Medium, and so does a cloud that can't be reached in time.
//  3. The server keeps the Value in the session for 30 minutes and acts on
//     it. High gets the page, Medium goes to /challenge and Low goes to
//     /automated-access.
//
// Environment variables
//
//	_51DEGREES_RESOURCE_KEY    the Resource Key, required. It goes in the
//	                           page, and has to carry HumanConfidence, which
//	                           the server checks at start. With none, the
//	                           example says where to get one and ends
//	                           without an error
//	_51DEGREES_LICENSE_KEY     a License Key of the same account, which
//	                           redeems. It stays on this server
//	_51DEGREES_CLOUD_ENDPOINT  the API base including /api/v4/, defaults
//	                           to https://cloud.51degrees.com/api/v4/
//
// Run from examples/pipeline with
//
//	go run ./human_confidence_redeem
//
// then open http://localhost:5151/ in a browser.
package main

import (
	"context"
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

	"github.com/51Degrees/51degrees-go/pipeline/v4/did"
)

// contactUs is where to ask for a Resource Key with HumanConfidence.
const contactUs = "https://51degrees.com/contact-us?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-redeem&utm_term=contact-us"

// configuratorURL is where a Resource Key can be created for free.
const configuratorURL = "https://51degrees.com/configure/?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-redeem&utm_term=resource-key-required"

// findOutMore gives the links the page ends with, for the console when there
// is no page to show them.
const findOutMore = `
Find out more
  Documentation: https://51degrees.com/documentation/?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-redeem&utm_term=find-out-more
  Pricing: https://51degrees.com/pricing?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-redeem&utm_term=find-out-more
  Contact us: https://51degrees.com/contact-us?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-redeem&utm_term=find-out-more
  https://github.com/51Degrees/51degrees-go
`

// defaultEndpoint is the cloud API base used when none is set.
const defaultEndpoint = "https://cloud.51degrees.com/api/v4/"

// listenPort is the port the server listens on.
const listenPort = "5151"

const (
	// keepMinutes is how long a session keeps its Value before the page
	// checks again.
	keepMinutes = 30
	// cloudTimeoutSeconds is the longest a slow cloud can hold up the
	// website. A redeem that takes longer counts as Medium.
	cloudTimeoutSeconds = 2
	// maxSealedBytes is larger than any sealed result. A larger one is never
	// sent to the cloud.
	maxSealedBytes = 16384
	// maxFormBytes caps the body /human-check reads, leaving room for the
	// form encoding of a sealed result at maxSealedBytes.
	maxFormBytes = 4 * maxSealedBytes
	// transactionBytes is the bytes of random in each transaction.
	transactionBytes = 32
	// sessionIDBytes is the bytes of random in each session cookie.
	sessionIDBytes = 32
	// maxSessions caps the sessions kept, so requests that send no cookie
	// can't grow the server's memory without limit.
	maxSessions = 10000
	// pruneSeconds is how often the sessions are swept for ones unused for
	// keepMinutes.
	pruneSeconds = 60
)

// sessionCookie names the cookie that carries the session id.
const sessionCookie = "hcsession"

//go:embed page.html
var page string

// config holds the settings the example reads from the environment, and
// the cloud timeout, which the tests shorten.
type config struct {
	API      string
	Resource string
	License  string
	Timeout  time.Duration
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
		Timeout:  cloudTimeoutSeconds * time.Second,
	}
}

// session is what the server keeps for one visitor. A Value is kept until
// the time in until.
type session struct {
	transaction string
	value       did.HumanConfidenceValue
	source      string
	until       time.Time
	lastUsed    time.Time
}

// example serves the gated page, the two pages a gate sends visitors to,
// and the call the holding page makes.
type example struct {
	http.Handler
	cfg    config
	client *did.HumanConfidenceClient
	notice string
	now    func() time.Time

	mu       sync.Mutex
	sessions map[string]*session
	prunedAt time.Time
}

// newExample checks that the Resource Key carries HumanConfidence, writing
// to console when it doesn't, builds the Human Confidence client where
// there is a License Key, and returns the example.
func newExample(cfg config, console io.Writer) (*example, error) {
	e := &example{
		cfg:      cfg,
		now:      time.Now,
		sessions: map[string]*session{},
	}
	if cfg.License != "" {
		client, err := did.NewHumanConfidenceClientBuilder().
			SetLicenseKey(cfg.License).
			SetEndpoint(cfg.API).
			SetTimeout(cfg.Timeout).
			Build()
		if err != nil {
			return nil, err
		}
		e.client = client
	}
	switch carries, err := carriesHumanConfidence(cfg); {
	case err != nil:
		// The error is not shown, because its text can hold the address,
		// which holds the Resource Key.
		fmt.Fprintf(console, "Could not check the Resource Key's "+
			"properties at %saccessibleproperties.\n", cfg.API)
	case !carries:
		fmt.Fprintf(console, "The Resource Key does not include HumanConfidence, "+
			"so every visitor counts as Medium. Contact us for a key that "+
			"does, at %s\n", contactUs)
		e.notice = `<p class="notice">The Resource Key does not include ` +
			`HumanConfidence, so every visitor counts as Medium. <a href="` +
			contactUs + `">Contact us</a> for a key that does.</p>`
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", e.gate)
	mux.HandleFunc("GET /challenge", e.challenge)
	mux.HandleFunc("GET /automated-access", e.automatedAccess)
	mux.HandleFunc("POST /human-check", e.humanCheck)
	e.Handler = mux
	return e, nil
}

// accessibleProperties is the part of the cloud's accessibleproperties
// answer the check reads.
type accessibleProperties struct {
	Products map[string]struct {
		Properties []struct {
			Name string
		}
	}
}

// carriesHumanConfidence asks the cloud's accessibleproperties, with a plain
// HTTP request, whether the Resource Key carries HumanConfidence. A key
// without it gets no Value, so every visitor would count as Medium.
func carriesHumanConfidence(cfg config) (bool, error) {
	client := &http.Client{Timeout: cfg.Timeout, CheckRedirect: checkRedirect}
	response, err := client.Get(cfg.API + "accessibleproperties?resource=" +
		url.QueryEscape(cfg.Resource))
	if err != nil {
		return false, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return false, fmt.Errorf("status code %d", response.StatusCode)
	}
	var answer accessibleProperties
	if err := json.NewDecoder(response.Body).Decode(&answer); err != nil {
		return false, err
	}
	for _, product := range answer.Products {
		for _, property := range product.Properties {
			if strings.EqualFold(property.Name, "HumanConfidence") {
				return true, nil
			}
		}
	}
	return false, nil
}

// checkRedirect is the CheckRedirect setting of the example's client.
func checkRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// randomHex returns n bytes of random as hex.
func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// sessionFor returns the visitor's session, making one and setting its
// cookie where the request has none the server knows. Sessions unused for
// keepMinutes are removed once every pruneSeconds, and where maxSessions
// are kept the least recently used one makes room. The caller holds e.mu.
func (e *example) sessionFor(w http.ResponseWriter, r *http.Request) *session {
	now := e.now()
	if now.Sub(e.prunedAt) >= pruneSeconds*time.Second {
		e.prunedAt = now
		for id, s := range e.sessions {
			if now.Sub(s.lastUsed) > keepMinutes*time.Minute {
				delete(e.sessions, id)
			}
		}
	}
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		if s, ok := e.sessions[cookie.Value]; ok {
			s.lastUsed = now
			return s
		}
	}
	if len(e.sessions) >= maxSessions {
		oldest := ""
		for id, s := range e.sessions {
			if oldest == "" || s.lastUsed.Before(e.sessions[oldest].lastUsed) {
				oldest = id
			}
		}
		delete(e.sessions, oldest)
	}
	id := randomHex(sessionIDBytes)
	s := &session{lastUsed: now}
	e.sessions[id] = s
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    id,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	return s
}

// gate serves the gated page. A session with a Value kept is sent where its
// Value says. Any other session gets the holding page with a transaction of
// its own, which no cache may keep.
func (e *example) gate(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	s := e.sessionFor(w, r)
	kept := e.now().Before(s.until)
	value, source := s.value, s.source
	if !kept && s.transaction == "" {
		// A random value ties the sealed result the page gets to this
		// session.
		s.transaction = randomHex(transactionBytes)
	}
	transaction := s.transaction
	e.mu.Unlock()
	if kept {
		switch value {
		case did.HumanConfidenceHigh:
			e.writePage(w, "High", "", answerText(value, source))
		case did.HumanConfidenceLow:
			http.Redirect(w, r, "/automated-access", http.StatusSeeOther)
		default:
			http.Redirect(w, r, "/challenge", http.StatusSeeOther)
		}
		return
	}
	script := e.cfg.API + url.PathEscape(e.cfg.Resource) +
		".js?transaction=" + url.QueryEscape(transaction)
	e.writePage(w, "holding", script, "")
}

// challenge is where the gate sends Medium. Replace it with your own
// challenge, such as a CAPTCHA or a sign-in, and keep High in the session
// when it's passed.
func (e *example) challenge(w http.ResponseWriter, r *http.Request) {
	e.writePage(w, "Medium", "", e.keptAnswer(w, r))
}

// automatedAccess is where the gate sends Low. Replace it with a page that
// says how to license your content or data, and log the visit.
func (e *example) automatedAccess(w http.ResponseWriter, r *http.Request) {
	e.writePage(w, "Low", "", e.keptAnswer(w, r))
}

// keptAnswer gives the text that says what the server acted on for the
// session, or empty where it has no Value kept.
func (e *example) keptAnswer(w http.ResponseWriter, r *http.Request) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.sessionFor(w, r)
	if !e.now().Before(s.until) {
		return ""
	}
	return answerText(s.value, s.source)
}

// answerText says what the server acted on, for the page.
func answerText(value did.HumanConfidenceValue, source string) string {
	if source == "" {
		return "The server acted on HumanConfidence " + value.String() +
			", with no HumanConfidenceSource."
	}
	return "The server acted on HumanConfidence " + value.String() +
		", with HumanConfidenceSource " + source + "."
}

// humanCheck takes the sealed result the holding page posts as
// humanconfidence, redeems it for the session's transaction, and keeps the
// Value in the session. The transaction is taken out of the session first,
// so each one is used once.
func (e *example) humanCheck(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	sealed := r.PostFormValue("humanconfidence")
	e.mu.Lock()
	s := e.sessionFor(w, r)
	transaction := s.transaction
	s.transaction = ""
	e.mu.Unlock()
	value, source := e.redeem(r.Context(), sealed, transaction)
	e.mu.Lock()
	s.value, s.source = value, source
	s.until = e.now().Add(keepMinutes * time.Minute)
	e.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// redeem gives the Value and its source for a sealed result. An empty or
// oversized sealed result, or one from a session with no transaction, is
// never sent and counts as Medium, as does every redemption whose outcome
// is not success and a cloud that can't be reached in time. Those have no
// source.
func (e *example) redeem(
	ctx context.Context,
	sealed, transaction string) (did.HumanConfidenceValue, string) {
	if sealed == "" || len(sealed) > maxSealedBytes || transaction == "" ||
		e.client == nil {
		return did.HumanConfidenceMedium, ""
	}
	result, err := e.client.Redeem(ctx, sealed, transaction)
	if err != nil {
		// The client's errors hold no key, sealed result or transaction.
		log.Printf("No redemption, so the visitor counts as Medium. %v", err)
	}
	// On an error the result is nil, which gives Medium and no source.
	source := ""
	if s, ok := result.HumanConfidenceSource(); ok {
		source = s.String()
	}
	return result.HumanConfidence(), source
}

// writePage serves the page as one of its views, with the client script's
// address for the holding view. No view may come from a cache, because the
// holding view carries the session's transaction.
func (e *example) writePage(w http.ResponseWriter, view, script, answer string) {
	quoted, _ := json.Marshal(script)
	body := strings.NewReplacer(
		`"__SCRIPT__"`, string(quoted),
		"__VIEW__", view,
		"__ANSWER__", html.EscapeString(answer),
		"__NOTICE__", e.notice).Replace(page)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, body)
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
		fmt.Println("No _51DEGREES_LICENSE_KEY set. Nothing can be redeemed " +
			"without one, so every visitor counts as Medium.")
	}
	e, err := newExample(cfg, os.Stdout)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Human Confidence gate demo on http://localhost:%s/, using %s\n",
		listenPort, cfg.API)
	log.Fatal(http.ListenAndServe("localhost:"+listenPort, e))
}
