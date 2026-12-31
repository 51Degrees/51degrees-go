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
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// The checks of the process, step by step, with the outcome each gives.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L337-L438

// A request with no signature headers reports Absent, and every other
// Property has no value and says why.
func TestNoSignatureIsAbsent(t *testing.T) {
	h := withTestKey(t)
	d := h.process(t, map[string]any{"header.host": "example.com"})
	wantOutcome(t, d, StatusAbsent, ReasonNoSignature)
	if d.AgentSignatureAgent().NoValueMessage() != noValueAbsent {
		t.Errorf("AgentSignatureAgent says %q, want %q",
			d.AgentSignatureAgent().NoValueMessage(), noValueAbsent)
	}
	if got := h.transport.count(testDirectoryURL); got != 0 {
		t.Errorf("the directory was fetched %d times, want none", got)
	}
}

// A request signed with the Ed25519 test key over the authority and the
// agent, the protocol draft's own form, is Verified, with every detail.
func TestAnEd25519SignatureIsVerified(t *testing.T) {
	h := newHarness(t, newFakeTransport().with(testDirectoryURL,
		directoryResponse(testDirectory("search"))), nil)
	s := newSigner()
	s.nonce = ptr("abc")
	d := h.process(t, s.signRequest().evidence("header"))
	wantOutcome(t, d, StatusVerified, ReasonVerified)
	for name, got := range map[string]string{
		"AgentSignatureAgent":     d.AgentSignatureAgent().ValueOrDefault(""),
		"AgentSignatureKeyId":     d.AgentSignatureKeyId().ValueOrDefault(""),
		"AgentSignatureAlgorithm": d.AgentSignatureAlgorithm().ValueOrDefault(""),
		"AgentSignatureNonce":     d.AgentSignatureNonce().ValueOrDefault(""),
		"AgentSignaturePurpose":   d.AgentSignaturePurpose().ValueOrDefault(""),
	} {
		want := map[string]string{
			"AgentSignatureAgent":     testAgent,
			"AgentSignatureKeyId":     testThumbprint,
			"AgentSignatureAlgorithm": AlgorithmEd25519,
			"AgentSignatureNonce":     "abc",
			"AgentSignaturePurpose":   "search",
		}[name]
		if got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
	if got := d.AgentSignatureCreated().ValueOrDefault(time.Time{}); !got.Equal(time.Unix(testCreated, 0)) {
		t.Errorf("AgentSignatureCreated is %v", got)
	}
	if got := d.AgentSignatureName().NoValueMessage(); got != noValueNoCard {
		t.Errorf("AgentSignatureName says %q, want %q", got, noValueNoCard)
	}
	request := h.transport.requests[0]
	if got := request.Header.Get("Accept"); got != DirectoryMediaType {
		t.Errorf("the fetch asked for %q, want %q", got, DirectoryMediaType)
	}
	if got := request.Header.Get("User-Agent"); !strings.HasPrefix(got, userAgentProduct+"/") {
		t.Errorf("the fetch's User-Agent is %q", got)
	}
}

// The request line components are rebuilt from the Evidence, byte for byte,
// and a request whose path differs from the one signed does not check out.
func TestTheRequestLineIsRebuiltFromTheEvidence(t *testing.T) {
	h := withTestKey(t)
	s := newSigner()
	s.extra = [][2]string{{`"@method"`, "GET"}, {`"@path"`, "/a%20b"},
		{`"@query"`, "?x=1"}, {`"@target-uri"`, "https://example.com/a%20b?x=1"},
		{`"@scheme"`, "https"}}
	line := map[string]any{"server.request-method": "GET",
		"server.request-path": "/a%20b", "server.request-query": "x=1"}
	evidence := merged(s.signRequest().evidence("header"), line)
	wantOutcome(t, h.process(t, evidence), StatusVerified, ReasonVerified)
	evidence["server.request-path"] = "/other"
	wantOutcome(t, h.process(t, evidence), StatusInvalid, ReasonSignatureMismatch)
	delete(evidence, "server.request-path")
	wantOutcome(t, h.process(t, evidence), StatusUnverified, ReasonComponentUnavailable)
}

// A key written as a Token on a covered Signature or Signature-Input
// component names no member, so the component can't be rebuilt. The same
// key as a String is rebuilt, and the base then differs from the one signed.
func TestAKeyWrittenAsATokenOnAnotherHeaderIsUnavailable(t *testing.T) {
	h := withTestKey(t)
	for _, header := range []string{"signature", "signature-input"} {
		for _, c := range []struct {
			key, status, reason string
		}{
			{`key=sig1`, StatusUnverified, ReasonComponentUnavailable},
			{`key="sig1"`, StatusInvalid, ReasonSignatureMismatch},
		} {
			evidence := newSigner().signRequest().evidence("header")
			input := evidence["header.signature-input"].(string)
			evidence["header.signature-input"] = strings.Replace(input, "(",
				`("`+header+`";`+c.key+` `, 1)
			t.Run(header+" "+c.key, func(t *testing.T) {
				wantOutcome(t, h.process(t, evidence), c.status, c.reason)
			})
		}
	}
}

// A signature covering a header outside the accepted Evidence cannot be
// rebuilt, even where the Evidence holds that header.
func TestAHeaderOutsideTheAcceptedEvidenceIsUnavailable(t *testing.T) {
	h := withTestKey(t)
	s := newSigner()
	s.extra = [][2]string{{`"content-type"`, "text/html"}}
	evidence := merged(s.signRequest().evidence("header"),
		map[string]any{"header.content-type": "text/html"})
	wantOutcome(t, h.process(t, evidence), StatusUnverified, ReasonComponentUnavailable)
}

// RFC 9421 section 2.3 makes the nonce a String, so a nonce written as a
// Token is not reported.
func TestANonceWrittenAsATokenIsNotReported(t *testing.T) {
	h := withTestKey(t)
	s := newSigner()
	s.nonce = ptr("abc")
	s.asToken = map[string]bool{"nonce": true}
	d := h.process(t, s.signRequest().evidence("header"))
	wantOutcome(t, d, StatusVerified, ReasonVerified)
	if d.AgentSignatureNonce().HasValue() {
		t.Errorf("AgentSignatureNonce is %q, want no value", d.AgentSignatureNonce().ValueOrDefault(""))
	}
}

// Every failure of the signature itself is reported with its status and
// reason, and none stops the Pipeline.
func TestEachCheckGivesItsOutcome(t *testing.T) {
	for _, c := range []struct {
		name           string
		change         func(*signer)
		evidence       func(map[string]any)
		status, reason string
	}{
		{name: "an expired signature", change: func(s *signer) {
			s.expires = ptr[int64](testCreated + 10)
		}, status: StatusInvalid, reason: ReasonExpired},
		{name: "a signature made in the future", change: func(s *signer) {
			s.created = ptr[int64](testCreated + 3600)
		}, status: StatusInvalid, reason: ReasonNotYetValid},
		{name: "no created", change: func(s *signer) { s.created = nil },
			status: StatusInvalid, reason: ReasonMissingParameter},
		{name: "no keyid", change: func(s *signer) { s.keyID = nil },
			status: StatusInvalid, reason: ReasonMissingParameter},
		{name: "a created no time can hold", change: func(s *signer) {
			s.created = ptr[int64](999_999_999_999_999)
		}, status: StatusInvalid, reason: ReasonMalformed},
		{name: "another tag", change: func(s *signer) { s.tag = ptr("other") },
			status: StatusInvalid, reason: ReasonTagMismatch},
		{name: "the tag as a Token", change: func(s *signer) { s.tagAsToken = true },
			status: StatusInvalid, reason: ReasonTagMismatch},
		{name: "the keyid as a Token", change: func(s *signer) {
			s.asToken = map[string]bool{"keyid": true}
		}, status: StatusInvalid, reason: ReasonMissingParameter},
		{name: "an alg the key is not for, as a Token", change: func(s *signer) {
			s.algorithm = ptr("rsa-pss-sha512")
			s.asToken = map[string]bool{"alg": true}
		}, status: StatusVerified, reason: ReasonVerified},
		{name: "the agent's key as a Token", change: func(s *signer) { s.agentKeyAsToken = true },
			status: StatusUnverified, reason: ReasonNoAgent},
		{name: "a keyed component with sf", change: func(s *signer) {
			s.extra = [][2]string{{`"signature-agent";key="agent1";sf`, `"` + testAgent + `"`}}
		}, status: StatusUnverified, reason: ReasonComponentUnavailable},
		{name: "a keyed component with bs", change: func(s *signer) {
			s.extra = [][2]string{{`"signature-agent";key="agent1";bs`, `"` + testAgent + `"`}}
		}, status: StatusUnverified, reason: ReasonComponentUnavailable},
		{name: "a keyed component with tr", change: func(s *signer) {
			s.extra = [][2]string{{`"signature-agent";key="agent1";tr`, `"` + testAgent + `"`}}
		}, status: StatusUnverified, reason: ReasonComponentUnavailable},
		{name: "a component with sf", change: func(s *signer) {
			s.extra = [][2]string{{`"signature-agent";sf`, `"` + testAgent + `"`}}
		}, status: StatusUnverified, reason: ReasonComponentUnavailable},
		{name: "a component with bs", change: func(s *signer) {
			s.extra = [][2]string{{`"signature-agent";bs`, `"` + testAgent + `"`}}
		}, status: StatusUnverified, reason: ReasonComponentUnavailable},
		{name: "a component with tr", change: func(s *signer) {
			s.extra = [][2]string{{`"signature-agent";tr`, `"` + testAgent + `"`}}
		}, status: StatusUnverified, reason: ReasonComponentUnavailable},
		{name: "a component of a related request", change: func(s *signer) {
			s.extra = [][2]string{{`"@authority";req`, strings.ToLower(s.host)}}
		}, status: StatusUnverified, reason: ReasonComponentUnavailable},
		{name: "no agent covered", change: func(s *signer) { s.agent = "" },
			status: StatusUnverified, reason: ReasonNoAgent},
		{name: "no authority covered", change: func(s *signer) { s.coverAuthority = false },
			status: StatusInvalid, reason: ReasonUnboundSignature},
		{name: "a key the directory does not hold", change: func(s *signer) {
			s.keyID = ptr("another-key")
		}, status: StatusInvalid, reason: ReasonUnknownKey},
		{name: "an algorithm the key is not for", change: func(s *signer) {
			s.algorithm = ptr("rsa-pss-sha512")
		}, status: StatusUnverified, reason: ReasonUnsupportedAlgorithm},
		{name: "a changed host", evidence: func(e map[string]any) {
			e["header.host"] = "other.example"
		}, status: StatusInvalid, reason: ReasonSignatureMismatch},
		{name: "an unreadable Signature-Agent", evidence: func(e map[string]any) {
			e["header.signature-agent"] = "("
		}, status: StatusInvalid, reason: ReasonMalformed},
		{name: "Signature alone", evidence: func(e map[string]any) {
			delete(e, "header.signature-input")
		}, status: StatusInvalid, reason: ReasonMalformed},
		{name: "a Signature-Agent over plain HTTP", change: func(s *signer) {
			s.agent = "http://signature-agent.test"
		}, status: StatusInvalid, reason: ReasonMalformed},
		{name: "an inline directory", change: func(s *signer) {
			s.agent = "data:" + DirectoryMediaType + ";base64," +
				base64.StdEncoding.EncodeToString([]byte(testDirectory("")))
		}, status: StatusUnverified, reason: ReasonInlineDirectory},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := withTestKey(t)
			s := newSigner()
			if c.change != nil {
				c.change(s)
			}
			evidence := s.signRequest().evidence("header")
			if c.evidence != nil {
				c.evidence(evidence)
			}
			wantOutcome(t, h.process(t, evidence), c.status, c.reason)
		})
	}
}

