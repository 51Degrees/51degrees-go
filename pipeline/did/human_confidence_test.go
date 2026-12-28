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

// Tests of the Human Confidence class library against a stand-in for the
// remote server, as the Required tests of
// https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/human-confidence.md#required-tests
// set them out for the class library.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	// Each holds characters that URL and JSON encoding change, so a
	// secret is looked for in each of its encoded forms.
	hcTestLicense     = "hc-test/license+key="
	hcTestSealed      = "hc-test sealed+result/\"quoted\"=="
	hcTestTransaction = "hc-test&transaction=+1"
)

// hcTestRequest is one request the stand-in received.
type hcTestRequest struct {
	method      string
	path        string
	rawQuery    string
	contentType string
	userAgent   string
	form        url.Values
}

// hcTestCloud is a stand-in for the remote server that answers every
// request with the status and body set, and records each request.
type hcTestCloud struct {
	t        *testing.T
	server   *httptest.Server
	mu       sync.Mutex
	status   int
	body     string
	location string
	requests []hcTestRequest
}

func newHCTestCloud(t *testing.T, status int, body string) *hcTestCloud {
	t.Helper()
	c := &hcTestCloud{t: t, status: status, body: body}
	c.server = httptest.NewServer(http.HandlerFunc(c.serve))
	t.Cleanup(c.server.Close)
	return c
}

func (c *hcTestCloud) serve(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	form, _ := url.ParseQuery(string(b))
	c.mu.Lock()
	c.requests = append(c.requests, hcTestRequest{
		method:      r.Method,
		path:        r.URL.Path,
		rawQuery:    r.URL.RawQuery,
		contentType: r.Header.Get("Content-Type"),
		userAgent:   r.Header.Get("User-Agent"),
		form:        form,
	})
	status, body, location := c.status, c.body, c.location
	c.mu.Unlock()
	if location != "" {
		w.Header().Set("Location", location)
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func (c *hcTestCloud) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.requests)
}

// endpoint is the stand-in's API base.
func (c *hcTestCloud) endpoint() string { return c.server.URL + "/api/v4/" }

