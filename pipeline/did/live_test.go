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

// Live tests against the 51Degrees cloud. The Resource Key is read from
// _51DEGREES_RESOURCE_KEY_51DID, and every test skips, naming it, where it
// is not set. The key has to carry the FODid product, and the CloudV5FODiD
// product for the marketing usages. An optional License Key of the same
// account is read from _51DEGREES_LICENSE_KEY_51DID. The endpoint is read
// from _51DEGREES_CLOUD_ENDPOINT by the client itself, and is the public
// cloud where that is not set. Every test here costs uses against the
// Resource Key.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"testing"
	"time"
)

const (
	clientLiveResourceVariable = "_51DEGREES_RESOURCE_KEY_51DID"
	clientLiveLicenseVariable  = "_51DEGREES_LICENSE_KEY_51DID"

	// clientLiveModelTerms is the versioned Model Terms for Marketing
	// document a marketing 51Did is created under, written out rather than
	// read from the package, so the test cannot agree with itself.
	clientLiveModelTerms = "https://m4ow.uk/mtm/2.txt"

	clientLiveChrome = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36" +
		" (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"
	clientLiveSafari = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)" +
		" AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4" +
		" Safari/605.1.15"
)

// clientLiveSnippets is what the 51Degrees client script collects and sends.
var clientLiveSnippets = map[string]string{
	"51D_ScreenPixelsHeight": "1080",
	"51D_ScreenPixelsWidth":  "1920",
	"51D_PixelRatio":         "1",
	"51D_GetHighEntropyValues": "eyJicmFuZHMiOlt7ImJyYW5kIjoiQ2hyb21pdW0iLCJ2ZXJzaW9uIjoiMTQwIn1d" +
		"LCJwbGF0Zm9ybSI6IldpbmRvd3MiLCJwbGF0Zm9ybVZlcnNpb24iOiIxNS4wLjAifQ",
	"51D_ThirdPartyCookiesEnabled": "true",
	"51D_ProfileIds":               "0",
	"51D_IsVisible":                "true",
	"51D_HasWebDriver":             "false",
}

// clientLive is a Client for the live cloud.
type clientLive struct {
	t        *testing.T
	resource string
	license  string
	c        *Client
}

// newClientLive skips the test, naming the variable, where no Resource Key
// is set.
func newClientLive(t *testing.T) *clientLive {
	t.Helper()
	resource := os.Getenv(clientLiveResourceVariable)
	if resource == "" {
		t.Skipf("%s is not set. Set it to a Resource Key with the FODid product, "+
			"and the CloudV5FODiD product for the marketing usages, to run the live tests.",
			clientLiveResourceVariable)
	}
	b := NewClientBuilder().SetResourceKey(resource)
	if license := os.Getenv(clientLiveLicenseVariable); license != "" {
		b.SetLicenseKey(license)
	}
	c, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	return &clientLive{t: t, resource: resource,
		license: os.Getenv(clientLiveLicenseVariable), c: c}
}

// get makes a request to the cloud with the User-Agent given, and returns
// the status and body.
func (l *clientLive) get(method, address, userAgent string) (int, string) {
	l.t.Helper()
	return l.getWith(method, address, userAgent, nil)
}

// getWith is get with the extra request headers given.
func (l *clientLive) getWith(method, address, userAgent string, headers map[string]string) (int, string) {
	l.t.Helper()
	req, err := http.NewRequest(method, address, nil)
	if err != nil {
		l.t.Fatal(err)
	}
	req.Header.Set("User-Agent", userAgent)
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		l.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// fodid returns the fodid member of a json endpoint answer.
func (l *clientLive) fodid(body string) map[string]interface{} {
	l.t.Helper()
	var answer map[string]interface{}
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		l.t.Fatalf("the json endpoint answered with %.300s", body)
	}
	f, _ := answer["fodid"].(map[string]interface{})
	return f
}

// identifiers returns every 51Did the fodid member holds.
func (l *clientLive) identifiers(f map[string]interface{}) []*FodID {
	l.t.Helper()
	var ids []*FodID
	for _, field := range []string{"idprobglobal", "idproblic"} {
		if text, _ := f[field].(string); text != "" {
			id, err := FromBase64(text)
			if err != nil {
				l.t.Fatalf("%s is not a 51Did: %v", field, err)
			}
			ids = append(ids, id)
		}
	}
	return ids
}

func clientLiveNullReason(f map[string]interface{}) string {
	for _, field := range []string{"idprobglobalnullreason", "idproblicnullreason"} {
		if reason, _ := f[field].(string); reason != "" {
			return reason
		}
	}
	return "no reason was given"
}