// A list of covered components that names one identifier twice reports
// Invalid with the reason Malformed, before every later check. The cases
// would otherwise give MissingParameter, NoAgent, UnboundSignature and
// ComponentUnavailable. The key id, read with the signature's parameters,
// keeps its value, no time is read, and no directory is fetched.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L370-L378
func TestARepeatedIdentifierIsMalformedBeforeAnyLaterCheck(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*signer)
	}{
		{"the authority twice", func(s *signer) {
			s.extra = [][2]string{{`"@authority"`, "example.com"}}
		}},
		{"the agent member twice", func(s *signer) {
			s.extra = [][2]string{{`"signature-agent";key="agent1"`, `"` + testAgent + `"`}}
		}},
		{"the authority twice with no created", func(s *signer) {
			s.extra = [][2]string{{`"@authority"`, "example.com"}}
			s.created = nil
		}},
		{"a header twice with no agent covered", func(s *signer) {
			s.agent = ""
			s.extra = [][2]string{{`"host"`, "example.com"}, {`"host"`, "example.com"}}
		}},
		{"a header twice with no authority covered", func(s *signer) {
			s.coverAuthority = false
			s.extra = [][2]string{{`"host"`, "example.com"}, {`"host"`, "example.com"}}
		}},
		{"a header outside the accepted Evidence twice", func(s *signer) {
			s.extra = [][2]string{{`"content-type"`, "text/html"}, {`"content-type"`, "text/html"}}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := withTestKey(t)
			s := newSigner()
			c.change(s)
			d := h.process(t, s.signRequest().evidence("header"))
			wantOutcome(t, d, StatusInvalid, ReasonMalformed)
			if got := d.AgentSignatureKeyId().ValueOrDefault(""); got != testThumbprint {
				t.Errorf("AgentSignatureKeyId is %q, want %q", got, testThumbprint)
			}
			if got := d.AgentSignatureExpires().NoValueMessage(); got != noValueMalformed {
				t.Errorf("AgentSignatureExpires says %q, want %q", got, noValueMalformed)
			}
			if got := h.transport.count(testDirectoryURL); got != 0 {
				t.Errorf("the directory was fetched %d times, want none", got)
			}
		})
	}
}

// A maximum lifetime, where one is set, makes a signature valid for longer
// Expired.
func TestAMaximumLifetimeIsApplied(t *testing.T) {
	h := newHarness(t, newFakeTransport().with(testDirectoryURL,
		directoryResponse(testDirectory(""))), func(b *Builder) *Builder {
		return b.SetMaxLifetime(24 * time.Hour)
	})
	wantOutcome(t, h.process(t, newSigner().signRequest().evidence("header")),
		StatusInvalid, ReasonExpired)
}

// An inline directory is read where the operator has turned it on.
func TestAnInlineDirectoryIsReadWhereAllowed(t *testing.T) {
	h := newHarness(t, newFakeTransport(), func(b *Builder) *Builder {
		return b.SetAllowInlineDirectory(true)
	})
	s := newSigner()
	s.agent = "data:" + DirectoryMediaType + ";base64," +
		base64.StdEncoding.EncodeToString([]byte(testDirectory("")))
	wantOutcome(t, h.process(t, s.signRequest().evidence("header")),
		StatusVerified, ReasonVerified)
}

