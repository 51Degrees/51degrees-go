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

// The Human Confidence class library redeems a sealed Human Confidence
// result outside a Pipeline, as Client.Redeem redeems a sealed creator
// context result. See
// https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/human-confidence.md#the-human-confidence-class-library

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// humanConfidenceRedeemPath is the route under the cloud endpoint a sealed
// Human Confidence result is redeemed at.
const humanConfidenceRedeemPath = "hc/redeem"

// HumanConfidenceSource says how HumanConfidence was worked out, as a
// sealed result that redeemed carries it.
type HumanConfidenceSource int

const (
	// HumanConfidenceSourcePassive is a Value worked out from the request
	// alone.
	HumanConfidenceSourcePassive HumanConfidenceSource = iota + 1

	// HumanConfidenceSourceActive is a Value worked out with the answers
	// to the 51Degrees browser tests as well.
	HumanConfidenceSourceActive
)

// String returns the word the remote server uses for the source, being
// Passive or Active.
func (s HumanConfidenceSource) String() string {
	switch s {
	case HumanConfidenceSourcePassive:
		return "Passive"
	case HumanConfidenceSourceActive:
		return "Active"
	default:
		return fmt.Sprintf("HumanConfidenceSource(%d)", int(s))
	}
}

// HumanConfidenceClient redeems a sealed Human Confidence result against the
// remote server, outside a Pipeline. A server whose page sent it a sealed
// result, with the transaction it gave that page, redeems it here with the
// account's License Key. Through a Pipeline the Cloud Request Engine
// redeems it instead, and gives the two Properties.
//
// It shares the Client's transport, errors and RedemptionOutcome. Every
// input travels in a POST form body, and none in the URL. No call follows
// a redirect, and no error holds the License Key, the sealed result or the
// transaction. A HumanConfidenceClient is safe for concurrent use, and one
// serves a whole server.
type HumanConfidenceClient struct {
	c *Client
}

// HumanConfidenceClientBuilder makes a HumanConfidenceClient. Start one with
// NewHumanConfidenceClientBuilder.
type HumanConfidenceClientBuilder struct {
	b ClientBuilder
}

// NewHumanConfidenceClientBuilder returns a HumanConfidenceClientBuilder
// with nothing set.
func NewHumanConfidenceClientBuilder() *HumanConfidenceClientBuilder {
	return &HumanConfidenceClientBuilder{}
}

// SetLicenseKey sets the License Key of the account the sealed result was
// made for, which is required. It stays on the server, travels only in the
// redeem request's body, and never appears in an error.
func (b *HumanConfidenceClientBuilder) SetLicenseKey(
	key string) *HumanConfidenceClientBuilder {
	b.b.SetLicenseKey(key)
	return b
}

// SetEndpoint sets the cloud endpoint, as ClientBuilder.SetEndpoint does.
// Where none is set, it is read from _51DEGREES_CLOUD_ENDPOINT, and where
// that is not set, DefaultEndpoint is used.
func (b *HumanConfidenceClientBuilder) SetEndpoint(
	url string) *HumanConfidenceClientBuilder {
	b.b.SetEndpoint(url)
	return b
}

// SetCloudRequestOrigin sets the value of the Origin header the request
// sends, as ClientBuilder.SetCloudRequestOrigin does.
func (b *HumanConfidenceClientBuilder) SetCloudRequestOrigin(
	origin string) *HumanConfidenceClientBuilder {
	b.b.SetCloudRequestOrigin(origin)
	return b
}

// SetHTTPClient sets the HTTP client the request is made with, as
// ClientBuilder.SetHTTPClient does. The one given is not changed.
func (b *HumanConfidenceClientBuilder) SetHTTPClient(
	c *http.Client) *HumanConfidenceClientBuilder {
	b.b.SetHTTPClient(c)
	return b
}

// SetTimeout sets how long the request waits for the remote server, as
// ClientBuilder.SetTimeout does. It is DefaultTimeout where none is set.
func (b *HumanConfidenceClientBuilder) SetTimeout(
	d time.Duration) *HumanConfidenceClientBuilder {
	b.b.SetTimeout(d)
	return b
}

// String shows the endpoint.
func (b HumanConfidenceClientBuilder) String() string {
	return "HumanConfidence" + b.b.String()
}

// GoString shows the endpoint.
func (b HumanConfidenceClientBuilder) GoString() string { return b.String() }

