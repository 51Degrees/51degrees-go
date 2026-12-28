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

package agentsignature

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// The test agent, which signs with the Ed25519 test key of RFC 9421 Appendix
// B.1.4.
const (
	testAgent        = "https://signature-agent.test"
	testDirectoryURL = testAgent + DirectoryPath
	testX            = "JrQLj5P_89iXES9-vFgrIy29clF9CC_oPPsw3c5D0bs"
	testThumbprint   = "poqkLGiymh_W0uP6PZFw-dvez3QJT5SolqXBCW38r0U"
	// testCreated is 1 January 2025, when the test signatures are made.
	testCreated = 1_735_689_600
	// testExpires is in 2124, so the test signatures stay valid.
	testExpires = 4_889_289_600
)

// testNow is the time the tests' clock gives, just after testCreated.
var testNow = time.Unix(testCreated+100, 0)

// testSeed is the private part of the Ed25519 test key of RFC 9421 Appendix
// B.1.4.
var testSeed = func() []byte {
	var key struct{ D string }
	raw, err := os.ReadFile("testdata/ed25519.json")
	if err != nil {
		panic(err)
	}
	if err := json.Unmarshal(raw, &key); err != nil {
		panic(err)
	}
	seed, err := base64.RawURLEncoding.DecodeString(key.D)
	if err != nil {
		panic(err)
	}
	return seed
}()

// testDirectory gives the key directory holding the test key.
func testDirectory(purpose string) string {
	extra := ""
	if purpose != "" {
		extra = fmt.Sprintf(`,"purpose":%q`, purpose)
	}
	return fmt.Sprintf(`{"keys":[{"kty":"OKP","crv":"Ed25519",`+
		`"kid":"test-key-ed25519","x":%q}]%s}`, testX, extra)
}

// signer says what to sign, with the defaults a Web Bot Auth agent uses.
type signer struct {
	label          string
	host           string
	coverAuthority bool
	agent          string
	agentLabel     string
	// agentParams are parameters of the Signature-Agent member, written
	// into the header and the signed member value alike.
	agentParams string
	created     *int64
	expires     *int64
	keyID       *string
	algorithm   *string
	nonce       *string
	tag         *string
	// tagAsToken writes the tag as a Token rather than a String.
	tagAsToken bool
	// asToken names the parameters among keyid, alg and nonce written as a
	// Token rather than a String.
	asToken map[string]bool
	// agentKeyAsToken writes the signature-agent component's key as a Token.
	agentKeyAsToken bool
	// extra are more components, as their identifier and value.
	extra [][2]string
	// sign signs the base, with the test key where it is nil.
	sign func([]byte) []byte
}

func ptr[T any](v T) *T { return &v }

func newSigner() *signer {
	return &signer{
		label:          "sig1",
		host:           "example.com",
		coverAuthority: true,
		agent:          testAgent,
		agentLabel:     "agent1",
		created:        ptr[int64](testCreated),
		expires:        ptr[int64](testExpires),
		keyID:          ptr(testThumbprint),
		algorithm:      ptr("ed25519"),
		tag:            ptr(TagWebBotAuth),
	}
}

// signed holds the three headers of a signed request, and the signature base
// they were signed over.
type signed struct {
	signature, input, agent string
	base                    string
}

