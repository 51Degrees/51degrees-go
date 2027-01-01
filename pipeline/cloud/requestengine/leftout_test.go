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

package requestengine

// The request leaves out the Evidence the specification lists, compared
// without regard to case, and carries the rest.
// See https://github.com/51Degrees/specifications/blob/4f84037bbbeaa2253681e3f3c0b913b42c244755/pipeline-specification/pipeline-elements/cloud-request-engine.md#processing

import (
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// formSent gives the form of the one request made for evidence, by a
// Pipeline of one engine, which accepts the keys in the JSON list accepted.
func formSent(t *testing.T, accepted string, evidence map[string]string) url.Values {
	t.Helper()
	return formOf(t, accepted, evidence,
		func(b *core.PipelineBuilder, e core.FlowElement) { b.AddFlowElement(e) })
}

// formOf is formSent for the Pipeline that add makes with the engine.
func formOf(t *testing.T, accepted string, evidence map[string]string,
	add func(*core.PipelineBuilder, core.FlowElement)) url.Values {
	t.Helper()
	cs := &cloudServer{jsonBody: `{"device":{"ismobile":true}}`,
		evidenceKeys: accepted}
	srv := httptest.NewServer(cs.handler())
	defer srv.Close()
	b := core.NewPipelineBuilder()
	add(b, buildEngine(t, srv))
	p, err := b.Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer p.Close()
	fd := p.CreateFlowData()
	for key, value := range evidence {
		fd.AddEvidence(key, value)
	}
	if err := processAndRead(fd); err != nil {
		t.Fatalf("process: %v", err)
	}
	return cs.lastForm
}

// accepting is a Flow Element that accepts the keys it's given and does
// nothing.
type accepting struct{ *core.BaseElement }

func newAccepting(keys ...string) *accepting {
	return &accepting{core.NewBaseElement("accepting",
		core.NewWhitelistFilter(keys...), nil)}
}

func (*accepting) Process(core.FlowData) error { return nil }

const listsUserAgent = `["header.user-agent"]`

func TestWhatTheRequestLeavesOut(t *testing.T) {
	for _, tc := range []struct {
		name     string
		accepted string
		key      string
		field    string
		sent     bool
	}{
		{"the Cookie header", `["header.cookie"]`, "header.cookie", "cookie", false},
		{"the Cookie header after another prefix", listsUserAgent, "server.header.cookie", "header.cookie", false},
		{"a session value", listsUserAgent, "session.visits", "visits", true},
		{"a site's own cookie", listsUserAgent, "cookie.session", "session", false},
		{"a listed cookie of a site's own", `["cookie.session"]`, "cookie.session", "session", false},
		{"a 51D_ cookie", listsUserAgent, "cookie.51D_ProfileIds", "51d_profileids", true},
		{"the path", `["server.request-path"]`, "server.request-path", "request-path", false},
		{"the path with no prefix", listsUserAgent, "request-path", "request-path", false},
		{"the path under an accepted parameter", `["query.request-path"]`, "query.request-path", "request-path", false},
		{"the query string", `["server.request-query"]`, "server.request-query", "request-query", false},
		{"the query string with no prefix", listsUserAgent, "request-query", "request-query", false},
		{"the method", listsUserAgent, "server.request-method", "request-method", true},
		{"a name that only ends in request-path", listsUserAgent, "header.my-request-path", "my-request-path", true},
		{"id.email", listsUserAgent, "query.id.email", "id.email", false},
		{"id.email with no prefix", `["query.id.email"]`, "id.email", "email", false},
		{"id.email under another prefix", `["query.id.email"]`, "header.id.email", "id.email", false},
		{"id.email accepted", `["query.id.email"]`, "query.id.email", "id.email", true},
		{"id.email after another name", `["query.id.email"]`, "query.x.id.email", "x.id.email", false},
		{"id.email after another name, under a header", `["query.id.email"]`, "header.x.id.email", "x.id.email", false},
		{"id.salt", listsUserAgent, "header.id.salt", "id.salt", false},
		{"id.salt accepted", `["header.id.salt"]`, "header.id.salt", "id.salt", true},
		{"id.salt with no prefix, accepted", `["id.salt"]`, "id.salt", "salt", true},
		{"id.usage under a header", listsUserAgent, "header.id.usage", "id.usage", true},
		{"a parameter no element accepts", listsUserAgent, "query.password", "password", false},
		{"client-ip where nothing accepts it", listsUserAgent, "query.client-ip", "client-ip", false},
		{"ja4 where nothing accepts it", listsUserAgent, "query.ja4", "ja4", false},
		{"h2 where nothing accepts it", listsUserAgent, "query.h2", "h2", false},
		{"session-id where nothing accepts it", listsUserAgent, "query.session-id", "session-id", false},
		{"sequence where nothing accepts it", listsUserAgent, "query.sequence", "sequence", false},
		{"tac where nothing accepts it", listsUserAgent, "query.tac", "tac", false},
		{"transaction where nothing accepts it", listsUserAgent, "query.transaction", "transaction", false},
		{"a parameter the engine accepts", `["query.tac"]`, "query.tac", "tac", true},
		{"a 51D_ parameter", listsUserAgent, "query.51D_BT7", "51d_bt7", true},
		{"a header the service doesn't list", listsUserAgent, "header.x-test", "x-test", true},
		{"the Host header", listsUserAgent, "header.host", "host", true},
		{"the Signature header", listsUserAgent, "header.signature", "signature", true},
		{"a listed signature parameter", `["query.signature"]`, "query.signature", "signature", false},
		{"a listed signature-input parameter", `["query.signature-input"]`, "query.signature-input", "signature-input", false},
		{"a listed signature-agent parameter", `["query.signature-agent"]`, "query.signature-agent", "signature-agent", false},
		{"a listed host parameter", `["query.host"]`, "query.host", "host", false},
		{"a listed protocol parameter", `["query.protocol"]`, "query.protocol", "protocol", false},
		{"a listed request-method parameter", `["query.request-method"]`, "query.request-method", "request-method", false},
		{"a listed request-query parameter", `["query.request-query"]`, "query.request-query", "request-query", false},
		{"a listed Request-Method header", `["header.request-method"]`, "header.request-method", "request-method", false},
		{"a name that only ends in request-method", listsUserAgent, "header.x.request-method", "x.request-method", true},
		{"the Authorization header", listsUserAgent, "header.authorization", "authorization", false},
		{"the Authorization header, listed", `["header.authorization"]`, "header.authorization", "authorization", false},
		{"the Proxy-Authorization header", listsUserAgent, "header.proxy-authorization", "proxy-authorization", false},
		{"the Proxy-Authorization header, listed", `["header.proxy-authorization"]`, "header.proxy-authorization", "proxy-authorization", false},
		{"the scheme of the connection", listsUserAgent, "server.request-scheme", "request-scheme", false},
		{"the scheme of the connection, listed", `["server.request-scheme"]`, "server.request-scheme", "request-scheme", true},
		{"the Forwarded header", listsUserAgent, "header.forwarded", "forwarded", false},
		{"the Forwarded header, listed", `["Header.Forwarded"]`, "header.forwarded", "forwarded", true},
		{"the X-Origin-Proto header", listsUserAgent, "header.x-origin-proto", "x-origin-proto", false},
		{"the X-Origin-Proto header, listed", `["header.x-origin-proto"]`, "header.x-origin-proto", "x-origin-proto", true},
		{"the X-Forwarded-Proto header", listsUserAgent, "header.x-forwarded-proto", "x-forwarded-proto", false},
		{"the X-Forwarded-Proto header, listed", `["header.x-forwarded-proto"]`, "header.x-forwarded-proto", "x-forwarded-proto", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			form := formSent(t, tc.accepted, map[string]string{
				"header.user-agent": "ua", tc.key: "value"})
			if got := form.Has(tc.field); got != tc.sent {
				t.Errorf("%s was sent = %v, want %v, in %v",
					tc.key, got, tc.sent, form)
			}
			if got := form.Get("user-agent"); got != "ua" {
				t.Errorf("user-agent was sent as %q, want ua", got)
			}
		})
	}
}