// Build returns a HumanConfidenceClient, or an ErrInvalidArgument error
// where no License Key is set.
func (b *HumanConfidenceClientBuilder) Build() (*HumanConfidenceClient, error) {
	if strings.TrimSpace(b.b.licenseKey) == "" {
		return nil, &ClientError{
			kind:    ErrInvalidArgument,
			Message: "a License Key is required",
		}
	}
	// The Client holds no Resource Key, as hc/redeem takes none, and has
	// the same endpoint, timeout and redirect rules as a 51Did Client.
	return &HumanConfidenceClient{c: b.b.build()}, nil
}

// String shows the endpoint.
func (h *HumanConfidenceClient) String() string {
	return "HumanConfidence" + h.c.String()
}

// GoString shows the endpoint.
func (h *HumanConfidenceClient) GoString() string { return h.String() }

// Endpoint returns the cloud endpoint the request is built on.
func (h *HumanConfidenceClient) Endpoint() string { return h.c.endpoint }

// Redeem redeems a sealed Human Confidence result with one POST request to
// hc/redeem. The sealed result goes exactly as the page sent it, as
// sealedResult. The transaction is the one the server gave the page, or
// empty where it gave none, and the client never makes one of its own. The
// License Key goes as license.
//
// A 200 or a 503 answer gives a HumanConfidenceRedeemResult, a 503 always
// being RedemptionUnconfirmed. The request is made once and never
// repeated, because a sealed result redeems once. A sealed result that is
// empty is refused with ErrInvalidArgument before any request. Any other
// answer, or a request that did not complete, gives an error and a nil
// result, whose HumanConfidence is Medium and which has no source, so a
// caller that reads the value either way counts the visitor as Medium.
func (h *HumanConfidenceClient) Redeem(
	ctx context.Context,
	sealedResult string,
	transaction string) (*HumanConfidenceRedeemResult, error) {
	if strings.TrimSpace(sealedResult) == "" {
		return nil, &ClientError{
			kind:    ErrInvalidArgument,
			Message: "a sealed result is required",
		}
	}
	form := url.Values{}
	form.Set("sealedResult", sealedResult)
	form.Set("transaction", transaction)
	form.Set("license", h.c.licenseKey)
	req, err := h.c.newFormRequest(ctx, humanConfidenceRedeemPath, form)
	if err != nil {
		return nil, err
	}
	status, body, err := h.c.send(req, sealedResult, transaction)
	if err != nil {
		return nil, err
	}
	switch status {
	case http.StatusOK, http.StatusServiceUnavailable:
		return humanConfidenceRedeemResultFrom(
			status, h.c.withoutSent(body, sealedResult, transaction)), nil
	}
	hidden := []string{sealedResult, transaction}
	switch status {
	case http.StatusBadRequest:
		return nil, h.c.failure(ErrInvalidArgument, status, body,
			errorsText(body), hidden)
	case http.StatusNotFound:
		return nil, h.c.failure(ErrNotSupported, status, body, fmt.Sprintf(
			"the remote server at '%s' does not offer %s",
			h.c.endpoint+humanConfidenceRedeemPath,
			humanConfidenceRedeemPath), hidden)
	}
	return nil, h.c.failure(ErrResponse, status, body, fmt.Sprintf(
		"Cloud service at '%s' returned status code '%d'",
		h.c.endpoint+humanConfidenceRedeemPath, status), hidden)
}

// HumanConfidenceRedeemResult is the answer to redeeming a sealed Human
// Confidence result. Read Redemption first. Only RedemptionSuccess carries
// the Value the sealed result holds, and its source. Every other outcome
// gives HumanConfidence Medium and no source.
//
// Redeem returns a nil result with every error, and HumanConfidence and
// HumanConfidenceSource can be read from it, giving Medium and no source.
// A nil result has no outcome, so the other methods are for a result that
// came without an error.
type HumanConfidenceRedeemResult struct {
	statusCode      int
	body            string
	redemption      RedemptionOutcome
	redemptionWord  string
	humanConfidence HumanConfidenceValue
	source          HumanConfidenceSource
	verifiedAt      time.Time
	hasVerifiedAt   bool
	seconds         int
	hasSeconds      bool
}

// StatusCode returns the HTTP status the remote server answered with, being
// 200 or 503.
func (r *HumanConfidenceRedeemResult) StatusCode() int { return r.statusCode }

// Body returns the answer's body as received, except that the License Key is
// hidden in it, and what the call sent is hidden in each null reason.
func (r *HumanConfidenceRedeemResult) Body() string { return r.body }