func hcTestClient(t *testing.T, endpoint string) *HumanConfidenceClient {
	t.Helper()
	h, err := NewHumanConfidenceClientBuilder().
		SetLicenseKey(hcTestLicense).
		SetEndpoint(endpoint).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// hcTestRedeem redeems against a stand-in answering with the status and
// body, and fails the test on an error.
func hcTestRedeem(t *testing.T, status int, body string) *HumanConfidenceRedeemResult {
	t.Helper()
	cloud := newHCTestCloud(t, status, body)
	r, err := hcTestClient(t, cloud.endpoint()).Redeem(
		context.Background(), hcTestSealed, hcTestTransaction)
	if err != nil {
		t.Fatalf("%d %s: %v", status, body, err)
	}
	if cloud.count() != 1 {
		t.Fatalf("%d %s: %d requests, want 1", status, body, cloud.count())
	}
	return r
}

// hcTestNoSecret fails the test where the text holds the License Key, the
// sealed result or the transaction, plain or URL encoded.
func hcTestNoSecret(t *testing.T, where, text string) {
	t.Helper()
	for _, secret := range []string{hcTestLicense, hcTestSealed, hcTestTransaction} {
		quoted, _ := json.Marshal(secret)
		for _, form := range []string{secret, url.QueryEscape(secret),
			url.PathEscape(secret), strings.Trim(string(quoted), `"`)} {
			if strings.Contains(text, form) {
				t.Errorf("%s holds %q: %s", where, secret, text)
			}
		}
	}
}

// hcTestNotRedeemed fails the test unless the result gives Medium and no
// source.
func hcTestNotRedeemed(t *testing.T, where string, r *HumanConfidenceRedeemResult) {
	t.Helper()
	if got := r.HumanConfidence(); got != HumanConfidenceMedium {
		t.Errorf("%s: HumanConfidence is %v, want Medium", where, got)
	}
	if source, ok := r.HumanConfidenceSource(); ok {
		t.Errorf("%s: HumanConfidenceSource is %v, want none", where, source)
	}
}

// One POST to hc/redeem carries the three inputs in the form body, and
// nothing in the address.
func TestHumanConfidenceRedeemSendsOnePostWithEveryInputInTheBody(t *testing.T) {
	cloud := newHCTestCloud(t, http.StatusOK,
		`{"humanConfidence":"High","humanConfidenceSource":"Active","status":"success"}`)
	if _, err := hcTestClient(t, cloud.endpoint()).Redeem(
		context.Background(), hcTestSealed, hcTestTransaction); err != nil {
		t.Fatal(err)
	}
	if cloud.count() != 1 {
		t.Fatalf("%d requests, want 1", cloud.count())
	}
	cloud.mu.Lock()
	r := cloud.requests[0]
	cloud.mu.Unlock()
	if r.method != http.MethodPost || r.path != "/api/v4/hc/redeem" {
		t.Errorf("the request is %s %s, want POST /api/v4/hc/redeem", r.method, r.path)
	}
	if r.rawQuery != "" {
		t.Errorf("the address has a query, %q", r.rawQuery)
	}
	if r.contentType != "application/x-www-form-urlencoded" {
		t.Errorf("the content type is %q", r.contentType)
	}
	if r.userAgent != UserAgent {
		t.Errorf("the User-Agent is %q, want %q", r.userAgent, UserAgent)
	}
	want := url.Values{
		"sealedResult": {hcTestSealed},
		"transaction":  {hcTestTransaction},
		"license":      {hcTestLicense},
	}
	if r.form.Encode() != want.Encode() {
		t.Errorf("the body is %q, want %q", r.form.Encode(), want.Encode())
	}
}

// A transaction that is empty is sent as an empty transaction.
func TestHumanConfidenceRedeemSendsAnEmptyTransaction(t *testing.T) {
	cloud := newHCTestCloud(t, http.StatusOK, `{"humanConfidence":"Medium","status":"expired"}`)
	if _, err := hcTestClient(t, cloud.endpoint()).Redeem(
		context.Background(), hcTestSealed, ""); err != nil {
		t.Fatal(err)
	}
	cloud.mu.Lock()
	values, ok := cloud.requests[0].form["transaction"]
	cloud.mu.Unlock()
	if !ok || len(values) != 1 || values[0] != "" {
		t.Errorf("the transaction sent is %q, want one empty value", values)
	}
}

// A sealed result that redeemed gives the Value and its source.
func TestHumanConfidenceRedeemSuccessGivesTheValueAndTheSource(t *testing.T) {
	for word, value := range map[string]HumanConfidenceValue{
		"High": HumanConfidenceHigh, "Medium": HumanConfidenceMedium, "Low": HumanConfidenceLow,
	} {
		for _, source := range []HumanConfidenceSource{
			HumanConfidenceSourcePassive, HumanConfidenceSourceActive,
		} {
			body := `{"humanConfidence":"` + word + `","humanConfidenceSource":"` +
				source.String() + `","status":"success",` +
				`"verifiedAt":"2026-12-10T14:03:53Z","secondsSinceVerified":2}`
			r := hcTestRedeem(t, http.StatusOK, body)
			if r.Redemption() != RedemptionSuccess || r.RedemptionWord() != "success" {
				t.Errorf("%s: the outcome is %v %q", body, r.Redemption(), r.RedemptionWord())
			}
			if r.HumanConfidence() != value {
				t.Errorf("%s: HumanConfidence is %v, want %v", body, r.HumanConfidence(), value)
			}
			if got, ok := r.HumanConfidenceSource(); !ok || got != source {
				t.Errorf("%s: HumanConfidenceSource is %v %v, want %v", body, got, ok, source)
			}
			at, ok := r.VerifiedAt()
			if !ok || !at.Equal(time.Date(2026, 12, 10, 14, 3, 53, 0, time.UTC)) {
				t.Errorf("%s: VerifiedAt is %v %v", body, at, ok)
			}
			if seconds, ok := r.SecondsSinceVerified(); !ok || seconds != 2 {
				t.Errorf("%s: SecondsSinceVerified is %d %v", body, seconds, ok)
			}
			if r.StatusCode() != http.StatusOK || r.Body() != body {
				t.Errorf("%s: the status and body are %d %q", body, r.StatusCode(), r.Body())
			}
		}
	}
}

// Every outcome other than success gives Medium and no source, and a word
// this package does not know reads as Unreadable.
func TestHumanConfidenceRedeemEachOtherOutcomeGivesMediumAndNoSource(t *testing.T) {
	for _, c := range []struct {
		word    string
		outcome RedemptionOutcome
	}{
		{"expired", RedemptionExpired},
		{"replayed", RedemptionReplayed},
		{"unreadable", RedemptionUnreadable},
		{"unconfirmed", RedemptionUnconfirmed},
		{"something-new", RedemptionUnreadable},
		{"EXPIRED", RedemptionExpired},
	} {
		// A source in a body that did not redeem is never read.
		body := `{"humanConfidence":"High","humanConfidenceSource":"Active","status":"` +
			c.word + `","verifiedAt":"2026-12-10T14:04:03Z","secondsSinceVerified":12}`
		r := hcTestRedeem(t, http.StatusOK, body)
		if r.Redemption() != c.outcome || r.RedemptionWord() != c.word {
			t.Errorf("%s: the outcome is %v %q, want %v", c.word,
				r.Redemption(), r.RedemptionWord(), c.outcome)
		}
		hcTestNotRedeemed(t, c.word, r)
		if seconds, ok := r.SecondsSinceVerified(); !ok || seconds != 12 {
			t.Errorf("%s: SecondsSinceVerified is %d %v", c.word, seconds, ok)
		}
	}
}

// A 503 is Unconfirmed whatever its body holds, and nothing else is read
// from it.
func TestHumanConfidenceRedeem503IsUnconfirmedWhateverItsBody(t *testing.T) {
	for _, body := range []string{
		"",
		"not json",
		`{"humanConfidence":"High","humanConfidenceSource":"Active","status":"success",` +
			`"secondsSinceVerified":1}`,
	} {
		r := hcTestRedeem(t, http.StatusServiceUnavailable, body)
		if r.Redemption() != RedemptionUnconfirmed || r.RedemptionWord() != "unconfirmed" {
			t.Errorf("%q: the outcome is %v %q", body, r.Redemption(), r.RedemptionWord())
		}
		if r.StatusCode() != http.StatusServiceUnavailable {
			t.Errorf("%q: the status is %d", body, r.StatusCode())
		}
		if _, ok := r.SecondsSinceVerified(); ok {
			t.Errorf("%q: SecondsSinceVerified was read from a 503", body)
		}
		hcTestNotRedeemed(t, body, r)
	}
}

// A 200 whose body is not a JSON object, or holds no status word, is
// Unreadable.
func TestHumanConfidenceRedeemBodyWithNoStatusIsUnreadable(t *testing.T) {
	for _, body := range []string{
		"",
		"not json",
		"[1,2]",
		`"success"`,
		"null",
		`{"humanConfidence":"High","humanConfidenceSource":"Active"}`,
		`{"status":3,"humanConfidence":"High","humanConfidenceSource":"Active"}`,
	} {
		r := hcTestRedeem(t, http.StatusOK, body)
		if r.Redemption() != RedemptionUnreadable || r.RedemptionWord() != "" {
			t.Errorf("%q: the outcome is %v %q, want Unreadable with no word",
				body, r.Redemption(), r.RedemptionWord())
		}
		hcTestNotRedeemed(t, body, r)
	}
}

// A success whose Value or source this package does not know is
// Unreadable, so it never reads as a pass.
func TestHumanConfidenceRedeemSuccessItCannotReadIsUnreadable(t *testing.T) {
	for _, body := range []string{
		`{"status":"success","humanConfidenceSource":"Active"}`,
		`{"status":"success","humanConfidence":"high","humanConfidenceSource":"Active"}`,
		`{"status":"success","humanConfidence":"Absent","humanConfidenceSource":"Active"}`,
		`{"status":"success","humanConfidence":"Unknown","humanConfidenceSource":"Active"}`,
		`{"status":"success","humanConfidence":3,"humanConfidenceSource":"Active"}`,
		`{"status":"success","humanConfidence":"High"}`,
		`{"status":"success","humanConfidence":"High","humanConfidenceSource":"active"}`,
		`{"status":"success","humanConfidence":"High","humanConfidenceSource":null}`,
	} {
		r := hcTestRedeem(t, http.StatusOK, body)
		if r.Redemption() != RedemptionUnreadable || r.RedemptionWord() != "success" {
			t.Errorf("%s: the outcome is %v %q, want Unreadable",
				body, r.Redemption(), r.RedemptionWord())
		}
		hcTestNotRedeemed(t, body, r)
	}
}

// Any other status is an error of its kind, with a nil result that gives
// Medium and no source, and neither the error's message nor its body holds
// the License Key, the sealed result or the transaction.
func TestHumanConfidenceRedeemOtherStatusIsAnErrorHoldingNoSecret(t *testing.T) {
	// The remote server can repeat what it was sent, as it repeats a
	// License Key it does not know in its 401.
	echo := hcTestLicense + " " + url.QueryEscape(hcTestSealed) + " " + hcTestTransaction
	// A JSON body holds each secret escaped, as the remote server writes it.
	errorsBody := func(message string) string {
		b, _ := json.Marshal(map[string][]string{"errors": {message}})
		return string(b)
	}
	for _, c := range []struct {
		status int
		body   string
		kind   error
	}{
		{http.StatusBadRequest, errorsBody("sealedResult " + echo + " is not valid"), ErrInvalidArgument},
		{http.StatusNotFound, `not found ` + echo, ErrNotSupported},
		{http.StatusUnauthorized, errorsBody("Invalid license key(s) supplied: '" + echo + "'"), ErrResponse},
		{http.StatusForbidden, echo, ErrResponse},
		{http.StatusInternalServerError, echo, ErrResponse},
		{http.StatusAccepted, echo, ErrResponse},
	} {
		cloud := newHCTestCloud(t, c.status, c.body)
		r, err := hcTestClient(t, cloud.endpoint()).Redeem(
			context.Background(), hcTestSealed, hcTestTransaction)
		if err == nil || !errors.Is(err, c.kind) {
			t.Errorf("%d: the error is %v, want %v", c.status, err, c.kind)
			continue
		}
		if r != nil {
			t.Errorf("%d: a result came with the error", c.status)
		}
		hcTestNotRedeemed(t, err.Error(), r)
		var ce *ClientError
		if !errors.As(err, &ce) || ce.StatusCode != c.status {
			t.Errorf("%d: the error is not a ClientError with the status", c.status)
			continue
		}
		hcTestNoSecret(t, "the message", ce.Message)
		hcTestNoSecret(t, "the body", ce.Body)
		if cloud.count() != 1 {
			t.Errorf("%d: %d requests, want 1", c.status, cloud.count())
		}
	}
}

// A redirect is a failure, the client does not follow it, and the error
// holds no secret.
func TestHumanConfidenceRedeemRedirectIsAFailure(t *testing.T) {
	target := newHCTestCloud(t, http.StatusOK,
		`{"humanConfidence":"High","humanConfidenceSource":"Active","status":"success"}`)
	for _, status := range []int{
		http.StatusMovedPermanently, http.StatusFound,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect,
	} {
		cloud := newHCTestCloud(t, status, "")
		cloud.location = target.endpoint() + "hc/redeem?license=" + hcTestLicense
		r, err := hcTestClient(t, cloud.endpoint()).Redeem(
			context.Background(), hcTestSealed, hcTestTransaction)
		if !errors.Is(err, ErrRedirect) {
			t.Errorf("%d: the error is %v, want ErrRedirect", status, err)
		}
		if err != nil {
			hcTestNoSecret(t, "the message", err.Error())
		}
		hcTestNotRedeemed(t, "a redirect", r)
	}
	if target.count() != 0 {
		t.Errorf("the redirect was followed %d times", target.count())
	}
}

// A request that does not complete is an error with a nil result, which
// gives Medium and no source, and the error holds no secret.
func TestHumanConfidenceRedeemCloudThatCannotBeReachedGivesMedium(t *testing.T) {
	cloud := newHCTestCloud(t, http.StatusOK, "")
	endpoint := cloud.endpoint()
	cloud.server.Close()
	r, err := hcTestClient(t, endpoint).Redeem(
		context.Background(), hcTestSealed, hcTestTransaction)
	if err == nil {
		t.Fatal("no error for a remote server that cannot be reached")
	}
	if r != nil {
		t.Error("a result came with the error")
	}
	hcTestNoSecret(t, "the message", err.Error())
	hcTestNotRedeemed(t, "no remote server", r)
}

// A remote server slower than the timeout is an error, and gives Medium.
func TestHumanConfidenceRedeemTimeoutGivesMedium(t *testing.T) {
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer slow.Close()
	defer close(release)
	h, err := NewHumanConfidenceClientBuilder().
		SetLicenseKey(hcTestLicense).
		SetEndpoint(slow.URL + "/api/v4/").
		SetTimeout(100 * time.Millisecond).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	r, err := h.Redeem(context.Background(), hcTestSealed, hcTestTransaction)
	if err == nil {
		t.Fatal("no error for a remote server slower than the timeout")
	}
	hcTestNoSecret(t, "the message", err.Error())
	hcTestNotRedeemed(t, "a timeout", r)
}

// A License Key that is blank is refused when the client is built.
func TestHumanConfidenceClientNeedsALicenseKey(t *testing.T) {
	for _, key := range []string{"", "  "} {
		_, err := NewHumanConfidenceClientBuilder().SetLicenseKey(key).Build()
		if !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%q: the error is %v, want ErrInvalidArgument", key, err)
		}
	}
}

