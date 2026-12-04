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

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// ---------------------------------------------------------------------
// Construction and endpoint
// ---------------------------------------------------------------------

// Python test_resource_key_is_required, .NET Constructor_EmptyResourceKey_Throws.
func TestBuild_RequiresAResourceKey(t *testing.T) {
	for _, key := range []string{"", " ", "\t\n"} {
		c, err := NewClientBuilder().SetResourceKey(key).Build()
		if c != nil {
			t.Errorf("%q: a client was built", key)
		}
		if !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%q: got %v, want ErrInvalidArgument", key, err)
		}
	}
}

// Python test_endpoint_defaults_to_the_public_cloud, .NET Endpoint_ReadFromEnvironmentWhenAbsent.
func TestBuild_EndpointDefaultsToThePublicCloud(t *testing.T) {
	t.Setenv(EndpointEnvironmentVariable, "")
	_ = os.Unsetenv(EndpointEnvironmentVariable)
	c, err := NewClientBuilder().SetResourceKey(clientResource).Build()
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Endpoint(); got != "https://cloud.51degrees.com/api/v4/" {
		t.Errorf("Endpoint() = %q", got)
	}
	if DefaultEndpoint != "https://cloud.51degrees.com/api/v4/" {
		t.Errorf("DefaultEndpoint = %q", DefaultEndpoint)
	}
}

// Python test_endpoint_read_from_the_environment, .NET Endpoint_ReadFromEnvironmentWhenAbsent.
func TestBuild_EndpointReadFromTheEnvironment(t *testing.T) {
	t.Setenv("_51DEGREES_CLOUD_ENDPOINT", "https://private.example/api/v4")
	c, err := NewClientBuilder().SetResourceKey(clientResource).Build()
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Endpoint(); got != "https://private.example/api/v4/" {
		t.Errorf("Endpoint() = %q", got)
	}
}

// Python test_constant_holds_the_name.
func TestBuild_ConstantHoldsTheVariableName(t *testing.T) {
	if EndpointEnvironmentVariable != "_51DEGREES_CLOUD_ENDPOINT" {
		t.Errorf("EndpointEnvironmentVariable = %q", EndpointEnvironmentVariable)
	}
}

// Python test_endpoint_argument_wins_and_is_normalised, .NET Endpoint_TrailingSlashIsNormalised.
func TestBuild_EndpointSetWinsAndIsNormalized(t *testing.T) {
	t.Setenv(EndpointEnvironmentVariable, "https://private.example/api/v4")
	for _, given := range []string{
		"https://cloud.example/api/v4",
		"https://cloud.example/api/v4/",
		"https://cloud.example/api/v4//",
		"https://cloud.example/api/v4///",
	} {
		c, err := NewClientBuilder().SetResourceKey(clientResource).
			SetEndpoint(given).Build()
		if err != nil {
			t.Fatal(err)
		}
		if got := c.Endpoint(); got != "https://cloud.example/api/v4/" {
			t.Errorf("%q: Endpoint() = %q", given, got)
		}
	}
}

// spec: A sealed creator context result, the endpoint read from _51DEGREES_CLOUD_ENDPOINT where none is given.
func TestRedeem_UsesTheEndpointFromTheEnvironment(t *testing.T) {
	cloud := newClientCloud(t)
	cloud.reply("id/redeem", http.StatusOK, `{"status":"replayed","context":"replayed"}`)
	t.Setenv(EndpointEnvironmentVariable, cloud.endpoint())
	c, err := NewClientBuilder().SetResourceKey(clientResource).Build()
	if err != nil {
		t.Fatal(err)
	}
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	r, err := c.Redeem(context.Background(), id, "sealed", "")
	if err != nil {
		t.Fatal(err)
	}
	if r.Redemption() != RedemptionReplayed {
		t.Errorf("Redemption() = %v", r.Redemption())
	}
	if got := cloud.last().Path; got != "/api/v4/id/redeem" {
		t.Errorf("path = %q", got)
	}
}

// .NET HasLicenceKey_ReflectsConstructor.
func TestBuild_HasLicenseKeyReflectsTheBuilder(t *testing.T) {
	for _, tc := range []struct {
		key  *string
		want bool
	}{
		{key: ptrTo("x"), want: true},
		{key: nil, want: false},
		{key: ptrTo(""), want: false},
	} {
		b := NewClientBuilder().SetResourceKey(clientResource)
		if tc.key != nil {
			b.SetLicenseKey(*tc.key)
		}
		c, err := b.Build()
		if err != nil {
			t.Fatal(err)
		}
		if c.HasLicenseKey() != tc.want {
			t.Errorf("HasLicenseKey() = %v, want %v", c.HasLicenseKey(), tc.want)
		}
		if c.ResourceKey() != clientResource {
			t.Errorf("ResourceKey() = %q", c.ResourceKey())
		}
	}
}