// create makes a 51Did through the json endpoint for this test's own
// connection. id.usage is required, as without it the service creates none.
func (l *clientLive) create() *FodID {
	l.t.Helper()
	ids, f := l.identifiersFor(url.Values{"id.usage": {"non-marketing"}}, http.MethodPost, UserAgent)
	if len(ids) == 0 {
		l.t.Fatalf("the cloud gave no 51Did for id.usage=non-marketing: %s", clientLiveNullReason(f))
	}
	return ids[len(ids)-1]
}

func (l *clientLive) identifiersFor(query url.Values, method, userAgent string) ([]*FodID, map[string]interface{}) {
	l.t.Helper()
	status, body := l.get(method, l.c.Endpoint()+url.PathEscape(l.resource)+".json?"+query.Encode(), userAgent)
	if status != http.StatusOK {
		l.t.Fatalf("the json endpoint answered %d: %.300s", status, body)
	}
	f := l.fodid(body)
	return l.identifiers(f), f
}

func (l *clientLive) noCreatorContext(detail string) string {
	return fmt.Sprintf("The cloud service at %s %s, so the creator context could not "+
		"be checked. Point _51DEGREES_CLOUD_ENDPOINT at a service that offers it, "+
		"or leave it unset for the 51Degrees cloud.", l.c.Endpoint(), detail)
}

// Python test_created_identifier_verifies_offline_and_through_the_cloud.
func TestLive_ACreatedIdentifierVerifiesOfflineAndThroughTheCloud(t *testing.T) {
	l := newClientLive(t)
	id := l.create()
	ctx := context.Background()
	if _, ok, err := l.c.PublicKeyFor(ctx, id); err != nil || !ok {
		t.Errorf("PublicKeyFor = %v, %v", ok, err)
	}
	if ok, err := l.c.VerifySignature(ctx, id); err != nil || !ok {
		t.Errorf("VerifySignature = %v, %v", ok, err)
	}
	if ok, err := l.c.Verify(ctx, id); err != nil || !ok {
		t.Errorf("Verify = %v, %v", ok, err)
	}
}

// Python test_garbage_result_redeems_as_unreadable.
func TestLive_AGarbageSealedResultRedeemsAsUnreadable(t *testing.T) {
	l := newClientLive(t)
	id := l.create()
	result, err := l.c.Redeem(context.Background(), id, "not-base64url!!", "x")
	if errors.Is(err, ErrNotSupported) {
		t.Fatal(l.noCreatorContext("answered that it does not offer the creator context (" + err.Error() + ")"))
	}
	if err != nil {
		t.Fatal(err)
	}
	if result.StatusCode() != 200 || result.Context() != ContextUnreadable ||
		result.Redemption() != RedemptionUnreadable {
		t.Errorf("StatusCode %d, Context %v, Redemption %v",
			result.StatusCode(), result.Context(), result.Redemption())
	}
}

// spec: Where the Value is returned, VerifyDetailed with a License Key gives a Value or the reason there is none.
func TestLive_VerifyDetailedWithTheLicenseKeyGivesAValueOrAReason(t *testing.T) {
	l := newClientLive(t)
	if !l.c.HasLicenseKey() {
		t.Skipf("%s is not set. Set it to a License Key of the Resource Key's account to run this test.",
			clientLiveLicenseVariable)
	}
	v, err := l.c.VerifyDetailed(context.Background(), l.create())
	if err != nil {
		t.Fatal(err)
	}
	if !v.Valid() {
		t.Error("the created 51Did did not verify")
	}
	_, hasValue := v.HumanConfidence().Value()
	_, hasReason := v.HumanConfidence().NullReason()
	if hasValue == hasReason {
		t.Errorf("value %v, reason %v: want exactly one", hasValue, hasReason)
	}
}

func (l *clientLive) assertAligned(label string, id *FodID, usage Usage, terms string, indirect bool) {
	l.t.Helper()
	if id.Usage() != usage {
		l.t.Errorf("%s: usage %v, want %v", label, id.Usage(), usage)
	}
	if id.UsageIsIndirect() != indirect {
		l.t.Errorf("%s: usage indirect %v, want %v", label, id.UsageIsIndirect(), indirect)
	}
	got, _ := id.Terms()
	if got != terms {
		l.t.Errorf("%s: terms %q, want %q", label, got, terms)
	}
	if id.Type() != IDTypeProbabilistic {
		l.t.Errorf("%s: an idprob value must be a Probabilistic identifier, got %v", label, id.Type())
	}
}