// A directory that fails gives Unverified, with no evidence against the
// agent, and is remembered so that the next request makes no fetch.
func TestADirectoryThatFailsIsUnverified(t *testing.T) {
	for _, c := range []struct {
		name     string
		response *fakeResponse
	}{
		{"a status of 500", &fakeResponse{status: http.StatusInternalServerError}},
		{"the wrong media type", &fakeResponse{status: http.StatusOK,
			contentType: "text/html", body: testDirectory("")}},
		{"a document that is not a directory", directoryResponse(`{"keys":[]}`)},
		{"a redirect", &fakeResponse{status: http.StatusOK, contentType: DirectoryMediaType,
			body: testDirectory(""), finalURL: "https://elsewhere.test/keys"}},
		{"a body over the limit", directoryResponse(testDirectory(strings.Repeat("x", 300_000)))},
		{"no answer", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			transport := newFakeTransport()
			if c.response != nil {
				transport.with(testDirectoryURL, c.response)
			}
			h := newHarness(t, transport, nil)
			evidence := newSigner().signRequest().evidence("header")
			wantOutcome(t, h.process(t, evidence), StatusUnverified, ReasonDirectoryUnavailable)
			wantOutcome(t, h.process(t, evidence), StatusUnverified, ReasonDirectoryUnavailable)
			if got := transport.count(testDirectoryURL); got > 1 {
				t.Errorf("the directory was fetched %d times, want once", got)
			}
		})
	}
}

// A directory that is too slow gives Timeout, and the fetch carries on, so a
// later request finds the keys. Requests that arrive while it runs share the
// one fetch.
func TestADirectoryThatIsTooSlowTimesOut(t *testing.T) {
	hold := make(chan struct{})
	response := directoryResponse(testDirectory(""))
	response.hold = hold
	transport := newFakeTransport().with(testDirectoryURL, response)
	h := newHarness(t, transport, func(b *Builder) *Builder {
		return b.SetWaitBudget(50 * time.Millisecond)
	})
	evidence := newSigner().signRequest().evidence("header")
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fd := h.pipeline.CreateFlowData()
			defer fd.Close()
			fd.AddEvidenceMap(evidence)
			fd.Process()
		}()
	}
	wg.Wait()
	wantOutcome(t, h.process(t, evidence), StatusTimeout, ReasonDirectoryPending)
	if !strings.Contains(h.log.String(), "had not been fetched after 50ms") {
		t.Errorf("the Timeout was not logged. The log is:\n%s", h.log)
	}
	close(hold)
	deadline := time.Now().Add(5 * time.Second)
	for h.element.cache.running.Load() > 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	wantOutcome(t, h.process(t, evidence), StatusVerified, ReasonVerified)
	if got := transport.count(testDirectoryURL); got != 1 {
		t.Errorf("the directory was fetched %d times, want once", got)
	}
}

// A fetch that outlasts the fetch timeout is abandoned, and the directory is
// then unavailable.
func TestAFetchIsAbandonedAtTheFetchTimeout(t *testing.T) {
	response := directoryResponse(testDirectory(""))
	response.hold = make(chan struct{})
	h := newHarness(t, newFakeTransport().with(testDirectoryURL, response),
		func(b *Builder) *Builder {
			return b.SetWaitBudget(2 * time.Second).SetFetchTimeout(50 * time.Millisecond)
		})
	wantOutcome(t, h.process(t, newSigner().signRequest().evidence("header")),
		StatusUnverified, ReasonDirectoryUnavailable)
}

// Addresses a sender could use to make a server fetch its own internal
// services are never fetched.
func TestOnlySafeAddressesAreFetched(t *testing.T) {
	for _, u := range []string{"https://agent.example/keys", "https://8.8.8.8/keys",
		"https://[2001:4860:4860::8888]/keys"} {
		if !isSafeURL(u) {
			t.Errorf("%s is refused", u)
		}
	}
	for _, u := range []string{"http://agent.example/keys", "https://user@agent.example/keys",
		"https://127.0.0.1/keys", "https://127.1/keys", "https://2130706433/keys",
		"https://0x7f.0.0.1/keys", "https://10.0.0.1/keys", "https://172.16.0.1/keys",
		"https://192.168.1.1/keys", "https://169.254.169.254/keys", "https://100.64.0.1/keys",
		"https://0.0.0.0/keys", "https://[::1]/keys", "https://[::]/keys",
		"https://[fe80::1]/keys", "https://[fd00::1]/keys", "https://[::ffff:10.0.0.1]/keys",
		"https://1.2.3.4.5/keys", "not an address"} {
		if isSafeURL(u) {
			t.Errorf("%s is allowed", u)
		}
	}
}

// A Signature-Agent member of type directory is a bare HTTPS origin, which
// resolves to the well known path.
func TestASignatureAgentResolvesToTheWellKnownPath(t *testing.T) {
	agents, ok := parseSignatureAgents(`agent1="https://Signer.Example.com:443"`, true, parseDictionary)
	if !ok || agents[0].keyURL != "https://signer.example.com"+DirectoryPath {
		t.Errorf("the member resolves to %+v", agents)
	}
	for _, header := range []string{`a="https://signer.example/keys"`,
		`a="https://signer.example/?"`, `a="https://signer.example/#"`,
		`a="https://user@signer.example"`, `a="http://signer.example"`,
		`a="https://signer.example";type=other`, `a=("https://signer.example")`} {
		if _, ok := parseSignatureAgents(header, true, parseDictionary); ok {
			t.Errorf("%s was read", header)
		}
	}
	if _, ok := parseSignatureAgents(`"https://signer.example"`, false, parseDictionary); ok {
		t.Error("the older bare string form was read where it is not allowed")
	}
}

