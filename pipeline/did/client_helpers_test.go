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

package did

// Shared builders for the client tests: signed envelopes with a chosen date
// and version, a key schedule as the remote server publishes one, a clock
// the tests move by hand, and a stand-in cloud that records every request
// and answers from a script, so no test here touches the network.

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	// clientResource is the Resource Key every stand-in client is built
	// with.
	clientResource = "AQAAAAAAAAA-resource"

	// clientLicense is the License Key the stand-in clients that hold one
	// are built with.
	clientLicense = "licence-key-value"

	// didTestDomain is the creator domain of the test envelopes.
	didTestDomain = "51degrees.com"
)

// didTestEpoch is the moment the envelope date counts minutes from.
var didTestEpoch = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

// didTestFirstStart is the start of the first key in a schedule, a Monday.
var didTestFirstStart = time.Date(2026, 8, 3, 0, 0, 0, 0, time.UTC)

// didTestSigner is a P-256 key pair and its public key in SPKI PEM form.
type didTestSigner struct {
	key *ecdsa.PrivateKey
	pem string
}

func didTestNewSigner(t *testing.T) *didTestSigner {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return &didTestSigner{
		key: key,
		pem: string(pem.EncodeToMemory(
			&pem.Block{Type: "PUBLIC KEY", Bytes: der})),
	}
}

