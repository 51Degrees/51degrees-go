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

package did

// The tests the specification requires of the Human Confidence class
// library, against a stand-in for the cloud service's hc/redeem endpoint on
// a local port.
// See https://github.com/51Degrees/specifications/blob/ec5975c/pipeline-specification/features/human-confidence.md#required-tests

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
)

// Made-up values, so no real key is used.
const (
	hcLicense     = "made-up-license-key-0123456789"
	hcSealed      = "made-up-sealed-result-ABCDEFGHIJ"
	hcTransaction = "made-up-transaction-KLMNOPQRST"
)

// hcRedeemServer stands in for hc/redeem. It answers every request with
// status and body, and keeps each request it was sent.
type hcRedeemServer struct {
	server *httptest.Server
	status int
	body   string

	mu       sync.Mutex
	requests []*http.Request
	forms    []url.Values
}

func newHCRedeemServer(t *testing.T, status int, body string) *hcRedeemServer {
	t.Helper()
	s := &hcRedeemServer{status: status, body: body}
	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		s.mu.Lock()
		s.requests = append(s.requests, r)
		s.forms = append(s.forms, r.PostForm)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(s.status)
		io.WriteString(w, s.body)
	}))
	t.Cleanup(s.server.Close)
	return s
}

func (s *hcRedeemServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

// endpoint is the stand-in's cloud endpoint, under which hc/redeem is.
func (s *hcRedeemServer) endpoint() string { return s.server.URL + "/api/v4/" }

func hcNewTestClient(t *testing.T, endpoint string) *HumanConfidenceClient {
	t.Helper()
	c, err := NewHumanConfidenceClientBuilder().SetLicenseKey(hcLicense).SetEndpoint(endpoint).Build()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// hcNoSecret checks that text holds none of the made-up secrets, in whole or
// in part.
func hcNoSecret(t *testing.T, text string) {
	t.Helper()
	for _, secret := range []string{hcLicense, hcSealed, hcTransaction,
		"0123456789", "ABCDEFGHIJ", "KLMNOPQRST"} {
		if strings.Contains(text, secret) {
			t.Errorf("%q holds %q", text, secret)
		}
	}
}

// The class library makes one POST to hc/redeem under the endpoint, with
// every input in the form body and none in the URL.
func TestHCRedeemMakesOneRequestToHcRedeem(t *testing.T) {
	s := newHCRedeemServer(t, http.StatusOK,
		`{"status":"success","humanConfidence":"High","humanConfidenceSource":"Active"}`)
	r, err := hcNewTestClient(t, s.endpoint()).Redeem(hcSealed, hcTransaction)
	if err != nil {
		t.Fatal(err)
	}
	if r.Outcome != RedemptionSuccess || r.HumanConfidence != "High" || r.HumanConfidenceSource != "Active" {
		t.Errorf("the redemption is %+v", r)
	}
	if n := s.count(); n != 1 {
		t.Fatalf("%d requests were made, want 1", n)
	}
	request, form := s.requests[0], s.forms[0]
	if request.Method != http.MethodPost || request.URL.Path != "/api/v4/hc/redeem" {
		t.Errorf("the request was %s %s", request.Method, request.URL.Path)
	}
	if request.URL.RawQuery != "" {
		t.Errorf("the URL holds %q", request.URL.RawQuery)
	}
	for field, want := range map[string]string{
		"sealedResult": hcSealed, "transaction": hcTransaction, "license": hcLicense,
	} {
		if got := form[field]; len(got) != 1 || got[0] != want {
			t.Errorf("the body's %s is %v, want %q", field, got, want)
		}
	}
}

// A page given no transaction is redeemed with an empty one.
func TestHCRedeemSendsAnEmptyTransaction(t *testing.T) {
	s := newHCRedeemServer(t, http.StatusOK, `{"status":"replayed","humanConfidence":"Medium"}`)
	if _, err := hcNewTestClient(t, s.endpoint()).Redeem(hcSealed, ""); err != nil {
		t.Fatal(err)
	}
	if got := s.forms[0]["transaction"]; len(got) != 1 || got[0] != "" {
		t.Errorf("the transaction sent is %v, want one empty value", got)
	}
}

// Each Redemption outcome is reported, with HumanConfidence Medium and no
// source wherever it is not Success. A 503 is Unconfirmed whatever its body
// holds, and a 200 whose body is not a JSON object, or holds no status, is
// Unreadable. So is a success whose Value or source is missing or unknown.
func TestHCRedeemReportsEachOutcome(t *testing.T) {
	for name, test := range map[string]struct {
		status  int
		body    string
		outcome RedemptionOutcome
		word    string
		level   string
		source  string
	}{
		"success, Active":   {200, `{"status":"success","humanConfidence":"Low","humanConfidenceSource":"Active"}`, RedemptionSuccess, "success", "Low", "Active"},
		"success, Passive":  {200, `{"status":"success","humanConfidence":"High","humanConfidenceSource":"Passive"}`, RedemptionSuccess, "success", "High", "Passive"},
		"expired":           {200, `{"status":"expired","humanConfidence":"Medium"}`, RedemptionExpired, "expired", "Medium", ""},
		"replayed":          {200, `{"status":"replayed","humanConfidence":"Medium"}`, RedemptionReplayed, "replayed", "Medium", ""},
		"unreadable":        {200, `{"status":"unreadable","humanConfidence":"Medium"}`, RedemptionUnreadable, "unreadable", "Medium", ""},
		"unconfirmed":       {503, `{"status":"unconfirmed","humanConfidence":"Medium"}`, RedemptionUnconfirmed, "unconfirmed", "Medium", ""},
		"503 with any body": {503, `<html>busy</html>`, RedemptionUnconfirmed, "unconfirmed", "Medium", ""},
		"503 that says success": {503, `{"status":"success","humanConfidence":"High","humanConfidenceSource":"Active"}`,
			RedemptionUnconfirmed, "unconfirmed", "Medium", ""},
		"a word the package does not know": {200, `{"status":"later","humanConfidence":"High"}`, RedemptionUnreadable, "later", "Medium", ""},
		"not a JSON object":                {200, `["success"]`, RedemptionUnreadable, "", "Medium", ""},
		"not JSON":                         {200, `success`, RedemptionUnreadable, "", "Medium", ""},
		"no status":                        {200, `{"humanConfidence":"High","humanConfidenceSource":"Active"}`, RedemptionUnreadable, "", "Medium", ""},
		"a status that is not text":        {200, `{"status":1}`, RedemptionUnreadable, "", "Medium", ""},
		"expired with High":                {200, `{"status":"expired","humanConfidence":"High"}`, RedemptionExpired, "expired", "Medium", ""},
		"success with no source":           {200, `{"status":"success","humanConfidence":"High"}`, RedemptionUnreadable, "success", "Medium", ""},
		"success with no Value":            {200, `{"status":"success","humanConfidenceSource":"Active"}`, RedemptionUnreadable, "success", "Medium", ""},
		"success with an unknown Value":    {200, `{"status":"success","humanConfidence":"Unknown","humanConfidenceSource":"Active"}`, RedemptionUnreadable, "success", "Medium", ""},
		"success with an unknown source":   {200, `{"status":"success","humanConfidence":"High","humanConfidenceSource":"Unknown"}`, RedemptionUnreadable, "success", "Medium", ""},
	} {
		t.Run(name, func(t *testing.T) {
			s := newHCRedeemServer(t, test.status, test.body)
			r, err := hcNewTestClient(t, s.endpoint()).Redeem(hcSealed, hcTransaction)
			if err != nil {
				t.Fatal(err)
			}
			want := HumanConfidenceRedeemResult{Outcome: test.outcome, Status: test.word,
				HumanConfidence: test.level, HumanConfidenceSource: test.source}
			if *r != want {
				t.Errorf("the redemption is %+v, want %+v", *r, want)
			}
			if n := s.count(); n != 1 {
				t.Errorf("%d requests were made, want 1", n)
			}
		})
	}
}

// The outcome's name is the one the specification gives it.
func TestHCRedemptionOutcomeNames(t *testing.T) {
	for outcome, name := range map[RedemptionOutcome]string{
		RedemptionSuccess: "Success", RedemptionExpired: "Expired", RedemptionReplayed: "Replayed",
		RedemptionUnreadable: "Unreadable", RedemptionUnconfirmed: "Unconfirmed",
	} {
		if got := outcome.String(); got != name {
			t.Errorf("%d is named %q, want %q", int(outcome), got, name)
		}
	}
}

// Any status code but 200 and 503 is an error with no outcome, made once and
// holding none of the inputs, even where the answer holds them.
func TestHCRedeemRaisesAnErrorForAnyOtherStatus(t *testing.T) {
	echo := `{"errors":["` + hcSealed + " " + hcLicense + " " + hcTransaction + `"]}`
	for _, status := range []int{400, 401, 403, 404, 429, 500, 502} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			s := newHCRedeemServer(t, status, echo)
			r, err := hcNewTestClient(t, s.endpoint()).Redeem(hcSealed, hcTransaction)
			if err == nil || r != nil {
				t.Fatalf("status %d gave %+v and %v, want an error and no outcome", status, r, err)
			}
			var cloudErr *requestengine.CloudRequestError
			if !errors.As(err, &cloudErr) || cloudErr.StatusCode != status {
				t.Errorf("the error %v is not a CloudRequestError with status %d", err, status)
			}
			if !strings.Contains(err.Error(), s.endpoint()+RedeemPath) || !strings.Contains(err.Error(), fmt.Sprint(status)) {
				t.Errorf("the error %q does not name the endpoint and the status", err)
			}
			hcNoSecret(t, err.Error())
			if n := s.count(); n != 1 {
				t.Errorf("%d requests were made, want 1", n)
			}
		})
	}
}

