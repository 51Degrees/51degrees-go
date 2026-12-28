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

package web

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/agentsignature"
)

const requestSchemeKey = "server.request-scheme"

// The scheme of the connection is Evidence where an element accepts it, and no
// header or request target changes it.
func TestTheSchemeOfTheConnectionIsEvidence(t *testing.T) {
	for _, c := range []struct {
		name, target string
		secured      bool
		want         string
	}{
		{"over TLS", "/a", true, "https"},
		{"not over TLS", "/a", false, "http"},
		{"with another scheme in the target", "https://example.com/a", false, "http"},
		{"with no request line", "", true, "https"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/a", nil)
			r.RequestURI, r.TLS = c.target, nil
			if c.secured {
				r.TLS = &tls.ConnectionState{}
			}
			for _, header := range []string{"X-Forwarded-Proto", "X-Origin-Proto", "Request-Scheme", "Protocol"} {
				r.Header.Set(header, map[bool]string{true: "http", false: "https"}[c.secured])
			}
			if got := requestEvidence(t, r, requestSchemeKey)[requestSchemeKey]; got != c.want {
				t.Errorf("the scheme is %v, want %s", got, c.want)
			}
			if got, found := requestEvidence(t, r, "header.host")[requestSchemeKey]; found {
				t.Errorf("the scheme is %v where no element accepts it, want none", got)
			}
		})
	}
}

// Behind a trusted proxy header.protocol is the scheme the proxy was called with,
// and the scheme of the connection stays that of the connection.
func TestATrustedProxyDoesNotChangeTheSchemeOfTheConnection(t *testing.T) {
	m := NewMiddleware(signatureMiddleware(t, "", false).pipeline, WithTrustedProxies("192.0.2.1/32"))
	r := httptest.NewRequest(http.MethodGet, "/a", nil)
	r.RemoteAddr = "192.0.2.1:1234"
	r.Header.Set("X-Forwarded-Proto", "https")
	fd := m.pipeline.CreateFlowData()
	defer fd.Close()
	m.populateEvidence(fd, r)
	for key, want := range map[string]string{"header.protocol": "https", requestSchemeKey: "http"} {
		if got, _ := fd.Evidence().Get(key); got != want {
			t.Errorf("%s is %v, want %s", key, got, want)
		}
	}
}

// signatureMiddleware is a middleware with the Agent Signature Element, and with
// an element that accepts and lists the keys given.
func signatureMiddleware(t *testing.T, fixed string, trusted bool, listed ...string) *Middleware {
	t.Helper()
	b := agentsignature.NewBuilder().SetTrustForwardedEvidence(trusted)
	if fixed != "" {
		b.SetFixedScheme(fixed)
	}
	e, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	p, err := core.NewPipelineBuilder().AddFlowElement(e).AddFlowElement(&acceptingEngine{
		core.NewBaseElement("accepting", core.NewWhitelistFilter(listed...), nil)}).Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return NewMiddleware(p)
}

// What can change the scheme takes part in the ETag, unless a fixed one is set.
func TestTheETagCoversWhatSettlesTheScheme(t *testing.T) {
	for _, fixed := range []string{"", "https"} {
		for _, trusted := range []bool{false, true} {
			m := signatureMiddleware(t, fixed, trusted)
			for key, values := range map[string][2]string{
				requestSchemeKey:           {"http", "https"},
				"header.forwarded":         {"proto=http", "proto=https"},
				"header.x-origin-proto":    {"http", "https"},
				"header.x-forwarded-proto": {"http", "https"},
			} {
				var etags [2]string
				for i, value := range values {
					fd := m.pipeline.CreateFlowData()
					fd.AddEvidence("header.protocol", "https")
					fd.AddEvidence(key, value)
					etags[i] = m.etag(fd)
					fd.Close()
				}
				if same, want := etags[0] == etags[1], fixed != ""; same != want {
					t.Errorf("fixed %q, trusted %v, %s: the ETags are the same %v, want %v", fixed, trusted, key, same, want)
				}
			}
		}
	}
}

// The Vary header names the headers a gateway gives the scheme in where they
// count, and one that another element lists in every case.
func TestTheVaryHeaderNamesAGatewaysHeadersWhereTheyCount(t *testing.T) {
	for _, fixed := range []string{"", "https"} {
		for _, trusted := range []bool{false, true} {
			for _, listed := range [][]string{nil, {"header.x-forwarded-proto"}} {
				vary := strings.Split(signatureMiddleware(t, fixed, trusted, listed...).varyHeader(), ", ")
				count := func(name string) (n int) {
					for _, got := range vary {
						if got == name {
							n++
						}
					}
					return n
				}
				for _, name := range []string{"Forwarded", "X-Origin-Proto", "X-Forwarded-Proto"} {
					want := 0
					if fixed == "" && trusted || listed != nil && name == "X-Forwarded-Proto" {
						want = 1
					}
					if got := count(name); got != want {
						t.Errorf("fixed %q, trusted %v, listed %v: Vary %q names %s %d times, want %d",
							fixed, trusted, listed, vary, name, got, want)
					}
				}
				if count("Signature-Input") != 1 {
					t.Errorf("Vary %q does not name Signature-Input once", vary)
				}
			}
		}
	}
}
