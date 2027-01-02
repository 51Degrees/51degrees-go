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

package web

// The Evidence that the check of a signed request reads, collected from
// requests sent as raw lines to a real server, so that the lines and the
// request target are those net/http gives.

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// evidenceServer returns a server behind the middleware that is not started,
// and the text Evidence a Pipeline that accepts every key held for each
// request sent to it.
func evidenceServer(t *testing.T) (*httptest.Server, <-chan map[string]string) {
	t.Helper()
	e := &acceptingEngine{core.NewBaseElement("accepting",
		everyKeyFilter{}, nil)}
	p, err := core.NewPipelineBuilder().AddFlowElement(e).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	t.Cleanup(func() { p.Close() })
	evidence := make(chan map[string]string, 1)
	server := httptest.NewUnstartedServer(NewMiddleware(p).Handler(http.HandlerFunc(
		func(_ http.ResponseWriter, r *http.Request) {
			got := map[string]string{}
			if fd, ok := FromContext(r.Context()); ok {
				for key, value := range fd.Evidence().AsMap() {
					if text, ok := value.(string); ok {
						got[key] = text
					}
				}
			}
			evidence <- got
		})))
	t.Cleanup(server.Close)
	return server, evidence
}

// sentEvidence sends the lines of a request to a server behind the
// middleware, and returns the text Evidence held for it.
func sentEvidence(t *testing.T, lines ...string) map[string]string {
	t.Helper()
	return sentEvidenceBehind(t, func(*http.Request) {}, lines...)
}

// sentEvidenceBehind is sentEvidence with a middleware of the application in
// front, which gives each request to before.
func sentEvidenceBehind(t *testing.T, before func(*http.Request), lines ...string) map[string]string {
	t.Helper()
	server, evidence := evidenceServer(t)
	next := server.Config.Handler
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		before(r)
		next.ServeHTTP(w, r)
	})
	server.Start()

	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(time.Minute)); err != nil {
		t.Fatalf("deadline: %v", err)
	}
	request := strings.Join(lines, "\r\n") + "\r\nConnection: close\r\n\r\n"
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatalf("send: %v", err)
	}
	response, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("response: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.StatusCode)
	}
	return <-evidence
}

// everyKeyFilter accepts every Evidence key.
type everyKeyFilter struct{}

func (everyKeyFilter) Include(string) bool { return true }

// Every line of a signature header, and of a header a gateway gives the scheme
// in, is in its Evidence, in the order sent and
// joined with a comma and a space, as RFC 9110 section 5.2 combines them. An
// empty line keeps its comma.
func TestEveryLineOfASignatureHeaderIsJoined(t *testing.T) {
	for _, name := range []string{"Signature", "Signature-Input", "Signature-Agent", "signature",
		"Forwarded", "X-Origin-Proto", "X-Forwarded-Proto"} {
		for _, c := range []struct {
			name  string
			lines []string
			want  string
		}{
			{"two lines", []string{"a=1", "b=2"}, "a=1, b=2"},
			{"empty first", []string{"", "a=1"}, ", a=1"},
			{"empty middle", []string{"a=1", "", "b=2"}, "a=1, , b=2"},
			{"empty last", []string{"a=1", ""}, "a=1, "},
			{"two empty lines", []string{"", ""}, ", "},
			{"one line", []string{"a=1"}, "a=1"},
			{"one empty line", []string{""}, ""},
		} {
			t.Run(name+"/"+c.name, func(t *testing.T) {
				lines := []string{"GET / HTTP/1.1", "Host: example.com"}
				for _, line := range c.lines {
					lines = append(lines, name+": "+line)
				}
				got, ok := sentEvidence(t, lines...)["header."+strings.ToLower(name)]
				if !ok || got != c.want {
					t.Errorf("the Evidence is %q (present %v), want %q", got, ok, c.want)
				}
			})
		}
	}
}

// The spaces and tabs at the ends of a line are not part of its value. HTTP/2
// carries them to the server, so they are taken off each line before the
// join. Any other header is as net/http gives it.
// See https://www.rfc-editor.org/rfc/rfc9421#section-2.1
func TestTheEndsOfALineAreTrimmedOverHTTP2(t *testing.T) {
	server, evidence := evidenceServer(t)
	server.EnableHTTP2 = true
	server.StartTLS()
	for _, name := range []string{"Signature", "Signature-Input", "Signature-Agent"} {
		for _, c := range []struct {
			lines []string
			want  string
		}{
			{[]string{"a=1 ", "\t b=2\t"}, "a=1, b=2"},
			{[]string{" a=\"b  c\" \t"}, "a=\"b  c\""},
			{[]string{"a=1", " \t"}, "a=1, "},
			{[]string{" ", "\t"}, ", "},
		} {
			request, err := http.NewRequest(http.MethodGet, server.URL, nil)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			request.Header[name] = c.lines
			request.Header["X-Other"] = []string{"a=1 "}
			response, err := server.Client().Do(request)
			if err != nil {
				t.Fatalf("send: %v", err)
			}
			response.Body.Close()
			if response.ProtoMajor != 2 {
				t.Fatalf("the request was sent over %s, want HTTP/2", response.Proto)
			}
			got := <-evidence
			if value := got["header."+strings.ToLower(name)]; value != c.want {
				t.Errorf("%s in lines %q: the Evidence is %q, want %q", name, c.lines, value, c.want)
			}
			if got["header.x-other"] != "a=1 " {
				t.Errorf("header.x-other = %q, want %q", got["header.x-other"], "a=1 ")
			}
		}
	}
}