func ptrTo(s string) *string { return &s }

// spec: Calls to the remote server, every call refuses a nil 51Did before any request.
func TestClient_RefusesANilFodIDBeforeAnyRequest(t *testing.T) {
	cloud := newClientCloud(t)
	c := clientBuild(t, cloud, clientLicense, nil)
	ctx := context.Background()
	calls := map[string]func() error{
		"Verify": func() error {
			_, err := c.Verify(ctx, nil)
			return err
		},
		"VerifyDetailed": func() error {
			v, err := c.VerifyDetailed(ctx, nil)
			if v != nil {
				t.Error("VerifyDetailed gave a result")
			}
			return err
		},
		"Redeem": func() error {
			r, err := c.Redeem(ctx, nil, "sealed", "t")
			if r != nil {
				t.Error("Redeem gave a result")
			}
			return err
		},
		"PublicKeyFor": func() error {
			_, ok, err := c.PublicKeyFor(ctx, nil)
			if ok {
				t.Error("PublicKeyFor found a key")
			}
			return err
		},
		"VerifySignature": func() error {
			ok, err := c.VerifySignature(ctx, nil)
			if ok {
				t.Error("VerifySignature verified")
			}
			return err
		},
		"VerifySignatureDetailed": func() error {
			check, err := c.VerifySignatureDetailed(ctx, nil)
			if check == SignatureCheckVerified {
				t.Error("VerifySignatureDetailed verified")
			}
			return err
		},
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%s: got %v, want ErrInvalidArgument", name, err)
		}
	}
	if n := len(cloud.all()); n != 0 {
		t.Errorf("%d requests were made", n)
	}
}

// ---------------------------------------------------------------------
// Verify through the remote server
// ---------------------------------------------------------------------

// Python CloudVerifyTests.test_200_valid, .NET Verify_200Valid_True.
func TestVerify_ReadsA200ValidAsTrueAndSendsAGet(t *testing.T) {
	cloud := newClientCloud(t)
	cloud.reply("id/verify", http.StatusOK, `{"valid":true}`)
	c := clientBuild(t, cloud, clientLicense, nil)
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	ok, err := c.Verify(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("Verify = %v, %v", ok, err)
	}
	r := cloud.last()
	if r.Method != http.MethodGet {
		t.Errorf("method = %s", r.Method)
	}
	if r.Path != "/api/v4/id/verify/"+clientResource {
		t.Errorf("path = %q", r.Path)
	}
	q := r.query()
	// Under both names, so a remote server that reads either answers.
	want := url.Values{"51did": {id.AsBase64URL()}, "owid": {id.AsBase64URL()}}
	if fmt.Sprint(q) != fmt.Sprint(want) {
		t.Errorf("query = %v, want %v", q, want)
	}
	if r.Header.Get("User-Agent") != UserAgent {
		t.Errorf("User-Agent = %q", r.Header.Get("User-Agent"))
	}
	// Verify sends no License Key anywhere.
	if strings.Contains(r.RequestURI, clientLicense) ||
		strings.Contains(r.Body, clientLicense) ||
		strings.Contains(fmt.Sprint(r.Header), clientLicense) {
		t.Error("Verify sent the License Key")
	}
}

// Python test_400_invalid, .NET Verify_400Invalid_False.
func TestVerify_ReadsA400ValidFalseAsFalse(t *testing.T) {
	cloud := newClientCloud(t)
	cloud.reply("id/verify", http.StatusBadRequest, `{"valid":false}`)
	c := clientBuild(t, cloud, clientLicense, nil)
	ok, err := c.Verify(context.Background(), didTestID(t, didTestNewSigner(t), didTestFirstStart))
	if err != nil || ok {
		t.Fatalf("Verify = %v, %v", ok, err)
	}
}

