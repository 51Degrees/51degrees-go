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

package did

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

// The recorded redeem answers. Each one from before status and
// humanConfidence were added is paired with the same answer as the remote
// server gives it now.

const clientRedeemedWithFactors = `{"signature":"verified","context":"mismatch",` +
	`"factors":{"transport":"verified","device":"mismatch","browserip":"verified",` +
	`"connectionip":"verified","asn":null,"platformname":"verified",` +
	`"platformversion":"mismatch","browsername":"verified",` +
	`"browserversion":"misconfigured"},` +
	`"verifiedAt":"2026-08-07T09:15:32Z","secondsSinceVerified":2}`

const clientRedeemedWithTheOldBrowserFactor = `{"signature":"verified","context":"mismatch",` +
	`"factors":{"transport":"verified","device":"verified","browserip":"verified",` +
	`"connectionip":"verified","asn":"verified","browser":"mismatch"},` +
	`"verifiedAt":"2026-08-07T09:15:32Z","secondsSinceVerified":2}`

const clientRedeemedWithNotRecordedFactors = `{"signature":"verified","context":"mismatch",` +
	`"factors":{"transport":"notrecorded","device":"verified","browserip":"mismatch",` +
	`"connectionip":"verified","asn":"misconfigured","platformname":"verified",` +
	`"platformversion":"notrecorded","browsername":"verified","browserversion":"verified"},` +
	`"verifiedAt":"2026-09-26T09:15:32Z","secondsSinceVerified":2}`

const clientRedeemedMisconfigured = `{"signature":"verified","context":"misconfigured",` +
	`"factors":{"transport":"misconfigured","device":"verified","browserip":"verified",` +
	`"connectionip":"verified","asn":"misconfigured","platformname":"verified",` +
	`"platformversion":"verified","browsername":"verified","browserversion":"verified"},` +
	`"verifiedAt":"2026-09-03T09:15:32Z","secondsSinceVerified":1}`

const clientRedeemedInvalidDate = `{"signature":"invalid","context":"invaliddate",` +
	`"verifiedAt":"2026-09-03T09:15:32Z","secondsSinceVerified":1}`

const clientRedeemedWithoutFactors = `{"signature":"verified","context":"verified",` +
	`"verifiedAt":"2026-08-07T09:15:32Z","secondsSinceVerified":1}`

const clientObsoleteResultMessage = "result is obsolete. Use sealedResult."

// clientWithFields returns the JSON object body with the fields added.
func clientWithFields(body string, fields map[string]interface{}) string {
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		panic(err)
	}
	for k, v := range fields {
		m[k] = v
	}
	return mustJSON(m)
}

type clientTodayAndNew struct {
	status int
	today  string
	new    string
}

func clientTodayAndNewAnswers() []clientTodayAndNew {
	return []clientTodayAndNew{
		{200, clientRedeemedWithFactors, clientWithFields(clientRedeemedWithFactors,
			map[string]interface{}{"humanConfidence": "High", "status": "success"})},
		{200, clientRedeemedWithoutFactors, clientWithFields(clientRedeemedWithoutFactors,
			map[string]interface{}{"humanConfidenceNullReason": clientNullReason, "status": "success"})},
		{200, clientRedeemedWithNotRecordedFactors, clientWithFields(clientRedeemedWithNotRecordedFactors,
			map[string]interface{}{"humanConfidence": "Absent", "status": "success",
				"obsolete": []string{clientObsoleteResultMessage}})},
		{200, `{"context":"expired","verifiedAt":"2026-08-07T09:15:32Z","secondsSinceVerified":14}`,
			`{"context":"expired","status":"expired","verifiedAt":"2026-08-07T09:15:32Z","secondsSinceVerified":14}`},
		{200, `{"context":"replayed"}`, `{"context":"replayed","status":"replayed"}`},
		{200, `{"context":"unreadable"}`, `{"context":"unreadable","status":"unreadable","obsolete":` +
			`["result is obsolete. Use sealedResult.","challenge is obsolete. Use transaction."]}`},
		{503, `{"context":"unconfirmed"}`, `{"context":"unconfirmed","status":"unconfirmed"}`},
	}
}

// clientRedeemer redeems against a stand-in cloud whose answer each call
// sets.
type clientRedeemer struct {
	t     *testing.T
	cloud *clientCloud
	c     *Client
	id    *FodID
}

func newClientRedeemer(t *testing.T, license string) *clientRedeemer {
	cloud := newClientCloud(t)
	return &clientRedeemer{
		t:     t,
		cloud: cloud,
		c:     clientBuild(t, cloud, license, nil),
		id:    didTestID(t, didTestNewSigner(t), didTestFirstStart),
	}
}

func (r *clientRedeemer) redeem(status int, body string) *RedeemResult {
	r.t.Helper()
	r.cloud.reply("id/redeem", status, body)
	result, err := r.c.Redeem(context.Background(), r.id, "sealed-result", "abc123")
	if err != nil {
		r.t.Fatalf("%d %s: %v", status, body, err)
	}
	return result
}

func (r *clientRedeemer) redeemError(status int, body string) (*ClientError, error) {
	r.t.Helper()
	r.cloud.reply("id/redeem", status, body)
	result, err := r.c.Redeem(context.Background(), r.id, "sealed-result", "abc123")
	if result != nil {
		r.t.Errorf("%d: a result was given with the error", status)
	}
	return clientErrorOf(r.t, err), err
}

// ---------------------------------------------------------------------
// The request
// ---------------------------------------------------------------------