// A request signed with the RSA-PSS test key of RFC 9421 Appendix B.1.2 is
// Verified through a directory that names the key directly.
func TestAnRSAPSSSignatureIsVerified(t *testing.T) {
	raw, err := os.ReadFile("testdata/rsapss.json")
	if err != nil {
		t.Fatal(err)
	}
	var jwk map[string]string
	if err := json.Unmarshal(raw, &jwk); err != nil {
		t.Fatal(err)
	}
	number := func(name string) *big.Int {
		b, err := base64.RawURLEncoding.DecodeString(jwk[name])
		if err != nil {
			t.Fatal(err)
		}
		return new(big.Int).SetBytes(b)
	}
	key := &rsa.PrivateKey{PublicKey: rsa.PublicKey{N: number("n"), E: int(number("e").Int64())},
		D: number("d"), Primes: []*big.Int{number("p"), number("q")}}
	key.Precompute()
	keysURL := "https://signature-agent.test/keys.json"
	directory := `{"keys":[{"kty":"RSA","kid":"rsa","n":"` + jwk["n"] + `","e":"` + jwk["e"] + `"}]}`
	h := newHarness(t, newFakeTransport().with(keysURL, &fakeResponse{
		status: http.StatusOK, contentType: JSONMediaType, body: directory}), nil)
	s := newSigner()
	s.agent = keysURL
	s.agentParams = ";type=jwks_uri"
	s.keyID = ptr("rsa")
	s.algorithm = ptr(AlgorithmRSAPSSSHA512)
	s.sign = func(b []byte) []byte {
		digest := sha512.Sum512(b)
		out, err := rsa.SignPSS(rand.Reader, key, crypto.SHA512, digest[:],
			&rsa.PSSOptions{SaltLength: sha512.Size})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	wantOutcome(t, h.process(t, s.signRequest().evidence("header")), StatusVerified, ReasonVerified)
}

// A signature forwarded under the query prefix is read only where forwarded
// Evidence is trusted, and then wholly from the query keys.
func TestForwardedEvidenceIsReadOnlyWhereTrusted(t *testing.T) {
	evidence := newSigner().signRequest().evidence("query")
	wantOutcome(t, withTestKey(t).process(t, evidence), StatusUnverified, ReasonForwardedNotTrusted)
	h := newHarness(t, newFakeTransport().with(testDirectoryURL,
		directoryResponse(testDirectory(""))), func(b *Builder) *Builder {
		return b.SetTrustForwardedEvidence(true)
	})
	wantOutcome(t, h.process(t, evidence), StatusVerified, ReasonVerified)
	mixed := merged(evidence, map[string]any{"header.host": "example.com"})
	delete(mixed, "query.host")
	wantOutcome(t, h.process(t, mixed), StatusUnverified, ReasonComponentUnavailable)
	if !h.element.EvidenceKeyFilter().Include("query.host") ||
		withTestKey(t).element.EvidenceKeyFilter().Include("query.host") {
		t.Error("query.host is accepted other than only where forwarded Evidence is trusted")
	}
}

// Of two signatures tagged web-bot-auth, the one that verifies answers, as
// the protocol draft's reverse proxy case needs.
func TestTheSignatureThatVerifiesAnswers(t *testing.T) {
	h := withTestKey(t)
	bad := newSigner()
	bad.label = "proxy"
	bad.keyID = ptr("unknown")
	good := newSigner().signRequest()
	other := bad.signRequest()
	evidence := good.evidence("header")
	evidence["header.signature"] = other.signature + ", " + good.signature
	evidence["header.signature-input"] = other.input + ", " + good.input
	wantOutcome(t, h.process(t, evidence), StatusVerified, ReasonVerified)
}

// The builder refuses a period out of range and a size below one.
func TestTheBuilderRefusesSettingsOutOfRange(t *testing.T) {
	for name, b := range map[string]*Builder{
		"a negative wait budget":   NewBuilder().SetWaitBudget(-time.Millisecond),
		"a lifetime over a year":   NewBuilder().SetCacheLifetime(MaximumPeriod + time.Second),
		"a cache size of zero":     NewBuilder().SetCacheSize(0),
		"a response limit of zero": NewBuilder().SetMaxResponseBytes(0),
		"no fetches":               NewBuilder().SetMaximumFetches(0),
		"too many fetches":         NewBuilder().SetMaximumFetches(MostFetches + 1),
		"no fetches a second":      NewBuilder().SetMaximumFetchesPerSecond(0),
	} {
		if _, err := b.Build(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// testCard is an agent card fetched from cardURL that names keysURL.
func testCard(cardURL, keysURL string) string {
	return `{"client_id":"` + cardURL + `","client_name":"Test Agent",` +
		`"jwks_uri":"` + keysURL + `","web_bot_auth":{"rfc9309-product-token":"TestBot",` +
		`"purpose":"search"}}`
}

// wantCard fails t unless the card Properties are those of testCard.
func wantCard(t *testing.T, d *Data, cardURL string) {
	t.Helper()
	for name, got := range map[string]string{
		"AgentSignatureName":         d.AgentSignatureName().ValueOrDefault(""),
		"AgentSignatureProductToken": d.AgentSignatureProductToken().ValueOrDefault(""),
		"AgentSignatureCardUrl":      d.AgentSignatureCardUrl().ValueOrDefault(""),
		"AgentSignaturePurpose":      d.AgentSignaturePurpose().ValueOrDefault(""),
	} {
		want := map[string]string{"AgentSignatureName": "Test Agent",
			"AgentSignatureProductToken": "TestBot", "AgentSignatureCardUrl": cardURL,
			"AgentSignaturePurpose": "search"}[name]
		if got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
}

// A Signature-Agent member of type cimd names an agent card, whose keys
// verify the signature and whose details are reported.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L686-L720
func TestAnAgentCardGivesTheKeysAndTheDetails(t *testing.T) {
	cardURL := testAgent + "/card.json"
	keysURL := testAgent + "/keys.json"
	h := newHarness(t, newFakeTransport().
		with(cardURL, &fakeResponse{status: http.StatusOK, contentType: JSONMediaType,
			body: testCard(cardURL, keysURL)}).
		with(keysURL, &fakeResponse{status: http.StatusOK, contentType: JSONMediaType,
			body: testDirectory("")}), nil)
	s := newSigner()
	s.agent = cardURL
	s.agentParams = ";type=cimd"
	d := h.process(t, s.signRequest().evidence("header"))
	wantOutcome(t, d, StatusVerified, ReasonVerified)
	wantCard(t, d, cardURL)
}

// A card that names another address than the one it was fetched from is
// refused, and the directory is then unavailable.
func TestACardFromAnotherAddressIsRefused(t *testing.T) {
	cardURL := testAgent + "/card.json"
	h := newHarness(t, newFakeTransport().with(cardURL, &fakeResponse{
		status: http.StatusOK, contentType: JSONMediaType,
		body: testCard(testAgent+"/other.json", testAgent+"/keys.json")}), nil)
	s := newSigner()
	s.agent = cardURL
	s.agentParams = ";type=cimd"
	wantOutcome(t, h.process(t, s.signRequest().evidence("header")),
		StatusUnverified, ReasonDirectoryUnavailable)
}

// The cards a configured registry lists are matched to a directory by their
// jwks_uri, and a card never changes the status.
func TestARegistryCardIsMatchedToTheDirectory(t *testing.T) {
	cardURL := "https://cards.test/agent.json"
	registryURL := "https://cards.test/registry.txt"
	h := newHarness(t, newFakeTransport().
		with(testDirectoryURL, directoryResponse(testDirectory(""))).
		with(registryURL, &fakeResponse{status: http.StatusOK, contentType: RegistryMediaType,
			body: "# cards\n" + cardURL + "\nhttp://cards.test/plain.json\n"}).
		with(cardURL, &fakeResponse{status: http.StatusOK, contentType: JSONMediaType,
			body: testCard(cardURL, testDirectoryURL)}), func(b *Builder) *Builder {
		return b.SetRegistry(registryURL)
	})
	d := h.process(t, newSigner().signRequest().evidence("header"))
	wantOutcome(t, d, StatusVerified, ReasonVerified)
	wantCard(t, d, cardURL)
	if got := h.transport.count(registryURL); got != 1 {
		t.Errorf("the registry was read %d times, want once", got)
	}
	h.process(t, newSigner().signRequest().evidence("header"))
	if got := h.transport.count(registryURL); got != 1 {
		t.Errorf("the registry was read %d times, want once in its hour", got)
	}
}

// budgetClock is a test clock with the timers of the waits on it. Time stands
// still while a request waits, until the address that never answers has been
// asked for. The clock then goes straight to the end of the wait, so it shows
// how long the request waits in all.
type budgetClock struct {
	*testClock
	reached chan struct{}
}

func (c *budgetClock) newTimer(d time.Duration) (<-chan time.Time, func() bool) {
	fired, stopped := make(chan time.Time, 1), false
	end := c.time().Add(d)
	go func() {
		<-c.reached
		c.mu.Lock()
		defer c.mu.Unlock()
		if stopped {
			return
		}
		if end.After(c.now) {
			c.now = end
		}
		fired <- c.now
	}()
	return fired, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		was := stopped
		stopped = true
		return !was
	}
}

// endsAtTheCard has the clock go to the end of the wait once a request waits for
// a card, by which time its directories have been read.
func (c *budgetClock) endsAtTheCard(h *harness) {
	h.element.settings.newTimer = func(d time.Duration) (<-chan time.Time, func() bool) {
		close(c.reached)
		return c.newTimer(d)
	}
}

// budgetHarness gives a harness on a budgetClock, where held is the address
// that never answers.
func budgetHarness(t *testing.T, client http.RoundTripper, held string,
	configure func(*Builder) *Builder) (*harness, *budgetClock) {
	t.Helper()
	clock := &budgetClock{testClock: newTestClock(), reached: make(chan struct{})}
	return newHarness(t, nil, func(b *Builder) *Builder {
		return configure(b).setClock(clock.time).setTimer(clock.newTimer).
			SetHTTPClient(&http.Client{Transport: reachedTransport{client, held, clock.reached}})
	}), clock
}

// A request waits for one wait budget in all, across its signatures, their
// directories and the registry cards. Three signatures, the first naming an
// agent whose directory is read but whose card waits on a registry still
// being read, and the other two naming agents whose directories don't answer,
// give an answer within that one budget.
func TestARequestWaitsOneBudgetAcrossItsSignatures(t *testing.T) {
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	registryURL := "https://cards.test/registry.txt"
	transport := newFakeTransport().
		with("https://agent1.test"+DirectoryPath, directoryResponse(testDirectory(""))).
		with("https://agent2.test"+DirectoryPath, &fakeResponse{hold: hold}).
		with("https://agent3.test"+DirectoryPath, &fakeResponse{hold: hold}).
		with(registryURL, &fakeResponse{hold: hold})
	const budget = 300 * time.Millisecond
	h, clock := budgetHarness(t, transport, "https://agent2.test"+DirectoryPath, func(b *Builder) *Builder {
		return b.SetWaitBudget(budget).SetRegistry(registryURL)
	})
	var signatures, inputs, agents []string
	for i := 1; i <= 3; i++ {
		s := newSigner()
		s.label = fmt.Sprintf("sig%d", i)
		s.agentLabel = fmt.Sprintf("agent%d", i)
		s.agent = fmt.Sprintf("https://agent%d.test", i)
		if i == 1 {
			s.keyID = ptr("a-key-the-directory-lacks")
		}
		signed := s.signRequest()
		signatures = append(signatures, signed.signature)
		inputs = append(inputs, signed.input)
		agents = append(agents, signed.agent)
	}
	evidence := map[string]any{
		"header.signature":       strings.Join(signatures, ", "),
		"header.signature-input": strings.Join(inputs, ", "),
		"header.signature-agent": strings.Join(agents, ", "),
		"header.host":            "example.com",
		"header.protocol":        "https",
	}
	wantOutcome(t, h.process(t, evidence), StatusInvalid, ReasonUnknownKey)
	if waited := clock.time().Sub(testNow); waited != budget {
		t.Errorf("the request waited %v, want the one wait budget of %v", waited, budget)
	}
}

// A registry still being read doesn't change a signature's status. Every
// signature's directory is waited for first, and the card gets only what is
// left of the wait budget.
func TestARegistryStillBeingReadChangesNoSignatureStatus(t *testing.T) {
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	registryURL := "https://cards.test/registry.txt"
	const slowURL = "https://agent2.test" + DirectoryPath
	transport := newFakeTransport().
		with("https://agent1.test"+DirectoryPath, directoryResponse(testDirectory(""))).
		with(slowURL, directoryResponse(testDirectory(""))).
		with(registryURL, &fakeResponse{hold: hold})
	const budget, delay = 600 * time.Millisecond, 100 * time.Millisecond
	var clock *budgetClock
	slow := transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == slowURL {
			clock.advance(delay)
		}
		return transport.RoundTrip(r)
	})
	h, clock := budgetHarness(t, slow, "", func(b *Builder) *Builder {
		return b.SetWaitBudget(budget).SetRegistry(registryURL)
	})
	clock.endsAtTheCard(h)
	var signatures, inputs, agents []string
	for i := 1; i <= 2; i++ {
		s := newSigner()
		s.label = fmt.Sprintf("sig%d", i)
		s.agentLabel = fmt.Sprintf("agent%d", i)
		s.agent = fmt.Sprintf("https://agent%d.test", i)
		if i == 1 {
			s.keyID = ptr("a-key-the-directory-lacks")
		}
		signed := s.signRequest()
		signatures = append(signatures, signed.signature)
		inputs = append(inputs, signed.input)
		agents = append(agents, signed.agent)
	}
	evidence := map[string]any{
		"header.signature":       strings.Join(signatures, ", "),
		"header.signature-input": strings.Join(inputs, ", "),
		"header.signature-agent": strings.Join(agents, ", "),
		"header.host":            "example.com",
		"header.protocol":        "https",
	}
	d := h.process(t, evidence)
	wantOutcome(t, d, StatusVerified, ReasonVerified)
	if name := d.AgentSignatureName(); name.HasValue() {
		value, _ := name.Value()
		t.Errorf("the card name has a value, %q, though the registry wasn't read", value)
	}
	if waited := clock.time().Sub(testNow); waited != budget {
		t.Errorf("the request waited %v, want the one wait budget of %v", waited, budget)
	}
}

// Each registry and each card has a fetch timeout of its own. A registry and a
// card that use theirs up are logged, and the card and the registry after them
// are read.
func TestASlowRegistryOrCardLeavesTheNextToBeRead(t *testing.T) {
	const slowURL = "https://cards.test/slow.txt"
	const registryURL = "https://cards.test/registry.txt"
	const laterURL = "https://cards.test/later.txt"
	const slow, next, last = "https://cards.test/slow.json", "https://cards.test/next.json", "https://cards.test/last.json"
	hold := make(chan struct{})
	defer close(hold)
	transport := newFakeTransport().
		with(testDirectoryURL, directoryResponse(testDirectory(""))).
		with(registryURL, &fakeResponse{status: http.StatusOK, contentType: RegistryMediaType,
			body: slow + "\n" + next + "\n"}).
		with(laterURL, &fakeResponse{status: http.StatusOK, contentType: RegistryMediaType, body: last}).
		with(next, &fakeResponse{status: http.StatusOK, contentType: JSONMediaType,
			body: testCard(next, "https://next.test/keys")}).
		with(last, &fakeResponse{status: http.StatusOK, contentType: JSONMediaType,
			body: testCard(last, "https://last.test/keys")})
	times := newRequestTimes(transport, slowURL, slow)
	h := newHarness(t, transport, func(b *Builder) *Builder {
		return b.SetRegistry(slowURL).SetRegistry(registryURL).SetRegistry(laterURL).
			SetHTTPClient(&http.Client{Transport: times})
	})
	h.process(t, newSigner().signRequest().evidence("header"))
	waitForRead(t, h)
	for _, keys := range []string{"https://next.test/keys", "https://last.test/keys"} {
		if card, _, _ := h.element.registries.find(keys); card == nil {
			t.Errorf("the card with the keys at %s was not read. The log is:\n%s", keys, h.log)
		}
	}
	for _, read := range [][]string{{slowURL}, {registryURL, slow, next}, {laterURL, last}} {
		times.wantOwnTimeouts(t, h.element.settings.fetchTimeout, read...)
	}
	for _, want := range []string{
		"The agent card registry at '" + slowURL + "' could not be read because",
		"The agent card at '" + slow + "' could not be read because",
		"1 of the 2 agent cards in the registry at '" + registryURL + "' could not be read.",
	} {
		if !strings.Contains(h.log.String(), want) {
			t.Errorf("the log has no %q. The log is:\n%s", want, h.log)
		}
	}
}

// The reachability check logs whether the address it fetches at start up
// could be read, and logs nothing about a request.
func TestTheReachabilityCheckLogsItsOutcomeOnly(t *testing.T) {
	for _, c := range []struct {
		name  string
		serve bool
		want  string
	}{
		{"reached", true, "reached the key directory at '" + testDirectoryURL + "' at start up"},
		{"not reached", false, "could NOT reach the key directory at '" + testDirectoryURL + "'"},
	} {
		t.Run(c.name, func(t *testing.T) {
			transport := newFakeTransport()
			if c.serve {
				transport.with(testDirectoryURL, directoryResponse(testDirectory("")))
			}
			// The check logs from a goroutine of its own, so the test reads
			// the log under the writer's lock.
			log := &lockedWriter{w: &strings.Builder{}}
			read := func() string {
				log.mu.Lock()
				defer log.mu.Unlock()
				return log.w.String()
			}
			newHarness(t, transport, func(b *Builder) *Builder {
				return b.SetReachabilityCheckURL(testDirectoryURL).SetLogger(
					slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})))
			})
			deadline := time.Now().Add(5 * time.Second)
			for !strings.Contains(read(), c.want) && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
			if !strings.Contains(read(), c.want) {
				t.Fatalf("the log has no %q. The log is:\n%s", c.want, read())
			}
			if strings.Contains(read(), "The request reports") {
				t.Errorf("the check logged a line about a request. The log is:\n%s", read())
			}
		})
	}
}