// Python test_only_a_200_can_be_valid.
func TestVerify_OnlyA200CanBeValid(t *testing.T) {
	cloud := newClientCloud(t)
	body := `{"valid":true,"humanConfidence":"High"}`
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	ctx := context.Background()
	for _, license := range []string{"", clientLicense} {
		c := clientBuild(t, cloud, license, nil)
		// A 400 is invalid whatever its body says.
		cloud.reply("id/verify", http.StatusBadRequest, body)
		if ok, err := c.Verify(ctx, id); err != nil || ok {
			t.Errorf("400: Verify = %v, %v", ok, err)
		}
		v, err := c.VerifyDetailed(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if v.Valid() || v.HumanConfidence() != (HumanConfidence{}) {
			t.Errorf("400: VerifyDetailed = %+v", *v)
		}
		// Any other status is an error whatever its body says.
		for _, status := range []int{201, 403, 404, 500, 503} {
			cloud.reply("id/verify", status, body)
			_, err := c.Verify(ctx, id)
			checkVerifyStatusError(t, err, status)
			_, err = c.VerifyDetailed(ctx, id)
			checkVerifyStatusError(t, err, status)
		}
	}
}

func checkVerifyStatusError(t *testing.T, err error, status int) {
	t.Helper()
	ce := clientErrorOf(t, err)
	if ce.StatusCode != status {
		t.Errorf("StatusCode = %d, want %d", ce.StatusCode, status)
	}
	if !errors.Is(err, ErrResponse) || errors.Is(err, ErrInvalidArgument) {
		t.Errorf("%d: wrong kind: %v", status, err)
	}
	if !strings.Contains(ce.Message, fmt.Sprint(status)) {
		t.Errorf("%d: message %q does not name the status", status, ce.Message)
	}
}

// Python test_400_errors_from_the_cloud_raises_the_argument_error, .NET Verify_400Errors_ThrowsArgumentException.
func TestVerify_A400WithErrorsIsAnInvalidArgument(t *testing.T) {
	cloud := newClientCloud(t)
	cloud.reply("id/verify", http.StatusBadRequest,
		`{"errors":["Value for 51did is not a 51Did this service issued."]}`)
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	for _, license := range []string{"", clientLicense} {
		c := clientBuild(t, cloud, license, nil)
		_, err := c.Verify(context.Background(), id)
		ce := clientErrorOf(t, err)
		if !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("Verify: got %v, want ErrInvalidArgument", err)
		}
		if !strings.Contains(ce.Message, "not a 51Did this service issued") {
			t.Errorf("message = %q", ce.Message)
		}
		if ce.StatusCode != 400 {
			t.Errorf("StatusCode = %d", ce.StatusCode)
		}
		// Python test_verify_detailed_raises_what_verify_raises.
		if _, err := c.VerifyDetailed(context.Background(), id); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("VerifyDetailed: got %v, want ErrInvalidArgument", err)
		}
	}
}

// Python test_other_status_raises_the_client_error, .NET Verify_OtherStatus_ThrowsHttpRequestException.
func TestVerify_OtherStatusIsAnErrorHoldingTheBody(t *testing.T) {
	cloud := newClientCloud(t)
	cloud.reply("id/verify", http.StatusInternalServerError, "boom")
	c := clientBuild(t, cloud, clientLicense, nil)
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	_, err := c.Verify(context.Background(), id)
	ce := clientErrorOf(t, err)
	if ce.StatusCode != 500 || ce.Body != "boom" || !errors.Is(err, ErrResponse) {
		t.Errorf("got %+v", *ce)
	}
	_, err = c.VerifyDetailed(context.Background(), id)
	if !errors.Is(err, ErrResponse) {
		t.Errorf("VerifyDetailed: got %v", err)
	}
}

// Python test_transport_failure_propagates_as_the_io_error.
func TestVerify_ATransportFailureIsAnError(t *testing.T) {
	cloud := newClientCloud(t)
	cloud.answer("id/verify", clientHangUp())
	c := clientBuild(t, cloud, clientLicense, nil)
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	if ok, err := c.Verify(context.Background(), id); err == nil || ok {
		t.Errorf("Verify = %v, %v", ok, err)
	}
	if v, err := c.VerifyDetailed(context.Background(), id); err == nil || v != nil {
		t.Errorf("VerifyDetailed = %v, %v", v, err)
	}
}