// Python test_request_is_a_post_with_every_field_in_the_body, .NET Redeem_RedeemedWithFactors (request shape).
func TestRedeem_SendsOnePostWithEveryInputInTheBodyUnderBothNames(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	r.redeem(200, clientRedeemedWithoutFactors)
	if n := len(r.cloud.all()); n != 1 {
		t.Fatalf("%d requests, want 1", n)
	}
	req := r.cloud.last()
	if req.Method != http.MethodPost {
		t.Errorf("method = %s", req.Method)
	}
	if req.RequestURI != "/api/v4/id/redeem" {
		t.Errorf("RequestURI = %q, want no query", req.RequestURI)
	}
	if req.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
		t.Errorf("Content-Type = %q", req.Header.Get("Content-Type"))
	}
	if req.Header.Get("User-Agent") != UserAgent {
		t.Errorf("User-Agent = %q", req.Header.Get("User-Agent"))
	}
	got := req.form()
	want := map[string][]string{
		"resource":     {clientResource},
		"51did":        {r.id.AsBase64URL()},
		"sealedResult": {"sealed-result"},
		"transaction":  {"abc123"},
		// The obsolete names carry the same values, for a remote server
		// that reads only those.
		"result":    {"sealed-result"},
		"challenge": {"abc123"},
		"license":   {clientLicense},
	}
	if !reflect.DeepEqual(map[string][]string(got), want) {
		t.Errorf("form = %v, want %v", got, want)
	}
	for _, v := range []string{clientLicense, clientResource, "sealed-result", "abc123"} {
		if strings.Contains(req.RequestURI, v) {
			t.Errorf("%q is in the URL", v)
		}
	}
}

// Python test_licence_is_omitted_when_none_was_given, .NET Redeem_WithoutLicenceKey_OmitsTheField.
func TestRedeem_LeavesOutTheLicenseWhereNoneWasGiven(t *testing.T) {
	r := newClientRedeemer(t, "")
	r.redeem(200, clientRedeemedWithoutFactors)
	f := r.cloud.last().form()
	var names []string
	for name := range f {
		names = append(names, name)
	}
	sort.Strings(names)
	want := []string{"51did", "challenge", "resource", "result", "sealedResult", "transaction"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("form names = %v, want %v", names, want)
	}
	if f.Get("resource") != clientResource {
		t.Errorf("resource = %q", f.Get("resource"))
	}
}

// Python RedeemArgumentTests (the new names, no transaction, an empty sealed result), .NET Redeem_RedeemedWithoutFactors (empty challenge).
func TestRedeem_SendsTheSealedResultAndTransactionExactlyAsGiven(t *testing.T) {
	for _, tc := range []struct{ sealed, transaction string }{
		{"sealed", "t1"},
		{"sealed", ""},
		{"", ""},
		{"Sx3+Jd/Wq8Np5Lk=", "a b&c=d%20e"},
		{" padded with spaces ", "ünïcödé"},
	} {
		r := newClientRedeemer(t, clientLicense)
		r.cloud.reply("id/redeem", http.StatusOK, clientRedeemedWithoutFactors)
		if _, err := r.c.Redeem(context.Background(), r.id, tc.sealed, tc.transaction); err != nil {
			t.Fatal(err)
		}
		f := r.cloud.last().form()
		for name, want := range map[string]string{
			"sealedResult": tc.sealed, "result": tc.sealed,
			"transaction": tc.transaction, "challenge": tc.transaction,
		} {
			values, present := f[name]
			if !present || len(values) != 1 || values[0] != want {
				t.Errorf("%q %q: %s = %v, want %q", tc.sealed, tc.transaction, name, values, want)
			}
		}
	}
}

// spec: A sealed creator context result, one request for each sealed result and never repeated, whatever the answer.
func TestRedeem_MakesOneRequestAndNeverRetries(t *testing.T) {
	for _, answer := range []struct {
		name string
		a    clientAnswer
	}{
		{"200", clientReply(200, clientRedeemedWithoutFactors)},
		{"503", clientReply(503, "Service Unavailable")},
		{"500", clientReply(500, "boom")},
		{"502", clientReply(502, "bad gateway")},
		{"504", clientReply(504, "timeout")},
		{"429", clientReply(429, "slow down")},
		{"hang up", clientHangUp()},
	} {
		r := newClientRedeemer(t, clientLicense)
		// A first call opens a connection, so the second is made on a
		// reused one, where a transport may be tempted to try again.
		r.cloud.reply("id/redeem", 200, clientRedeemedWithoutFactors)
		if _, err := r.c.Redeem(context.Background(), r.id, "first", ""); err != nil {
			t.Fatal(err)
		}
		r.cloud.answer("id/redeem", answer.a)
		_, _ = r.c.Redeem(context.Background(), r.id, "second", "")
		if n := r.cloud.count("id/redeem"); n != 2 {
			t.Errorf("%s: %d requests for two calls", answer.name, n)
		}
	}
}

// Python test_transport_failure_propagates_as_the_io_error, .NET Redeem_TransportFailure_ThrowsHttpRequestException.
func TestRedeem_ATransportFailureIsAnErrorAndNoResult(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	r.cloud.answer("id/redeem", clientHangUp())
	result, err := r.c.Redeem(context.Background(), r.id, "sealed-result", "abc123")
	if err == nil || result != nil {
		t.Errorf("Redeem = %v, %v", result, err)
	}
	var ce *ClientError
	if errors.As(err, &ce) && ce.StatusCode != 0 {
		t.Errorf("StatusCode = %d, want none", ce.StatusCode)
	}
}

