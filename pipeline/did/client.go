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
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/internal/hiding"
)

// DefaultEndpoint is the cloud endpoint used where neither WithEndpoint nor
// the _51DEGREES_CLOUD_ENDPOINT environment variable gives one.
const DefaultEndpoint = "https://cloud.51degrees.com/api/v4/"

// EndpointEnvironmentVariable is the environment variable read for the
// cloud endpoint where WithEndpoint gives none.
const EndpointEnvironmentVariable = "_51DEGREES_CLOUD_ENDPOINT"

// DefaultTimeout is how long a call waits for the remote server where
// WithHTTPClient gives no client of the caller's own.
const DefaultTimeout = 30 * time.Second

// UserAgent is sent with every request, so the remote server can tell which
// package called.
const UserAgent = "51degrees-go-did"

// maximumEncodedLength is the longest identifier text the client looks at.
// It guards against obviously malformed input, and says nothing about how
// long a 51Did is, because those lengths belong to the remote server.
const maximumEncodedLength = 4096

// maximumErrorBody is the most of a body an error holds.
const maximumErrorBody = 1000

// licenseKeyHeader is the header VerifyDetailed sends the License Key in,
// as the Rust and Python clients do.
const licenseKeyHeader = "X-51D-License-Key"

// hiddenText is what a value the client never shows reads as in an error.
const hiddenText = "(hidden)"

// The errors a Client returns can be told apart with errors.Is.
var (
	// ErrInvalidArgument is an identifier the client refused before any
	// request, or one the remote server refused with a 400.
	ErrInvalidArgument = errors.New("invalid argument")

	// ErrNotSupported is a remote server that does not offer the creator
	// context, having answered the redeem request with a 404.
	ErrNotSupported = errors.New("the creator context is not offered")

	// ErrRedirect is a remote server that answered with a redirect, which
	// the client never follows.
	ErrRedirect = errors.New("the remote server answered with a redirect")

	// ErrResponse is any other answer that was not the one asked for.
	ErrResponse = errors.New("unexpected answer")
)

// ClientError is the error a Client returns for an answer it could not
// use. No Resource Key, License Key, sealed result or transaction the call
// sent appears in its message or its body.
type ClientError struct {
	kind error

	// Message says what went wrong.
	Message string

	// StatusCode is the HTTP status, or 0 where there was none.
	StatusCode int

	// Body is the answer's body, cut short where it is long, or empty where
	// there was none.
	Body string
}

// Error returns the message.
func (e *ClientError) Error() string { return e.Message }

// Is reports whether the error is of the kind given, being one of
// ErrInvalidArgument, ErrNotSupported, ErrRedirect or ErrResponse.
func (e *ClientError) Is(target error) bool { return target == e.kind }

// Client does what a server needs with a 51Did against the remote server:
// reads the signing keys and verifies signatures with them offline,
// verifies through the remote server, and redeems a sealed creator context
// result. A Client is safe for concurrent use, and one serves a whole
// server.
//
// Every call keeps to the Cloud Request Engine's rules for HTTP requests,
// and so never follows a redirect, whatever credential it carries. See
// https://github.com/51Degrees/specifications/blob/main/did-specification/package-surface.md#calls-to-the-remote-server
type Client struct {
	resourceKey string
	licenseKey  string
	endpoint    string
	origin      string
	http        *http.Client
	now         func() time.Time

	// hidden are the values to hide in an error, being the Resource Key, the
	// License Key and, where it is several keys in one, each of them.
	hidden hiding.Values

	mu          sync.Mutex
	keys        []PublicKey
	fetchedAt   time.Time
	refetchedAt time.Time
	fetches     atomic.Int64
}

// ClientBuilder makes a Client. Start one with NewClientBuilder.
type ClientBuilder struct {
	resourceKey string
	licenseKey  string
	endpoint    string
	origin      string
	httpClient  *http.Client
	timeout     time.Duration
	now         func() time.Time
}

// NewClientBuilder returns a ClientBuilder with nothing set.
func NewClientBuilder() *ClientBuilder { return &ClientBuilder{} }

// SetResourceKey sets the Resource Key, which is required. It travels in
// the route of the key and verify requests and in the body of the redeem
// request.
func (b *ClientBuilder) SetResourceKey(key string) *ClientBuilder {
	b.resourceKey = key
	return b
}

// SetLicenseKey sets a License Key of the same account as the Resource
// Key. It is needed to redeem where the account holds License Keys, and for
// a Human Confidence Value. It is sent in the redeem request's body and in
// VerifyDetailed's X-51D-License-Key header, never in a URL, and never
// appears in an error.
func (b *ClientBuilder) SetLicenseKey(key string) *ClientBuilder {
	b.licenseKey = key
	return b
}