// A sealed result that is blank is refused before any request.
func TestHumanConfidenceRedeemRefusesABlankSealedResult(t *testing.T) {
	cloud := newHCTestCloud(t, http.StatusOK, `{"status":"success"}`)
	h := hcTestClient(t, cloud.endpoint())
	for _, sealed := range []string{"", " \t"} {
		r, err := h.Redeem(context.Background(), sealed, hcTestTransaction)
		if !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%q: the error is %v, want ErrInvalidArgument", sealed, err)
		}
		hcTestNotRedeemed(t, "a blank sealed result", r)
	}
	if cloud.count() != 0 {
		t.Errorf("%d requests for a blank sealed result", cloud.count())
	}
}

// The endpoint comes from SetEndpoint, then the environment variable, then
// the default, and ends in one slash.
func TestHumanConfidenceClientEndpoint(t *testing.T) {
	build := func() *HumanConfidenceClient {
		h, err := NewHumanConfidenceClientBuilder().SetLicenseKey(hcTestLicense).Build()
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	t.Setenv(EndpointEnvironmentVariable, "")
	if got := build().Endpoint(); got != DefaultEndpoint {
		t.Errorf("the endpoint is %q, want %q", got, DefaultEndpoint)
	}
	t.Setenv(EndpointEnvironmentVariable, "https://cloud.example.com/api/v4")
	if got := build().Endpoint(); got != "https://cloud.example.com/api/v4/" {
		t.Errorf("the endpoint is %q from the environment", got)
	}
	if got := hcTestClient(t, "https://other.example.com/api/v4//").Endpoint(); got !=
		"https://other.example.com/api/v4/" {
		t.Errorf("the endpoint is %q from SetEndpoint", got)
	}
}

// One client serves many calls at once, each with its own sealed result.
func TestHumanConfidenceClientIsSafeForConcurrentUse(t *testing.T) {
	cloud := newHCTestCloud(t, http.StatusOK,
		`{"humanConfidence":"Low","humanConfidenceSource":"Passive","status":"success"}`)
	h := hcTestClient(t, cloud.endpoint())
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		sealed := fmt.Sprintf("%s-%d", hcTestSealed, i)
		go func() {
			defer wg.Done()
			r, err := h.Redeem(context.Background(), sealed, hcTestTransaction)
			if err != nil || r.HumanConfidence() != HumanConfidenceLow {
				t.Errorf("a concurrent call gave %v %v", r.HumanConfidence(), err)
			}
		}()
	}
	wg.Wait()
	if cloud.count() != 20 {
		t.Errorf("%d requests, want 20", cloud.count())
	}
}