// spec: A sealed creator context result, a request that times out is an error and no result.
func TestRedeem_ATimeoutIsAnErrorAndNoResult(t *testing.T) {
	cloud := newClientCloud(t)
	cloud.answer("id/redeem", func(w http.ResponseWriter, req *http.Request, rec *clientRequest) {
		select {
		case <-req.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	c, err := NewClientBuilder().SetResourceKey(clientResource).
		SetEndpoint(cloud.endpoint()).SetTimeout(100 * time.Millisecond).Build()
	if err != nil {
		t.Fatal(err)
	}
	result, err := c.Redeem(context.Background(),
		didTestID(t, didTestNewSigner(t), didTestFirstStart), "sealed", "")
	if err == nil || result != nil {
		t.Errorf("Redeem = %v, %v", result, err)
	}
	if n := cloud.count("id/redeem"); n != 1 {
		t.Errorf("%d requests", n)
	}
}

// ---------------------------------------------------------------------
// Errors
// ---------------------------------------------------------------------

// Python test_400_errors_raises_the_argument_error, .NET Redeem_400Errors_ThrowsArgumentException.
func TestRedeem_A400IsAnInvalidArgumentWithTheErrorsText(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	ce, err := r.redeemError(400, `{"errors":["'zzz' is not a valid Base64-encoded 51Did."]}`)
	if !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("got %v", err)
	}
	if !strings.Contains(ce.Message, "not a valid Base64-encoded 51Did") || ce.StatusCode != 400 {
		t.Errorf("got %+v", *ce)
	}
	// Every entry is in the message.
	ce, _ = r.redeemError(400, `{"errors":["first problem","second problem"]}`)
	if !strings.Contains(ce.Message, "first problem") || !strings.Contains(ce.Message, "second problem") {
		t.Errorf("Message = %q", ce.Message)
	}
	if n := r.cloud.count("id/redeem"); n != 2 {
		t.Errorf("%d requests", n)
	}
}

// spec: A sealed creator context result, a 400 without an errors member says the input was refused with the body.
func TestRedeem_A400WithoutErrorsHoldsTheBody(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	for _, body := range []string{"the sealed result was refused", `{"message":"no"}`, `{"errors":[]}`} {
		ce, err := r.redeemError(400, body)
		if !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("%s: got %v", body, err)
		}
		if !strings.Contains(ce.Message, body) {
			t.Errorf("%s: Message = %q", body, ce.Message)
		}
	}
}

// Python test_404_raises_not_supported, test_404_names_the_endpoint_without_keys, .NET Redeem_404_ThrowsNotSupported.
func TestRedeem_A404IsNotSupportedAndNamesTheEndpoint(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	ce, err := r.redeemError(404, "Not Found")
	if !errors.Is(err, ErrNotSupported) || errors.Is(err, ErrResponse) {
		t.Errorf("got %v", err)
	}
	if ce.StatusCode != 404 || ce.Body != "Not Found" {
		t.Errorf("got %+v", *ce)
	}
	if !strings.Contains(ce.Message, r.cloud.endpoint()+"id/redeem") ||
		!strings.Contains(ce.Message, "does not offer the creator context") {
		t.Errorf("Message = %q", ce.Message)
	}
	if strings.Contains(ce.Message, clientResource) || strings.Contains(ce.Message, clientLicense) {
		t.Errorf("Message = %q shows a key", ce.Message)
	}
}

// Python test_other_status_raises_the_client_error, .NET Redeem_OtherStatus_ThrowsHttpRequestException.
func TestRedeem_AnyOtherStatusIsAnErrorNamingTheStatusAndHoldingTheBody(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	for _, status := range []int{201, 202, 204, 401, 403, 409, 429, 500, 502, 504} {
		body := fmt.Sprintf(`{"errors":["no %d"]}`, status)
		if status == 204 {
			body = ""
		}
		ce, err := r.redeemError(status, body)
		if !errors.Is(err, ErrResponse) || errors.Is(err, ErrInvalidArgument) || errors.Is(err, ErrNotSupported) {
			t.Errorf("%d: got %v", status, err)
		}
		if ce.StatusCode != status || ce.Body != body {
			t.Errorf("%d: got %+v", status, *ce)
		}
		if !strings.Contains(ce.Message, fmt.Sprintf("'%d'", status)) {
			t.Errorf("%d: Message = %q", status, ce.Message)
		}
	}
}

// spec: A sealed creator context result, the error for any other status holds the body cut short where it is long.
func TestRedeem_ALongBodyIsCutShort(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	body := strings.Repeat("0123456789", 500)
	ce, _ := r.redeemError(500, body)
	if len(ce.Body) >= len(body) || !strings.HasPrefix(body, strings.TrimSuffix(ce.Body, "...")) {
		t.Errorf("Body is %d characters", len(ce.Body))
	}
	if len(ce.Body) == 0 {
		t.Error("Body is empty")
	}
	if len(ce.Message) >= len(body) {
		t.Errorf("Message is %d characters", len(ce.Message))
	}
}

// ---------------------------------------------------------------------
// Reading a 200 or a 503
// ---------------------------------------------------------------------

// Python test_redeemed_with_factors, .NET Redeem_RedeemedWithFactors.
func TestRedeem_ReadsARedemptionWithFactors(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	result := r.redeem(200, clientRedeemedWithFactors)
	if result.StatusCode() != 200 || result.Body() != clientRedeemedWithFactors {
		t.Errorf("StatusCode %d, Body %q", result.StatusCode(), result.Body())
	}
	if result.Context() != ContextMismatch || result.ContextWord() != "mismatch" {
		t.Errorf("Context %v %q", result.Context(), result.ContextWord())
	}
	if result.Signature() != SignatureVerified {
		t.Errorf("Signature %v", result.Signature())
	}
	factors, ok := result.Factors()
	want := map[string]FactorOutcome{
		"transport": FactorVerified, "device": FactorMismatch,
		"browserip": FactorVerified, "connectionip": FactorVerified,
		// A null is not one of the four words, so it is a mismatch.
		"asn": FactorMismatch, "platformname": FactorVerified,
		"platformversion": FactorMismatch, "browsername": FactorVerified,
		"browserversion": FactorMisconfigured,
	}
	if !ok || !reflect.DeepEqual(factors, want) {
		t.Errorf("Factors = %v, %v", factors, ok)
	}
	at, ok := result.VerifiedAt()
	if !ok || !at.Equal(time.Date(2026, 8, 7, 9, 15, 32, 0, time.UTC)) || at.Location() != time.UTC {
		t.Errorf("VerifiedAt = %v, %v", at, ok)
	}
	if s, ok := result.SecondsSinceVerified(); !ok || s != 2 {
		t.Errorf("SecondsSinceVerified = %d, %v", s, ok)
	}
	// Status-less, so the Redemption outcome is read from the verdict.
	if result.Redemption() != RedemptionSuccess || result.RedemptionWord() != "" {
		t.Errorf("Redemption %v %q", result.Redemption(), result.RedemptionWord())
	}
}

// Python test_the_four_browser_factors_are_read_in_the_cloud_order (order dropped: a Go map has none), .NET Redeem_FourBrowserFactors_AreReadByName.
func TestRedeem_ReadsTheFourBrowserFactorsByName(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	factors, _ := r.redeem(200, clientRedeemedWithFactors).Factors()
	for _, name := range []string{FactorTransport, FactorDevice, FactorBrowserIP,
		FactorConnectionIP, FactorASN, FactorPlatformName, FactorPlatformVersion,
		FactorBrowserName, FactorBrowserVersion} {
		if _, ok := factors[name]; !ok {
			t.Errorf("%s is missing", name)
		}
	}
	if _, ok := factors["browser"]; ok {
		t.Error("browser is present")
	}
	if len(factors) != 9 {
		t.Errorf("%d factors", len(factors))
	}
}

// .NET FactorName_All_IsTheNineCloudNamesInOrder.
func TestFactorNames_AreTheWordsTheRemoteServerWrites(t *testing.T) {
	got := []string{FactorTransport, FactorDevice, FactorBrowserIP,
		FactorConnectionIP, FactorASN, FactorPlatformName, FactorPlatformVersion,
		FactorBrowserName, FactorBrowserVersion}
	want := []string{"transport", "device", "browserip", "connectionip",
		"asn", "platformname", "platformversion", "browsername", "browserversion"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

// Python test_the_old_browser_factor_populates_none_of_the_four, .NET Redeem_OldBrowserFactorOnly_PopulatesNoNewFactor.
func TestRedeem_TheOldBrowserFactorPopulatesNoneOfTheFour(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	factors, ok := r.redeem(200, clientRedeemedWithTheOldBrowserFactor).Factors()
	if !ok {
		t.Fatal("no factors")
	}
	for _, name := range []string{FactorPlatformName, FactorPlatformVersion,
		FactorBrowserName, FactorBrowserVersion} {
		if _, present := factors[name]; present {
			t.Errorf("%s is present", name)
		}
	}
	// A name not listed is kept under its own key.
	if factors["browser"] != FactorMismatch {
		t.Errorf("browser = %v", factors["browser"])
	}
}

// Python test_a_factor_the_creator_did_not_record_is_its_own_outcome, .NET Redeem_NotRecordedFactors_AreTheirOwnOutcome.
func TestRedeem_ReadsNotRecordedMismatchAndMisconfiguredAsDistinct(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	result := r.redeem(200, clientRedeemedWithNotRecordedFactors)
	factors, _ := result.Factors()
	for name, want := range map[string]FactorOutcome{
		"transport": FactorNotRecorded, "platformversion": FactorNotRecorded,
		"browserip": FactorMismatch, "asn": FactorMisconfigured, "device": FactorVerified,
	} {
		if factors[name] != want {
			t.Errorf("%s = %v, want %v", name, factors[name], want)
		}
	}
	if FactorNotRecorded == FactorMismatch || FactorNotRecorded == FactorMisconfigured ||
		FactorMisconfigured == FactorMismatch {
		t.Error("the factor outcomes are not distinct")
	}
	if len(factors) != 9 || result.Context() != ContextMismatch {
		t.Errorf("%d factors, context %v", len(factors), result.Context())
	}
}

// .NET Redeem_MisconfiguredFactors_AreNotMismatches.
func TestRedeem_MisconfiguredFactorsAreNotMismatches(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	result := r.redeem(200, clientRedeemedMisconfigured)
	if result.Context() != ContextMisconfigured || result.ContextWord() != "misconfigured" {
		t.Errorf("Context %v %q", result.Context(), result.ContextWord())
	}
	factors, _ := result.Factors()
	if len(factors) != 9 || factors["transport"] != FactorMisconfigured || factors["asn"] != FactorMisconfigured {
		t.Errorf("Factors = %v", factors)
	}
	for name, f := range factors {
		if f == FactorMismatch {
			t.Errorf("%s reads as a mismatch", name)
		}
	}
}

// Python test_a_factor_word_this_package_does_not_list_is_a_mismatch, test_a_null_factor_is_a_mismatch, test_each_listed_factor_word_is_read_only_from_its_own_word, .NET Redeem_UnknownFactorValue_IsStillAMismatch.
func TestRedeem_ReadsEachFactorWordOnlyFromItsOwnWord(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	for _, tc := range []struct {
		word interface{}
		want FactorOutcome
	}{
		{"verified", FactorVerified},
		{"mismatch", FactorMismatch},
		{"misconfigured", FactorMisconfigured},
		{"notrecorded", FactorNotRecorded},
		// The words are compared without regard to case.
		{"Verified", FactorVerified},
		{"MISMATCH", FactorMismatch},
		{"Misconfigured", FactorMisconfigured},
		{"NotRecorded", FactorNotRecorded},
		{"", FactorMismatch},
		{"not recorded", FactorMismatch},
		{"somethingnewer", FactorMismatch},
		{nil, FactorMismatch},
		{7, FactorMismatch},
		{true, FactorMismatch},
	} {
		body := mustJSON(map[string]interface{}{
			"signature": "verified", "context": "mismatch",
			"factors": map[string]interface{}{"transport": tc.word}})
		factors, _ := r.redeem(200, body).Factors()
		if factors["transport"] != tc.want {
			t.Errorf("%#v: got %v, want %v", tc.word, factors["transport"], tc.want)
		}
	}
}

// spec: What the verification outcomes are, a package does not collapse the Factor block, and the block a caller is given is its own.
func TestRedeem_FactorsIsACopyOfTheWholeBlock(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	result := r.redeem(200, clientRedeemedWithFactors)
	first, _ := result.Factors()
	first["transport"] = FactorMismatch
	delete(first, "device")
	second, _ := result.Factors()
	if second["transport"] != FactorVerified || len(second) != 9 {
		t.Errorf("the result changed: %v", second)
	}
}

// Python test_redeemed_without_factors, .NET Redeem_RedeemedWithoutFactors.
func TestRedeem_ReadsARedemptionWithoutFactors(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	result := r.redeem(200, clientRedeemedWithoutFactors)
	if result.Context() != ContextVerified || result.Signature() != SignatureVerified {
		t.Errorf("Context %v, Signature %v", result.Context(), result.Signature())
	}
	if f, ok := result.Factors(); ok || f != nil {
		t.Errorf("Factors = %v, %v", f, ok)
	}
	if s, ok := result.SecondsSinceVerified(); !ok || s != 1 {
		t.Errorf("SecondsSinceVerified = %d, %v", s, ok)
	}
	if _, ok := result.VerifiedAt(); !ok {
		t.Error("no VerifiedAt")
	}
}

// .NET Redeem_InvalidDate_IsReadAndCarriesNoFactors, Redeem_SignatureInvalid.
func TestRedeem_ReadsTheSignatureAndContextIndependently(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	for _, tc := range []struct {
		body      string
		signature SignatureOutcome
		context   ContextOutcome
	}{
		{clientRedeemedInvalidDate, SignatureInvalid, ContextInvalidDate},
		{`{"signature":"invalid","context":"verified"}`, SignatureInvalid, ContextVerified},
		{`{"signature":"verified","context":"mismatch"}`, SignatureVerified, ContextMismatch},
		{`{"context":"verified"}`, SignatureUnknown, ContextVerified},
		{`{"status":"success","context":"verified"}`, SignatureUnknown, ContextVerified},
		{`{"status":"success","context":"nocontext","signature":"invalid"}`, SignatureInvalid, ContextNoContext},
		{`{"signature":"invalid","context":"notcheckable"}`, SignatureInvalid, ContextNotCheckable},
	} {
		result := r.redeem(200, tc.body)
		if result.Signature() != tc.signature || result.Context() != tc.context {
			t.Errorf("%s: Signature %v, Context %v", tc.body, result.Signature(), result.Context())
		}
		if tc.body == clientRedeemedInvalidDate {
			if _, ok := result.Factors(); ok {
				t.Error("an invalid date carried factors")
			}
		}
	}
}

// Python test_expired, test_replayed, test_unreadable, test_nocontext_and_notcheckable, .NET Redeem_Expired, Redeem_Replayed, Redeem_Unreadable.
func TestRedeem_ReadsEachStatusLessContextWord(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	result := r.redeem(200, `{"context":"expired","verifiedAt":"2026-08-07T09:15:32Z","secondsSinceVerified":14}`)
	if result.Context() != ContextExpired || result.Redemption() != RedemptionExpired ||
		result.Signature() != SignatureUnknown {
		t.Errorf("expired: %v %v %v", result.Context(), result.Redemption(), result.Signature())
	}
	if s, ok := result.SecondsSinceVerified(); !ok || s != 14 {
		t.Errorf("expired: SecondsSinceVerified = %d, %v", s, ok)
	}
	if _, ok := result.VerifiedAt(); !ok {
		t.Error("expired: no VerifiedAt")
	}
	if _, ok := result.Factors(); ok {
		t.Error("expired: factors")
	}
	result = r.redeem(200, `{"context":"replayed"}`)
	if result.Context() != ContextReplayed || result.Signature() != SignatureUnknown {
		t.Errorf("replayed: %v %v", result.Context(), result.Signature())
	}
	if _, ok := result.VerifiedAt(); ok {
		t.Error("replayed: VerifiedAt")
	}
	if _, ok := result.SecondsSinceVerified(); ok {
		t.Error("replayed: SecondsSinceVerified")
	}
	result = r.redeem(200, `{"context":"unreadable"}`)
	if result.Context() != ContextUnreadable || result.StatusCode() != 200 {
		t.Errorf("unreadable: %v %d", result.Context(), result.StatusCode())
	}
	if r.redeem(200, `{"signature":"verified","context":"nocontext"}`).Context() != ContextNoContext {
		t.Error("nocontext")
	}
	if r.redeem(200, `{"signature":"invalid","context":"notcheckable"}`).Context() != ContextNotCheckable {
		t.Error("notcheckable")
	}
}

// Python test_503_unconfirmed_is_a_result, test_503_is_unconfirmed_whatever_the_body_says, test_the_result_class_reads_a_503_directly, .NET Redeem_503Unconfirmed.
func TestRedeem_ReadsA503AsUnconfirmed(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	for _, body := range []string{
		"", "Service Unavailable", "[]", `{"context":"unconfirmed"}`,
		clientWithFields(clientRedeemedWithFactors, map[string]interface{}{
			"humanConfidence": "High", "status": "success"}),
		`{"context":"verified","signature":"verified"}`,
		mustJSON(map[string]interface{}{
			"status": "success", "context": "verified", "signature": "verified",
			"humanConfidence": "High", "humanConfidenceNullReason": clientNullReason,
			"factors":    map[string]string{"transport": "verified"},
			"verifiedAt": "2026-08-07T09:15:32Z", "secondsSinceVerified": 3}),
	} {
		result := r.redeem(503, body)
		if result.StatusCode() != 503 || result.Body() != body {
			t.Errorf("%q: StatusCode %d, Body %q", body, result.StatusCode(), result.Body())
		}
		if result.Redemption() != RedemptionUnconfirmed || result.RedemptionWord() != "unconfirmed" {
			t.Errorf("%q: Redemption %v %q", body, result.Redemption(), result.RedemptionWord())
		}
		if result.Context() != ContextUnconfirmed || result.ContextWord() != "unconfirmed" {
			t.Errorf("%q: Context %v %q", body, result.Context(), result.ContextWord())
		}
		// Nothing else is read from the body of a 503.
		if result.Signature() != SignatureUnknown {
			t.Errorf("%q: Signature %v", body, result.Signature())
		}
		if result.HumanConfidence() != (HumanConfidence{}) {
			t.Errorf("%q: HumanConfidence %+v", body, result.HumanConfidence())
		}
		if _, ok := result.Factors(); ok {
			t.Errorf("%q: factors", body)
		}
		if _, ok := result.VerifiedAt(); ok {
			t.Errorf("%q: VerifiedAt", body)
		}
		if _, ok := result.SecondsSinceVerified(); ok {
			t.Errorf("%q: SecondsSinceVerified", body)
		}
	}
}

// Python test_200_that_is_not_a_json_object_reads_as_unreadable, .NET Redeem_NonJsonBody_IsUnreadable.
func TestRedeem_ReadsA200ThatIsNotAJSONObjectAsUnreadable(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	for _, body := range []string{"<html>", "", "null", "[]", `"verified"`, "7", `{"status":"success"`} {
		result := r.redeem(200, body)
		clientAssertUnreadable(t, body, result)
		if result.Body() != body || result.StatusCode() != 200 {
			t.Errorf("%q: StatusCode %d, Body %q", body, result.StatusCode(), result.Body())
		}
	}
}

// Python test_200_with_neither_status_nor_context_reads_as_unreadable.
func TestRedeem_ReadsA200WithNeitherStatusNorContextAsUnreadable(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	for _, body := range []string{
		`{"signature":"verified"}`,
		`{"signature":"invalid","humanConfidence":"High"}`,
		`{"status":null,"context":null,"signature":"verified"}`,
		`{"status":7,"signature":"verified","factors":{"transport":"verified"}}`,
		`{}`,
	} {
		result := r.redeem(200, body)
		clientAssertUnreadable(t, body, result)
		// A signature member in such an answer is not read, nor anything
		// else.
		if _, ok := result.HumanConfidence().Value(); ok {
			t.Errorf("%s: a Value was read", body)
		}
		if _, ok := result.Factors(); ok {
			t.Errorf("%s: factors were read", body)
		}
	}
}

func clientAssertUnreadable(t *testing.T, body string, result *RedeemResult) {
	t.Helper()
	if result.Redemption() != RedemptionUnreadable {
		t.Errorf("%q: Redemption %v", body, result.Redemption())
	}
	if result.Context() != ContextUnreadable {
		t.Errorf("%q: Context %v", body, result.Context())
	}
	if result.Signature() != SignatureUnknown {
		t.Errorf("%q: Signature %v", body, result.Signature())
	}
}

// Python test_unknown_context_string_maps_to_unreadable_and_keeps_raw, .NET Redeem_UnknownContextString_IsUnreadableWithRawValue.
func TestRedeem_ReadsAnUnknownContextWordAsUnreadableKeepingTheWord(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	for _, word := range []string{"somethingnew", "something-new"} {
		result := r.redeem(200, mustJSON(map[string]string{"context": word}))
		if result.Context() != ContextUnreadable || result.ContextWord() != word {
			t.Errorf("%s: Context %v %q", word, result.Context(), result.ContextWord())
		}
		if result.Redemption() != RedemptionUnreadable {
			t.Errorf("%s: Redemption %v", word, result.Redemption())
		}
	}
	// spec: An outcome a package does not know, the remote server's own
	// unreadable carries the word unreadable.
	result := r.redeem(200, `{"status":"unreadable","context":"unreadable"}`)
	if result.ContextWord() != "unreadable" || result.RedemptionWord() != "unreadable" {
		t.Errorf("words %q %q", result.ContextWord(), result.RedemptionWord())
	}
}

// Python test_a_status_this_package_does_not_know_reads_as_unreadable.
func TestRedeem_ReadsAnUnknownStatusWordAsUnreadableKeepingTheWord(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	for _, body := range []string{
		`{"context":"somethingnew","status":"somethingnew"}`,
		`{"context":"verified","signature":"verified","status":"somethingnew"}`,
	} {
		result := r.redeem(200, body)
		if result.Redemption() != RedemptionUnreadable || result.RedemptionWord() != "somethingnew" {
			t.Errorf("%s: Redemption %v %q", body, result.Redemption(), result.RedemptionWord())
		}
		if _, ok := result.HumanConfidence().NullReason(); ok {
			t.Errorf("%s: a reason was given for a result that did not redeem", body)
		}
	}
}

// Python test_the_status_is_read_from_status_rather_than_context.
func TestRedeem_ReadsTheRedemptionFromStatusRatherThanContext(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	result := r.redeem(200, clientWithFields(clientRedeemedWithoutFactors,
		map[string]interface{}{"status": "replayed"}))
	if result.Redemption() != RedemptionReplayed || result.RedemptionWord() != "replayed" {
		t.Errorf("Redemption %v %q", result.Redemption(), result.RedemptionWord())
	}
}

// Python test_every_member_reads_a_new_answer_as_it_reads_today_s, test_reading_a_new_answer_gives_no_warning (an obsolete member is not an error).
func TestRedeem_ReadsANewAnswerAsItReadsTodays(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	type members struct {
		StatusCode  int
		Context     ContextOutcome
		ContextWord string
		Signature   SignatureOutcome
		Factors     map[string]FactorOutcome
		HasFactors  bool
		VerifiedAt  time.Time
		HasAt       bool
		Seconds     int
		HasSeconds  bool
	}
	read := func(status int, body string) members {
		result := r.redeem(status, body)
		m := members{StatusCode: result.StatusCode(), Context: result.Context(),
			ContextWord: result.ContextWord(), Signature: result.Signature()}
		m.Factors, m.HasFactors = result.Factors()
		m.VerifiedAt, m.HasAt = result.VerifiedAt()
		m.Seconds, m.HasSeconds = result.SecondsSinceVerified()
		return m
	}
	for _, a := range clientTodayAndNewAnswers() {
		today, now := read(a.status, a.today), read(a.status, a.new)
		if !reflect.DeepEqual(today, now) {
			t.Errorf("%s\ntoday %+v\nnow   %+v", a.today, today, now)
		}
	}
}

// Python test_success_with_the_value, test_success_without_a_key_valid_for_human_confidence, test_success_for_a_51did_that_carries_no_value.
func TestRedeem_ReadsTheHumanConfidenceOfASuccess(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	answers := clientTodayAndNewAnswers()

	result := r.redeem(200, answers[0].new)
	if result.Redemption() != RedemptionSuccess || result.RedemptionWord() != "success" {
		t.Errorf("Redemption %v %q", result.Redemption(), result.RedemptionWord())
	}
	if v, ok := result.HumanConfidence().Value(); !ok || v != HumanConfidenceHigh {
		t.Errorf("Value %v %v", v, ok)
	}
	if _, ok := result.HumanConfidence().NullReason(); ok {
		t.Error("a reason was given beside a Value")
	}

	result = r.redeem(200, answers[1].new)
	if _, ok := result.HumanConfidence().Value(); ok {
		t.Error("a Value was given")
	}
	if reason, ok := result.HumanConfidence().NullReason(); !ok || reason != clientNullReason {
		t.Errorf("NullReason %q %v", reason, ok)
	}

	result = r.redeem(200, answers[2].new)
	if v, ok := result.HumanConfidence().Value(); !ok || v != HumanConfidenceAbsent {
		t.Errorf("Value %v %v", v, ok)
	}
}

// Python test_each_value_is_read_from_its_own_word, test_an_unknown_value_keeps_the_word_as_sent, test_a_missing_value_is_none_not_absent.
func TestRedeem_ReadsEachHumanConfidenceWord(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	for _, tc := range []struct {
		word     interface{}
		want     HumanConfidenceValue
		hasValue bool
		kept     string
	}{
		{"High", HumanConfidenceHigh, true, "High"},
		{"Medium", HumanConfidenceMedium, true, "Medium"},
		{"Low", HumanConfidenceLow, true, "Low"},
		{"Absent", HumanConfidenceAbsent, true, "Absent"},
		// The words are compared without regard to case.
		{"high", HumanConfidenceHigh, true, "high"},
		{"ABSENT", HumanConfidenceAbsent, true, "ABSENT"},
		// Any other value is Absent, never High, Medium or Low, with the
		// word kept as sent.
		{"Unknown", HumanConfidenceAbsent, true, "Unknown"},
		{"Highest", HumanConfidenceAbsent, true, "Highest"},
		{"", HumanConfidenceAbsent, true, ""},
		{7, HumanConfidenceAbsent, true, ""},
		{true, HumanConfidenceAbsent, true, ""},
		// A null is no Value at all.
		{nil, HumanConfidenceAbsent, false, ""},
	} {
		body := clientWithFields(clientRedeemedWithoutFactors, map[string]interface{}{
			"humanConfidence": tc.word, "status": "success"})
		h := r.redeem(200, body).HumanConfidence()
		v, ok := h.Value()
		if v != tc.want || ok != tc.hasValue || h.Word() != tc.kept {
			t.Errorf("%#v: Value %v %v, Word %q", tc.word, v, ok, h.Word())
		}
		reason, hasReason := h.NullReason()
		if tc.hasValue && hasReason {
			t.Errorf("%#v: a reason %q beside a Value", tc.word, reason)
		}
		if !tc.hasValue && (!hasReason || reason != NoHumanConfidenceReason) {
			t.Errorf("%#v: NullReason %q %v", tc.word, reason, hasReason)
		}
	}
}

// spec: Where the Value is returned, neither member gives the reason exactly as the specification words it.
func TestRedeem_GivesTheSpecificationsReasonWhereNeitherMemberIsPresent(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	result := r.redeem(200, `{"status":"success","context":"verified","signature":"verified"}`)
	reason, ok := result.HumanConfidence().NullReason()
	want := "No value: the remote server returned no Human Confidence Value. " +
		"Check that the cloud endpoint supports Human Confidence."
	if !ok || reason != want {
		t.Errorf("NullReason = %q, %v", reason, ok)
	}
	if NoHumanConfidenceReason != want {
		t.Errorf("NoHumanConfidenceReason = %q", NoHumanConfidenceReason)
	}
}

// Python test_each_failure_status.
func TestRedeem_ReadsEachFailureStatusWithNoValue(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	for _, a := range clientTodayAndNewAnswers()[3:] {
		var parsed map[string]interface{}
		_ = json.Unmarshal([]byte(a.new), &parsed)
		word := parsed["status"].(string)
		want := map[string]RedemptionOutcome{
			"expired": RedemptionExpired, "replayed": RedemptionReplayed,
			"unreadable": RedemptionUnreadable, "unconfirmed": RedemptionUnconfirmed,
		}[word]
		result := r.redeem(a.status, a.new)
		if result.Redemption() != want || result.RedemptionWord() != word {
			t.Errorf("%s: Redemption %v %q", word, result.Redemption(), result.RedemptionWord())
		}
		// A sealed result that did not redeem has no unsealed result, so no
		// Value and no reason either.
		if result.HumanConfidence() != (HumanConfidence{}) {
			t.Errorf("%s: HumanConfidence %+v", word, result.HumanConfidence())
		}
	}
}

// Python test_an_answer_without_status_is_read_from_context, test_without_status_only_the_five_verdicts_read_as_success.
func TestRedeem_ReadsTheRedemptionFromContextWhereThereIsNoStatus(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	reasons := map[string]RedemptionOutcome{
		"expired": RedemptionExpired, "replayed": RedemptionReplayed,
		"unreadable": RedemptionUnreadable, "unconfirmed": RedemptionUnconfirmed,
	}
	for _, a := range clientTodayAndNewAnswers() {
		var parsed map[string]interface{}
		_ = json.Unmarshal([]byte(a.today), &parsed)
		word := parsed["context"].(string)
		want, isReason := reasons[word]
		if !isReason {
			want = RedemptionSuccess
		}
		result := r.redeem(a.status, a.today)
		if result.Redemption() != want {
			t.Errorf("%s: Redemption %v, want %v", word, result.Redemption(), want)
		}
		// A 503 is read as unconfirmed without reading its body.
		wantWord := ""
		if a.status == 503 {
			wantWord = "unconfirmed"
		}
		if result.RedemptionWord() != wantWord {
			t.Errorf("%s: RedemptionWord %q", word, result.RedemptionWord())
		}
		if _, ok := result.HumanConfidence().Value(); ok {
			t.Errorf("%s: a Value", word)
		}
		// A remote server from before the Value sends no member, and the
		// package says so where the sealed result redeemed.
		reason, ok := result.HumanConfidence().NullReason()
		if want == RedemptionSuccess && (!ok || reason != NoHumanConfidenceReason) {
			t.Errorf("%s: NullReason %q %v", word, reason, ok)
		}
		if want != RedemptionSuccess && ok {
			t.Errorf("%s: NullReason %q for a result that did not redeem", word, reason)
		}
	}
	// The words are read without regard to case, as the Context and
	// Signature words are.
	for _, word := range []string{"verified", "mismatch", "nocontext", "misconfigured", "invaliddate", "Verified", "NoContext"} {
		if got := r.redeem(200, mustJSON(map[string]string{"context": word})).Redemption(); got != RedemptionSuccess {
			t.Errorf("%s: Redemption %v", word, got)
		}
	}
	for word, want := range reasons {
		if got := r.redeem(200, mustJSON(map[string]string{"context": word})).Redemption(); got != want {
			t.Errorf("%s: Redemption %v", word, got)
		}
	}
	// A word outside the five verdicts and the four reasons is never read
	// as a pass. notcheckable is a Context outcome but not a verdict the
	// check reaches, so it is no exception.
	for _, body := range []string{
		`{"context":"somethingnew"}`, `{"context":"success"}`,
		`{"context":"notcheckable"}`, `{"context":"NotCheckable"}`,
		`{"context":"pending"}`, `{}`, `{"status":7}`,
	} {
		if got := r.redeem(200, body).Redemption(); got != RedemptionUnreadable {
			t.Errorf("%s: Redemption %v, want Unreadable", body, got)
		}
	}
}

// Python ObsoleteContextResultTests.test_the_cloud_still_writes_the_obsolete_words_to_context.
func TestRedeem_StillReportsTheFourObsoleteContextOutcomes(t *testing.T) {
	r := newClientRedeemer(t, clientLicense)
	for word, want := range map[string]ContextOutcome{
		"expired": ContextExpired, "replayed": ContextReplayed,
		"unreadable": ContextUnreadable, "unconfirmed": ContextUnconfirmed,
	} {
		status := 200
		if word == "unconfirmed" {
			status = 503
		}
		result := r.redeem(status, mustJSON(map[string]string{"context": word, "status": word}))
		if result.Context() != want || result.ContextWord() != word {
			t.Errorf("%s: Context %v %q", word, result.Context(), result.ContextWord())
		}
	}
}

// The reason there is no Value leaves out what the call sent, and everything
// outside it is as it came.
func TestRedeem_ANullReasonLeavesOutWhatWasSent(t *testing.T) {
	result := newClientRedeemer(t, clientLicense).redeem(200, `{"context":"sealed-result",`+
		`"humanConfidence":null,"humanConfidenceNullReason":"Not #sealed-result# or #ABC123#."}`)
	want := "Not #" + hiddenText + "# or #" + hiddenText + "#."
	if got, ok := result.HumanConfidence().NullReason(); !ok || got != want {
		t.Errorf("the reason is %q, want %q", got, want)
	}
	unconfirmed := newClientRedeemer(t, clientLicense).redeem(503,
		`{"humanConfidenceNullReason":"Not #sealed-result# or #ABC123#."}`)
	if body := unconfirmed.Body(); body != `{"humanConfidenceNullReason":"`+want+`"}` {
		t.Errorf("the body of a 503 is %q", body)
	}
	if result.ContextWord() != "sealed-result" || strings.Contains(result.Body(), "#sealed-result#") {
		t.Errorf("the body is %q", result.Body())
	}
}