// A write to the Element Data once the Element has finished is a late
// write, which is logged as a warning and stored.
// See https://github.com/51Degrees/specifications/blob/a90ba516a3bfadc58dd7a51535d83af6bdaed291/pipeline-specification/features/thread-safety.md?plain=1#L156-L158
func TestElementDataWrittenLate(t *testing.T) {
	h := withTestKey(t)
	d := h.process(t, map[string]any{"header.host": "example.com"})
	d.Set("written-after-processing", true)
	if v, err := d.Get("written-after-processing"); err != nil || v != true {
		t.Errorf("the value written after processing is %v (%v), want it stored", v, err)
	}
	if !strings.Contains(h.log.String(), "after the Flow Elements that write it finished") {
		t.Errorf("the late write was not logged. The log is:\n%s", h.log)
	}
}

// signedWithInputOf gives a request whose Signature-Input is exactly length
// bytes, padded with a nonce, signed so that it verifies.
func signedWithInputOf(t *testing.T, length int) map[string]any {
	t.Helper()
	s := newSigner()
	s.nonce = ptr("")
	short := len(s.signRequest().input)
	if length < short {
		t.Fatalf("a Signature-Input can't be shorter than %d bytes", short)
	}
	s.nonce = ptr(strings.Repeat("n", length-short))
	evidence := s.signRequest().evidence("header")
	if got := len(evidence["header.signature-input"].(string)); got != length {
		t.Fatalf("the Signature-Input is %d bytes, want %d", got, length)
	}
	return evidence
}