// Python test_every_usage_reads_back_the_terms_and_flags.
func TestLive_EveryUsageReadsBackTheTermsAndFlags(t *testing.T) {
	l := newClientLive(t)
	for _, tc := range []struct {
		name  string
		usage Usage
		terms string
	}{
		{"non-marketing", UsageNonMarketing, ""},
		{"standard", UsageStandard, clientLiveModelTerms},
		{"personalized", UsagePersonalized, clientLiveModelTerms},
	} {
		ids, f := l.identifiersFor(url.Values{"id.usage": {tc.name},
			"values": {"FODiD.IdProbGlobal", "FODiD.IdProbLic"}}, http.MethodPost, UserAgent)
		if len(ids) == 0 {
			t.Errorf("the cloud gave no 51Did for id.usage=%s: %s", tc.name, clientLiveNullReason(f))
		}
		for i, id := range ids {
			l.assertAligned(fmt.Sprintf("%s[%d]", tc.name, i), id, tc.usage, tc.terms, false)
		}
	}
}

// Python test_consent_string_sets_the_usage_is_indirect_bit.
func TestLive_AConsentStringSetsTheUsageIsIndirectBit(t *testing.T) {
	l := newClientLive(t)
	for _, tc := range []struct {
		tcString string
		usage    Usage
		name     string
	}{
		{"AAAAAAAAAAAAAAAAAAAAAAAAAP_w", UsagePersonalized, "personalized"},
		{"AAAAAAAAAAAAAAAAAAAAAAAAAMMg", UsageStandard, "standard"},
	} {
		// No id.usage is sent, as a stated usage wins over a consent string.
		ids, f := l.identifiersFor(url.Values{"tcstring": {tc.tcString},
			"values": {"FODiD.IdProbGlobal", "FODiD.IdProbLic"}}, http.MethodPost, UserAgent)
		if len(ids) == 0 {
			t.Errorf("the cloud gave no 51Did for a consent string granting the %s usage: %s",
				tc.name, clientLiveNullReason(f))
		}
		for i, id := range ids {
			l.assertAligned(fmt.Sprintf("consent/%s[%d]", tc.name, i), id, tc.usage, clientLiveModelTerms, true)
		}
	}
}

// createAsABrowser makes a 51Did the way a page does, sending the snippet
// values with the request and naming the 51Did Properties.
//
// A Resource Key whose Properties include HumanConfidence requests it on
// every call, and where the cloud hands out the browser tests too, the
// page's first answer carries no 51Did. The 51Did comes on a later call
// with the browser test answers, which this test can't make, so it then
// asks with the License Key alone, in the X-51D-License-Key header, which
// requests only the 51Did Properties it names. Python's live test does the
// same.
func (l *clientLive) createAsABrowser() *FodID {
	l.t.Helper()
	q := url.Values{"id.usage": {"standard"},
		"values": {"FODiD.IdProbGlobal", "FODiD.IdProbLic"}}
	for k, v := range clientLiveSnippets {
		q.Set(k, v)
	}
	status, body := l.get(http.MethodGet,
		l.c.Endpoint()+url.PathEscape(l.resource)+".json?"+q.Encode(), clientLiveChrome)
	if status != http.StatusOK {
		l.t.Fatalf("the json endpoint answered %d: %.300s", status, body)
	}
	f := l.fodid(body)
	ids := l.identifiers(f)
	if len(ids) == 0 && clientLiveWaitsForBrowserTests(body) {
		if l.license == "" {
			l.t.Skipf("The 51Did waits for the browser test answers, and %s "+
				"is not set to ask without them.", clientLiveLicenseVariable)
		}
		status, body = l.getWith(http.MethodGet, l.c.Endpoint()+"json?"+q.Encode(),
			clientLiveChrome, map[string]string{"X-51D-License-Key": l.license})
		if status != http.StatusOK {
			l.t.Fatalf("the json endpoint answered the License Key call %d: %.300s",
				status, strings.ReplaceAll(body, l.license, "(hidden)"))
		}
		f = l.fodid(body)
		ids = l.identifiers(f)
	}
	if len(ids) == 0 {
		l.t.Fatalf("the cloud gave no 51Did for a browser shaped request: %s", clientLiveNullReason(f))
	}
	return ids[len(ids)-1]
}

// clientLiveWaitsForBrowserTests reports whether an answer requested
// HumanConfidence, its derived member holding it with a value or without,
// and handed out the browser tests as a non-empty
// browserderived.BrowserTestsJavaScript. Only then does the cloud hold the
// 51Did back.
func clientLiveWaitsForBrowserTests(body string) bool {
	var answer map[string]interface{}
	if json.Unmarshal([]byte(body), &answer) != nil {
		return false
	}
	member := func(parent interface{}, name string) interface{} {
		m, _ := parent.(map[string]interface{})
		for key, value := range m {
			if strings.EqualFold(key, name) {
				return value
			}
		}
		return nil
	}
	derived, _ := member(answer, "derived").(map[string]interface{})
	requested := false
	for key := range derived {
		requested = requested || strings.EqualFold(key, "humanconfidence")
	}
	script, _ := member(member(answer, "browserderived"), "browsertestsjavascript").(string)
	return requested && strings.TrimSpace(script) != ""
}