// SetEndpoint sets the cloud endpoint, including its /api/v4/ segment. A
// value without a trailing slash gains one. Where none is set, the
// endpoint is read from _51DEGREES_CLOUD_ENDPOINT, and where that is not
// set, DefaultEndpoint is used.
func (b *ClientBuilder) SetEndpoint(url string) *ClientBuilder {
	b.endpoint = url
	return b
}

// SetCloudRequestOrigin sets the value of the Origin header every request
// sends. Where none is set, no Origin header is sent.
func (b *ClientBuilder) SetCloudRequestOrigin(origin string) *ClientBuilder {
	b.origin = origin
	return b
}

// SetHTTPClient sets the HTTP client the requests are made with. The
// Client uses a copy whose redirect policy refuses every redirect, so the
// one given is not changed. Where the given client has no timeout, the copy
// takes the one SetTimeout sets, or DefaultTimeout.
func (b *ClientBuilder) SetHTTPClient(c *http.Client) *ClientBuilder {
	b.httpClient = c
	return b
}

// SetTimeout sets how long a request waits for the remote server. It is
// DefaultTimeout where none is set. It applies to a client given with
// SetHTTPClient only where that client has no timeout of its own.
func (b *ClientBuilder) SetTimeout(d time.Duration) *ClientBuilder {
	b.timeout = d
	return b
}

// setClock sets the clock the key cache measures its age by, for tests.
func (b *ClientBuilder) setClock(now func() time.Time) *ClientBuilder {
	b.now = now
	return b
}

// String shows the endpoint.
func (b ClientBuilder) String() string {
	return "ClientBuilder{endpoint: " + hide(b.endpoint,
		hiddenIn(b.licenseKey, b.resourceKey)) + "}"
}

// GoString shows the endpoint.
func (b ClientBuilder) GoString() string { return b.String() }

// Build returns a Client, or an ErrInvalidArgument error where no Resource
// Key is set.
func (b *ClientBuilder) Build() (*Client, error) {
	if strings.TrimSpace(b.resourceKey) == "" {
		return nil, &ClientError{
			kind:    ErrInvalidArgument,
			Message: "a Resource Key is required",
		}
	}
	return b.build(), nil
}

// build returns a Client with the endpoint, timeout and redirect rules set,
// whatever keys the builder holds.
func (b *ClientBuilder) build() *Client {
	c := &Client{
		resourceKey: b.resourceKey,
		licenseKey:  b.licenseKey,
		endpoint:    b.endpoint,
		origin:      b.origin,
		now:         b.now,
		hidden:      hiddenIn(b.licenseKey, b.resourceKey),
	}
	if c.now == nil {
		c.now = func() time.Time { return time.Now().UTC() }
	}
	timeout := b.timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if b.httpClient != nil {
		copied := *b.httpClient
		if copied.Timeout == 0 {
			copied.Timeout = timeout
		}
		c.http = &copied
	} else {
		c.http = &http.Client{Timeout: timeout}
	}
	if c.endpoint == "" {
		c.endpoint = os.Getenv(EndpointEnvironmentVariable)
	}
	if c.endpoint == "" {
		c.endpoint = DefaultEndpoint
	}
	c.endpoint = strings.TrimRight(c.endpoint, "/") + "/"
	// A redirect is never followed, whatever credential the request
	// carries. The answer is returned as it is and read as a failure.
	c.http.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return c
}

// String shows the endpoint.
func (c *Client) String() string {
	return "Client{endpoint: " + hide(c.endpoint, c.hidden) + "}"
}

// GoString shows the endpoint.
func (c *Client) GoString() string { return c.String() }

// Endpoint returns the cloud endpoint every request is built on.
func (c *Client) Endpoint() string { return c.endpoint }

// ResourceKey returns the Resource Key the requests carry.
func (c *Client) ResourceKey() string { return c.resourceKey }

// HasLicenseKey reports whether the Client was given a License Key.
func (c *Client) HasLicenseKey() bool { return c.licenseKey != "" }

// Verification is the answer to verifying a 51Did through the remote
// server.
type Verification struct {
	valid           bool
	humanConfidence HumanConfidence
}

// Valid reports whether the remote server verified the signature.
func (v *Verification) Valid() bool { return v.valid }

// HumanConfidence returns the Human Confidence Value the 51Did carries, or
// the reason the answer held none.
func (v *Verification) HumanConfidence() HumanConfidence {
	return v.humanConfidence
}