// The source reads as the word the remote server uses.
func TestHumanConfidenceSourceString(t *testing.T) {
	for source, want := range map[HumanConfidenceSource]string{
		HumanConfidenceSourcePassive: "Passive",
		HumanConfidenceSourceActive:  "Active",
		HumanConfidenceSource(0):     "HumanConfidenceSource(0)",
	} {
		if got := source.String(); got != want {
			t.Errorf("%d is %q, want %q", int(source), got, want)
		}
	}
}

// The reason there is no Value leaves out what the call sent, and everything
// outside it is as it came.
func TestHumanConfidenceRedeem_ANullReasonLeavesOutWhatWasSent(t *testing.T) {
	answer := map[string]any{"redemption": hcTestTransaction, "humanConfidence": nil,
		"humanConfidenceNullReason": "Not #" + hcTestSealed + "# or #" + hcTestTransaction + "#."}
	body, err := json.Marshal(answer)
	if err != nil {
		t.Fatal(err)
	}
	answer["humanConfidenceNullReason"] = "Not #" + hiddenText + "# or #" + hiddenText + "#."
	want, _ := json.Marshal(answer)
	for _, status := range []int{200, 503} {
		if r := hcTestRedeem(t, status, string(body)); r.Body() != string(want) {
			t.Errorf("the body of a %d is %s, want %s", status, r.Body(), want)
		}
	}
}