// The Referer header is sent up to its first "?", whether or not the cloud
// service lists it, and a parameter of the same name is sent whole.
func TestTheRefererIsSentWithoutItsQueryString(t *testing.T) {
	const page = "https://example.com/a"
	for _, tc := range []struct{ accepted, key, want string }{
		{listsUserAgent, "header.referer", page},
		{`["header.referer"]`, "header.referer", page},
		{`["query.referer"]`, "query.referer", page + "?q=1"},
	} {
		form := formSent(t, tc.accepted, map[string]string{tc.key: page + "?q=1"})
		if got := form.Get("referer"); got != tc.want {
			t.Errorf("%s with %s accepted was sent as %q, want %q",
				tc.key, tc.accepted, got, tc.want)
		}
	}
}

// Evidence gives its keys in lower case, so the keys are given to isSent
// itself, which compares them without regard to case.
func TestLetterCaseDoesNotChangeWhatIsSent(t *testing.T) {
	p, err := core.NewPipelineBuilder().
		AddFlowElement(newAccepting("query.accepted", "query.id.email",
			"query.signature", "query.host")).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer p.Close()
	fd := p.CreateFlowData()
	for key, want := range map[string]bool{
		"Header.COOKIE":         false,
		"Server.Request-PATH":   false,
		"Request-Query":         false,
		"Server.HTTP-Request":   false,
		"Header.ID.Salt":        false,
		"Query.ID.Email":        true,
		"COOKIE.Session":        false,
		"Cookie.51d_Profile":    true,
		"QUERY.Password":        false,
		"Query.51d_Field":       true,
		"QUERY.Accepted":        true,
		"HEADER.X-Not-Listed":   true,
		"Header.My-Request-ID":  true,
		"QUERY.Signature":       false,
		"Query.HOST":            false,
		"HEADER.Host":           true,
		"HEADER.Request-Method": false,
		"SERVER.Request-Method": true,
	} {
		if got := isSent(fd, key); got != want {
			t.Errorf("isSent(%q) = %v, want %v", key, got, want)
		}
	}
}