// Verify checks the identifier's signature through the remote server's
// verify endpoint, which needs no License Key. It sends none, so the answer
// carries no Human Confidence Value. Use VerifyDetailed for that.
func (c *Client) Verify(ctx context.Context, id *FodID) (bool, error) {
	v, err := c.verify(ctx, id, false)
	if err != nil {
		return false, err
	}
	return v.valid, nil
}

// VerifyDetailed checks the identifier's signature through the remote
// server, and returns the Human Confidence Value it carries. The request is
// the GET that Verify makes. Where the Client holds a License Key, it goes in
// the X-51D-License-Key header, so it never reaches a URL.
func (c *Client) VerifyDetailed(ctx context.Context, id *FodID) (*Verification, error) {
	return c.verify(ctx, id, true)
}

func (c *Client) verify(ctx context.Context, id *FodID, withLicense bool) (*Verification, error) {
	if id == nil {
		return nil, &ClientError{
			kind:    ErrInvalidArgument,
			Message: "a 51Did is required",
		}
	}
	text := id.AsBase64URL()
	// The identifier goes under both names, so the request works with a
	// remote server that reads either.
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		c.endpoint+"id/verify/"+url.PathEscape(c.resourceKey)+
			"?51did="+url.QueryEscape(text)+"&owid="+url.QueryEscape(text),
		nil)
	if err != nil {
		return nil, c.hidden.Error(err, hiddenMask)
	}
	if withLicense && c.licenseKey != "" {
		req.Header.Set(licenseKeyHeader, c.licenseKey)
	}
	status, body, err := c.send(req)
	if err != nil {
		return nil, err
	}
	var hidden []string
	var parsed map[string]interface{}
	_ = json.Unmarshal([]byte(c.withoutLicenseKey(body)), &parsed)
	valid, hasValid := parsed["valid"].(bool)
	switch {
	case status == http.StatusOK && hasValid:
		return &Verification{
			valid:           valid,
			humanConfidence: humanConfidenceFrom(parsed, valid),
		}, nil
	case status == http.StatusBadRequest && hasValid:
		// The remote server answers a signature that fails with a 400
		// holding valid false, so a 400 is invalid whatever valid says.
		return &Verification{}, nil
	case status == http.StatusBadRequest && parsed["errors"] != nil:
		return nil, c.failure(ErrInvalidArgument, status, body,
			errorsText(body), hidden)
	}
	return nil, c.failure(ErrResponse, status, body, fmt.Sprintf(
		"Cloud service at '%s' returned status code '%d'",
		c.endpoint+"id/verify", status), hidden)
}

// Redeem redeems a sealed creator context result for the 51Did it was made
// for, with one POST request to id/redeem, as
// https://github.com/51Degrees/specifications/blob/main/did-specification/package-surface.md#a-sealed-creator-context-result
// sets out. The sealed result goes exactly as the caller received it. The
// transaction is the one the check was asked for with, or empty where there
// was none, and the Client never makes one of its own. Every input goes in
// the request body, under its current name and its obsolete one, so the
// call works with a remote server that reads only the obsolete names.
//
// A 200 or a 503 answer gives a RedeemResult, a 503 always being
// RedemptionUnconfirmed. The request is made once and never repeated,
// because a sealed result redeems once. Any other answer, or a request that
// did not complete, gives an error and no result.
func (c *Client) Redeem(
	ctx context.Context,
	id *FodID,
	sealedResult string,
	transaction string) (*RedeemResult, error) {
	if id == nil {
		return nil, &ClientError{
			kind:    ErrInvalidArgument,
			Message: "a 51Did is required",
		}
	}
	form := url.Values{}
	form.Set("51did", id.AsBase64URL())
	form.Set("sealedResult", sealedResult)
	form.Set("result", sealedResult)
	form.Set("transaction", transaction)
	form.Set("challenge", transaction)
	form.Set("resource", c.resourceKey)
	if c.licenseKey != "" {
		form.Set("license", c.licenseKey)
	}
	req, err := c.newFormRequest(ctx, "id/redeem", form)
	if err != nil {
		return nil, err
	}
	status, body, err := c.send(req, sealedResult, transaction)
	if err != nil {
		return nil, err
	}
	switch status {
	case http.StatusOK, http.StatusServiceUnavailable:
		return redeemResultFrom(status,
			c.withoutSent(body, sealedResult, transaction)), nil
	}
	hidden := []string{sealedResult, transaction}
	switch status {
	case http.StatusBadRequest:
		return nil, c.failure(ErrInvalidArgument, status, body,
			errorsText(body), hidden)
	case http.StatusNotFound:
		return nil, c.failure(ErrNotSupported, status, body, fmt.Sprintf(
			"the remote server at '%s' does not offer the creator context",
			c.endpoint+"id/redeem"), hidden)
	}
	return nil, c.failure(ErrResponse, status, body, fmt.Sprintf(
		"Cloud service at '%s' returned status code '%d'",
		c.endpoint+"id/redeem", status), hidden)
}