// signRequest signs the request. The signature base is written out here line
// by line rather than with the Element's own code, so that a fault in how the
// Element builds it shows as a failed test.
func (s *signer) signRequest() signed {
	var components [][2]string
	if s.coverAuthority {
		components = append(components, [2]string{`"@authority"`, strings.ToLower(s.host)})
	}
	var agentHeader string
	if s.agent != "" {
		member := `"` + s.agent + `"` + s.agentParams
		if s.agentLabel != "" {
			agentHeader = s.agentLabel + "=" + member
			key := `"` + s.agentLabel + `"`
			if s.agentKeyAsToken {
				key = s.agentLabel
			}
			components = append(components, [2]string{`"signature-agent";key=` + key, member})
		} else {
			agentHeader = member
			components = append(components, [2]string{`"signature-agent"`, member})
		}
	}
	components = append(components, s.extra...)
	ids := make([]string, len(components))
	for i, c := range components {
		ids[i] = c[0]
	}
	params := "(" + strings.Join(ids, " ") + ")"
	if s.created != nil {
		params += fmt.Sprintf(";created=%d", *s.created)
	}
	if s.expires != nil {
		params += fmt.Sprintf(";expires=%d", *s.expires)
	}
	for _, p := range []struct {
		name  string
		value *string
	}{{"keyid", s.keyID}, {"alg", s.algorithm}, {"nonce", s.nonce}, {"tag", s.tag}} {
		if p.value != nil && ((p.name == "tag" && s.tagAsToken) || s.asToken[p.name]) {
			params += ";" + p.name + "=" + *p.value
		} else if p.value != nil {
			params += fmt.Sprintf(";%s=%q", p.name, *p.value)
		}
	}
	var base strings.Builder
	for _, c := range components {
		base.WriteString(c[0] + ": " + c[1] + "\n")
	}
	base.WriteString(`"@signature-params": ` + params)
	sign := s.sign
	if sign == nil {
		key := ed25519.NewKeyFromSeed(testSeed)
		sign = func(b []byte) []byte { return ed25519.Sign(key, b) }
	}
	return signed{
		signature: s.label + "=:" + base64.StdEncoding.EncodeToString(sign([]byte(base.String()))) + ":",
		input:     s.label + "=" + params,
		agent:     agentHeader,
		base:      base.String(),
	}
}

// evidence gives the Evidence of the signed request arriving at example.com
// over HTTPS, under prefix.
func (s signed) evidence(prefix string) map[string]any {
	e := map[string]any{
		prefix + ".signature":       s.signature,
		prefix + ".signature-input": s.input,
		prefix + ".host":            "example.com",
		prefix + ".protocol":        "https",
	}
	if s.agent != "" {
		e[prefix+".signature-agent"] = s.agent
	}
	return e
}

// fakeResponse is one answer of the fake client.
type fakeResponse struct {
	status      int
	contentType string
	body        string
	headers     map[string]string
	// delay holds the answer back.
	delay time.Duration
	// hold holds the answer back until it is closed.
	hold chan struct{}
	// finalURL is the address the client says answered, as a client that
	// follows a redirect would say, where it is not the one asked for.
	finalURL string
	// err, where it is set, is what the client gives in place of an answer.
	err error
}

// directoryResponse serves a key directory as the directory media type.
func directoryResponse(body string) *fakeResponse {
	return &fakeResponse{status: http.StatusOK, contentType: DirectoryMediaType, body: body}
}

// fakeTransport answers from memory, counts the requests it gets for each
// address, and fails for any address it has no answer for.
type fakeTransport struct {
	mu        sync.Mutex
	responses map[string]*fakeResponse
	calls     map[string]int
	requests  []*http.Request
}

func newFakeTransport() *fakeTransport {
	return &fakeTransport{responses: map[string]*fakeResponse{}, calls: map[string]int{}}
}

func (f *fakeTransport) with(url string, r *fakeResponse) *fakeTransport {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.responses[url] = r
	return f
}

func (f *fakeTransport) count(url string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[url]
}

func (f *fakeTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	url := request.URL.String()
	f.mu.Lock()
	f.calls[url]++
	f.requests = append(f.requests, request)
	r := f.responses[url]
	f.mu.Unlock()
	if r == nil {
		return nil, fmt.Errorf("nothing is served at %s", url)
	}
	if r.hold != nil {
		select {
		case <-r.hold:
		case <-request.Context().Done():
			return nil, request.Context().Err()
		}
	}
	if r.delay > 0 {
		select {
		case <-time.After(r.delay):
		case <-request.Context().Done():
			return nil, request.Context().Err()
		}
	}
	if r.err != nil {
		return nil, r.err
	}
	answered := request
	if r.finalURL != "" {
		answered = request.Clone(request.Context())
		answered.URL, _ = answered.URL.Parse(r.finalURL)
	}
	header := http.Header{}
	if r.contentType != "" {
		header.Set("Content-Type", r.contentType)
	}
	for k, v := range r.headers {
		header.Set(k, v)
	}
	return &http.Response{
		StatusCode:    r.status,
		Header:        header,
		Body:          io.NopCloser(strings.NewReader(r.body)),
		ContentLength: -1,
		Request:       answered,
	}, nil
}