// sign returns the 64-byte r||s signature over SHA-256 of the data.
func (s *didTestSigner) sign(t *testing.T, data []byte) []byte {
	t.Helper()
	h := sha256.Sum256(data)
	r, v, err := ecdsa.Sign(rand.Reader, s.key, h[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	v.FillBytes(sig[32:])
	return sig
}

// didTestProbabilisticPayload is a 37-byte Probabilistic payload with
// recognizable bytes.
func didTestProbabilisticPayload() []byte {
	p := make([]byte, 37)
	p[0] = 0b0000_0101
	copy(p[1:5], []byte{0x78, 0x56, 0x34, 0x12})
	for i := 0; i < 32; i++ {
		p[5+i] = byte(0x20 + i)
	}
	return p
}

// didTestRandomPayload is a 21-byte Random payload.
func didTestRandomPayload() []byte {
	p := make([]byte, 21)
	p[0] = 1<<6 | 0b001
	for i := 0; i < 16; i++ {
		p[5+i] = byte(0x40 + i)
	}
	return p
}

// didTestContextPayload is a Probabilistic payload, a Terms byte that states
// no terms, and then a creator context section of an arbitrary length.
func didTestContextPayload() []byte {
	p := append(didTestProbabilisticPayload(), 0)
	for i := 1; i < 24; i++ {
		p = append(p, byte(i))
	}
	return p
}

// didTestEnvelope returns the bytes of an envelope: the version byte, the
// domain and a zero, the minutes since the epoch and the payload length as
// little endian uint32 values, the payload, and the signature over all of
// those.
func didTestEnvelope(
	t *testing.T,
	s *didTestSigner,
	version byte,
	domain string,
	date time.Time,
	payload []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	b.WriteByte(version)
	b.WriteString(domain)
	b.WriteByte(0)
	minutes := uint32(date.Sub(didTestEpoch) / time.Minute)
	_ = binary.Write(&b, binary.LittleEndian, minutes)
	_ = binary.Write(&b, binary.LittleEndian, uint32(len(payload)))
	b.Write(payload)
	b.Write(s.sign(t, b.Bytes()))
	return b.Bytes()
}

// didTestIDFrom reads a FodID from the bytes, failing the test where they
// are not one.
func didTestIDFrom(t *testing.T, b []byte) *FodID {
	t.Helper()
	id, err := FromByteArray(b)
	if err != nil {
		t.Fatalf("the test envelope did not parse: %v", err)
	}
	return id
}

// didTestID is a version 3 Probabilistic FodID signed by the signer and
// dated as given.
func didTestID(t *testing.T, s *didTestSigner, date time.Time) *FodID {
	t.Helper()
	return didTestIDFrom(t, didTestEnvelope(
		t, s, 3, didTestDomain, date, didTestProbabilisticPayload()))
}

// didTestIDWith is didTestID with the payload, version and domain given.
func didTestIDWith(
	t *testing.T,
	s *didTestSigner,
	date time.Time,
	payload []byte,
	version byte,
	domain string) *FodID {
	t.Helper()
	return didTestIDFrom(t, didTestEnvelope(t, s, version, domain, date, payload))
}

// clientISO writes the moment as .NET's "o" format does, with seven
// fractional digits, which is what the key endpoint emits.
func clientISO(at time.Time) string {
	return at.UTC().Format("2006-01-02T15:04:05.0000000Z")
}

// clientClock is a clock the tests move by hand.
type clientClock struct {
	mu  sync.Mutex
	now time.Time
}

func newClientClock(at time.Time) *clientClock { return &clientClock{now: at} }

func (c *clientClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clientClock) set(at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = at
}

func (c *clientClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// clientScheduleEntry is one published key: its start, its key pair and
// its end, which is the zero time where the remote server sends none.
type clientScheduleEntry struct {
	start  time.Time
	signer *didTestSigner
	end    time.Time
}

// clientSchedule is a weekly key list, Monday 00:00 UTC starts, each with
// its own key pair, published as the remote server publishes it.
type clientSchedule struct {
	t       *testing.T
	mu      sync.Mutex
	spacing time.Duration
	entries []*clientScheduleEntry
}

func newClientSchedule(t *testing.T, count int, withEnds bool) *clientSchedule {
	t.Helper()
	s := &clientSchedule{t: t, spacing: 7 * 24 * time.Hour}
	for i := 0; i < count; i++ {
		s.entries = append(s.entries, &clientScheduleEntry{
			start:  didTestFirstStart.Add(time.Duration(i) * s.spacing),
			signer: didTestNewSigner(t),
		})
	}
	if withEnds {
		s.addEnds()
	}
	return s
}

func (s *clientSchedule) start(i int) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.entries[i].start
}

func (s *clientSchedule) end(i int) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.entries[i].end
}

func (s *clientSchedule) signer(i int) *didTestSigner {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.entries[i].signer
}

func (s *clientSchedule) ordered() []*clientScheduleEntry {
	o := append([]*clientScheduleEntry(nil), s.entries...)
	sort.Slice(o, func(i, j int) bool { return o[i].start.Before(o[j].start) })
	return o
}

// addEnds gives each entry the next entry's start as its end, and the
// newest the start of the key after it, which is not published yet.
func (s *clientSchedule) addEnds() {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.ordered()
	for i := 0; i+1 < len(o); i++ {
		o[i].end = o[i+1].start
	}
	o[len(o)-1].end = o[len(o)-1].start.Add(s.spacing)
}

// publishNext publishes the key that starts where the newest one ends, and
// returns its index.
func (s *clientSchedule) publishNext() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	o := s.ordered()
	newest := o[len(o)-1]
	start := newest.end
	var end time.Time
	if start.IsZero() {
		start = newest.start.Add(s.spacing)
	} else {
		end = start.Add(s.spacing)
	}
	s.entries = append(s.entries, &clientScheduleEntry{
		start: start, signer: didTestNewSigner(s.t), end: end})
	return len(s.entries) - 1
}

// endEarly ends the key at the moment, and returns its scheduled end.
func (s *clientSchedule) endEarly(i int, at time.Time) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	scheduled := s.entries[i].end
	s.entries[i].end = at
	return scheduled
}

// replace ends the key early at the moment and publishes a replacement from
// then to the replaced key's scheduled end, and returns its index.
func (s *clientSchedule) replace(i int, at time.Time) int {
	scheduled := s.endEarly(i, at)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = append(s.entries, &clientScheduleEntry{
		start: at, signer: didTestNewSigner(s.t), end: scheduled})
	return len(s.entries) - 1
}