// Where the request target is in absolute form, its authority is the host
// Evidence, whatever the Host header says, with the port as sent.
// See https://www.rfc-editor.org/rfc/rfc9112#section-3.2.2
func TestTheAuthorityOfAnAbsoluteTargetIsTheHost(t *testing.T) {
	for _, c := range []struct{ name, target, host, want string }{
		{"the same host", "http://target.example/a?b", "target.example", "target.example"},
		{"a different host", "http://target.example/a?b", "other.example", "target.example"},
		{"a different host and a port", "http://target.example:8080/a?b", "other.example", "target.example:8080"},
		{"the default port", "http://target.example:80/a?b", "other.example", "target.example:80"},
		{"the same host and port", "http://target.example:8080/a?b", "target.example:8080", "target.example:8080"},
		{"an empty port", "http://target.example:/a?b", "other.example", "target.example:"},
		{"an empty host", "http://target.example/a?b", "", "target.example"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := sentEvidence(t, "GET "+c.target+" HTTP/1.1", "Host: "+c.host)
			if got["header.host"] != c.want {
				t.Errorf("header.host = %q, want %q", got["header.host"], c.want)
			}
		})
	}
}

// Where the request target is a URL that names no host, the request has none,
// in the Evidence and in the headers that are shared.
// See https://www.rfc-editor.org/rfc/rfc9110#section-4.2.1
func TestATargetThatNamesNoHostGivesNone(t *testing.T) {
	for _, target := range []string{"http:", "http:/a", "http:?b", "http:///p", "http://",
		"HTTPS:///p", "http://:8080/p", "http://user@/p"} {
		t.Run(target, func(t *testing.T) {
			for _, scheme := range []string{"http", ""} {
				var shared string
				got := sentEvidenceBehind(t, func(r *http.Request) {
					r.URL.Scheme = scheme
					shared = core.NewWebRequest(r).Headers().Get("Host")
				}, "GET "+target+" HTTP/1.1", "Host: other.example")
				if host, ok := got["header.host"]; !ok || host != "" {
					t.Errorf("header.host = %q, want it empty", host)
				}
				if shared != "" {
					t.Errorf("the shared Host = %q, want none", shared)
				}
			}
		})
	}
}

// A middleware in front can set the scheme and the host of a request. The
// scheme leaves the host as it is, and a host that it sets is the host.
func TestAMiddlewareInFrontCanSetTheSchemeAndTheHost(t *testing.T) {
	for _, target := range []string{"/a?b", "//a", "http://www.site.example/a?b"} {
		for _, scheme := range []string{"", "http", "https"} {
			for _, set := range []string{"", "public.example:8443"} {
				t.Run(target+" "+scheme+" "+set, func(t *testing.T) {
					want := "www.site.example"
					if set != "" {
						want = set
					}
					var shared string
					got := sentEvidenceBehind(t, func(r *http.Request) {
						r.URL.Scheme = scheme
						if set != "" {
							r.Host = set
						}
						shared = core.NewWebRequest(r).Headers().Get("Host")
					}, "GET "+target+" HTTP/1.1", "Host: www.site.example")
					if got["header.host"] != want {
						t.Errorf("header.host = %q, want %q", got["header.host"], want)
					}
					if shared != want {
						t.Errorf("the shared Host = %q, want %q", shared, want)
					}
				})
			}
		}
	}
}

// A request with no request line, which a server did not read, keeps its host
// with any scheme.
func TestARequestThatNoServerReadKeepsItsHost(t *testing.T) {
	for _, target := range []string{"", "/"} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RequestURI = target
		r.URL.Scheme = "http"
		if host := core.NewWebRequest(r).Headers().Get("Host"); host != "example.com" {
			t.Errorf("the target %q: the shared Host = %q, want %q", target, host, "example.com")
		}
	}
}

// A target with another scheme leaves the host as it is.
func TestATargetWithAnotherSchemeLeavesTheHost(t *testing.T) {
	got := sentEvidence(t, "GET ftp:///a HTTP/1.1", "Host: other.example")
	if got["header.host"] != "other.example" {
		t.Errorf("header.host = %q, want %q", got["header.host"], "other.example")
	}
}

// An ordinary request has the Evidence its lines give and no more. The host
// is the Host header as sent, and any other repeated header has its first
// line.
func TestAnOrdinaryRequestHasItsEvidenceAsSent(t *testing.T) {
	for _, host := range []string{"example.com", "example.com:80", "example.com:", "Example.com:8080"} {
		got := sentEvidence(t,
			"GET /a?u=http://target.example/ HTTP/1.1",
			"Host: "+host,
			"X-Forwarded-Host: proxy.example",
			"Accept: text/html",
			"Accept: text/plain",
			"Signature: a=1")
		// The test server listens on the IPv6 loopback address where the
		// machine has no IPv4.
		client := got["server.client-ip"]
		if !net.ParseIP(client).IsLoopback() {
			t.Errorf("server.client-ip = %q, want a loopback address", client)
		}
		want := map[string]string{
			"header.host":             host,
			"header.x-forwarded-host": "proxy.example",
			"header.accept":           "text/html",
			"header.signature":        "a=1",
			"header.connection":       "close",
			"header.protocol":         "http",
			"query.u":                 "http://target.example/",
			"server.client-ip":        client,
			requestMethodKey:          "GET",
			requestPathKey:            "/a",
			requestQueryKey:           "u=http://target.example/",
			"server.request-scheme":   "http",
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("Host %q: the Evidence is %v, want %v", host, got, want)
		}
	}
}