// The sizes the growth tests compare. The larger is eight times the
// smaller, so work in proportion to the size takes about eight times as much,
// and work in proportion to its square about sixty-four times.
const (
	smallHeaderBytes = 128 * 1024
	largeHeaderBytes = 8 * smallHeaderBytes
	// maximumGrowth is the most the larger may take, as a multiple of the
	// smaller, which is three times what linear work gives, to leave room
	// for the noise of a shared runner, and a third of what quadratic
	// work gives.
	maximumGrowth = 24
	// growthRuns is how many times each size is measured, the least counting,
	// so that a pause for garbage collection in one run is not counted.
	growthRuns = 3
	// growthCPU is the processor time of one run, at least.
	growthCPU = 200 * time.Millisecond
)

// leastCPU gives the least processor time f takes over growthRuns runs. Each
// run repeats f for at least growthCPU, as a system can count that time in
// steps of 16 milliseconds.
func leastCPU(t *testing.T, f func()) time.Duration {
	t.Helper()
	var best time.Duration
	for i := 0; i < growthRuns; i++ {
		var used time.Duration
		times := 0
		for started := cpuTime(t); used < growthCPU; times++ {
			f()
			used = cpuTime(t) - started
		}
		if each := used / time.Duration(times); i == 0 || each < best {
			best = each
		}
	}
	return best
}

// wantLinearGrowth fails t unless run takes at most maximumGrowth times the
// processor time for largeHeaderBytes as for smallHeaderBytes, and logs both.
func wantLinearGrowth(t *testing.T, run func(size int)) {
	t.Helper()
	small := leastCPU(t, func() { run(smallHeaderBytes) })
	large := leastCPU(t, func() { run(largeHeaderBytes) })
	growth := float64(large) / float64(small)
	t.Logf("%d bytes took %v of processor time and %d bytes took %v, %.1f times as much",
		smallHeaderBytes, small, largeHeaderBytes, large, growth)
	if growth > maximumGrowth {
		t.Errorf("eight times the header took %.1f times the processor time, more than %d",
			growth, maximumGrowth)
	}
}

// parameterHeader gives a Signature-Input of at least size bytes, being the
// test signature's input followed by parameters each with a new name.
func parameterHeader(size int) string {
	var b strings.Builder
	b.WriteString(newSigner().signRequest().input)
	for i := 0; b.Len() < size; i++ {
		fmt.Fprintf(&b, ";p%d", i)
	}
	return b.String()
}

// A long signature header made of parameters, each name new, is answered in
// time in proportion to its length, which would take time in proportion to
// the square of its length if each parameter were compared with every
// earlier one. Headers this long make a signature base over
// maximumSignatureBaseBytes, so they report Unverified with the reason
// BaseTooLarge without a check. A signed header that keeps its base under
// the limit verifies, and a long signed one reports BaseTooLarge.
func TestALargeSignatureHeaderIsAnsweredInLinearTime(t *testing.T) {
	h := withTestKey(t)
	wantOutcome(t, h.process(t, signedWithInputOf(t, maximumSignatureBaseBytes/2)),
		StatusVerified, ReasonVerified)
	wantOutcome(t, h.process(t, signedWithInputOf(t, largeHeaderBytes)),
		StatusUnverified, ReasonBaseTooLarge)
	evidence := newSigner().signRequest().evidence("header")
	evidence["header.signature-input"] = parameterHeader(largeHeaderBytes)
	wantOutcome(t, h.process(t, evidence), StatusUnverified, ReasonBaseTooLarge)
	wantLinearGrowth(t, func(size int) {
		evidence["header.signature-input"] = parameterHeader(size)
		h.process(t, evidence)
	})
}

// signedWithBaseOf gives a request whose signature base is exactly length
// bytes, padded with a nonce, signed so that it verifies.
func signedWithBaseOf(t *testing.T, length int) map[string]any {
	t.Helper()
	s := newSigner()
	s.nonce = ptr("")
	short := len(s.signRequest().base)
	if length < short {
		t.Fatalf("a signature base can't be shorter than %d bytes", short)
	}
	s.nonce = ptr(strings.Repeat("n", length-short))
	r := s.signRequest()
	if got := len(r.base); got != length {
		t.Fatalf("the signature base is %d bytes, want %d", got, length)
	}
	return r.evidence("header")
}

// A signature base of exactly maximumSignatureBaseBytes, 65,536 bytes with
// the @signature-params line, is built and verifies. One byte more is not
// built, and reports Unverified with the reason BaseTooLarge, with the
// details the signature carries kept.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L408-L412
// and https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L515-L523
func TestASignatureBaseIsHeldTo64KB(t *testing.T) {
	h := withTestKey(t)
	wantOutcome(t, h.process(t, signedWithBaseOf(t, 65_536)),
		StatusVerified, ReasonVerified)
	d := h.process(t, signedWithBaseOf(t, 65_537))
	wantOutcome(t, d, StatusUnverified, ReasonBaseTooLarge)
	if got := d.AgentSignatureKeyId().ValueOrDefault(""); got != testThumbprint {
		t.Errorf("AgentSignatureKeyId is %q, want %q", got, testThumbprint)
	}
	if got := d.AgentSignatureAgent().ValueOrDefault(""); got != testAgent {
		t.Errorf("AgentSignatureAgent is %q, want %q", got, testAgent)
	}
	if got := d.AgentSignatureCreated().ValueOrDefault(time.Time{}); !got.Equal(time.Unix(testCreated, 0)) {
		t.Errorf("AgentSignatureCreated is %v", got)
	}
	if got := d.AgentSignaturePurpose().NoValueMessage(); got != noValuePurposeNotRead {
		t.Errorf("AgentSignaturePurpose says %q, want %q", got, noValuePurposeNotRead)
	}
	if got := h.transport.count(testDirectoryURL); got != 1 {
		t.Errorf("the directory was fetched %d times, want once, for the base of 65,536 bytes", got)
	}
}

