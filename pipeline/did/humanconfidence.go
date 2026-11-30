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

// Package did redeems sealed results with the cloud service outside a
// Pipeline. It holds the Human Confidence class library, which redeems a
// sealed Human Confidence result with one request to the cloud service's
// hc/redeem endpoint, and the Redemption outcome it reports.
// See https://github.com/51Degrees/specifications/blob/ec5975c/pipeline-specification/features/human-confidence.md#the-human-confidence-class-library
package did

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
)

// RedemptionOutcome says what happened when a sealed result was redeemed.
// See https://github.com/51Degrees/specifications/blob/ec5975c/did-specification/package-surface.md#the-redemption-outcome
type RedemptionOutcome int

// The Redemption outcomes.
const (
	// RedemptionUnreadable is where the cloud service could not read the
	// sealed result with the inputs given, or its answer could not be read.
	RedemptionUnreadable RedemptionOutcome = iota
	// RedemptionSuccess is where the sealed result redeemed.
	RedemptionSuccess
	// RedemptionExpired is where the sealed result was not redeemed in time.
	RedemptionExpired
	// RedemptionReplayed is where the sealed result had already been
	// redeemed.
	RedemptionReplayed
	// RedemptionUnconfirmed is where the cloud service could not complete
	// the redemption.
	RedemptionUnconfirmed
)

// String gives the outcome's name.
func (o RedemptionOutcome) String() string {
	switch o {
	case RedemptionSuccess:
		return "Success"
	case RedemptionExpired:
		return "Expired"
	case RedemptionReplayed:
		return "Replayed"
	case RedemptionUnconfirmed:
		return "Unconfirmed"
	}
	return "Unreadable"
}

// outcomes are the outcomes the cloud service's status words give.
var outcomes = map[string]RedemptionOutcome{
	"success":     RedemptionSuccess,
	"expired":     RedemptionExpired,
	"replayed":    RedemptionReplayed,
	"unreadable":  RedemptionUnreadable,
	"unconfirmed": RedemptionUnconfirmed,
}

// notRedeemed is the HumanConfidence wherever the outcome is not
// RedemptionSuccess. Human Confidence can't be worked out from a sealed
// result that didn't redeem, so it is never High or Low.
const notRedeemed = "Medium"

// HumanConfidenceRedeemResult is what the cloud service gave for a sealed
// result.
type HumanConfidenceRedeemResult struct {
	// Outcome is the Redemption outcome.
	Outcome RedemptionOutcome
	// Status is the status word as the cloud service sent it, empty where it
	// sent none. Where Outcome is RedemptionUnreadable it tells a word the
	// package does not know from the cloud service's own unreadable.
	Status string
	// HumanConfidence is High, Medium or Low. It is Medium wherever Outcome
	// is not RedemptionSuccess.
	HumanConfidence string
	// HumanConfidenceSource is Passive or Active, as the sealed result
	// carries it, where Outcome is RedemptionSuccess, and empty otherwise.
	HumanConfidenceSource string
}

// RedeemPath is the cloud service's redeem endpoint for a sealed Human
// Confidence result, under the cloud endpoint.
const RedeemPath = "hc/redeem"

// HumanConfidenceClientBuilder builds a HumanConfidenceClient.
type HumanConfidenceClientBuilder struct {
	licenseKey string
	endpoint   string
	httpClient *http.Client
	timeout    time.Duration
}

// NewHumanConfidenceClientBuilder creates a HumanConfidenceClientBuilder. The
// cloud endpoint is the _51DEGREES_CLOUD_ENDPOINT environment variable where
// it is set, and otherwise requestengine.DefaultEndpoint. SetEndpoint
// overrides both.
func NewHumanConfidenceClientBuilder() *HumanConfidenceClientBuilder {
	return &HumanConfidenceClientBuilder{timeout: requestengine.DefaultTimeout}
}