// Python test_verify_detailed_sends_the_licence_key_in_a_header.
func TestVerifyDetailed_SendsTheLicenseKeyInAHeaderOnly(t *testing.T) {
	cloud := newClientCloud(t)
	cloud.reply("id/verify", http.StatusOK, `{"valid":true,"humanConfidence":"Medium"}`)
	c := clientBuild(t, cloud, clientLicense, nil)
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	v, err := c.VerifyDetailed(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if value, ok := v.HumanConfidence().Value(); !v.Valid() || !ok || value != HumanConfidenceMedium {
		t.Errorf("got valid %v, value %v %v", v.Valid(), value, ok)
	}
	r := cloud.last()
	if r.Method != http.MethodGet || r.Path != "/api/v4/id/verify/"+clientResource {
		t.Errorf("request = %s %s", r.Method, r.RequestURI)
	}
	q, _ := url.ParseQuery(r.RawQuery)
	if q.Get("51did") != id.AsBase64URL() || q.Get("owid") != id.AsBase64URL() {
		t.Errorf("query = %v", q)
	}
	if r.Header.Get("X-51D-License-Key") != clientLicense {
		t.Errorf("X-51D-License-Key = %q", r.Header.Get("X-51D-License-Key"))
	}
	if strings.Contains(r.RequestURI, clientLicense) || strings.Contains(r.Body, clientLicense) {
		t.Error("the License Key is in the URL or the body")
	}
}

// Verify sends no License Key, even where the Client holds one.
func TestVerify_SendsNoLicenseKeyHeader(t *testing.T) {
	cloud := newClientCloud(t)
	cloud.reply("id/verify", http.StatusOK, `{"valid":true}`)
	c := clientBuild(t, cloud, clientLicense, nil)
	if _, err := c.Verify(context.Background(),
		didTestID(t, didTestNewSigner(t), didTestFirstStart)); err != nil {
		t.Fatal(err)
	}
	if h := cloud.last().Header.Get("X-51D-License-Key"); h != "" {
		t.Errorf("X-51D-License-Key = %q", h)
	}
}

// Python test_verify_detailed_without_a_licence_key_sends_none.
func TestVerifyDetailed_WithoutALicenseKeySendsNone(t *testing.T) {
	cloud := newClientCloud(t)
	cloud.reply("id/verify", http.StatusOK, mustJSON(map[string]interface{}{
		"valid": true, "humanConfidenceNullReason": clientNullReason}))
	c := clientBuild(t, cloud, "", nil)
	v, err := c.VerifyDetailed(context.Background(),
		didTestID(t, didTestNewSigner(t), didTestFirstStart))
	if err != nil {
		t.Fatal(err)
	}
	r := cloud.last()
	if r.Method != http.MethodGet || r.form().Get("license") != "" {
		t.Errorf("request = %s %s %q", r.Method, r.RequestURI, r.Body)
	}
	if _, ok := v.HumanConfidence().Value(); ok {
		t.Error("a Value was given")
	}
	if reason, ok := v.HumanConfidence().NullReason(); !ok || reason != clientNullReason {
		t.Errorf("NullReason() = %q, %v", reason, ok)
	}
}

// Python test_verify_reads_the_new_answers_as_it_reads_today_s.
func TestVerify_ReadsTheHumanConfidenceAnswersAsTrue(t *testing.T) {
	cloud := newClientCloud(t)
	c := clientBuild(t, cloud, clientLicense, nil)
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	for _, body := range []string{
		`{"valid":true,"humanConfidence":"Medium"}`,
		mustJSON(map[string]interface{}{"valid": true, "humanConfidenceNullReason": clientNullReason}),
	} {
		cloud.reply("id/verify", http.StatusOK, body)
		if ok, err := c.Verify(context.Background(), id); err != nil || !ok {
			t.Errorf("%s: Verify = %v, %v", body, ok, err)
		}
	}
}

// Python test_verify_detailed_reads_an_unknown_value_as_absent, test_verify_detailed_reads_a_missing_value_as_none, test_verify_detailed_reads_today_s_answers.
func TestVerifyDetailed_ReadsTheHumanConfidenceMembers(t *testing.T) {
	cloud := newClientCloud(t)
	c := clientBuild(t, cloud, clientLicense, nil)
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	for _, tc := range []struct {
		body      string
		value     HumanConfidenceValue
		hasValue  bool
		word      string
		reason    string
		hasReason bool
	}{
		{`{"valid":true,"humanConfidence":"Medium"}`, HumanConfidenceMedium, true, "Medium", "", false},
		{`{"valid":true,"humanConfidence":"Highest"}`, HumanConfidenceAbsent, true, "Highest", "", false},
		{`{"valid":true,"humanConfidence":""}`, HumanConfidenceAbsent, true, "", "", false},
		{`{"valid":true,"humanConfidence":7}`, HumanConfidenceAbsent, true, "", "", false},
		{mustJSON(map[string]interface{}{"valid": true, "humanConfidenceNullReason": clientNullReason}),
			HumanConfidenceAbsent, false, "", clientNullReason, true},
		{`{"valid":true,"humanConfidence":null}`, HumanConfidenceAbsent, false, "", NoHumanConfidenceReason, true},
		{`{"valid":true}`, HumanConfidenceAbsent, false, "", NoHumanConfidenceReason, true},
	} {
		cloud.reply("id/verify", http.StatusOK, tc.body)
		v, err := c.VerifyDetailed(context.Background(), id)
		if err != nil {
			t.Fatalf("%s: %v", tc.body, err)
		}
		h := v.HumanConfidence()
		value, has := h.Value()
		reason, hasReason := h.NullReason()
		if !v.Valid() || value != tc.value || has != tc.hasValue || h.Word() != tc.word ||
			reason != tc.reason || hasReason != tc.hasReason {
			t.Errorf("%s: got valid %v, value %v %v, word %q, reason %q %v",
				tc.body, v.Valid(), value, has, h.Word(), reason, hasReason)
		}
	}
}

// Python test_verify_and_redeem_read_the_fields_the_same_way.
func TestVerifyDetailed_ReadsHumanConfidenceAsRedeemDoes(t *testing.T) {
	cloud := newClientCloud(t)
	c := clientBuild(t, cloud, clientLicense, nil)
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	for _, fields := range []map[string]interface{}{
		{"humanConfidence": "High"},
		{"humanConfidence": "low"},
		{"humanConfidence": "Highest"},
		{"humanConfidence": 7},
		{"humanConfidence": nil},
		{"humanConfidenceNullReason": clientNullReason},
		{"humanConfidenceNullReason": 7},
		{},
	} {
		verifyBody := map[string]interface{}{"valid": true}
		redeemBody := map[string]interface{}{"status": "success", "context": "verified"}
		for k, v := range fields {
			verifyBody[k] = v
			redeemBody[k] = v
		}
		cloud.reply("id/verify", http.StatusOK, mustJSON(verifyBody))
		cloud.reply("id/redeem", http.StatusOK, mustJSON(redeemBody))
		v, err := c.VerifyDetailed(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		r, err := c.Redeem(context.Background(), id, "sealed-result", "abc")
		if err != nil {
			t.Fatal(err)
		}
		if v.HumanConfidence() != r.HumanConfidence() {
			t.Errorf("%v: verify %+v, redeem %+v", fields, v.HumanConfidence(), r.HumanConfidence())
		}
	}
}

// ---------------------------------------------------------------------
// The rules every request keeps to
// ---------------------------------------------------------------------

// clientCall is one call the Client makes to the remote server, with the
// route it reaches.
type clientCall struct {
	name    string
	route   string
	license string
	call    func(c *Client, id *FodID) error
}

func clientCalls() []clientCall {
	ctx := context.Background()
	return []clientCall{
		{"PublicKeys", "id/key", clientLicense, func(c *Client, id *FodID) error {
			_, err := c.PublicKeys(ctx)
			return err
		}},
		{"PublicKeyFor", "id/key", clientLicense, func(c *Client, id *FodID) error {
			_, _, err := c.PublicKeyFor(ctx, id)
			return err
		}},
		{"VerifySignature", "id/key", clientLicense, func(c *Client, id *FodID) error {
			_, err := c.VerifySignature(ctx, id)
			return err
		}},
		{"Verify", "id/verify", clientLicense, func(c *Client, id *FodID) error {
			_, err := c.Verify(ctx, id)
			return err
		}},
		{"VerifyDetailed with a License Key", "id/verify", clientLicense, func(c *Client, id *FodID) error {
			_, err := c.VerifyDetailed(ctx, id)
			return err
		}},
		{"VerifyDetailed without a License Key", "id/verify", "", func(c *Client, id *FodID) error {
			_, err := c.VerifyDetailed(ctx, id)
			return err
		}},
		{"Redeem", "id/redeem", clientLicense, func(c *Client, id *FodID) error {
			_, err := c.Redeem(ctx, id, clientSealed, clientTransaction)
			return err
		}},
	}
}

const (
	clientSealed      = "Sx3+Jd/Wq8Np5Lk="
	clientTransaction = "Tz6Hc1Ye0Gu9Fo2P"
)

// spec: cloud-request-engine.md HTTP requests, a redirect is never followed and its error names the endpoint and the status code and shows no credential.
func TestClient_DoesNotFollowARedirectOnAnyCall(t *testing.T) {
	var followed int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&followed, 1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"valid":true,"status":"success","context":"verified"}`))
	}))
	defer target.Close()
	location := target.URL + "/api/v4/id/verify/" + clientResource +
		"?license=" + clientLicense + "&resource=" + clientResource
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	for _, call := range clientCalls() {
		for _, status := range []int{301, 302, 303, 307, 308} {
			name := fmt.Sprintf("%s %d", call.name, status)
			cloud := newClientCloud(t)
			cloud.answer(call.route, clientRedirect(status, location))
			c := clientBuild(t, cloud, call.license, nil)
			err := call.call(c, id)
			ce := clientErrorOf(t, err)
			if !errors.Is(err, ErrRedirect) {
				t.Errorf("%s: got %v, want ErrRedirect", name, err)
			}
			if ce.StatusCode != status {
				t.Errorf("%s: StatusCode = %d", name, ce.StatusCode)
			}
			if !strings.Contains(ce.Message, fmt.Sprintf("'%d'", status)) {
				t.Errorf("%s: message %q does not name the status code", name, ce.Message)
			}
			if !strings.Contains(ce.Message, cloud.endpoint()+call.route) {
				t.Errorf("%s: message %q does not name the endpoint", name, ce.Message)
			}
			texts := []string{ce.Message, ce.Body, err.Error(), fmt.Sprintf("%+v", ce)}
			for _, text := range texts {
				if strings.Contains(text, clientResource) || strings.Contains(text, target.URL) {
					t.Errorf("%s: %q shows the Resource Key or the redirect", name, text)
				}
			}
			clientAssertNoPart(t, texts, clientLicense, clientSealed, clientTransaction)
			if n := len(cloud.all()); n != 1 {
				t.Errorf("%s: %d requests, want 1", name, n)
			}
		}
	}
	if n := atomic.LoadInt32(&followed); n != 0 {
		t.Errorf("a redirect was followed %d times", n)
	}
}

// spec: cloud-request-engine.md HTTP requests, an HTTP client the caller gives is used without following a redirect, and is not itself changed.
func TestClient_DoesNotFollowARedirectWithTheCallersHTTPClient(t *testing.T) {
	var followed int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&followed, 1)
		_, _ = w.Write([]byte(`{"valid":true}`))
	}))
	defer target.Close()
	cloud := newClientCloud(t)
	cloud.answer("id/verify", clientRedirect(http.StatusTemporaryRedirect, target.URL))
	given := &http.Client{Timeout: 5 * time.Second}
	c, err := NewClientBuilder().SetResourceKey(clientResource).
		SetLicenseKey(clientLicense).SetEndpoint(cloud.endpoint()).
		SetHTTPClient(given).Build()
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Verify(context.Background(), didTestID(t, didTestNewSigner(t), didTestFirstStart))
	if !errors.Is(err, ErrRedirect) {
		t.Errorf("got %v, want ErrRedirect", err)
	}
	if atomic.LoadInt32(&followed) != 0 {
		t.Error("the redirect was followed")
	}
	if given.CheckRedirect != nil {
		t.Error("the caller's HTTP client was changed")
	}
}

// spec: cloud-request-engine.md HTTP requests, the Origin header is set from CloudRequestOrigin on every request.
func TestClient_SendsTheOriginOnEveryRequest(t *testing.T) {
	signer := didTestNewSigner(t)
	schedule := newClientSchedule(t, 4, false)
	id := didTestID(t, signer, didTestFirstStart.Add(24*time.Hour))
	for _, origin := range []string{"https://publisher.example", ""} {
		for _, call := range clientCalls() {
			cloud := newClientCloud(t)
			cloud.answer("id/key", schedule.answer())
			cloud.reply("id/verify", http.StatusOK, `{"valid":true}`)
			cloud.reply("id/redeem", http.StatusOK, `{"status":"replayed","context":"replayed"}`)
			b := NewClientBuilder().SetResourceKey(clientResource).
				SetEndpoint(cloud.endpoint()).SetCloudRequestOrigin(origin)
			if call.license != "" {
				b.SetLicenseKey(call.license)
			}
			c, err := b.Build()
			if err != nil {
				t.Fatal(err)
			}
			if err := call.call(c, id); err != nil {
				t.Fatalf("%s: %v", call.name, err)
			}
			for _, r := range cloud.all() {
				got, present := r.Header["Origin"]
				if origin == "" && present {
					t.Errorf("%s: Origin %v sent where none was set", call.name, got)
				}
				if origin != "" && r.Header.Get("Origin") != origin {
					t.Errorf("%s: Origin = %q", call.name, r.Header.Get("Origin"))
				}
				if r.Header.Get("User-Agent") != UserAgent {
					t.Errorf("%s: User-Agent = %q", call.name, r.Header.Get("User-Agent"))
				}
			}
		}
	}
}

// spec: Calls to the remote server, the License Key travels only in a request body and never in a URL.
func TestClient_NeverPutsTheLicenseKeyInAURL(t *testing.T) {
	schedule := newClientSchedule(t, 4, false)
	id := didTestID(t, schedule.signer(1), schedule.start(1).Add(time.Hour))
	cloud := newClientCloud(t)
	cloud.answer("id/key", schedule.answer())
	cloud.reply("id/verify", http.StatusOK, `{"valid":true}`)
	cloud.reply("id/redeem", http.StatusOK, `{"status":"replayed","context":"replayed"}`)
	for _, call := range clientCalls() {
		c := clientBuild(t, cloud, clientLicense, nil)
		if err := call.call(c, id); err != nil {
			t.Fatalf("%s: %v", call.name, err)
		}
	}
	for _, r := range cloud.all() {
		if strings.Contains(r.RequestURI, clientLicense) {
			t.Errorf("the License Key is in %s", r.RequestURI)
		}
		if r.Method == http.MethodPost && r.RawQuery != "" {
			t.Errorf("a POST carried a query: %s", r.RequestURI)
		}
	}
}

// ---------------------------------------------------------------------
// No error holds the License Key, the sealed result or the transaction
// ---------------------------------------------------------------------

// clientEcho answers with the status and a body that repeats the License
// Key, the sealed result and the transaction the request carried, in the
// shape given.
func clientEcho(status int, shape string) clientAnswer {
	return clientReplyFunc(func(rec *clientRequest) (int, string) {
		f := rec.form()
		var values []string
		for _, name := range []string{"license", "sealedResult", "transaction"} {
			if v := f.Get(name); v != "" {
				values = append(values, v)
			}
		}
		if v := rec.Header.Get("X-51D-License-Key"); v != "" {
			values = append(values, v)
		}
		switch shape {
		case "errors":
			var entries []string
			for _, v := range values {
				entries = append(entries, "Invalid license key(s) supplied: '"+v+"'")
			}
			return status, mustJSON(map[string]interface{}{"errors": entries})
		case "escaped":
			// With the two characters .NET's JSON writer escapes by
			// default, so a body can hold a value in a form other than
			// its own.
			body := mustJSON(map[string]interface{}{"errors": values})
			body = strings.ReplaceAll(body, "+", `+`)
			return status, strings.ReplaceAll(body, "/", `/`)
		case "other json":
			return status, mustJSON(map[string]interface{}{
				"message": strings.Join(values, " "), "values": values})
		case "url encoded":
			var encoded []string
			for _, v := range values {
				encoded = append(encoded, url.QueryEscape(v))
			}
			return status, "Refused " + strings.Join(encoded, " ")
		case "url encoded in json":
			var encoded []string
			for _, v := range values {
				encoded = append(encoded, "value="+url.QueryEscape(v))
			}
			return status, mustJSON(map[string]interface{}{"errors": encoded})
		case "form":
			// The pairs of the request body as sent, leaving out the
			// 51Did, whose base64 could hold a run of a value by chance.
			var pairs []string
			for _, pair := range strings.Split(rec.Body, "&") {
				if !strings.HasPrefix(pair, "51did=") && !strings.HasPrefix(pair, "owid=") {
					pairs = append(pairs, pair)
				}
			}
			return status, "Refused " + strings.Join(pairs, "&")
		default:
			return status, "Refused " + strings.Join(values, " ")
		}
	})
}

var clientEchoShapes = []string{
	"errors", "escaped", "other json", "text", "url encoded",
	"url encoded in json", "form"}

func clientErrorTexts(err error) []string {
	texts := []string{err.Error(), fmt.Sprintf("%v", err), fmt.Sprintf("%+v", err)}
	var ce *ClientError
	if errors.As(err, &ce) {
		texts = append(texts, ce.Message, ce.Body, fmt.Sprintf("%#v", *ce))
	}
	return texts
}

// Python ErrorsHoldNoKeyTests.test_redeem_errors_hold_no_key_sealed_result_or_transaction.
func TestRedeem_ErrorsHoldNoLicenseKeySealedResultOrTransaction(t *testing.T) {
	cloud := newClientCloud(t)
	license := "LK7q9ZxW2mVb4Rt8"
	c := clientBuild(t, cloud, license, nil)
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	for _, status := range []int{400, 401, 404, 500} {
		for _, shape := range clientEchoShapes {
			cloud.answer("id/redeem", clientEcho(status, shape))
			r, err := c.Redeem(context.Background(), id, clientSealed, clientTransaction)
			if r != nil {
				t.Errorf("%d %s: a result was given", status, shape)
			}
			ce := clientErrorOf(t, err)
			if ce.StatusCode != status {
				t.Errorf("%d %s: StatusCode = %d", status, shape, ce.StatusCode)
			}
			f := cloud.last().form()
			if f.Get("license") != license || f.Get("sealedResult") != clientSealed ||
				f.Get("transaction") != clientTransaction {
				t.Fatalf("the request did not carry the values: %v", f)
			}
			clientAssertNoPart(t, clientErrorTexts(err), license, clientSealed, clientTransaction)
		}
	}
}

// Python ErrorsHoldNoKeyTests.test_verify_errors_hold_no_key.
func TestVerifyDetailed_ErrorsHoldNoLicenseKey(t *testing.T) {
	cloud := newClientCloud(t)
	license := "LK7q9ZxW2mVb4Rt8"
	c := clientBuild(t, cloud, license, nil)
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	for _, status := range []int{400, 401, 404, 500} {
		for _, shape := range clientEchoShapes {
			cloud.answer("id/verify", clientEcho(status, shape))
			_, err := c.VerifyDetailed(context.Background(), id)
			ce := clientErrorOf(t, err)
			if ce.StatusCode != status {
				t.Errorf("%d %s: StatusCode = %d", status, shape, ce.StatusCode)
			}
			if cloud.last().Header.Get("X-51D-License-Key") != license {
				t.Fatal("the request did not carry the License Key")
			}
			clientAssertNoPart(t, clientErrorTexts(err), license)
		}
	}
}

// Python ErrorsHoldNoKeyTests.test_a_message_without_the_values_is_kept.
func TestRedeem_AMessageWithoutTheValuesIsKept(t *testing.T) {
	cloud := newClientCloud(t)
	body := `{"errors":["'zzz' is not a valid Base64-encoded 51Did."]}`
	cloud.reply("id/redeem", http.StatusBadRequest, body)
	c := clientBuild(t, cloud, "LK7q9ZxW2mVb4Rt8", nil)
	_, err := c.Redeem(context.Background(),
		didTestID(t, didTestNewSigner(t), didTestFirstStart), clientSealed, clientTransaction)
	ce := clientErrorOf(t, err)
	if !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("got %v", err)
	}
	if ce.Message != "'zzz' is not a valid Base64-encoded 51Did." {
		t.Errorf("Message = %q", ce.Message)
	}
	if ce.Body != body {
		t.Errorf("Body = %q", ce.Body)
	}
}

// spec: A sealed creator context result, a transport failure holds no License Key, sealed result or transaction.
func TestRedeem_ATransportFailureHoldsNoValues(t *testing.T) {
	cloud := newClientCloud(t)
	cloud.answer("id/redeem", clientHangUp())
	license := "LK7q9ZxW2mVb4Rt8"
	c := clientBuild(t, cloud, license, nil)
	_, err := c.Redeem(context.Background(),
		didTestID(t, didTestNewSigner(t), didTestFirstStart), clientSealed, clientTransaction)
	if err == nil {
		t.Fatal("no error")
	}
	clientAssertNoPart(t, clientErrorTexts(err), license, clientSealed, clientTransaction)
}

// clientNullReason is the reason the remote server gives in place of the
// Value to a call whose License Key is not valid for Human Confidence. The
// address is split so that the UTM link lint does not read the server's
// text as a link of this repository.
const clientNullReason = "humanConfidence is a paid feature. You need a " +
	"License Key valid for Human Confidence, presented on this call, to " +
	"retrieve it. Visit https://" + "51degrees.com/pricing for details"

func mustJSON(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// The remote server can repeat the Resource Key it was sent, as in
// "'<key>' could not be read as a valid resource key.", and a transport
// error can quote the address it failed on, which holds the Resource Key.
// Neither shows in an error, as in the Rust and Python clients.
func TestClient_ErrorsHoldNoResourceKey(t *testing.T) {
	ctx := context.Background()
	echo := clientReplyFunc(func(*clientRequest) (int, string) {
		return http.StatusBadRequest, mustJSON(map[string]interface{}{
			"errors": []string{"'" + clientResource +
				"' could not be read as a valid resource key."}})
	})
	for _, call := range []struct {
		name  string
		route string
		run   func(c *Client, id *FodID) error
	}{
		{"Verify", "id/verify", func(c *Client, id *FodID) error {
			_, err := c.Verify(ctx, id)
			return err
		}},
		{"VerifyDetailed", "id/verify", func(c *Client, id *FodID) error {
			_, err := c.VerifyDetailed(ctx, id)
			return err
		}},
		{"Redeem", "id/redeem", func(c *Client, id *FodID) error {
			_, err := c.Redeem(ctx, id, clientSealed, clientTransaction)
			return err
		}},
		{"PublicKeys", "id/key", func(c *Client, _ *FodID) error {
			_, err := c.PublicKeys(ctx)
			return err
		}},
	} {
		for _, answer := range []struct {
			name string
			a    clientAnswer
		}{{"an answer that repeats it", echo}, {"a transport failure", clientHangUp()}} {
			cloud := newClientCloud(t)
			cloud.noKeepAlives()
			cloud.answer(call.route, answer.a)
			c := clientBuild(t, cloud, clientLicense, nil)
			err := call.run(c, didTestID(t, didTestNewSigner(t), didTestFirstStart))
			if err == nil {
				t.Errorf("%s, %s: no error", call.name, answer.name)
				continue
			}
			for _, text := range clientErrorTexts(err) {
				if strings.Contains(text, clientResource) ||
					strings.Contains(text, url.PathEscape(clientResource)) {
					t.Errorf("%s, %s: the Resource Key is in %q",
						call.name, answer.name, text)
				}
			}
		}
	}
}

// A client given with SetHTTPClient that has no timeout of its own takes
// the one SetTimeout sets, and one that has a timeout keeps it. The client
// given is not changed.
func TestSetTimeout_AppliesToAGivenClientWithNone(t *testing.T) {
	for _, tc := range []struct {
		name  string
		given time.Duration
		set   time.Duration
		want  time.Duration
	}{
		{"no timeout, SetTimeout", 0, 300 * time.Millisecond, 300 * time.Millisecond},
		{"no timeout, none set", 0, 0, DefaultTimeout},
		{"its own timeout", 5 * time.Second, 300 * time.Millisecond, 5 * time.Second},
	} {
		given := &http.Client{Timeout: tc.given}
		b := NewClientBuilder().SetResourceKey(clientResource).SetHTTPClient(given)
		if tc.set > 0 {
			b.SetTimeout(tc.set)
		}
		c, err := b.Build()
		if err != nil {
			t.Fatal(err)
		}
		if c.http.Timeout != tc.want {
			t.Errorf("%s: the timeout is %v, want %v", tc.name, c.http.Timeout, tc.want)
		}
		if given.Timeout != tc.given {
			t.Errorf("%s: the given client was changed", tc.name)
		}
	}
}