// Parameters are read in time in proportion to their number.
func TestParametersAreReadInLinearTime(t *testing.T) {
	d, ok := parseDictionary(parameterHeader(largeHeaderBytes))
	if !ok || len(d.get("sig1").parameters) < 100_000 {
		t.Fatal("the header was not read")
	}
	wantLinearGrowth(t, func(size int) {
		header := parameterHeader(size)
		if _, ok := parseDictionary(header); !ok {
			t.Fatal("the header was not read")
		}
	})
}

// The Element's own client has a transport of its own, which reads at most
// 64 KB of response headers.
func TestTheOwnClientHasItsOwnTransport(t *testing.T) {
	e, err := NewBuilder().Build()
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	transport, ok := e.client.Transport.(*http.Transport)
	if !ok || transport == http.DefaultTransport {
		t.Fatalf("the client's transport is %T, the default one %v", e.client.Transport, ok)
	}
	if transport.MaxResponseHeaderBytes != 64*1024 {
		t.Errorf("the transport reads %d bytes of response headers, want 65536",
			transport.MaxResponseHeaderBytes)
	}
}

// A key whose nbf or exp excludes the moment the signature was created
// gives Invalid with the reason KeyExpired, and a key valid then verifies.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L426-L427
func TestAKeyNotValidWhenTheSignatureWasMadeIsKeyExpired(t *testing.T) {
	directory := func(times string) string {
		return fmt.Sprintf(`{"keys":[{"kty":"OKP","crv":"Ed25519",`+
			`"kid":"test-key-ed25519","x":%q%s}]}`, testX, times)
	}
	for _, c := range []struct {
		name, times, status, reason string
	}{
		{"expired before", fmt.Sprintf(`,"exp":%d`, testCreated-1), StatusInvalid, ReasonKeyExpired},
		{"not valid until after", fmt.Sprintf(`,"nbf":%d`, testCreated+1), StatusInvalid, ReasonKeyExpired},
		{"expired in milliseconds", fmt.Sprintf(`,"exp":%d`, (testCreated-1)*1000), StatusInvalid, ReasonKeyExpired},
		{"valid then", fmt.Sprintf(`,"nbf":%d,"exp":%d`, testCreated, testCreated), StatusVerified, ReasonVerified},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, newFakeTransport().with(testDirectoryURL,
				directoryResponse(directory(c.times))), nil)
			wantOutcome(t, h.process(t, newSigner().signRequest().evidence("header")),
				c.status, c.reason)
		})
	}
}

// An RSA key of fewer than minimumRSAModulusBits counts as a key that cannot
// be read, so a signature made with it doesn't verify, while one at the
// limit does.
func TestAnRSAKeyUnderTheMinimumIsNotUsed(t *testing.T) {
	message := []byte("the signature base")
	digest := sha512.Sum512(message)
	for _, c := range []struct {
		bits int
		used bool
	}{
		{1536, false},
		{minimumRSAModulusBits, true},
	} {
		t.Run(fmt.Sprintf("%d bits", c.bits), func(t *testing.T) {
			key, err := rsa.GenerateKey(rand.Reader, c.bits)
			if err != nil {
				t.Fatal(err)
			}
			signature, err := rsa.SignPSS(rand.Reader, key, crypto.SHA512, digest[:],
				&rsa.PSSOptions{SaltLength: sha512.Size, Hash: crypto.SHA512})
			if err != nil {
				t.Fatal(err)
			}
			k := &jsonWebKey{
				keyType:  "RSA",
				modulus:  base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
				exponent: base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
			}
			if got := verifyRSAPSS(k, message, signature); got != c.used {
				t.Errorf("a %d bit key verified %v, want %v", c.bits, got, c.used)
			}
		})
	}
}

// An RSA key larger than maximumRSAModulusBits is refused before any check,
// because a check takes longer the larger the key, and the key is chosen by
// whoever holds the directory. A key at the limit reaches the check.
func TestAnRSAKeyOverTheLimitIsNotChecked(t *testing.T) {
	for _, c := range []struct {
		name    string
		bits    int
		checked bool
	}{
		{"at the limit", maximumRSAModulusBits, true},
		{"one byte over the limit", maximumRSAModulusBits + 8, false},
		{"a million bits", 1 << 20, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			modulus := make([]byte, c.bits/8)
			modulus[0] = 0x80
			modulus[len(modulus)-1] = 1
			directory := `{"keys":[{"kty":"RSA","kid":"big","alg":"PS512","n":"` +
				base64.RawURLEncoding.EncodeToString(modulus) + `","e":"AQAB"}]}`
			h := newHarness(t, newFakeTransport().with(testDirectoryURL,
				directoryResponse(directory)), func(b *Builder) *Builder {
				return b.SetMaxResponseBytes(1 << 20)
			})
			checks := 0
			original := verifyPSS
			verifyPSS = func(pub *rsa.PublicKey, hash crypto.Hash, digest, sig []byte,
				opts *rsa.PSSOptions) error {
				checks++
				return original(pub, hash, digest, sig, opts)
			}
			defer func() { verifyPSS = original }()
			s := newSigner()
			s.keyID = ptr("big")
			s.algorithm = ptr(AlgorithmRSAPSSSHA512)
			wantOutcome(t, h.process(t, s.signRequest().evidence("header")),
				StatusInvalid, ReasonSignatureMismatch)
			if got := checks > 0; got != c.checked {
				t.Errorf("the key reached the check %d times, want checked %v", checks, c.checked)
			}
		})
	}
}

// The sf, bs, and tr parameters ask for a value to be written again, so a
// derived component carrying one cannot be rebuilt, whatever the parameter's
// value is.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L546-L548
func TestADerivedComponentWithSfBsOrTrIsUnavailable(t *testing.T) {
	h := withTestKey(t)
	for _, name := range []string{"sf", "bs", "tr", "sf=?0"} {
		for _, c := range [][2]string{{`"@method"`, "GET"}, {`"@path"`, "/p"},
			{`"@scheme"`, "https"}, {`"@target-uri"`, "https://example.com/p"}} {
			t.Run(c[0]+";"+name, func(t *testing.T) {
				s := newSigner()
				s.extra = [][2]string{{c[0] + ";" + name, c[1]}}
				evidence := merged(s.signRequest().evidence("header"), map[string]any{
					"server.request-method": "GET", "server.request-path": "/p",
					"server.request-query": ""})
				wantOutcome(t, h.process(t, evidence), StatusUnverified, ReasonComponentUnavailable)
			})
		}
	}
}

// A value in the signature base is trimmed of space and tab, and of no
// other character. The values are signed without what surrounds them here,
// so the signature verifies only where that is trimmed.
// See https://www.rfc-editor.org/rfc/rfc9110.html#section-5.6.3
func TestOnlySpaceAndTabAreTrimmedInTheSignatureBase(t *testing.T) {
	h := withTestKey(t)
	for _, key := range []string{"header.protocol", "header.host"} {
		// A protocol that is neither scheme leaves the scheme not known.
		status, reason := StatusInvalid, ReasonSignatureMismatch
		if key == "header.protocol" {
			status, reason = StatusUnverified, ReasonComponentUnavailable
		}
		for _, c := range []struct {
			around, status, reason string
		}{
			{" \t", StatusVerified, ReasonVerified},
			{"\v", status, reason},
			{"\f", status, reason},
			{"\r\n", status, reason},
		} {
			t.Run(fmt.Sprintf("%s %q", key, c.around), func(t *testing.T) {
				s := newSigner()
				s.extra = [][2]string{{`"@scheme"`, "https"}, {`"host"`, "example.com"}}
				evidence := s.signRequest().evidence("header")
				evidence[key] = c.around + evidence[key].(string) + c.around
				wantOutcome(t, h.process(t, evidence), c.status, c.reason)
			})
		}
	}
}