// A request that does not complete, as when the service can't be reached or
// takes too long, is an error with no outcome, holding none of the inputs.
func TestHCRedeemRaisesAnErrorWhereTheRequestDoesNotComplete(t *testing.T) {
	t.Run("the service can't be reached", func(t *testing.T) {
		s := newHCRedeemServer(t, http.StatusOK, `{"status":"success"}`)
		s.server.Close()
		r, err := hcNewTestClient(t, s.endpoint()).Redeem(hcSealed, hcTransaction)
		if err == nil || r != nil {
			t.Fatalf("gave %+v and %v, want an error and no outcome", r, err)
		}
		hcNoSecret(t, err.Error())
	})
	t.Run("the request times out", func(t *testing.T) {
		release := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}))
		t.Cleanup(server.Close)
		t.Cleanup(func() { close(release) })
		c, err := NewHumanConfidenceClientBuilder().SetLicenseKey(hcLicense).SetEndpoint(server.URL + "/").
			SetTimeout(200 * time.Millisecond).Build()
		if err != nil {
			t.Fatal(err)
		}
		r, err := c.Redeem(hcSealed, hcTransaction)
		if err == nil || r != nil {
			t.Fatalf("gave %+v and %v, want an error and no outcome", r, err)
		}
		hcNoSecret(t, err.Error())
	})
}