// newFormRequest makes a POST request to the path under the endpoint with
// the form as its body.
func (c *Client) newFormRequest(
	ctx context.Context,
	path string,
	form url.Values) (*http.Request, error) {
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		c.endpoint+path,
		strings.NewReader(form.Encode()))
	if err != nil {
		return nil, c.hidden.Error(err, hiddenMask)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req, nil
}

// send makes the request and returns the status code and the body,
// whatever the status. A redirect is returned as an ErrRedirect failure
// that names the endpoint and the status code and shows no credential. A
// request that did not complete returns the transport's error, with the
// Resource Key, the License Key, and each of hidden replaced in its message, and
// errors.As finds the transport's own error as it was.
func (c *Client) send(req *http.Request, hidden ...string) (
	int, string, error) {
	secrets := c.hidden.With(hidden...)
	req.Header.Set("User-Agent", UserAgent)
	if c.origin != "" {
		req.Header.Set("Origin", c.origin)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, "", secrets.Error(err, hiddenMask)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, "", secrets.Error(err, hiddenMask)
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		// The address is named without its query, and the redirect's
		// Location is never repeated, so no credential reaches the message.
		address := *req.URL
		address.RawQuery = ""
		address.User = nil
		return 0, "", &ClientError{
			kind: ErrRedirect,
			Message: fmt.Sprintf(
				"Cloud service at '%s' returned status code '%d', a "+
					"redirect, which is not followed",
				hide(address.String(), secrets),
				resp.StatusCode),
			StatusCode: resp.StatusCode,
		}
	}
	return resp.StatusCode, string(b), nil
}

// failure builds the error for an answer, with the Resource Key, the
// License Key and the values given hidden in its message and body. The
// remote server can repeat a key it was sent, for example in a message that
// says it could not read it.
func (c *Client) failure(
	kind error,
	status int,
	body string,
	message string,
	hidden []string) error {
	secrets := c.hidden.With(hidden...)
	body = hide(body, secrets)
	if len(body) > maximumErrorBody {
		body = body[:maximumErrorBody] + "..."
	}
	message = hide(message, secrets)
	if kind == ErrResponse && body != "" {
		message += " with content " + body
	}
	return &ClientError{
		kind:       kind,
		Message:    message,
		StatusCode: status,
		Body:       body,
	}
}

// withoutLicenseKey returns an answer that worked with the License Key
// hidden in it, for every value, reason, and body read from it.
func (c *Client) withoutLicenseKey(body string) string {
	return hiding.New(hiding.LicenseKeys(c.licenseKey)...).
		ReplaceInJSON(body, hiddenMask)
}

// withoutSent returns what withoutLicenseKey does, with what the call sent
// hidden in each null reason. Everything else is as it came.
func (c *Client) withoutSent(body string, sent ...string) string {
	return hiding.New(hiding.LicenseKeys(c.licenseKey)...).With(sent...).
		ReplaceInReasons(c.withoutLicenseKey(body), hiddenMask)
}

// errorsText joins the entries of the body's errors member, or returns the
// body where there is none. A number keeps the digits it was written with.
func errorsText(body string) string {
	var parsed map[string]interface{}
	reader := json.NewDecoder(strings.NewReader(body))
	reader.UseNumber()
	_ = reader.Decode(&parsed)
	entries, ok := parsed["errors"].([]interface{})
	if !ok || len(entries) == 0 {
		return body
	}
	parts := make([]string, 0, len(entries))
	for _, entry := range entries {
		parts = append(parts, fmt.Sprint(entry))
	}
	return strings.Join(parts, " ")
}

// hide returns the text with each value left out, in any letter case, and in
// its plain, URL encoded, and JSON escaped forms. A match of another value that
// overlaps the License Key is not left out.
func hide(text string, secrets hiding.Values) string {
	return secrets.Replace(text, hiddenMask)
}

// hiddenIn gives the values to hide in an error, being the License Key and,
// where it is several keys in one, each of them, and the Resource Key.
func hiddenIn(licenseKey, resourceKey string) hiding.Values {
	return hiding.New(hiding.LicenseKeys(licenseKey)...).With(resourceKey)
}

// hiddenMask gives what a hidden value reads as.
func hiddenMask(string) string { return hiddenText }