// A covered component whose value holds a character outside ASCII cannot be
// rebuilt, whether the base was signed over the character's UTF-8 bytes, over
// a question mark, or over the letter it folds to in lower case.
func TestAComponentOutsideASCIIIsUnavailable(t *testing.T) {
	h := withTestKey(t)
	for _, c := range []struct{ key, component, sent, signed string }{
		{"header.host", `"host"`, "example.com\u00e9", "example.com\u00e9"},
		{"header.host", `"host"`, "example.com\u00e9", "example.com?"},
		{"header.host", `"host"`, "example.com\u00a0", "example.com"},
		{"header.protocol", `"@scheme"`, "https\u00a0", "https"},
		{"header.protocol", `"@scheme"`, "http\u017f", "http\u017f"},
		{"server.request-method", `"@method"`, "G\u00c9T", "G\u00c9T"},
		{"server.request-path", `"@path"`, "/\u00e9", "/\u00e9"},
		{"server.request-path", `"@path"`, "/\xff", "/\xff"},
		{"server.request-query", `"@query"`, "\u00e9", "?\u00e9"},
	} {
		t.Run(fmt.Sprintf("%s %q signed as %q", c.component, c.sent, c.signed), func(t *testing.T) {
			s := newSigner()
			if c.key == "header.host" {
				// The authority comes from the same header.
				s.coverAuthority = false
				s.extra = [][2]string{{`"@authority"`, c.signed}}
			}
			s.extra = append([][2]string{{c.component, c.signed}}, s.extra...)
			evidence := s.signRequest().evidence("header")
			evidence[c.key] = c.sent
			wantOutcome(t, h.process(t, evidence), StatusUnverified, ReasonComponentUnavailable)
		})
	}
	t.Run("the Kelvin sign in a host", func(t *testing.T) {
		s := newSigner()
		s.host = "kelvin.example"
		evidence := s.signRequest().evidence("header")
		evidence["header.host"] = "\u212aelvin.example"
		wantOutcome(t, h.process(t, evidence), StatusUnverified, ReasonComponentUnavailable)
	})
}

// A component that is not a string, listed twice, reports Malformed before
// any later check, and is compared as it is written strictly. Listed once,
// it cannot be rebuilt.
func TestARepeatedComponentThatIsNotAStringIsMalformed(t *testing.T) {
	h := withTestKey(t)
	for _, c := range []struct {
		components     []string
		status, reason string
	}{
		{[]string{"1", "1"}, StatusInvalid, ReasonMalformed},
		{[]string{"1", "01"}, StatusInvalid, ReasonMalformed},
		{[]string{"a", "a"}, StatusInvalid, ReasonMalformed},
		{[]string{"?1", "?1"}, StatusInvalid, ReasonMalformed},
		{[]string{"1", "2"}, StatusUnverified, ReasonComponentUnavailable},
		{[]string{"a", `"a"`}, StatusUnverified, ReasonComponentUnavailable},
	} {
		t.Run(strings.Join(c.components, " and "), func(t *testing.T) {
			s := newSigner()
			for _, component := range c.components {
				s.extra = append(s.extra, [2]string{component, ""})
			}
			wantOutcome(t, h.process(t, s.signRequest().evidence("header")), c.status, c.reason)
			if c.reason == ReasonMalformed {
				s.created = nil
				wantOutcome(t, h.process(t, s.signRequest().evidence("header")), c.status, c.reason)
			}
		})
	}
}

// A Host header holding only white space names no host, so neither
// "@authority" nor "@target-uri" can be rebuilt.
func TestAHostOfOnlyWhiteSpaceIsUnavailable(t *testing.T) {
	h := withTestKey(t)
	for _, host := range []string{"", " ", " \t "} {
		for _, c := range [][2]string{{`"@authority"`, ""}, {`"@target-uri"`, "https:///p"}} {
			t.Run(fmt.Sprintf("%s from %q", c[0], host), func(t *testing.T) {
				s := newSigner()
				s.coverAuthority = false
				s.extra = [][2]string{c}
				evidence := merged(s.signRequest().evidence("header"), map[string]any{
					"header.host": host, "server.request-path": "/p", "server.request-query": ""})
				wantOutcome(t, h.process(t, evidence), StatusUnverified, ReasonComponentUnavailable)
			})
		}
	}
}

// An empty port after the host is left out of "@authority" and "@target-uri",
// as the default one is.
func TestAnEmptyPortIsLeftOutOfTheAuthorityAndTheTargetURI(t *testing.T) {
	h := withTestKey(t)
	for _, scheme := range []string{"http", "https"} {
		for host, authority := range map[string]string{"Example.com:": "example.com", "[::1]:": "[::1]"} {
			for _, c := range [][2]string{{`"@authority"`, authority},
				{`"@target-uri"`, scheme + "://" + authority + "/p"}} {
				t.Run(fmt.Sprintf("%s from %q over %s", c[0], host, scheme), func(t *testing.T) {
					s := newSigner()
					s.coverAuthority = false
					s.extra = [][2]string{c}
					evidence := merged(s.signRequest().evidence("header"), map[string]any{
						"header.host": host, "header.protocol": scheme,
						"server.request-path": "/p", "server.request-query": ""})
					wantOutcome(t, h.process(t, evidence), StatusVerified, ReasonVerified)
				})
			}
		}
	}
}

// A Host header that starts with a colon names no host, so neither
// "@authority" nor "@target-uri" can be rebuilt. Each is signed over the value
// with the default port removed and over the value as sent.
func TestAHostThatStartsWithAColonIsUnavailable(t *testing.T) {
	h := withTestKey(t)
	for _, host := range []string{":443", ":", ":8443", " :443", "::1"} {
		for _, authority := range []string{strings.TrimSuffix(strings.TrimSpace(host), ":443"),
			strings.TrimSpace(host)} {
			for _, c := range [][2]string{{`"@authority"`, authority},
				{`"@target-uri"`, "https://" + authority + "/p"}} {
				t.Run(fmt.Sprintf("%s from %q", c[0], host), func(t *testing.T) {
					s := newSigner()
					s.coverAuthority = false
					s.extra = [][2]string{c}
					evidence := merged(s.signRequest().evidence("header"), map[string]any{
						"header.host": host, "server.request-path": "/p", "server.request-query": ""})
					wantOutcome(t, h.process(t, evidence), StatusUnverified, ReasonComponentUnavailable)
				})
			}
		}
	}
}

// The components are taken in the order written. One that cannot be rebuilt
// decides before the length of the base is looked at for it, even where the
// @signature-params line alone passes the limit, and the length decides
// before any component after the one that passes it.
func TestAComponentIsRebuiltBeforeTheLengthIsChecked(t *testing.T) {
	h := withTestKey(t)
	for _, c := range []struct{ name, first, reason string }{
		{"unavailable first", `("x-none" "@authority"`, ReasonComponentUnavailable},
		{"unavailable second", `("@authority" "x-none"`, ReasonBaseTooLarge},
		{"not a string first", `(1 "@authority"`, ReasonComponentUnavailable},
		{"not a string second", `("@authority" 1`, ReasonBaseTooLarge},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newSigner()
			s.nonce = ptr(strings.Repeat("a", maximumSignatureBaseBytes))
			evidence := s.signRequest().evidence("header")
			evidence["header.signature-input"] = strings.Replace(
				evidence["header.signature-input"].(string), `("@authority"`, c.first, 1)
			wantOutcome(t, h.process(t, evidence), StatusUnverified, c.reason)
		})
	}
}
