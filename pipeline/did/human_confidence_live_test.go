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

// Live tests of the Human Confidence class library against the 51Degrees
// cloud. A Resource Key with the Bespoke product, read from
// _51DEGREES_RESOURCE_KEY_BESPOKE, gets a sealed result from a server call,
// and the License Key of the same account, read from
// _51DEGREES_LICENSE_KEY_BESPOKE, redeems it. Every test skips, naming the
// variable, where one is not set. The endpoint is read from
// _51DEGREES_CLOUD_ENDPOINT, and is the public cloud where that is not set.
// No failure message holds a key or a sealed result. Every test here costs
// uses against the keys.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/internal/hiding"
)

const (
	hcLiveResourceVariable = "_51DEGREES_RESOURCE_KEY_BESPOKE"
	hcLiveLicenseVariable  = "_51DEGREES_LICENSE_KEY_BESPOKE"

	hcLiveUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) " +
		"AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36"
)

// hcLive holds the keys and a client for the live cloud.
type hcLive struct {
	t        *testing.T
	resource string
	license  string
	client   *HumanConfidenceClient
}

// hcLiveSetting returns the variable's value, or skips the test naming it.
func hcLiveSetting(t *testing.T, name string) string {
	t.Helper()
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		t.Skipf("%s is not set, so this live test is skipped.", name)
	}
	return value
}

func newHCLive(t *testing.T) *hcLive {
	t.Helper()
	l := &hcLive{
		t:        t,
		resource: hcLiveSetting(t, hcLiveResourceVariable),
		license:  hcLiveSetting(t, hcLiveLicenseVariable),
	}
	h, err := NewHumanConfidenceClientBuilder().SetLicenseKey(l.license).Build()
	if err != nil {
		t.Fatal(err)
	}
	l.client = h
	return l
}

// hide returns the text with the keys and the sealed results left out.
func (l *hcLive) hide(text string, sealed ...string) string {
	return hide(text, hiding.New(l.resource, l.license).With(sealed...))
}

// sealed asks the cloud for HumanConfidence with a browser's User-Agent,
// as a server does, and returns the sealed result the answer holds.
func (l *hcLive) sealed() string {
	l.t.Helper()
	resp, err := (&http.Client{Timeout: 30 * time.Second}).PostForm(
		l.client.Endpoint()+url.PathEscape(l.resource)+".json",
		url.Values{
			"user-agent": {hcLiveUserAgent},
			"values":     {"derived.humanconfidence,derived.humanconfidencesource"},
		})
	if err != nil {
		l.t.Fatalf("the server call failed, %s", l.hide(err.Error()))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var answer struct {
		Derived map[string]interface{} `json:"derived"`
	}
	_ = json.Unmarshal(body, &answer)
	sealed, _ := answer.Derived["humanconfidence"].(string)
	if resp.StatusCode != http.StatusOK || sealed == "" {
		l.t.Fatalf("the server call gave HTTP %d and no sealed result, %.300s",
			resp.StatusCode, l.hide(string(body)))
	}
	if _, isValue := humanConfidenceValues[sealed]; isValue {
		l.t.Fatalf("the server call gave the Value %s, not a sealed result", sealed)
	}
	return sealed
}

// redeem redeems the sealed result with the transaction, and fails the test
// on an error, with the keys and the sealed result hidden.
func (l *hcLive) redeem(sealed, transaction string) *HumanConfidenceRedeemResult {
	l.t.Helper()
	r, err := l.client.Redeem(context.Background(), sealed, transaction)
	if err != nil {
		l.t.Fatalf("the redemption failed, %s", l.hide(err.Error(), sealed))
	}
	return r
}

// A sealed result from a server call redeems with the License Key, and
// gives a Value with the source Passive, as no browser tests ran.
func TestLiveHumanConfidenceRedeemsASealedResult(t *testing.T) {
	l := newHCLive(t)
	r := l.redeem(l.sealed(), "")
	if r.Redemption() != RedemptionSuccess {
		t.Fatalf("the outcome is %v, %s", r.Redemption(), l.hide(r.Body()))
	}
	switch r.HumanConfidence() {
	case HumanConfidenceHigh, HumanConfidenceMedium, HumanConfidenceLow:
	default:
		t.Errorf("HumanConfidence is %v", r.HumanConfidence())
	}
	if source, ok := r.HumanConfidenceSource(); !ok || source != HumanConfidenceSourcePassive {
		t.Errorf("HumanConfidenceSource is %v %v, want Passive", source, ok)
	}
	if _, ok := r.VerifiedAt(); !ok {
		t.Error("the answer has no verifiedAt")
	}
	if seconds, ok := r.SecondsSinceVerified(); !ok || seconds < 0 || seconds > 10 {
		t.Errorf("SecondsSinceVerified is %d %v", seconds, ok)
	}
}

// A sealed result made with no transaction does not redeem with one, and
// gives Medium and no source.
func TestLiveHumanConfidenceOtherTransactionIsUnreadable(t *testing.T) {
	l := newHCLive(t)
	r := l.redeem(l.sealed(), "a-transaction-the-page-was-not-given")
	if r.Redemption() != RedemptionUnreadable {
		t.Errorf("the outcome is %v, want Unreadable", r.Redemption())
	}
	hcTestNotRedeemed(t, "another transaction", r)
}

// Text that is not a sealed result is Unreadable, and gives Medium and no
// source.
func TestLiveHumanConfidenceTextThatIsNotSealedIsUnreadable(t *testing.T) {
	l := newHCLive(t)
	r := l.redeem("not-a-sealed-result", "")
	if r.Redemption() != RedemptionUnreadable {
		t.Errorf("the outcome is %v, want Unreadable", r.Redemption())
	}
	hcTestNotRedeemed(t, "not a sealed result", r)
}

// A sealed result redeemed more than 10 seconds after it was made is
// Expired, and gives Medium and no source.
func TestLiveHumanConfidenceLateRedemptionIsExpired(t *testing.T) {
	l := newHCLive(t)
	sealed := l.sealed()
	time.Sleep(12 * time.Second)
	r := l.redeem(sealed, "")
	if r.Redemption() != RedemptionExpired {
		t.Errorf("the outcome is %v, want Expired", r.Redemption())
	}
	hcTestNotRedeemed(t, "a late redemption", r)
	if seconds, ok := r.SecondsSinceVerified(); !ok || seconds <= 10 {
		t.Errorf("SecondsSinceVerified is %d %v", seconds, ok)
	}
}

// A License Key the cloud does not know is an error that holds neither
// that key nor the sealed result, with a nil result that gives Medium.
func TestLiveHumanConfidenceUnknownLicenseKeyIsAnError(t *testing.T) {
	l := newHCLive(t)
	sealed := l.sealed()
	unknown := "not-a-license-key-" + time.Now().UTC().Format("150405")
	h, err := NewHumanConfidenceClientBuilder().SetLicenseKey(unknown).Build()
	if err != nil {
		t.Fatal(err)
	}
	r, err := h.Redeem(context.Background(), sealed, "")
	if !errors.Is(err, ErrResponse) {
		t.Fatalf("the error is %v, want ErrResponse", l.hide(errText(err), sealed))
	}
	var ce *ClientError
	if errors.As(err, &ce) {
		for _, text := range []string{ce.Message, ce.Body} {
			if strings.Contains(text, unknown) || strings.Contains(text, sealed) {
				t.Error("the error holds the License Key or the sealed result")
			}
		}
	}
	hcTestNotRedeemed(t, "an unknown License Key", r)
}

// errText is the error's text, or empty for no error.
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
