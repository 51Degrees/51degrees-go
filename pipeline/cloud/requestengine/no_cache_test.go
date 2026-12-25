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

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines/cache"
)

// A result that holds a value made for the one request that asked for it,
// such as a 51Did, must not be stored in or served from a cache. This engine
// keeps no cache, so every request reaches the cloud service and each answer
// carries its own value.
// See https://github.com/51Degrees/specifications/blob/dbaf099c712e2bd3a2a80bfb4eaf284b079f05eb/pipeline-specification/features/caching.md?plain=1#L137-L149
func TestEachRequestReachesTheCloudServiceEvenWithTheSameEvidence(t *testing.T) {
	const requests = 3
	cs := &cloudServer{
		jsonBody: `{"device":{"ismobile":true},"fodid":"made for one request"}`,
	}
	srv := httptest.NewServer(cs.handler())
	defer srv.Close()
	p, err := core.NewPipelineBuilder().AddFlowElement(buildEngine(t, srv)).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer p.Close()

	for i := 0; i < requests; i++ {
		fd := p.CreateFlowData()
		fd.AddEvidence("header.user-agent", "the same User-Agent every time")
		if err := fd.Process(); err != nil {
			t.Fatalf("request %d: %v", i+1, err)
		}
		// Each answer reaches the caller, so a test that counted requests
		// could not pass by processing nothing.
		data, err := fd.Get(DataKey)
		if err != nil {
			t.Fatalf("request %d gave no cloud data: %v", i+1, err)
		}
		cloudData, ok := data.(*CloudRequestData)
		if !ok {
			t.Fatalf("request %d gave %T, want a *CloudRequestData", i+1, data)
		}
		if answer := cloudData.JSONResponse(); !strings.Contains(answer, "fodid") {
			t.Fatalf("request %d gave %q, want the answer holding its fodid", i+1, answer)
		}
	}

	if got := cs.jsonRequests.Load(); got != requests {
		t.Errorf("the cloud service was asked %d times for %d requests with "+
			"the same Evidence, want %d, so an answer holding a value made "+
			"for one request was served to another", got, requests, requests)
	}
}

// A response made for one visitor is never stored in or served from a
// cache. That is one carrying a sealed Human Confidence result, a JavaScript
// Property of browserderived with a value, or a 51Did, or one for a request
// carrying a session id, sequence, JA4 or HTTP/2 settings. This engine
// meets the rule by never using a cache at all, not even one set with
// SetCache. Every request reaches the cloud service, whatever the answer
// holds. See TestACacheIsNeverUsedForABrowserTest for the browser test
// cases.
func TestACacheSetOnTheEngineIsNeverUsed(t *testing.T) {
	answers := map[string]string{
		"a sealed Passive result": `{"derived":{"humanconfidence":` +
			`"AKZrUdpSyCDDBb1gSk3W2frqVWk7faTkj2jZx",` +
			`"humanconfidencesource":"Passive"}}`,
		// HumanConfidence's values are High, Medium and Low, so Unknown is
		// a sealed result.
		"Unknown, a sealed result": `{"derived":{"humanconfidence":"Unknown",` +
			`"humanconfidencesource":"Passive"}}`,
		"an unsealed Active value": `{"derived":{"humanconfidence":"High",` +
			`"humanconfidencesource":"Active"}}`,
		"a null value": `{"derived":{"humanconfidence":null,` +
			`"humanconfidencenullreason":"No Human Confidence."}}`,
		"a blank value":           `{"derived":{"humanconfidence":" "}}`,
		"a 51Did":                 `{"fodid":{"idprobglobal":"AQID"}}`,
		"nothing for one visitor": `{"device":{"ismobile":true}}`,
	}
	for name, body := range answers {
		t.Run(name, func(t *testing.T) {
			cs := &cloudServer{jsonBody: body}
			srv := httptest.NewServer(cs.handler())
			defer srv.Close()
			e := buildEngine(t, srv)
			e.SetCache(cache.NewLRUCache(cache.DefaultSize, 0))
			p, err := core.NewPipelineBuilder().AddFlowElement(e).Build()
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			defer p.Close()

			const requests = 2
			for i := 0; i < requests; i++ {
				fd := p.CreateFlowData()
				fd.AddEvidence("header.user-agent", "the same User-Agent every time")
				if err := fd.Process(); err != nil {
					t.Fatalf("request %d: %v", i+1, err)
				}
				data, err := fd.Get(DataKey)
				if err != nil {
					t.Fatalf("request %d gave no cloud data: %v", i+1, err)
				}
				cloudData, ok := data.(*CloudRequestData)
				if !ok {
					t.Fatalf("request %d gave %T, want a *CloudRequestData", i+1, data)
				}
				if answer, err := cloudData.Response(); err != nil || answer != body {
					t.Fatalf("request %d gave %q, %v, want %q", i+1, answer, err, body)
				}
			}
			if got := cs.jsonRequests.Load(); got != requests {
				t.Errorf("the cloud service was asked %d times for %d requests "+
					"with the same Evidence, want %d, so a cache stood in for it",
					got, requests, requests)
			}
		})
	}
}

// A response with a browser test is never stored in a cache or served from
// one. This covers each way the caching rule gives for telling a browser
// test. Browser tests are the JavaScript Properties of browserderived, and
// all the names below are made up.
func TestACacheIsNeverUsedForABrowserTest(t *testing.T) {
	const typed = `{"Products":{"browserderived":{"Properties":[` +
		`{"Name":"Q7Hx2bJavaScript","Type":"JavaScript"}]}}}`
	const untyped = `{"Products":{"browserderived":{"Properties":[]}}}`
	cases := []struct{ name, products, body string }{
		{"only the accessible Properties type it, in another letter case", typed,
			`{"browserderived":{"q7hx2bjavascript":"run();"},"javascriptProperties":[]}`},
		{"only javascriptProperties lists it", untyped,
			`{"browserderived":{"k2mz9p":"run();"},` +
				`"javascriptProperties":["browserderived.k2mz9p"]}`},
		{"only javascriptProperties lists it, in another letter case", untyped,
			`{"browserderived":{"k2mz9p":"run();"},` +
				`"javascriptProperties":["BrowserDerived.K2Mz9P"]}`},
		{"the accessible Properties give no type and nothing lists it", untyped,
			`{"browserderived":{"k2mz9p":"run();"}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cs := &cloudServer{jsonBody: c.body, products: c.products}
			srv := httptest.NewServer(cs.handler())
			defer srv.Close()
			e := buildEngine(t, srv)
			e.SetCache(cache.NewLRUCache(cache.DefaultSize, 0))
			p, err := core.NewPipelineBuilder().AddFlowElement(e).Build()
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			defer p.Close()
			const requests = 2
			for i := 0; i < requests; i++ {
				fd := p.CreateFlowData()
				fd.AddEvidence("header.user-agent", "the same User-Agent every time")
				if err := fd.Process(); err != nil {
					t.Fatalf("request %d: %v", i+1, err)
				}
				data, err := core.Get[*CloudRequestData](fd)
				if err != nil {
					t.Fatalf("request %d gave no cloud data: %v", i+1, err)
				}
				if answer, err := data.Response(); err != nil || answer != c.body {
					t.Fatalf("request %d gave %q, %v, want %q", i+1, answer, err, c.body)
				}
			}
			if got := cs.jsonRequests.Load(); got != requests {
				t.Errorf("the cloud service was asked %d times for %d requests "+
					"with the same Evidence, want %d, so a cache stood in for it",
					got, requests, requests)
			}
		})
	}
}