// A redirect is not followed. It is an error naming the endpoint and the
// status code, holding none of the inputs, and the address it points to
// receives no request.
func TestHCRedeemDoesNotFollowARedirect(t *testing.T) {
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			target := newHCRedeemServer(t, http.StatusOK,
				`{"status":"success","humanConfidence":"High","humanConfidenceSource":"Active"}`)
			var redirected atomic.Int64
			redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				redirected.Add(1)
				w.Header().Set("Location", target.endpoint()+RedeemPath)
				w.WriteHeader(status)
			}))
			t.Cleanup(redirecting.Close)
			endpoint := redirecting.URL + "/api/v4/"
			// An HTTP client of the caller's own, which follows redirects,
			// is given, and the class library still follows none.
			c, err := NewHumanConfidenceClientBuilder().SetLicenseKey(hcLicense).
				SetEndpoint(endpoint).SetHTTPClient(&http.Client{}).Build()
			if err != nil {
				t.Fatal(err)
			}
			r, err := c.Redeem(hcSealed, hcTransaction)
			if err == nil || r != nil {
				t.Fatalf("a %d gave %+v and %v, want an error and no outcome", status, r, err)
			}
			if !strings.Contains(err.Error(), endpoint+RedeemPath) ||
				!strings.Contains(err.Error(), fmt.Sprint(status)) {
				t.Errorf("the error %q does not name the endpoint and the status", err)
			}
			hcNoSecret(t, err.Error())
			if n := target.count(); n != 0 {
				t.Errorf("the redirect's target received %d requests, want 0", n)
			}
			if n := redirected.Load(); n != 1 {
				t.Errorf("%d requests were made, want 1", n)
			}
		})
	}
}

// With no endpoint given, the class library uses _51DEGREES_CLOUD_ENDPOINT,
// and with that not set, the default endpoint.
func TestHCEndpoint(t *testing.T) {
	t.Setenv(requestengine.EnvCloudEndpoint, "")
	c, err := NewHumanConfidenceClientBuilder().SetLicenseKey(hcLicense).Build()
	if err != nil {
		t.Fatal(err)
	}
	if want := requestengine.DefaultEndpoint + RedeemPath; c.endpoint != want {
		t.Errorf("the endpoint is %q, want %q", c.endpoint, want)
	}

	s := newHCRedeemServer(t, http.StatusOK, `{"status":"expired","humanConfidence":"Medium"}`)
	t.Setenv(requestengine.EnvCloudEndpoint, s.endpoint())
	c, err = NewHumanConfidenceClientBuilder().SetLicenseKey(hcLicense).Build()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Redeem(hcSealed, hcTransaction); err != nil {
		t.Fatal(err)
	}
	if n := s.count(); n != 1 {
		t.Errorf("the endpoint in the environment received %d requests, want 1", n)
	}
}

// A client with no License Key is refused, and printing a client never shows
// its License Key.
func TestHCLicenseKey(t *testing.T) {
	if _, err := NewHumanConfidenceClientBuilder().SetLicenseKey("  ").Build(); err == nil {
		t.Error("a client with no License Key was built")
	}
	c := hcNewTestClient(t, "https://cloud.example.com/api/v4/")
	for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
		hcNoSecret(t, fmt.Sprintf(format, c))
	}
}