// longLimit is the wait budget and the fetch timeout of a test that is not
// about either. It is far longer than any work of a test, so it only ends a
// test that hangs. A test of a limit sets its own.
const longLimit = 5 * time.Minute

// runToEnd runs f, and fails t where f is still running after longLimit.
func runToEnd(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(longLimit):
		t.Fatalf("%s hasn't ended after %v", what, longLimit)
	}
}

// harness is a Pipeline holding only the Element, built with the fake
// client.
type harness struct {
	transport *fakeTransport
	pipeline  core.Pipeline
	element   *Element
	log       *strings.Builder
}

// logTo gives a logger that writes to log.
func logTo(log *strings.Builder) *slog.Logger {
	return slog.New(slog.NewTextHandler(&lockedWriter{w: log}, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// lockedWriter lets several goroutines log into one builder.
type lockedWriter struct {
	mu sync.Mutex
	w  *strings.Builder
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// newHarness builds the harness, with the test clock, limits no test reaches,
// and the builder configured as configure says.
func newHarness(t *testing.T, transport *fakeTransport, configure func(*Builder) *Builder) *harness {
	t.Helper()
	log := &strings.Builder{}
	b := NewBuilder().SetHTTPClient(&http.Client{Transport: transport}).
		SetWaitBudget(longLimit).SetFetchTimeout(longLimit).
		setClock(func() time.Time { return testNow }).SetLogger(logTo(log))
	if configure != nil {
		b = configure(b)
	}
	e, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	p, err := core.NewPipelineBuilder().SetLogger(logTo(log)).AddFlowElement(e).Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return &harness{transport: transport, pipeline: p, element: e, log: log}
}

// withTestKey gives a harness whose client serves the test key's directory.
func withTestKey(t *testing.T) *harness {
	return newHarness(t, newFakeTransport().with(testDirectoryURL,
		directoryResponse(testDirectory(""))), nil)
}

// waitEnd gives the end of a wait that starts now and that no test reaches, on
// the clock the Element reads.
func (h *harness) waitEnd() time.Time { return h.element.settings.clock().Add(longLimit) }

// process processes the Evidence and gives the Element Data.
func (h *harness) process(t *testing.T, evidence map[string]any) *Data {
	t.Helper()
	fd := h.pipeline.CreateFlowData()
	t.Cleanup(func() { fd.Close() })
	fd.AddEvidenceMap(evidence)
	if err := fd.Process(); err != nil {
		t.Fatal(err)
	}
	d, err := core.Get[*Data](fd)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// merged joins the Evidence maps, later ones replacing earlier ones.
func merged(maps ...map[string]any) map[string]any {
	out := map[string]any{}
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

// outcomeOf gives the status and the reason.
func outcomeOf(t *testing.T, d *Data) (string, string) {
	t.Helper()
	status, err := d.AgentSignature().Value()
	if err != nil {
		t.Fatalf("AgentSignature has no value: %v", err)
	}
	reason, err := d.AgentSignatureReason().Value()
	if err != nil {
		t.Fatalf("AgentSignatureReason has no value: %v", err)
	}
	return status, reason
}

// wantOutcome fails t unless d has the status and reason.
func wantOutcome(t *testing.T, d *Data, status, reason string) {
	t.Helper()
	gotStatus, gotReason := outcomeOf(t, d)
	if gotStatus != status || gotReason != reason {
		t.Errorf("the outcome is %s %s, want %s %s", gotStatus, gotReason, status, reason)
	}
}