// json returns the key list body, newest first so the client has to sort
// it. startField is startsAt or created. Where since is given, only the
// entries that start at or after it are listed, as the datetime parameter
// asks.
func (s *clientSchedule) json(startField string, since *time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var list []map[string]interface{}
	for _, e := range s.ordered() {
		if since != nil && e.start.Before(*since) {
			continue
		}
		entry := map[string]interface{}{"publicKey": e.signer.pem}
		if startField == "startsAt" {
			entry["startsAt"] = clientISO(e.start)
			entry["weekStart"] = clientISO(e.start)
			entry["created"] = clientISO(e.start.Add(-90 * 24 * time.Hour))
		} else {
			entry["created"] = clientISO(e.start)
		}
		if !e.end.IsZero() {
			entry["endsAt"] = clientISO(e.end)
		}
		list = append([]map[string]interface{}{entry}, list...)
	}
	if list == nil {
		list = []map[string]interface{}{}
	}
	b, _ := json.Marshal(list)
	return string(b)
}

// answer is the key route's answer, honoring the datetime parameter.
func (s *clientSchedule) answer() clientAnswer {
	return func(w http.ResponseWriter, r *http.Request, rec *clientRequest) {
		var since *time.Time
		if text := rec.query().Get("datetime"); text != "" {
			at, err := time.Parse(time.RFC3339Nano, text)
			if err != nil {
				http.Error(w, "bad datetime", http.StatusBadRequest)
				return
			}
			since = &at
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, s.json("startsAt", since))
	}
}

// clientRequest is one request the stand-in cloud received.
type clientRequest struct {
	Method     string
	Path       string
	RawQuery   string
	RequestURI string
	Header     http.Header
	Body       string
}

func (r clientRequest) query() url.Values {
	q, _ := url.ParseQuery(r.RawQuery)
	return q
}

// form returns the request body read as a form.
func (r clientRequest) form() url.Values {
	f, _ := url.ParseQuery(r.Body)
	return f
}

// since returns the start a key request asked from, and false where it
// asked for the whole list.
func (r clientRequest) since(t *testing.T) (time.Time, bool) {
	t.Helper()
	text := r.query().Get("datetime")
	if text == "" {
		return time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		t.Fatalf("datetime %q is not a date: %v", text, err)
	}
	return at, true
}

// clientAnswer answers one request to the stand-in cloud.
type clientAnswer func(w http.ResponseWriter, r *http.Request, rec *clientRequest)

// clientReply answers with the status and body.
func clientReply(status int, body string) clientAnswer {
	return func(w http.ResponseWriter, r *http.Request, rec *clientRequest) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

// clientReplyFunc answers with the status and body the function gives.
func clientReplyFunc(f func(rec *clientRequest) (int, string)) clientAnswer {
	return func(w http.ResponseWriter, r *http.Request, rec *clientRequest) {
		status, body := f(rec)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

// clientHangUp closes the connection without answering, so the request
// does not complete.
func clientHangUp() clientAnswer {
	return func(w http.ResponseWriter, r *http.Request, rec *clientRequest) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			panic("the stand-in cloud cannot hang up")
		}
		conn, _, err := hj.Hijack()
		if err != nil {
			panic(err)
		}
		_ = conn.Close()
	}
}

// clientRedirect answers with a redirect to the location.
func clientRedirect(status int, location string) clientAnswer {
	return func(w http.ResponseWriter, r *http.Request, rec *clientRequest) {
		w.Header().Set("Location", location)
		w.WriteHeader(status)
	}
}

// clientHeld answers once release is closed, after signaling on started
// that the request arrived.
func clientHeld(started chan<- struct{}, release <-chan struct{}, then clientAnswer) clientAnswer {
	return func(w http.ResponseWriter, r *http.Request, rec *clientRequest) {
		started <- struct{}{}
		<-release
		then(w, r, rec)
	}
}

// clientCloud is a stand-in remote server. It records every request and
// answers from a script keyed on the route under /api/v4/, being id/key,
// id/verify or id/redeem. Each route holds a queue of answers. Each request
// takes the first, and the last is kept for every later request.
type clientCloud struct {
	t        *testing.T
	server   *httptest.Server
	mu       sync.Mutex
	requests []clientRequest
	answers  map[string][]clientAnswer
}

func newClientCloud(t *testing.T) *clientCloud {
	t.Helper()
	c := &clientCloud{t: t, answers: map[string][]clientAnswer{}}
	c.server = httptest.NewServer(http.HandlerFunc(c.serve))
	t.Cleanup(c.server.Close)
	return c
}

// noKeepAlives closes each connection after its answer, so no request is
// made on a reused connection. Go's transport repeats a GET that failed on a
// reused connection, which would make one key fetch reach the stand-in cloud
// twice.
func (c *clientCloud) noKeepAlives() { c.server.Config.SetKeepAlivesEnabled(false) }

// endpoint is the cloud endpoint, with its /api/v4/ segment.
func (c *clientCloud) endpoint() string { return c.server.URL + "/api/v4/" }

func (c *clientCloud) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	rec := clientRequest{
		Method:     r.Method,
		Path:       r.URL.Path,
		RawQuery:   r.URL.RawQuery,
		RequestURI: r.RequestURI,
		Header:     r.Header.Clone(),
		Body:       string(body),
	}
	c.mu.Lock()
	c.requests = append(c.requests, rec)
	var answer clientAnswer
	for route, queue := range c.answers {
		if strings.HasPrefix(r.URL.Path, "/api/v4/"+route) && len(queue) > 0 {
			answer = queue[0]
			if len(queue) > 1 {
				c.answers[route] = queue[1:]
			}
			break
		}
	}
	c.mu.Unlock()
	if answer == nil {
		http.Error(w, "no answer scripted for "+r.URL.Path, http.StatusNotFound)
		return
	}
	answer(w, r, &rec)
}