// verifyContext is step one of the browser check, the call the page makes,
// which answers with a sealed result the page cannot read. sealedResult is
// read, and result only where there is no sealedResult.
func (l *clientLive) verifyContext(id *FodID, userAgent string) string {
	l.t.Helper()
	q := url.Values{"51did": {id.AsBase64()}}
	for k, v := range clientLiveSnippets {
		q.Set(k, v)
	}
	status, body := l.get(http.MethodGet,
		l.c.Endpoint()+"id/verify-context/"+url.PathEscape(l.resource)+"?"+q.Encode(), userAgent)
	if status == http.StatusNotFound {
		l.t.Fatal(l.noCreatorContext("answered 404 from id/verify-context"))
	}
	if status != http.StatusOK {
		l.t.Fatalf("id/verify-context answered %d: %.300s", status, body)
	}
	var answer map[string]interface{}
	_ = json.Unmarshal([]byte(body), &answer)
	if sealed, ok := answer["sealedResult"].(string); ok {
		return sealed
	}
	if sealed, ok := answer["result"].(string); ok {
		return sealed
	}
	l.t.Fatal(l.noCreatorContext("holds no creator context secret, so it answered in the open with " +
		fmt.Sprintf("%.200s", body)))
	return ""
}

// Python BrowserCreatorContextLiveTests.test_a_page_creates_reads_back_verifies_and_redeems.
func TestLive_APageCreatesReadsBackVerifiesAndRedeems(t *testing.T) {
	l := newClientLive(t)
	id := l.createAsABrowser()
	if id.Usage() != UsageStandard || id.Type() != IDTypeProbabilistic {
		t.Errorf("usage %v, type %v", id.Usage(), id.Type())
	}
	ctx := context.Background()
	if ok, err := l.c.VerifySignature(ctx, id); err != nil || !ok {
		t.Errorf("VerifySignature = %v, %v", ok, err)
	}
	if ok, err := l.c.Verify(ctx, id); err != nil || !ok {
		t.Errorf("Verify = %v, %v", ok, err)
	}
	redeemed, err := l.c.Redeem(ctx, id, l.verifyContext(id, clientLiveChrome), "")
	if err != nil {
		t.Fatal(err)
	}
	if !l.c.HasLicenseKey() {
		if redeemed.Context() != ContextUnreadable {
			t.Errorf("without a License Key: Context %v", redeemed.Context())
		}
		return
	}
	if redeemed.Redemption() != RedemptionSuccess || redeemed.Context() != ContextVerified ||
		redeemed.Signature() != SignatureVerified {
		t.Errorf("Redemption %v, Context %v, Signature %v",
			redeemed.Redemption(), redeemed.Context(), redeemed.Signature())
	}
}

// Python BrowserCreatorContextLiveTests.test_another_browser_redeems_as_a_mismatch_naming_every_factor.
func TestLive_AnotherBrowserRedeemsAsAMismatchNamingEveryFactor(t *testing.T) {
	l := newClientLive(t)
	id := l.createAsABrowser()
	redeemed, err := l.c.Redeem(context.Background(), id, l.verifyContext(id, clientLiveSafari), "")
	if err != nil {
		t.Fatal(err)
	}
	if !l.c.HasLicenseKey() {
		if redeemed.Context() != ContextUnreadable {
			t.Errorf("without a License Key: Context %v", redeemed.Context())
		}
		return
	}
	if redeemed.Context() != ContextMismatch {
		t.Errorf("Context %v", redeemed.Context())
	}
	if redeemed.Signature() != SignatureVerified {
		t.Errorf("the identifier is genuine whichever browser presents it: Signature %v", redeemed.Signature())
	}
	factors, ok := redeemed.Factors()
	if !ok {
		t.Fatal("a mismatch says which factors moved")
	}
	var names []string
	for name := range factors {
		names = append(names, name)
	}
	sort.Strings(names)
	want := []string{FactorASN, FactorBrowserIP, FactorBrowserName, FactorBrowserVersion,
		FactorConnectionIP, FactorDevice, FactorPlatformName, FactorPlatformVersion, FactorTransport}
	sort.Strings(want)
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("the service reported %v, not the factors this package documents", names)
	}
	for _, name := range []string{FactorBrowserName, FactorBrowserVersion} {
		if factors[name] != FactorMismatch {
			t.Errorf("%s must differ between the two browsers: %v", name, factors[name])
		}
	}
}
