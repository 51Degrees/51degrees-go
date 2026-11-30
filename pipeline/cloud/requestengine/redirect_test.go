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

// No request to the cloud service follows a redirect, whatever credential it
// carries. A redirect is a failure whose error names the endpoint and the
// status code and shows no credential.
// See https://github.com/51Degrees/specifications/blob/7a9ec10/pipeline-specification/pipeline-elements/cloud-request-engine.md#http-requests

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// Made-up credentials, so no real key is used.
const (
	redirectResourceKey = "made-up-resource-key-RRRR1111"
	redirectLicenseKey  = "made-up-license-key-LLLL2222"
)

// redirectPair is a stand-in cloud service that answers every request with
// a redirect to a second stand-in, which counts the requests it receives.
type redirectPair struct {
	redirecting *httptest.Server
	target      *httptest.Server
	followed    atomic.Int64
}

func newRedirectPair(t *testing.T, status int) *redirectPair {
	t.Helper()
	p := &redirectPair{}
	p.target = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.followed.Add(1)
		w.Write([]byte(`{"device":{"ismobile":true}}`))
	}))
	t.Cleanup(p.target.Close)
	p.redirecting = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", p.target.URL+r.URL.Path)
		w.WriteHeader(status)
	}))
	t.Cleanup(p.redirecting.Close)
	return p
}

// redirectCredentials are the credentials each call is tried with.
var redirectCredentials = map[string]func(*Builder){
	"a Resource Key": func(b *Builder) { b.SetResourceKey(redirectResourceKey) },
	"a License Key": func(b *Builder) {
		b.SetLicenseKey(redirectLicenseKey).SetRequestedProperties("device.ismobile")
	},
	"both": func(b *Builder) {
		b.SetResourceKey(redirectResourceKey).SetLicenseKey(redirectLicenseKey).
			SetRequestedProperties("device.ismobile")
	},
}

// redirectEngine builds an engine against p, with a discovery state so the
// build makes no request, and with an HTTP client of the caller's own that
// follows redirects.
func redirectEngine(t *testing.T, p *redirectPair, credentials func(*Builder)) *CloudRequestEngine {
	t.Helper()
	b := NewBuilder().
		SetEndpoint(p.redirecting.URL + "/").
		SetHTTPClient(&http.Client{}).
		SetRecoveryDuration(0).
		SetDiscoveryState(&DiscoveryState{EvidenceKeys: []string{}, Products: map[string]ProductMeta{}})
	credentials(b)
	e, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// checkRedirectError checks that err is a CloudRequestError with status,
// naming endpoint and status and holding no credential, and that the
// redirect's target received no request.
func checkRedirectError(t *testing.T, p *redirectPair, err error, endpoint string, status int) {
	t.Helper()
	if err == nil {
		t.Fatal("the redirect was not a failure")
	}
	var cloudErr *CloudRequestError
	if !errors.As(err, &cloudErr) || cloudErr.StatusCode != status {
		t.Errorf("the error %v is not a CloudRequestError with status %d", err, status)
	}
	text := err.Error()
	if !strings.Contains(text, endpoint) || !strings.Contains(text, fmt.Sprintf("'%d'", status)) {
		t.Errorf("the error %q does not name %s and %d", text, endpoint, status)
	}
	for _, secret := range []string{redirectResourceKey, redirectLicenseKey, "RRRR1111", "LLLL2222", p.target.URL} {
		if strings.Contains(text, secret) {
			t.Errorf("the error %q holds %q", text, secret)
		}
	}
	if n := p.followed.Load(); n != 0 {
		t.Errorf("the redirect's target received %d requests, want 0", n)
	}
}

func TestTheJSONCallDoesNotFollowARedirect(t *testing.T) {
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
		for name, credentials := range redirectCredentials {
			t.Run(fmt.Sprintf("%d with %s", status, name), func(t *testing.T) {
				p := newRedirectPair(t, status)
				e := redirectEngine(t, p, credentials)
				pipeline, err := core.NewPipelineBuilder().AddFlowElement(e).Build()
				if err != nil {
					t.Fatal(err)
				}
				defer pipeline.Close()
				fd := pipeline.CreateFlowData()
				fd.AddEvidence("header.user-agent", "a browser")
				checkRedirectError(t, p, processAndRead(fd), p.redirecting.URL+"/json", status)
			})
		}
	}
}

func TestTheAccessiblePropertiesCallDoesNotFollowARedirect(t *testing.T) {
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
		for name, credentials := range redirectCredentials {
			t.Run(fmt.Sprintf("%d with %s", status, name), func(t *testing.T) {
				p := newRedirectPair(t, status)
				_, err := redirectEngine(t, p, credentials).fetchAccessibleProperties()
				checkRedirectError(t, p, err, p.redirecting.URL+"/accessibleproperties", status)
			})
		}
	}
}

func TestTheEvidenceKeysCallDoesNotFollowARedirect(t *testing.T) {
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
		for name, credentials := range redirectCredentials {
			t.Run(fmt.Sprintf("%d with %s", status, name), func(t *testing.T) {
				p := newRedirectPair(t, status)
				_, err := redirectEngine(t, p, credentials).fetchEvidenceKeys()
				checkRedirectError(t, p, err, p.redirecting.URL+"/evidencekeys", status)
			})
		}
	}
}

// A redirect at build time is not followed either, and the build goes on as
// for any other failure that is not the caller's.
func TestDiscoveryAtBuildDoesNotFollowARedirect(t *testing.T) {
	p := newRedirectPair(t, http.StatusTemporaryRedirect)
	if _, err := NewBuilder().SetEndpoint(p.redirecting.URL + "/").
		SetHTTPClient(&http.Client{}).SetResourceKey(redirectResourceKey).Build(); err != nil {
		t.Fatal(err)
	}
	if n := p.followed.Load(); n != 0 {
		t.Errorf("the redirect's target received %d requests, want 0", n)
	}
}

// The HTTP client given to the builder is not changed, so a caller's own
// client still follows redirects elsewhere.
func TestTheGivenClientIsNotChanged(t *testing.T) {
	given := &http.Client{}
	p := newRedirectPair(t, http.StatusFound)
	b := NewBuilder().SetEndpoint(p.redirecting.URL + "/").SetHTTPClient(given).
		SetResourceKey(redirectResourceKey).
		SetDiscoveryState(&DiscoveryState{EvidenceKeys: []string{}, Products: map[string]ProductMeta{}})
	if _, err := b.Build(); err != nil {
		t.Fatal(err)
	}
	if given.CheckRedirect != nil {
		t.Error("the builder changed the HTTP client it was given")
	}
}