// A key another Flow Element in the Pipeline accepts counts as accepted,
// wherever that element is.
func TestTheRequestCarriesWhatAnyElementAccepts(t *testing.T) {
	accepts := func() core.FlowElement {
		return newAccepting("query.session-id", "query.id.email")
	}
	for name, add := range map[string]func(*core.PipelineBuilder, core.FlowElement){
		"before the engine": func(b *core.PipelineBuilder, e core.FlowElement) {
			b.AddFlowElement(accepts()).AddFlowElement(e)
		},
		"after the engine": func(b *core.PipelineBuilder, e core.FlowElement) {
			b.AddFlowElement(e).AddFlowElement(accepts())
		},
		"in a parallel group": func(b *core.PipelineBuilder, e core.FlowElement) {
			b.AddParallel(e, accepts())
		},
	} {
		t.Run(name, func(t *testing.T) {
			form := formOf(t, listsUserAgent, map[string]string{
				"query.session-id": "s",
				"query.id.email":   "e",
				"query.other":      "o",
			}, add)
			for field, want := range map[string]bool{
				"session-id": true, "id.email": true, "other": false} {
				if got := form.Has(field); got != want {
					t.Errorf("%s was sent = %v, want %v", field, got, want)
				}
			}
		})
	}
}

// The scheme keys are sent by what the cloud service lists. Another Flow
// Element that accepts them doesn't change that.
func TestTheSchemeKeysGoByWhatTheServiceLists(t *testing.T) {
	keys := []string{"server.request-scheme", "header.forwarded",
		"header.x-origin-proto", "header.x-forwarded-proto"}
	evidence := map[string]string{"header.x-test": "x"}
	for _, key := range keys {
		evidence[key] = "https"
	}
	form := formOf(t, listsUserAgent, evidence,
		func(b *core.PipelineBuilder, e core.FlowElement) {
			b.AddFlowElement(newAccepting(keys...)).AddFlowElement(e)
		})
	for _, key := range keys {
		if _, field := core.SplitEvidenceKey(key); form.Has(field) {
			t.Errorf("%s was sent, in %v", key, form)
		}
	}
	if !form.Has("x-test") {
		t.Errorf("x-test was not sent, in %v", form)
	}
	srv := httptest.NewServer((&cloudServer{
		evidenceKeys: listsUserAgent}).handler())
	defer srv.Close()
	e := buildEngine(t, srv)
	for key, want := range map[string]bool{"HEADER.Forwarded": true,
		"Server.Request-Scheme": true, "HEADER.User-Agent": false,
		"HEADER.X-Test": false} {
		if got := e.isUnlistedConnectionKey(key); got != want {
			t.Errorf("isUnlistedConnectionKey(%q) = %v, want %v", key, got, want)
		}
	}
}

