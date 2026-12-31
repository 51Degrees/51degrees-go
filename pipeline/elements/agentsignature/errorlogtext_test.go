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
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// The values the lines below leave out.
const (
	hiddenLicense     = "LICENSEKEY43210"
	hiddenSealed      = "SEALEDresult0123456789"
	hiddenTransaction = "transaction-value-98765"
)

// noRoute is a transport with nothing at the other end.
type noRoute struct{}

func (noRoute) RoundTrip(*http.Request) (*http.Response, error) { return nil, errors.New("no route") }

// besideCloudEngine gives a harness with a Cloud Request Engine before or
// after the Element, and the engine.
func besideCloudEngine(t *testing.T, first bool, transport *fakeTransport,
	configure func(*Builder) *Builder) (*harness, *lineLog, *requestengine.CloudRequestEngine) {
	return aroundCloudEngine(t, transport, configure, func(element, cloud core.FlowElement) []core.FlowElement {
		if first {
			return []core.FlowElement{cloud, element}
		}
		return []core.FlowElement{element, cloud}
	})
}

// aroundCloudEngine gives a harness whose Pipeline has the Flow Elements that
// place gives for the Element and a Cloud Request Engine, and the engine.
func aroundCloudEngine(t *testing.T, transport *fakeTransport, configure func(*Builder) *Builder,
	place func(element, cloud core.FlowElement) []core.FlowElement) (*harness, *lineLog, *requestengine.CloudRequestEngine) {
	t.Helper()
	log := &lineLog{}
	h := newHarness(t, transport, func(b *Builder) *Builder { return configure(b).SetLogger(slog.New(log)) })
	cloud, err := requestengine.NewBuilder().SetResourceKey("resource").SetLicenseKey(hiddenLicense).
		SetDiscoveryState(&requestengine.DiscoveryState{EvidenceKeys: []string{"query.humanconfidence"},
			Products: map[string]requestengine.ProductMeta{}}).
		SetHTTPClient(&http.Client{Transport: noRoute{}}).SetLogger(logTo(&strings.Builder{})).Build()
	if err != nil {
		t.Fatal(err)
	}
	b := core.NewPipelineBuilder().SetLogger(logTo(&strings.Builder{})).SetSuppressProcessExceptions(true)
	for _, e := range place(h.element, cloud) {
		b.AddFlowElement(e)
	}
	p, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	h.pipeline = p
	return h, log, cloud
}

// lineWith waits for a line that has text and gives it.
func lineWith(t *testing.T, log *lineLog, text string) string {
	t.Helper()
	for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if lines := log.with(text); len(lines) > 0 {
			return lines[0]
		}
	}
	t.Fatalf("no line has %q", text)
	return ""
}

// Each line about an address or a key id has asterisks for the License Key, the
// sealed result, and the transaction, whether the Cloud Request Engine is
// before the Element or after it. The address is still fetched as it was sent.
func TestALineLeavesOutTheKeyAndTheValues(t *testing.T) {
	inAddress := func(s *signer, value string) {
		s.agent, s.agentParams = "https://agent.test/a-"+value+"-b", ";type=jwks_uri"
	}
	stuck := make(chan struct{})
	defer close(stuck)
	for _, c := range []struct {
		name     string
		response *fakeResponse
		running  int64
		budget   time.Duration
		sign     func(s *signer, value string)
		line     string
	}{
		{name: "a failed fetch", response: &fakeResponse{status: http.StatusInternalServerError},
			sign: inAddress, line: "could not be read because"},
		{name: "a media type", response: &fakeResponse{status: http.StatusOK, contentType: "VALUE"},
			sign: inAddress, line: "the media type was"},
		{name: "no fetch started", running: DefaultMaximumFetches, sign: inAddress,
			line: "too many fetches have started"},
		{name: "a Timeout", response: &fakeResponse{hold: stuck}, budget: time.Millisecond,
			sign: inAddress, line: "had not been"},
		{name: "key times", response: &fakeResponse{status: http.StatusOK, contentType: "application/json",
			body: strings.Replace(testDirectory(""), `"kid"`, `"nbf":1700000000000,"kid"`, 1)},
			sign: inAddress, line: "carried key times"},
		{name: "a data: directory", sign: func(s *signer, value string) {
			s.agent = "data:" + DirectoryMediaType + ";x=" + value + ";base64," +
				base64.StdEncoding.EncodeToString([]byte("{"))
		}, line: "the directory could not be read"},
		{name: "a key id", response: directoryResponse(`{"keys":[{"kty":"oct","kid":"a-VALUE-b"}]}`),
			sign: func(s *signer, value string) {
				s.keyID, s.algorithm = ptr("a-"+value+"-b"), ptr(AlgorithmHMACSHA256)
			}, line: "shared secret algorithm"},
	} {
		for _, value := range []string{hiddenLicense, hiddenSealed, hiddenTransaction} {
			for _, first := range []bool{true, false} {
				t.Run(c.name+" "+value, func(t *testing.T) {
					s := newSigner()
					c.sign(s, value)
					address := testDirectoryURL
					if s.agentParams != "" {
						address = s.agent
					}
					transport := newFakeTransport()
					if c.response != nil {
						r := *c.response
						r.contentType = strings.Replace(r.contentType, "VALUE", value, 1)
						r.body = strings.Replace(r.body, "VALUE", value, 1)
						transport.with(address, &r)
					}
					h, log, _ := besideCloudEngine(t, first, transport, func(b *Builder) *Builder {
						if c.budget == 0 {
							c.budget = 10 * time.Second
						}
						return b.SetWaitBudget(c.budget).SetAllowInlineDirectory(true)
					})
					h.element.cache.running.Add(c.running)
					defer h.element.cache.running.Add(-c.running)
					h.process(t, merged(s.signRequest().evidence("header"), map[string]any{
						"query.humanconfidence": hiddenSealed, "query.transaction": hiddenTransaction,
						// A piece of the License Key, which is found first.
						"cookie.challenge": "KEY"}))
					line := lineWith(t, log, c.line)
					if strings.Contains(strings.ToLower(line), strings.ToLower(value)) ||
						!strings.Contains(line, strings.Repeat("*", len(value))) {
						t.Errorf("the line is %s", line)
					}
					if c.response != nil {
						// A Timeout can be reported before the client is asked.
						for end := time.Now().Add(time.Minute); transport.count(address) == 0; time.Sleep(time.Millisecond) {
							if time.Now().After(end) {
								t.Fatal("the address was not fetched as it was sent")
							}
						}
					}
				})
			}
		}
	}
}