// answer replaces the route's answers with the one given.
func (c *clientCloud) answer(route string, a clientAnswer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.answers[route] = []clientAnswer{a}
}

// reply replaces the route's answers with the status and body.
func (c *clientCloud) reply(route string, status int, body string) {
	c.answer(route, clientReply(status, body))
}

// queue adds answers to the route's queue, after any not yet taken.
func (c *clientCloud) queue(route string, answers ...clientAnswer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.answers[route] = append(c.answers[route], answers...)
}

// all returns a copy of every request received.
func (c *clientCloud) all() []clientRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]clientRequest(nil), c.requests...)
}

// count returns how many requests went to the route.
func (c *clientCloud) count(route string) int {
	n := 0
	for _, r := range c.all() {
		if strings.HasPrefix(r.Path, "/api/v4/"+route) {
			n++
		}
	}
	return n
}

// last returns the most recent request, failing the test where there is
// none.
func (c *clientCloud) last() clientRequest {
	c.t.Helper()
	all := c.all()
	if len(all) == 0 {
		c.t.Fatal("the stand-in cloud received no request")
	}
	return all[len(all)-1]
}

// clientBuild builds a Client for the stand-in cloud, with the License Key
// where one is given and the clock where one is given.
func clientBuild(t *testing.T, cloud *clientCloud, license string, clock *clientClock) *Client {
	t.Helper()
	b := NewClientBuilder().SetResourceKey(clientResource).SetEndpoint(cloud.endpoint())
	if license != "" {
		b.SetLicenseKey(license)
	}
	if clock != nil {
		b.setClock(clock.Now)
	}
	c, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// clientErrorOf returns the error as a *ClientError, failing the test where
// it is not one.
func clientErrorOf(t *testing.T, err error) *ClientError {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error, got none")
	}
	var ce *ClientError
	if !errors.As(err, &ce) {
		t.Fatalf("expected a *ClientError, got %T: %v", err, err)
	}
	return ce
}

// clientAssertNoPart fails the test where any run of four characters of any
// value appears in any of the texts.
func clientAssertNoPart(t *testing.T, texts []string, values ...string) {
	t.Helper()
	for _, v := range values {
		for i := 0; i+4 <= len(v); i++ {
			part := v[i : i+4]
			for _, text := range texts {
				if strings.Contains(text, part) {
					t.Errorf("%q, part of a hidden value, appears in %q", part, text)
				}
			}
		}
	}
}