// The method that's sent is the one of the request line, and a header takes
// the place of a parameter of the same name.
func TestTheRequestAndItsHeadersGiveTheNamesSent(t *testing.T) {
	form := formSent(t, `["query.host","query.request-method"]`, map[string]string{
		"query.host":            "parameter",
		"header.host":           "header",
		"query.request-method":  "parameter",
		"header.request-method": "header",
		"server.request-method": "GET",
	})
	for field, want := range map[string]string{
		"host": "header", "request-method": "GET"} {
		if got := form.Get(field); got != want {
			t.Errorf("%s was sent as %q, want %q", field, got, want)
		}
	}
}

// The name goes to the key that's sent, so a parameter that's left out
// doesn't take the place of a header of the same name.
func TestAKeyLeftOutTakesNoPrecedence(t *testing.T) {
	form := formSent(t, listsUserAgent, map[string]string{
		"query.x-test":  "parameter",
		"header.x-test": "header",
		"cookie.other":  "cookie",
		"server.other":  "server",
	})
	for field, want := range map[string]string{
		"x-test": "header", "other": "server"} {
		if got := form.Get(field); got != want {
			t.Errorf("%s was sent as %q, want %q", field, got, want)
		}
	}
}

// flowDataIn is Flow Data that gives the Pipeline it is told to.
type flowDataIn struct {
	core.FlowData
	pipeline core.Pipeline
}

func (fd flowDataIn) Pipeline() core.Pipeline { return fd.pipeline }

// noFilterPipeline is a Pipeline that gives no Evidence key filter.
type noFilterPipeline struct{ core.Pipeline }

func (noFilterPipeline) EvidenceKeyFilter() core.EvidenceKeyFilter { return nil }

// With no Pipeline, or no filter, nothing accepts a key.
func TestNoPipelineOrFilterAcceptsNoKey(t *testing.T) {
	p, err := core.NewPipelineBuilder().
		AddFlowElement(newAccepting("query.field")).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer p.Close()
	fd := p.CreateFlowData()
	for name, test := range map[string]struct {
		pipeline core.Pipeline
		want     bool
	}{
		"the Pipeline": {p, true},
		"no Pipeline":  {nil, false},
		"no filter":    {noFilterPipeline{p}, false},
	} {
		in := flowDataIn{fd, test.pipeline}
		if got := isAccepted(in, "query.field"); got != test.want {
			t.Errorf("%s: query.field is accepted = %v, want %v", name, got, test.want)
		}
	}
}