// A line about a fetch that ends after the request has gone leaves out the
// transaction kept for its page, which is used up by then, wherever the
// transaction is.
func TestALineWrittenAfterTheRequestLeavesOutItsTransaction(t *testing.T) {
	const agent = "https://agent.test/"
	list := func(elements ...core.FlowElement) []core.FlowElement { return elements }
	group := func(elements ...core.FlowElement) core.FlowElement { return core.NewParallelElements(nil, elements...) }
	places := map[string]func(element, cloud core.FlowElement) []core.FlowElement{
		"engine first":            func(e, c core.FlowElement) []core.FlowElement { return list(c, e) },
		"engine last":             func(e, c core.FlowElement) []core.FlowElement { return list(e, c) },
		"engine in a group first": func(e, c core.FlowElement) []core.FlowElement { return list(group(c), e) },
		"engine in a group last":  func(e, c core.FlowElement) []core.FlowElement { return list(e, group(group(c))) },
		"both in one group":       func(e, c core.FlowElement) []core.FlowElement { return list(group(e, c)) },
	}
	for _, c := range []struct {
		name string
		// path is what the address asked for ends with.
		path, agentType string
		response        fakeResponse
		line            string
	}{
		{"the address", "a-VALUE-b", AgentTypeJWKSURI,
			fakeResponse{status: http.StatusInternalServerError}, "the response status was 500"},
		{"a media type", "keys", AgentTypeJWKSURI,
			fakeResponse{status: http.StatusOK, contentType: "a-VALUE-b"}, "the media type was"},
		{"a client's error", "keys", AgentTypeJWKSURI,
			fakeResponse{err: errors.New("a-VALUE-b")}, "could not be read because"},
		{"the address a card names", "card", AgentTypeCIMD,
			fakeResponse{status: http.StatusOK, contentType: JSONMediaType,
				body: testCard(agent+"card", agent+"a-VALUE-b")}, "the response status was 500"},
	} {
		for where, place := range places {
			t.Run(c.name+", "+where, func(t *testing.T) {
				hold := make(chan struct{})
				transport := newFakeTransport()
				h, log, cloud := aroundCloudEngine(t, transport, func(b *Builder) *Builder {
					return b.SetWaitBudget(time.Millisecond).SetFetchTimeout(time.Minute)
				}, place)
				page, err := cloud.HumanConfidencePage()
				if err != nil {
					t.Fatal(err)
				}
				// The page's script address is where a browser has the transaction.
				script, err := url.Parse(page.ScriptURL("https://cloud.test/api/v4/", "resource"))
				if err != nil {
					t.Fatal(err)
				}
				transaction := script.Query().Get("transaction")
				with := func(text string) string { return strings.Replace(text, "VALUE", transaction, 1) }
				s := newSigner()
				s.agent, s.agentParams = agent+with(c.path), ";type="+c.agentType
				r := c.response
				r.hold, r.contentType, r.body = hold, with(r.contentType), with(r.body)
				if r.err != nil {
					r.err = errors.New(with(r.err.Error()))
				}
				transport.with(agent+"a-"+transaction+"-b", &fakeResponse{status: http.StatusInternalServerError, hold: hold})
				transport.with(s.agent, &r)
				fd := h.pipeline.CreateFlowData()
				fd.AddEvidenceMap(merged(s.signRequest().evidence("header"), map[string]any{
					"query.humanconfidence": hiddenSealed, "query.humanconfidencepage": page.ID()}))
				if err := fd.Process(); err != nil {
					t.Fatal(err)
				}
				fd.Close()
				close(hold)
				hidden := "a-" + strings.Repeat("*", len(transaction)) + "-b"
				line := lineWith(t, log, c.line)
				if len(log.with(transaction)) > 0 || !strings.Contains(line, hidden) {
					t.Errorf("the line is %s", line)
				}
			})
		}
	}
}

// A value at the place where the text is cut is left out before the cut.
func TestAValueWhereALineIsCutIsLeftOut(t *testing.T) {
	h, log, _ := besideCloudEngine(t, true, newFakeTransport(), func(b *Builder) *Builder {
		return b.SetWaitBudget(10 * time.Second)
	})
	s := newSigner()
	start := "https://agent.test/"
	s.agent = start + strings.Repeat("a", maximumLoggedCharacters-len(start)-5) + hiddenSealed
	s.agentParams = ";type=jwks_uri"
	h.process(t, merged(s.signRequest().evidence("header"), map[string]any{"query.humanconfidence": hiddenSealed}))
	if line := lineWith(t, log, "could not be read because"); !strings.Contains(line, "aaa*****...'") {
		t.Errorf("the line is %s", line)
	}
}