// SetLicenseKey sets the License Key of the account the sealed result was
// made for.
func (b *HumanConfidenceClientBuilder) SetLicenseKey(key string) *HumanConfidenceClientBuilder {
	b.licenseKey = key
	return b
}

// SetEndpoint sets the cloud endpoint, being the API base ending /api/v4/.
func (b *HumanConfidenceClientBuilder) SetEndpoint(endpoint string) *HumanConfidenceClientBuilder {
	b.endpoint = endpoint
	return b
}

// SetHTTPClient sets the HTTP client to make the request with. The
// HumanConfidenceClient uses a copy of it that follows no redirect.
func (b *HumanConfidenceClientBuilder) SetHTTPClient(c *http.Client) *HumanConfidenceClientBuilder {
	b.httpClient = c
	return b
}

// SetTimeout sets how long the request may take, where no HTTP client is
// set. It is requestengine.DefaultTimeout by default.
func (b *HumanConfidenceClientBuilder) SetTimeout(d time.Duration) *HumanConfidenceClientBuilder {
	b.timeout = d
	return b
}

// Build creates the HumanConfidenceClient. A License Key that is empty or
// only white space is refused.
func (b *HumanConfidenceClientBuilder) Build() (*HumanConfidenceClient, error) {
	licenseKey := strings.TrimSpace(b.licenseKey)
	if licenseKey == "" {
		return nil, fmt.Errorf("the Human Confidence client needs the License Key " +
			"of the account the sealed result was made for, so set one with SetLicenseKey")
	}
	endpoint := strings.TrimSpace(b.endpoint)
	if endpoint == "" {
		endpoint = strings.TrimSpace(os.Getenv(requestengine.EnvCloudEndpoint))
	}
	if endpoint == "" {
		endpoint = requestengine.DefaultEndpoint
	}
	client := &http.Client{Timeout: b.timeout}
	if b.httpClient != nil {
		copied := *b.httpClient
		client = &copied
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &HumanConfidenceClient{
		licenseKey: licenseKey,
		endpoint:   strings.TrimRight(endpoint, "/") + "/" + RedeemPath,
		httpClient: client,
	}, nil
}

// HumanConfidenceClient redeems sealed Human Confidence results outside a
// Pipeline. It is safe to use from several goroutines at once.
type HumanConfidenceClient struct {
	licenseKey string
	endpoint   string
	httpClient *http.Client
}

// String names the client and its endpoint, and never its License Key.
func (c *HumanConfidenceClient) String() string { return "HumanConfidenceClient(" + c.endpoint + ")" }

// GoString gives the same as String.
func (c *HumanConfidenceClient) GoString() string { return c.String() }

// Redeem redeems sealedResult, exactly as the page sent it, with transaction,
// being the one the page was given, or empty where it was given none. It
// makes one request and never repeats it, as a sealed result redeems once.
//
// It reads the answer where the status code is 200 or 503, reporting a 503
// as RedemptionUnconfirmed whatever its body holds, and a 200 whose body is
// not a JSON object, or holds no status, as RedemptionUnreadable. A success
// whose HumanConfidence is not High, Medium or Low, or whose
// HumanConfidenceSource is not Passive or Active, is RedemptionUnreadable
// too. Wherever the outcome is not RedemptionSuccess, HumanConfidence is
// Medium. For any other status code, a redirect included, and where the
// request does not complete, it returns a *requestengine.CloudRequestError
// and no HumanConfidenceRedeemResult. No error holds the sealed result, the
// License Key or the transaction.
func (c *HumanConfidenceClient) Redeem(sealedResult, transaction string) (*HumanConfidenceRedeemResult, error) {
	form := url.Values{
		"sealedResult": {sealedResult},
		"transaction":  {transaction},
		"license":      {c.licenseKey},
	}
	request, err := http.NewRequest(http.MethodPost, c.endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, requestengine.NewCloudRequestError(fmt.Sprintf(
			"could not make the request to cloud service at '%s'", c.endpoint), nil)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := c.httpClient.Do(request)
	if err != nil {
		// The error names the URL, which holds none of the three, and the
		// cause, such as a timeout. Its text is not kept, so nothing the
		// transport wrote can show them.
		return nil, requestengine.NewCloudRequestError(fmt.Sprintf(
			"the request to cloud service at '%s' did not complete", c.endpoint), nil)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, requestengine.NewCloudResponseError(fmt.Sprintf(
			"the answer from cloud service at '%s' could not be read", c.endpoint),
			response.StatusCode, response.Header)
	}
	switch response.StatusCode {
	case http.StatusOK:
		return readHCRedeemResult(body), nil
	case http.StatusServiceUnavailable:
		return &HumanConfidenceRedeemResult{Outcome: RedemptionUnconfirmed, Status: "unconfirmed",
			HumanConfidence: notRedeemed}, nil
	}
	return nil, statusError(c.endpoint, response)
}

// statusError gives the error for an answer whose status code is not 200 or
// 503. The answer's content is left out, as the request carried a sealed
// result and a transaction, and the answer could hold a part of either.
func statusError(endpoint string, response *http.Response) error {
	status := response.StatusCode
	var message string
	switch {
	case status >= 300 && status < 400:
		message = fmt.Sprintf("Cloud service at '%s' answered with a redirect, status "+
			"code '%d', which is not followed.", endpoint, status)
	case status == http.StatusBadRequest:
		message = fmt.Sprintf("Cloud service at '%s' refused an input, status code "+
			"'%d'. Its content is left out, as the request carried a sealed result.",
			endpoint, status)
	case status == http.StatusNotFound:
		message = fmt.Sprintf("Cloud service at '%s' does not offer Human Confidence "+
			"redemption, status code '%d'.", endpoint, status)
	default:
		message = fmt.Sprintf("Cloud service at '%s' returned status code '%d'. Its "+
			"content is left out, as the request carried a sealed result.", endpoint, status)
	}
	return requestengine.NewCloudResponseError(message, status, response.Header)
}

// readHCRedeemResult reads the body of a 200 answer.
func readHCRedeemResult(body []byte) *HumanConfidenceRedeemResult {
	unreadable := &HumanConfidenceRedeemResult{Outcome: RedemptionUnreadable, HumanConfidence: notRedeemed}
	answer, ok := lowerKeys(body)
	if !ok {
		return unreadable
	}
	var status string
	if json.Unmarshal(answer["status"], &status) != nil {
		return unreadable
	}
	unreadable.Status = status
	outcome, known := outcomes[strings.ToLower(status)]
	if !known {
		return unreadable
	}
	if outcome != RedemptionSuccess {
		return &HumanConfidenceRedeemResult{Outcome: outcome, Status: status, HumanConfidence: notRedeemed}
	}
	var level, source string
	if json.Unmarshal(answer["humanconfidence"], &level) != nil || !redeemedLevel(level) ||
		json.Unmarshal(answer["humanconfidencesource"], &source) != nil ||
		(source != "Passive" && source != "Active") {
		// A success that gives no Value or source can't be used.
		return unreadable
	}
	return &HumanConfidenceRedeemResult{Outcome: RedemptionSuccess, Status: status,
		HumanConfidence: level, HumanConfidenceSource: source}
}

// redeemedLevel reports whether level is one a sealed result redeems to,
// being High, Medium or Low, exactly.
func redeemedLevel(level string) bool {
	return level == "High" || level == "Medium" || level == "Low"
}

// lowerKeys parses raw as a JSON object, with its keys in lower case.
func lowerKeys(raw []byte) (map[string]json.RawMessage, bool) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return nil, false
	}
	out := make(map[string]json.RawMessage, len(object))
	for key, value := range object {
		out[strings.ToLower(key)] = value
	}
	return out, true
}
