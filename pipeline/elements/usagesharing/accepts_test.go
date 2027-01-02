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

package usagesharing

import (
	"fmt"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// httpRequestKey is the Evidence key the web integration gives the request.
const httpRequestKey = "server.http-request"

// userAgentEngine accepts only the User-Agent header, as a detection engine
// accepts only the Evidence that changes its result.
type userAgentEngine struct{ *core.BaseElement }

func (e *userAgentEngine) Process(core.FlowData) error { return nil }

// newSharingPipeline builds a Pipeline of a userAgentEngine and a usage
// sharing element that shares nothing, so no test sends anything.
func newSharingPipeline(t *testing.T, b *Builder) (core.Pipeline, *Element) {
	t.Helper()
	e := b.SetSharePercentage(0).SetShareUsageURL("http://127.0.0.1:1/").Build()
	engine := &userAgentEngine{BaseElement: core.NewBaseElement("device",
		core.NewWhitelistFilter("header.user-agent"), nil)}
	p, err := core.NewPipelineBuilder().AddFlowElement(engine).
		AddFlowElement(e).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	t.Cleanup(func() { p.Close() })
	return p, e
}

// The usage sharing element accepts no Evidence, so a Pipeline holding it
// accepts only what its other elements accept, and If-None-Match or any
// other header no element uses stays out of cache keys and the ETag.
func TestUsageSharingAcceptsNoEvidence(t *testing.T) {
	p, e := newSharingPipeline(t, NewBuilder())
	for _, key := range []string{"header.if-none-match", "header.x-test",
		"cookie.51d_test", "query.51d_test", "server.client-ip",
		httpRequestKey} {
		if p.EvidenceKeyFilter().Include(key) {
			t.Errorf("the Pipeline accepts %s", key)
		}
		if e.EvidenceKeyFilter().Include(key) {
			t.Errorf("the usage sharing element accepts %s", key)
		}
	}
	if !p.EvidenceKeyFilter().Include("header.user-agent") {
		t.Error("the Pipeline does not accept the engine's header.user-agent")
	}
}

// With the web request in the Evidence, usage sharing shares the request's
// headers, cookies and query string parameters that the sharing rules let
// through, a header no element accepts among them, with its client IP address,
// protocol and method. It leaves out the Cookie header, a blocked header, the
// path and the request itself, and a key also in the Evidence keeps the
// Evidence value.
func TestUsageSharingSharesTheWebRequest(t *testing.T) {
	p, e := newSharingPipeline(t, NewBuilder().SetBlockedHTTPHeaders("x-blocked"))

	r := httptest.NewRequest("GET", "/page?51D_q=1&other=2", nil)
	r.Header.Set("User-Agent", "from-request")
	r.Header.Set("X-Test", "shared")
	r.Header.Set("X-Blocked", "not shared")
	r.Header.Set("Cookie", "a=b; 51D_c=3")

	fd := p.CreateFlowData()
	fd.AddEvidence("header.user-agent", "from-evidence")
	fd.AddEvidence(httpRequestKey, core.NewWebRequest(r).
		WithClientIP("203.0.113.5").WithProtocol("https"))

	want := map[string]string{
		"header.host":           "example.com",
		"header.user-agent":     "from-evidence",
		"header.x-test":         "shared",
		"header.protocol":       "https",
		"cookie.51d_c":          "3",
		"query.51d_q":           "1",
		"server.client-ip":      "203.0.113.5",
		"server.request-method": "GET",
	}
	if got := e.shareableEvidence(fd); !reflect.DeepEqual(got, want) {
		t.Errorf("shared %v, want %v", got, want)
	}
}

// The headers that hold credentials are never shared, and the Referer header is
// shared up to its first "?" or "#", from the Evidence and from the web
// request, whether or not all Evidence is shared.
func TestUsageSharingLeavesOutCredentialsAndTheReferersQuery(t *testing.T) {
	const page = "https://example.com/a"
	for _, all := range []bool{false, true} {
		for _, fromRequest := range []bool{false, true} {
			p, e := newSharingPipeline(t, NewBuilder().SetShareAllEvidence(all))
			fd := p.CreateFlowData()
			if fromRequest {
				r := httptest.NewRequest("GET", "/page", nil)
				r.Header.Set("Authorization", "Basic abc")
				r.Header.Set("Proxy-Authorization", "Basic abc")
				r.Header.Set("Referer", page+"?q=1")
				fd.AddEvidence(httpRequestKey, core.NewWebRequest(r))
			} else {
				fd.AddEvidence("header.authorization", "Basic abc")
				fd.AddEvidence("header.proxy-authorization", "Basic abc")
				fd.AddEvidence("header.referer", page+"?q=1")
			}
			got := e.shareableEvidence(fd)
			for _, key := range []string{"header.authorization", "header.proxy-authorization"} {
				if value, ok := got[key]; ok {
					t.Errorf("all %v, from the request %v: %s is shared as %q", all, fromRequest, key, value)
				}
			}
			if got["header.referer"] != page {
				t.Errorf("all %v, from the request %v: the Referer is shared as %q, want %q",
					all, fromRequest, got["header.referer"], page)
			}
		}
	}
}

// Without a web request, usage sharing shares the Evidence values the
// sharing rules let through, as it always has. A parameter named in the
// include list is not shared unless its name starts 51D_.
func TestUsageSharingSharesEvidenceWithoutAWebRequest(t *testing.T) {
	p, e := newSharingPipeline(t, NewBuilder().SetBlockedHTTPHeaders("x-blocked").
		SetIncludedQueryStringParameters("myparam"))

	fd := p.CreateFlowData()
	fd.AddEvidenceMap(map[string]any{
		"header.user-agent": "agent",
		"header.x-test":     "shared",
		"header.x-blocked":  "not shared",
		"cookie.51d_c":      "3",
		"cookie.other":      "not shared",
		"query.51d_q":       "1",
		"query.myparam":     "4",
		"query.other":       "not shared",
		"server.client-ip":  "203.0.113.5",
	})

	want := map[string]string{
		"header.user-agent": "agent",
		"header.x-test":     "shared",
		"cookie.51d_c":      "3",
		"query.51d_q":       "1",
		"server.client-ip":  "203.0.113.5",
	}
	if got := e.shareableEvidence(fd); !reflect.DeepEqual(got, want) {
		t.Errorf("shared %v, want %v", got, want)
	}
}

// Whatever the configuration, and even when all Evidence is shared, these
// keys are never shared, matched as the whole key or after a ".".
func TestUsageSharingNeverSharesTheNeverSharedKeys(t *testing.T) {
	configs := map[string]*Builder{
		"default":   NewBuilder(),
		"share all": NewBuilder().SetShareAllEvidence(true),
		"no blocks": NewBuilder().SetBlockedHTTPHeaders(),
		"share all and no blocks": NewBuilder().SetShareAllEvidence(true).
			SetBlockedHTTPHeaders().SetShareAllQueryStringParameters(true),
	}
	never := []string{"id.email", "id.salt", "server.request-query",
		"server.request-path", "header.cookie", "header.Cookie",
		"query.id.email", "query.request-path"}
	for name, b := range configs {
		e := b.Build()
		for _, key := range never {
			if e.isShared(key) {
				t.Errorf("%s: isShared(%q) = true, want false", name, key)
			}
		}
		if e.cfg.shareAllEvidence && !e.isShared("query.51D_valid.email") {
			t.Errorf("%s: isShared(query.51D_valid.email) = false, want true", name)
		}
		e.Close()
	}
}

// A sealed result and its page are never shared, though a Pipeline accepts
// both.
func TestUsageSharingNeverSharesASealedResultOrItsPage(t *testing.T) {
	accepted := func(string) bool { return true }
	for _, shareAll := range []bool{false, true} {
		e := NewBuilder().SetShareAllEvidence(shareAll).Build()
		for key, want := range map[string]bool{
			"humanconfidence":           false,
			"humanconfidencepage":       false,
			"header.humanconfidence":    false,
			"cookie.humanconfidence":    false,
			"session.humanconfidence":   false,
			"query.humanconfidence":     false,
			"Query.HumanConfidence":     false,
			"query.humanconfidencepage": false,
			"QUERY.HUMANCONFIDENCEPAGE": false,
			"query.myhumanconfidence":   true,
		} {
			if got := e.isSharedIn(key, accepted); got != want {
				t.Errorf("share all %v: isSharedIn(%q) = %v, want %v",
					shareAll, key, got, want)
			}
		}
		e.Close()
	}
}

// The eight keys that are never passed on and the headers that hold
// credentials aren't shared, though a Pipeline accepts them. The other headers
// and the method of the request line are.
func TestUsageSharingSharesNoneOfTheKeysNeverPassedOn(t *testing.T) {
	accepted := func(string) bool { return true }
	for _, shareAll := range []bool{false, true} {
		e := NewBuilder().SetShareAllEvidence(shareAll).
			SetShareAllQueryStringParameters(true).Build()
		for key, want := range map[string]bool{
			"query.signature":       false,
			"Query.Signature-Input": false,
			"query.signature-agent": false,
			"QUERY.HOST":            false,
			"query.protocol":        false,
			"query.request-method":  false,
			"query.request-path":    false,
			"query.request-query":   false,
			"query.hostname":        true,
			"header.host":           true,
			"header.signature":      true,
			"server.request-method": true,
			"server.request-scheme": true,
			"header.forwarded":      true,

			"header.authorization":              false,
			"Header.Proxy-Authorization":        false,
			"server.header.proxy-authorization": false,
			"header.x-authorization":            true,
			"header.referer":                    true,
		} {
			if got := e.isSharedIn(key, accepted); got != want {
				t.Errorf("share all %v: isSharedIn(%q) = %v, want %v",
					shareAll, key, got, want)
			}
		}
		e.Close()
	}
}

// An element before usage sharing accepts a sealed result, its page, and a
// campaign, in the Evidence or in the web request. Only the campaign is sent.
func TestUsageSharingSendsNoSealedResultOrItsPage(t *testing.T) {
	for _, shareAll := range []bool{false, true} {
		for _, inRequest := range []bool{false, true} {
			t.Run(fmt.Sprintf("share all %v, in the request %v", shareAll,
				inRequest), func(t *testing.T) {
				sent := &capture{}
				srv := sent.server()
				defer srv.Close()
				engine := &userAgentEngine{BaseElement: core.NewBaseElement(
					"device", core.NewWhitelistFilter("query.humanconfidence",
						"query.humanconfidencepage", "query.campaign"), nil)}
				p, err := core.NewPipelineBuilder().AddFlowElement(engine).
					AddFlowElement(NewBuilder().SetHTTPClient(srv.Client()).
						SetShareUsageURL(srv.URL).
						SetMinimumEntriesPerMessage(1).
						SetShareAllEvidence(shareAll).Build()).Build()
				if err != nil {
					t.Fatalf("build: %v", err)
				}
				defer p.Close()

				fd := p.CreateFlowData()
				if inRequest {
					fd.AddEvidence(httpRequestKey, core.NewWebRequest(
						httptest.NewRequest("GET", "/page?humanconfidence="+
							"sealed-value&humanconfidencepage=page-value&"+
							"campaign=spring", nil)))
				} else {
					fd.AddEvidenceMap(map[string]any{
						"query.humanconfidence":     "sealed-value",
						"query.humanconfidencepage": "page-value",
						"query.campaign":            "spring",
					})
				}
				if err := fd.Process(); err != nil {
					t.Fatalf("process: %v", err)
				}
				sent.waitFor(t, 1)

				sent.mu.Lock()
				body := string(sent.bodies[0])
				sent.mu.Unlock()
				for _, value := range []string{"sealed-value", "page-value"} {
					if strings.Contains(body, value) {
						t.Errorf("sent %s: %s", value, body)
					}
				}
				if !strings.Contains(body,
					`<query Name="campaign">spring</query>`) {
					t.Errorf("the campaign was not sent: %s", body)
				}
			})
		}
	}
}

// Two requests that differ only in the sealed result and its page count as
// identical, so the second is not shared. The third has another campaign and
// is sent after both.
func TestTheSealedResultAndItsPageAreNotComparedForARepeat(t *testing.T) {
	sent := &capture{}
	srv := sent.server()
	defer srv.Close()
	engine := &userAgentEngine{BaseElement: core.NewBaseElement(
		"device", core.NewWhitelistFilter("query.humanconfidence",
			"query.humanconfidencepage", "query.campaign"), nil)}
	p, err := core.NewPipelineBuilder().AddFlowElement(engine).
		AddFlowElement(NewBuilder().SetHTTPClient(srv.Client()).
			SetShareUsageURL(srv.URL).
			SetMinimumEntriesPerMessage(1).Build()).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer p.Close()
	for _, request := range [][3]string{
		{"sealed-1", "page-1", "spring"},
		{"sealed-2", "page-2", "spring"},
		{"sealed-3", "page-3", "summer"},
	} {
		fd := p.CreateFlowData()
		fd.AddEvidence("query.humanconfidence", request[0])
		fd.AddEvidence("query.humanconfidencepage", request[1])
		fd.AddEvidence("query.campaign", request[2])
		if err := fd.Process(); err != nil {
			t.Fatalf("process: %v", err)
		}
	}
	waitForEntries(t, sent, 2)

	records := strings.Join(devices(sent), "\n")
	for _, campaign := range []string{"spring", "summer"} {
		if got := strings.Count(records, ">"+campaign+"<"); got != 1 {
			t.Errorf("the campaign %s was sent %d times, want once:\n%s",
				campaign, got, records)
		}
	}
}

// With all Evidence shared, the Cookie header is still left out, whether it
// is in the Evidence or in the request, and the cookies starting 51D_ are
// shared as their own cookie Evidence.
func TestUsageSharingNeverSharesTheCookieHeader(t *testing.T) {
	p, e := newSharingPipeline(t, NewBuilder().SetShareAllEvidence(true))

	r := httptest.NewRequest("GET", "/page", nil)
	r.Header.Set("Cookie", "a=secret; 51D_c=3")

	fd := p.CreateFlowData()
	fd.AddEvidenceMap(map[string]any{
		"header.cookie":        "a=secret; 51D_c=3",
		"id.email":             "a@example.com",
		"server.request-query": "x=1",
		"server.request-path":  "/page",
	})
	fd.AddEvidence(httpRequestKey, core.NewWebRequest(r))

	got := e.shareableEvidence(fd)
	for _, key := range []string{"header.cookie", "id.email",
		"server.request-query", "server.request-path"} {
		if _, found := got[key]; found {
			t.Errorf("shared %s", key)
		}
	}
	if got["cookie.51d_c"] != "3" {
		t.Errorf("cookie.51d_c = %q, want 3, shared %v", got["cookie.51d_c"], got)
	}
}

// Only the cookies starting 51D_ are shared, whatever the configuration and
// even when all Evidence is shared, from the Evidence and from the web
// request alike.
// See https://github.com/51Degrees/specifications/blob/b6fae7fe24e0cde33c5b9d4dd12026c0e7727188/pipeline-specification/pipeline-elements/usage-sharing-element.md?plain=1#L65-L69
func TestUsageSharingSharesNoCookieBut51D(t *testing.T) {
	for _, shareAll := range []bool{false, true} {
		p, e := newSharingPipeline(t, NewBuilder().SetShareAllEvidence(shareAll))
		for key, want := range map[string]bool{
			"cookie.51D_x": true, "cookie.51d_x": true,
			"cookie.sessionid": false, "cookie.other": false,
		} {
			if got := e.isShared(key); got != want {
				t.Errorf("share all %v: isShared(%q) = %v, want %v",
					shareAll, key, got, want)
			}
		}

		r := httptest.NewRequest("GET", "/page", nil)
		r.Header.Set("Cookie", "51D_c=3; site=private")
		fd := p.CreateFlowData()
		fd.AddEvidence("cookie.own", "private")
		fd.AddEvidence(httpRequestKey, core.NewWebRequest(r))
		got := e.shareableEvidence(fd)
		if got["cookie.51d_c"] != "3" {
			t.Errorf("share all %v: cookie.51d_c = %q, shared %v",
				shareAll, got["cookie.51d_c"], got)
		}
		for _, key := range []string{"cookie.site", "cookie.own"} {
			if _, found := got[key]; found {
				t.Errorf("share all %v: shared %s", shareAll, key)
			}
		}
	}
}

// A session value is shared only when its name starts 51D_.
func TestUsageSharingSharesOnlyTheSessionValuesStarting51D(t *testing.T) {
	e := NewBuilder().Build()
	defer e.Close()
	for key, want := range map[string]bool{
		"session.51D_x": true, "session.51d_x": true, "session.other": false,
	} {
		if got := e.isShared(key); got != want {
			t.Errorf("isShared(%q) = %v, want %v", key, got, want)
		}
	}
}

// The Cookie header is blocked by default, as the specification names it.
func TestUsageSharingBlocksTheCookieHeaderByDefault(t *testing.T) {
	e := NewBuilder().Build()
	defer e.Close()
	if _, ok := e.cfg.blockedHeaders["cookie"]; !ok {
		t.Errorf("default blocked headers = %v, want cookie", e.cfg.blockedHeaders)
	}
}

// A session value in the web request is shared only when its name starts
// 51D_, unless all Evidence is shared, when every session value is.
func TestUsageSharingSharesTheSessionValuesOfTheWebRequest(t *testing.T) {
	for _, shareAll := range []bool{false, true} {
		p, e := newSharingPipeline(t,
			NewBuilder().SetShareAllEvidence(shareAll))
		r := httptest.NewRequest("GET", "/page", nil)
		fd := p.CreateFlowData()
		fd.AddEvidence(httpRequestKey, core.NewWebRequest(r).WithSession(
			map[string]string{"51D_s": "1", "other": "2"}))

		got := e.shareableEvidence(fd)
		if got["session.51d_s"] != "1" {
			t.Errorf("share all %v: session.51d_s = %q, shared %v",
				shareAll, got["session.51d_s"], got)
		}
		if _, found := got["session.other"]; found != shareAll {
			t.Errorf("share all %v: session.other shared = %v", shareAll, found)
		}
	}
}

// No rule removes the Resource Key or the License Key. Under the fiftyone
// prefix, the names the cloud service gives them, they are shared whatever
// the configuration, even when the blocked headers name them. As query
// string or form parameters their names do not start 51D_, so they are never
// shared, whatever the configuration.
// See https://github.com/51Degrees/specifications/blob/e89679e/pipeline-specification/pipeline-elements/usage-sharing-element.md#shared-evidence
func TestUsageSharingKeepsTheResourceAndLicenseKeys(t *testing.T) {
	fiftyone := []string{"fiftyone.resource-key", "fiftyone.license-key"}
	query := []string{"query.resource", "query.license", "query.licence"}
	for name, c := range map[string]struct {
		b     *Builder
		query bool
	}{
		"default":   {NewBuilder(), false},
		"no blocks": {NewBuilder().SetBlockedHTTPHeaders(), false},
		"keys blocked": {NewBuilder().SetBlockedHTTPHeaders("resource-key",
			"license-key", "fiftyone.resource-key", "fiftyone.license-key"),
			false},
		"allow listed": {NewBuilder().SetIncludedQueryStringParameters(
			"Resource", "License", "Licence"), false},
		"all query": {NewBuilder().SetShareAllQueryStringParameters(true), false},
		"share all": {NewBuilder().SetShareAllEvidence(true), false},
	} {
		e := c.b.Build()
		for _, key := range fiftyone {
			if !e.isShared(key) {
				t.Errorf("%s: isShared(%q) = false, want true", name, key)
			}
		}
		for _, key := range query {
			if got := e.isShared(key); got != c.query {
				t.Errorf("%s: isShared(%q) = %v, want %v",
					name, key, got, c.query)
			}
		}
		e.Close()
	}
}

// The keys are found in the web request under the same rules as in the
// Evidence, so reading the request as well loses neither of them, and the
// query string parameters naming them are not shared.
func TestUsageSharingSharesTheKeysOfTheWebRequest(t *testing.T) {
	for _, allQuery := range []bool{false, true} {
		p, e := newSharingPipeline(t,
			NewBuilder().SetShareAllQueryStringParameters(allQuery))
		r := httptest.NewRequest("GET", "/page?resource=r&license=l", nil)
		fd := p.CreateFlowData()
		fd.AddEvidence("fiftyone.resource-key", "r")
		fd.AddEvidence("fiftyone.license-key", "l")
		fd.AddEvidence(httpRequestKey, core.NewWebRequest(r))

		got := e.shareableEvidence(fd)
		for _, key := range []string{"fiftyone.resource-key",
			"fiftyone.license-key"} {
			if _, found := got[key]; !found {
				t.Errorf("all query %v: %s not shared, shared %v",
					allQuery, key, got)
			}
		}
		for _, key := range []string{"query.resource", "query.license"} {
			if v, found := got[key]; found {
				t.Errorf("all query %v: %s = %q, found %v, shared %v",
					allQuery, key, v, found, got)
			}
		}
	}
}

// The eight keys that are never passed on aren't shared from the web request
// either, though a Flow Element in the Pipeline accepts them.
func TestUsageSharingSharesNoneOfTheEightKeysOfTheWebRequest(t *testing.T) {
	names := []string{"signature", "signature-input", "signature-agent", "host",
		"protocol", "request-method", "request-path", "request-query"}
	query := url.Values{"campaign": {"spring"}}
	keys := []string{"query.campaign"}
	for _, name := range names {
		query.Set(name, "value")
		keys = append(keys, "query."+name)
	}
	for _, all := range []bool{false, true} {
		e := NewBuilder().SetShareAllEvidence(all).SetSharePercentage(0).
			SetShareUsageURL("http://127.0.0.1:1/").Build()
		p, err := core.NewPipelineBuilder().
			AddFlowElement(&userAgentEngine{BaseElement: core.NewBaseElement(
				"accepting", core.NewWhitelistFilter(keys...), nil)}).
			AddFlowElement(e).Build()
		if err != nil {
			t.Fatal(err)
		}
		fd := p.CreateFlowData()
		fd.AddEvidence(httpRequestKey, core.NewWebRequest(
			httptest.NewRequest("GET", "/page?"+query.Encode(), nil)))
		got := e.shareableEvidence(fd)
		if got["query.campaign"] != "spring" {
			t.Errorf("all %v: query.campaign is shared as %q", all, got["query.campaign"])
		}
		for _, name := range names {
			if value, ok := got["query."+name]; ok {
				t.Errorf("all %v: query.%s is shared as %q", all, name, value)
			}
		}
		p.Close()
	}
}

// Two requests whose Referer headers differ only after the "?" are a repeat,
// as they're compared by what is shared.
func TestTheReferersQueryIsNotComparedForARepeat(t *testing.T) {
	sent := &capture{}
	srv := sent.server()
	defer srv.Close()
	p, err := core.NewPipelineBuilder().AddFlowElement(
		NewBuilder().SetHTTPClient(srv.Client()).SetShareUsageURL(srv.URL).
			SetMinimumEntriesPerMessage(1).Build()).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer p.Close()
	for _, referer := range []string{"first?q=1", "first?q=2", "second?q=3"} {
		fd := p.CreateFlowData()
		fd.AddEvidence("header.referer", "https://example.com/"+referer)
		if err := fd.Process(); err != nil {
			t.Fatalf("process: %v", err)
		}
	}
	waitForEntries(t, sent, 2)
	records := strings.Join(devices(sent), "\n")
	for _, page := range []string{"first", "second"} {
		if got := strings.Count(records, ">https://example.com/"+page+"<"); got != 1 {
			t.Errorf("%s was shared %d times, want once, in\n%s", page, got, records)
		}
	}
}
