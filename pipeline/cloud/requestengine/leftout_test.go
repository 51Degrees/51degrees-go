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

package requestengine

// The request leaves out the Evidence the specification lists, compared
// without regard to case, and carries the rest.
// See https://github.com/51Degrees/specifications/blob/3e83bc71b118402bc37299dd5de10366f23b1d05/pipeline-specification/pipeline-elements/cloud-request-engine.md#processing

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

// Evidence gives its keys in lower case, so the keys are given to isSent
// itself, which compares them without regard to case.
func TestLetterCaseDoesNotChangeWhatIsSent(t *testing.T) {
	p, err := core.NewPipelineBuilder().
		AddFlowElement(newAccepting("query.accepted", "query.id.email")).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer p.Close()
	fd := p.CreateFlowData()
	for key, want := range map[string]bool{
		"Header.COOKIE":        false,
		"Server.Request-PATH":  false,
		"Request-Query":        false,
		"Server.HTTP-Request":  false,
		"Header.ID.Salt":       false,
		"Query.ID.Email":       true,
		"COOKIE.Session":       false,
		"Cookie.51d_Profile":   true,
		"QUERY.Password":       false,
		"Query.51d_Field":      true,
		"QUERY.Accepted":       true,
		"HEADER.X-Not-Listed":  true,
		"Header.My-Request-ID": true,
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