// Redemption returns what happened to the sealed result.
func (r *HumanConfidenceRedeemResult) Redemption() RedemptionOutcome {
	return r.redemption
}

// RedemptionWord returns the status word exactly as the remote server sent
// it, so that a word this package reads as Unreadable is still visible. It
// is empty where the answer held none, and unconfirmed for a 503.
func (r *HumanConfidenceRedeemResult) RedemptionWord() string {
	return r.redemptionWord
}

// HumanConfidence returns the Value the sealed result holds, being High,
// Medium or Low, where Redemption is RedemptionSuccess. It is Medium for
// every other outcome and for a nil result, and never Absent.
func (r *HumanConfidenceRedeemResult) HumanConfidence() HumanConfidenceValue {
	if r == nil || r.redemption != RedemptionSuccess {
		return HumanConfidenceMedium
	}
	return r.humanConfidence
}

// HumanConfidenceSource returns how the Value was worked out, being
// Passive or Active as the sealed result carries it, where Redemption is
// RedemptionSuccess, and false for every other outcome and for a nil
// result.
func (r *HumanConfidenceRedeemResult) HumanConfidenceSource() (
	HumanConfidenceSource, bool) {
	if r == nil || r.redemption != RedemptionSuccess {
		return 0, false
	}
	return r.source, true
}

// VerifiedAt returns when the browser tests' result was sealed, and false
// where the answer did not say.
func (r *HumanConfidenceRedeemResult) VerifiedAt() (time.Time, bool) {
	return r.verifiedAt, r.hasVerifiedAt
}

// SecondsSinceVerified returns the whole seconds between the sealing and
// this redemption by the remote server's clock, and false where the answer
// did not say.
func (r *HumanConfidenceRedeemResult) SecondsSinceVerified() (int, bool) {
	return r.seconds, r.hasSeconds
}

// humanConfidenceValues are the Values a sealed result that redeemed holds,
// matched exactly, as the remote server writes them.
var humanConfidenceValues = map[string]HumanConfidenceValue{
	"High":   HumanConfidenceHigh,
	"Medium": HumanConfidenceMedium,
	"Low":    HumanConfidenceLow,
}

// humanConfidenceSources are the sources a sealed result that redeemed
// carries, matched exactly, as the remote server writes them.
var humanConfidenceSources = map[string]HumanConfidenceSource{
	"Passive": HumanConfidenceSourcePassive,
	"Active":  HumanConfidenceSourceActive,
}

// humanConfidenceRedeemResultFrom reads an answer whose status code is 200
// or 503, as
// https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/human-confidence.md#the-human-confidence-class-library
// sets out.
func humanConfidenceRedeemResultFrom(
	statusCode int,
	body string) *HumanConfidenceRedeemResult {
	r := &HumanConfidenceRedeemResult{
		statusCode: statusCode,
		body:       body,
		redemption: RedemptionUnreadable,
	}
	if statusCode == http.StatusServiceUnavailable {
		// Unconfirmed whatever the body holds, and nothing else is read
		// from it, so a body shaped like a redeemed result gives no Value.
		r.redemption = RedemptionUnconfirmed
		r.redemptionWord = "unconfirmed"
		return r
	}
	var parsed map[string]interface{}
	if json.Unmarshal([]byte(body), &parsed) != nil || parsed == nil {
		return r
	}
	word, ok := parsed["status"].(string)
	if !ok {
		return r
	}
	r.redemptionWord = word
	r.redemption = redemptionOf(word)
	if text, ok := parsed["verifiedAt"].(string); ok {
		if t, err := time.Parse(time.RFC3339Nano, text); err == nil {
			r.verifiedAt = t.UTC()
			r.hasVerifiedAt = true
		}
	}
	if seconds, ok := parsed["secondsSinceVerified"].(float64); ok {
		r.seconds = int(seconds)
		r.hasSeconds = true
	}
	if r.redemption != RedemptionSuccess {
		return r
	}
	// A success whose Value or source this package does not know is
	// Unreadable, so an answer it cannot read never reads as a pass.
	valueWord, _ := parsed["humanConfidence"].(string)
	sourceWord, _ := parsed["humanConfidenceSource"].(string)
	value, hasValue := humanConfidenceValues[valueWord]
	source, hasSource := humanConfidenceSources[sourceWord]
	if !hasValue || !hasSource {
		r.redemption = RedemptionUnreadable
		return r
	}
	r.humanConfidence = value
	r.source = source
	return r
}
