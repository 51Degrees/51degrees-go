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

// Package requestengine implements the Cloud Request Engine, which makes a
// single HTTP call to a remote 51Degrees cloud service per Flow Data and exposes
// the raw JSON response for downstream Cloud Aspect Engines to deserialize.
//
// See https://github.com/51Degrees/specifications/blob/e89679e/pipeline-specification/pipeline-elements/cloud-request-engine.md
package requestengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines/cache"
	"github.com/51Degrees/51degrees-go/pipeline/v4/internal/errortext"
	"github.com/51Degrees/51degrees-go/pipeline/v4/internal/hiding"
)

// DataKey is the Element Data key under which the Cloud Request Engine stores
// its result.
const DataKey = "cloud-response"

// JSONResponseProperty is the Property name holding the raw JSON response body.
const JSONResponseProperty = "json-response"

// Default endpoint configuration.
const (
	DefaultEndpoint      = "https://cloud.51degrees.com/api/v4/"
	DefaultTimeout       = 2 * time.Second
	DefaultFailures      = 10
	DefaultFailureWindow = 100 * time.Second
	DefaultRecovery      = 60 * time.Second
	// DefaultRecoveryMultiplier of 1.0 keeps the recovery duration fixed. Set a
	// value greater than 1 to grow it exponentially after consecutive trips.
	DefaultRecoveryMultiplier = 1.0
	// DefaultMaxRecovery of 0 leaves the exponentially grown recovery duration
	// uncapped.
	DefaultMaxRecovery = 0 * time.Second
)

// CloudRequestData is the Aspect Data produced by the Cloud Request Engine.
// Its json-response is a lazy property whose task is the HTTP request the
// engine started while it processed. Every read of json-response waits for
// that request.
// See https://github.com/51Degrees/specifications/blob/d79bbe3b2aef86273570742f6b660f29bfe72816/pipeline-specification/pipeline-elements/cloud-request-engine.md?plain=1#L200-L202
type CloudRequestData struct {
	*engines.BaseAspectData
	// failed is set where the engine sent no request for the Flow Data, or
	// could not start one.
	failed bool
	// notRedeemed says what became of a sealed Human Confidence result the
	// Flow Data carries. It's empty where the request sent the sealed
	// result, or where there was none, and otherwise the message
	// HumanConfidenceSource gives for why it wasn't redeemed.
	notRedeemed string
	// valuesToHide holds the sealed result and the transaction of the Flow
	// Data, sent or not.
	valuesToHide []string
	// others holds the same of another Cloud Request Engine in the
	// Pipeline, whose Element Data this one's place holds.
	others atomic.Pointer[[]string]
	// task is the request, nil where the engine failed before starting one.
	task *requestTask
	// fd is the Flow Data the data is held in, so that the first reader to
	// meet a failed request while it is processed can add the error to it.
	fd atomic.Pointer[flowDataRef]
}

// flowDataRef holds a Flow Data, so that it can be kept atomically.
type flowDataRef struct{ core.FlowData }

// requestTask is a request the engine started. done is closed once body or
// err is set, and neither changes after that.
type requestTask struct {
	engine *CloudRequestEngine
	done   chan struct{}
	body   string
	err    error
	// recorded is set by the first reader to meet err.
	recorded atomic.Bool
}

func newCloudRequestData() *CloudRequestData {
	return &CloudRequestData{BaseAspectData: engines.NewBaseAspectData()}
}

// AddedToFlowData keeps the Flow Data the data is held in, then does what
// Aspect Data does.
func (d *CloudRequestData) AddedToFlowData(fd core.FlowData, key string, data core.ElementData) {
	d.fd.CompareAndSwap(nil, &flowDataRef{fd})
	d.BaseAspectData.AddedToFlowData(fd, key, data)
}

// Response waits for the request and gives the raw JSON response body, or
// the error the request failed with. The first reader to meet a failure
// while the Flow Data is processed adds it once to the Flow Data's errors as
// an error of the Cloud Request Engine. A failure met once processing has
// finished reaches only the reader, because adding it then would be a late
// write.
// See https://github.com/51Degrees/specifications/blob/d79bbe3b2aef86273570742f6b660f29bfe72816/pipeline-specification/pipeline-elements/cloud-request-engine.md?plain=1#L364-L382
func (d *CloudRequestData) Response() (string, error) {
	if d.Closed() {
		return "", fmt.Errorf("cannot get '%s': %w", JSONResponseProperty, core.ErrElementDataClosed)
	}
	t := d.task
	if t == nil {
		if d.failed {
			return "", core.NewDataError("the cloud request failed or was not sent")
		}
		v, err := d.BaseAspectData.Get(JSONResponseProperty)
		s, _ := v.(string)
		return s, err
	}
	<-t.done
	if t.err != nil && t.recorded.CompareAndSwap(false, true) {
		if ref := d.fd.Load(); ref != nil && !core.ProcessingFinished(ref.FlowData) {
			ref.AddError(t.err, t.engine)
		}
	}
	return t.body, t.err
}

// Failed reports whether the Cloud Request Engine has no response for this
// Flow Data, because the request failed or wasn't sent, waiting for a
// request that was sent to finish. It lets a downstream Cloud Aspect Engine
// tell this apart from a Pipeline with no Cloud Request Engine, so a missing
// Property can be reported as a failed cloud request.
func (d *CloudRequestData) Failed() bool {
	if d.failed {
		return true
	}
	if d.task == nil {
		return false
	}
	_, err := d.Response()
	return err != nil
}

// JSONResponse returns the raw JSON response body, waiting for the request,
// or an empty string where the request failed.
func (d *CloudRequestData) JSONResponse() string {
	s, _ := d.Response()
	return s
}

// Get returns the value of a Property by name. A read of json-response waits
// for the request, and gives its error where it failed.
func (d *CloudRequestData) Get(propertyName string) (any, error) {
	if d.task != nil && strings.EqualFold(propertyName, JSONResponseProperty) {
		s, err := d.Response()
		if err != nil {
			return nil, err
		}
		return s, nil
	}
	return d.BaseAspectData.Get(propertyName)
}

// AsMap returns every Property value, json-response included once the
// request has answered, waiting for it.
func (d *CloudRequestData) AsMap() map[string]any {
	m := d.BaseAspectData.AsMap()
	if d.task != nil {
		if s, err := d.Response(); err == nil {
			m[JSONResponseProperty] = s
		}
	}
	return m
}

// PropertyMeta describes a single Property as reported by the accessible
// properties endpoint.
type PropertyMeta struct {
	// Name is the name of the Property.
	Name string `json:"Name"`
	// Type is the data type of the Property value (for example "String" or "Int32").
	Type string `json:"Type"`
	// Category is the category the Property belongs to.
	Category string `json:"Category"`
	// ItemProperties describes the sub-Properties of a list/collection Property,
	// where each item is itself a set of Properties.
	ItemProperties []PropertyMeta `json:"ItemProperties,omitempty"`
	// DelayExecution is true for a JavaScript Property whose code should
	// run only when the page asks for it.
	DelayExecution bool `json:"DelayExecution,omitempty"`
	// EvidenceProperties are the Properties whose JavaScript, when run, gives
	// Evidence for this Property's value.
	EvidenceProperties []string `json:"EvidenceProperties,omitempty"`
}

// ProductMeta describes the Properties available for a single product (Aspect).
type ProductMeta struct {
	// DataTier is the data tier (for example "Lite" or "Premium") that the
	// configured credentials grant access to for this product.
	DataTier string `json:"DataTier"`
	// Properties are the Properties available for this product.
	Properties []PropertyMeta `json:"Properties"`
}

// accessiblePropertiesResponse is the shape of the accessible properties
// endpoint response.
type accessiblePropertiesResponse struct {
	Products map[string]ProductMeta `json:"Products"`
}

// DiscoveryState holds what the engine discovers from the cloud service when
// it is built, being the accepted Evidence keys and the accessible
// Properties. Both depend only on the credentials, so a host that starts
// often can keep the state from one build, for example as JSON, and give it
// to the next build with Builder.SetDiscoveryState so that build makes no
// request.
// See https://github.com/51Degrees/specifications/blob/e89679e/pipeline-specification/pipeline-elements/cloud-request-engine.md#resilience
type DiscoveryState struct {
	// EvidenceKeys are the Evidence keys the cloud service accepts.
	EvidenceKeys []string `json:"EvidenceKeys"`
	// Products are the accessible Properties, keyed by product (Aspect).
	Products map[string]ProductMeta `json:"Products"`
}

// CloudRequestEngine makes requests to the remote cloud service.
type CloudRequestEngine struct {
	*engines.BaseAspectEngine

	httpClient  *http.Client
	resourceKey string
	licenseKey  string
	origin      string

	// licenseKeys are the License Key and, where it is several keys in one,
	// each of them.
	// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/human-confidence.md
	licenseKeys hiding.Values

	// requestedProperties are the fully qualified names of the Properties a
	// request asks for, sent as values beside whichever key is set.
	requestedProperties []string
	// notReturnedReported is set once the first answer to a request that
	// asked for Properties has been compared with the request.
	notReturnedReported atomic.Bool

	// transactions holds the Human Confidence transaction issued for each
	// page.
	transactions transactions

	dataEndpoint         string
	propertiesEndpoint   string
	evidenceKeysEndpoint string

	// The discovery results, nil until known. Each is set once, when the
	// engine is built or, after a transient failure then, by the first use
	// that fetches it.
	products     atomic.Pointer[map[string]ProductMeta]
	evidenceKeys atomic.Pointer[core.WhitelistFilter]

	// cacheIgnoredLogged makes SetCache warn once.
	cacheIgnoredLogged sync.Once

	// productsFailed is true from a failed request for the accessible
	// Properties until one succeeds.
	productsFailed atomic.Bool

	// Recovery mode state.
	failuresToEnterRecovery int
	failureWindow           time.Duration
	recoveryDuration        time.Duration
	recoveryMultiplier      float64
	maxRecoveryDuration     time.Duration
	recMu                   sync.Mutex
	failureTimes            []time.Time
	recoveryUntil           time.Time
	// consecutiveRecoveries counts how many times recovery has been tripped in a
	// row without an intervening success, driving the exponential backoff. It is
	// reset by recordSuccess.
	consecutiveRecoveries int

	now func() time.Time // injectable clock for testing

	// tasksMu is held for reading while Process starts a request, and for
	// writing by Close, so that no request starts once Close waits for
	// tasks.
	tasksMu sync.RWMutex
	closed  bool
	tasks   sync.WaitGroup
}

// errEngineClosed is the error Process gives once the engine is closed.
var errEngineClosed = errors.New("the Cloud Request Engine has been closed")

// KnownPublicProperties returns the accessible Properties, keyed by product,
// and true once they are known, making no request. It returns false after a
// transient failure at build time until a use has fetched them. It returns a
// copy, so a caller may change it without changing the engine.
func (e *CloudRequestEngine) KnownPublicProperties() (map[string]ProductMeta, bool) {
	if p := e.products.Load(); p != nil {
		return cloneProducts(*p), true
	}
	return nil, false
}

// PublicPropertiesRequestFailed reports whether the last request for the
// accessible Properties failed, leaving them unknown. It makes no request.
func (e *CloudRequestEngine) PublicPropertiesRequestFailed() bool {
	return e.products.Load() == nil && e.productsFailed.Load()
}

// PublicProperties returns the accessible Properties, keyed by product, which
// are normally fetched when the engine is built. After a transient failure
// then, a call fetches them unless the engine is in its recovery period, so
// call it while processing, where SuppressProcessExceptions covers a failure.
// It returns a copy, so a caller may change it without changing the engine.
// See https://github.com/51Degrees/specifications/blob/e89679e/pipeline-specification/pipeline-elements/cloud-request-engine.md#revised-design-eager-discovery-at-build-time-transient-failure-fallback
func (e *CloudRequestEngine) PublicProperties() (map[string]ProductMeta, error) {
	if p := e.products.Load(); p != nil {
		return cloneProducts(*p), nil
	}
	if until, inRecovery := e.inRecovery(); inRecovery {
		return nil, &TemporarilyUnavailableError{RecoveryUntil: until}
	}
	if err := e.loadProducts(); err != nil {
		return nil, err
	}
	return cloneProducts(*e.products.Load()), nil
}

// PackageName gives the path of the Go module this Flow Element is from.
func (e *CloudRequestEngine) PackageName() string { return core.ModulePath(e) }

// PackageVersion gives the version in use of the Go module this Flow Element
// is from.
func (e *CloudRequestEngine) PackageVersion() string { return core.ModuleVersion(e) }

// Process builds the cloud request from the Evidence, starts it, and adds
// Element Data whose json-response is a lazy property whose task is that
// request, returning without waiting for the response. The task holds only
// the request, and never reads the Flow Data.
// See https://github.com/51Degrees/specifications/blob/d79bbe3b2aef86273570742f6b660f29bfe72816/pipeline-specification/pipeline-elements/cloud-request-engine.md?plain=1#L364-L382
func (e *CloudRequestEngine) Process(fd core.FlowData) error {
	// Every exit that adds no request, a panic included, adds Element Data
	// marked failed, so the Cloud Aspect Engines add no error of their own.
	// A panic still reaches the Pipeline, which records it as this engine's
	// error. The Element Data says why a sealed Human Confidence result the
	// Flow Data carries wasn't redeemed: notRedeemed where an exit has set
	// it, and otherwise a failed request.
	added := false
	notRedeemed, known := "", false
	// Read first, as the page's transaction is kept only until it's taken.
	values := e.valuesToHide(fd)
	secrets := e.leftOut(fd)
	defer func() {
		if !added {
			if !known {
				notRedeemed = e.unansweredMessage(fd, true)
			}
			e.storeFailed(fd, notRedeemed, values)
		}
	}()

	// While recovering, bypass all outbound calls, discovery included, and
	// signal temporary unavailability, so a struggling server is not hammered
	// and consumer requests do not stall.
	if until, inRecovery := e.inRecovery(); inRecovery {
		notRedeemed, known = e.unansweredMessage(fd, false), true
		return &TemporarilyUnavailableError{RecoveryUntil: until}
	}

	// Discovery normally completed when the engine was built. After a
	// transient failure then, it is retried here, so a failure is a processing
	// error that SuppressProcessExceptions covers.
	if err := e.retryDiscovery(); err != nil {
		return err
	}

	// buildForm takes the page's transaction, so from here the reason is
	// the one it gives, or a failed request where it sent the sealed result.
	form, reason := e.buildForm(fd)
	notRedeemed, known = reason, true
	if notRedeemed == "" && CarriesSealedResult(fd) {
		notRedeemed = msgRequestFailed
	}
	task, err := e.startRequest(form, secrets)
	if err != nil {
		return err
	}
	data := newCloudRequestData()
	data.task = task
	data.notRedeemed = reason
	data.valuesToHide = values
	e.addData(fd, data)
	added = true
	return nil
}

// startRequest starts the data request for form on its own goroutine, and
// gives its task, or an error once the engine is closed. The reasons in the
// answer leave out secrets, as the log entries of the request do. The goroutine
// counts the outcome toward the recovery period before the task finishes.
// A panic on the goroutine fails the task with an error naming the panic,
// as a panic in Process fails that Flow Element, rather than end the
// program.
// See https://github.com/51Degrees/specifications/blob/d79bbe3b2aef86273570742f6b660f29bfe72816/pipeline-specification/features/thread-safety.md?plain=1#L178-L183
func (e *CloudRequestEngine) startRequest(form url.Values, secrets hiding.Values) (*requestTask, error) {
	e.tasksMu.RLock()
	defer e.tasksMu.RUnlock()
	if e.closed {
		return nil, errEngineClosed
	}
	t := &requestTask{engine: e, done: make(chan struct{})}
	e.tasks.Add(1)
	go func() {
		defer e.tasks.Done()
		defer close(t.done)
		// Deferred last, so it runs before done is closed.
		defer func() {
			if r := recover(); r != nil {
				t.body = ""
				t.err = fmt.Errorf("panic processing element '%s': %s",
					e.DataKey(), hide(fmt.Sprint(r), secrets))
			}
		}()
		body, err := e.makeDataRequest(form)
		if err != nil {
			e.recordFailure(err)
			t.err = err
			return
		}
		e.recordSuccess()
		e.reportPropertiesNotReturned(body)
		t.body = secrets.ReplaceInReasons(body, asterisks)
	}()
	return t, nil
}

// String shows the data endpoint, and never a key.
func (e *CloudRequestEngine) String() string {
	return "CloudRequestEngine{endpoint: " + hide(e.dataEndpoint, e.licenseKeys) + "}"
}

// GoString shows the data endpoint, and never a key.
func (e *CloudRequestEngine) GoString() string { return e.String() }

// SetCache keeps no cache and logs one warning, however often it is called.
// Every request reaches the cloud service, so an answer made for one visitor
// is never served to another. Code that sets a cache still builds and runs.
func (e *CloudRequestEngine) SetCache(c cache.Cache) {
	if c == nil {
		return
	}
	e.cacheIgnoredLogged.Do(func() {
		e.Logger().Warn("the cache given to the Cloud Request Engine is " +
			"ignored, because every request is sent to the cloud service")
	})
}

// Close waits for every request the engine has started, so that closing the
// engine or its Pipeline waits for every lazy task, and the engine processes
// nothing after it.
// See https://github.com/51Degrees/specifications/blob/d79bbe3b2aef86273570742f6b660f29bfe72816/pipeline-specification/features/resource-cleanup.md?plain=1#L33-L40
func (e *CloudRequestEngine) Close() error {
	e.tasksMu.Lock()
	e.closed = true
	e.tasksMu.Unlock()
	e.tasks.Wait()
	return e.BaseAspectEngine.Close()
}

// storeFailed adds this engine's Element Data marked failed, for a Flow Data
// the engine has no response for. A Cloud Aspect Engine after it can then
// tell a failed request from a Pipeline with no Cloud Request Engine, and
// adds no error of its own. notRedeemed is why a sealed Human Confidence
// result the Flow Data carries wasn't redeemed, and valuesToHide is what
// the method of that name gave for it.
func (e *CloudRequestEngine) storeFailed(fd core.FlowData, notRedeemed string, valuesToHide []string) {
	data := newCloudRequestData()
	data.failed = true
	data.notRedeemed = notRedeemed
	data.valuesToHide = valuesToHide
	e.addData(fd, data)
}

// addData adds the engine's Element Data to fd. Where another Cloud Request
// Engine has added its own, that stays, and is given the values to hide of
// this one's request.
func (e *CloudRequestEngine) addData(fd core.FlowData, data *CloudRequestData) {
	held, ok := fd.GetOrAdd(e.DataKey(), func(core.FlowData) core.ElementData { return data }).(*CloudRequestData)
	if !ok || held == data {
		return
	}
	for {
		before := held.others.Load()
		values := slices.Clone(data.valuesToHide)
		if before != nil {
			values = append(values, *before...)
		}
		if held.others.CompareAndSwap(before, &values) {
			return
		}
	}
}

func (e *CloudRequestEngine) makeDataRequest(form url.Values) (string, error) {
	raw, resp, err := e.postEndpoint(e.dataEndpoint, form)
	if err != nil {
		return "", err
	}
	if !json.Valid(raw) {
		return "", NewCloudResponseError(
			hide(fmt.Sprintf("failed to parse the response from cloud service at '%s' as JSON",
				e.dataEndpoint), e.licenseKeys), resp.StatusCode, resp.Header)
	}
	return string(raw), nil
}

// postEndpoint posts form to endpoint as URL-encoded form data, so the
// credentials it holds stay out of the URL, and returns the checked answer,
// with the License Key hidden in every string of it. The License Key, and the
// sealed result and the transaction the form carries, are hidden in every
// message it builds. A match of the last two that overlaps the License Key is
// left out.
func (e *CloudRequestEngine) postEndpoint(endpoint string, form url.Values) ([]byte, *http.Response, error) {
	secrets := e.secretsIn(form)
	req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, nil, secrets.Error(err, asterisks)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	e.setCommonHeaders(req)

	resp, err := e.httpClient.Do(req)
	if err != nil {
		return nil, nil, NewCloudRequestError(
			hide(fmt.Sprintf("error contacting cloud service at '%s'", endpoint), secrets),
			secrets.With(e.resourceKey).Error(err, asterisks))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	resp.Header = hideInHeaders(resp.Header, e.licenseKeys)
	e.logWarnings(raw, secrets)

	if err := e.checkResponse(endpoint, resp.StatusCode, resp.Header, raw, secrets); err != nil {
		return nil, nil, err
	}
	return []byte(e.licenseKeys.ReplaceInJSON(string(raw), asterisks)), resp, nil
}

// credentials returns the configured keys as the form fields the cloud
// service reads them from, being resource and license.
// See https://github.com/51Degrees/specifications/blob/e89679e/pipeline-specification/pipeline-elements/cloud-request-engine.md#credentials
func (e *CloudRequestEngine) credentials() url.Values {
	form := url.Values{}
	if e.resourceKey != "" {
		form.Set("resource", e.resourceKey)
	}
	if e.licenseKey != "" {
		form.Set("license", e.licenseKey)
	}
	return form
}

// secretsIn gives the values no message may hold, in whole or in part,
// being the License Key, and the sealed result and the transaction form
// carries.
// See https://github.com/51Degrees/specifications/blob/81c1e4df5c7eb923d88ec3b1926d562b0a754ad3/pipeline-specification/features/human-confidence.md#what-a-package-never-exposes
func (e *CloudRequestEngine) secretsIn(form url.Values) hiding.Values {
	return e.licenseKeys.With(form.Get(sealedResultField),
		form.Get(transactionField))
}

// valuesToHide gives every sealed result and transaction fd's Evidence holds,
// whether or not they're sent, and the transaction kept for its page.
func (e *CloudRequestEngine) valuesToHide(fd core.FlowData) []string {
	return append(valuesToHideIn(fd), e.keptFor(fd)...)
}

// keptFor gives the transaction e keeps for the page fd's Evidence names, or
// has taken for it, and changes nothing. It gives nothing where there is none.
func (e *CloudRequestEngine) keptFor(fd core.FlowData) []string {
	if raw, ok := fd.Evidence().Get(PageEvidence); ok {
		if kept, ok := e.transactions.known(valueToString(raw), e.now()); ok {
			return []string{kept}
		}
	}
	return nil
}

// valuesToHideIn gives every sealed result and transaction fd's Evidence
// holds.
func valuesToHideIn(fd core.FlowData) []string {
	var values []string
	for key, raw := range fd.Evidence().AsMap() {
		_, field := core.SplitEvidenceKey(key)
		if strings.EqualFold(field, sealedResultField) ||
			slices.ContainsFunc(transactionFields, func(name string) bool {
				return strings.EqualFold(field, name)
			}) {
			values = append(values, valueToString(raw))
		}
	}
	return values
}

// SealedErrorLogText returns text, which is about an error of any Flow
// Element, with every sealed result and transaction in fd's Evidence hidden.
// It is for a Flow Element that can stand in a Pipeline with no Cloud Request
// Engine.
func SealedErrorLogText(text string, fd core.FlowData) string {
	return hide(text, hiding.New().With(valuesToHideIn(fd)...))
}

// ErrorLogText returns text, which is about an error of any Flow Element,
// with the License Key, and the sealed result and the transaction of fd,
// hidden. The License Key's places are found first, with those of the License
// Key of any other Cloud Request Engine in the Pipeline, and the transaction
// any of them keeps for the page is hidden too.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/human-confidence.md
func (e *CloudRequestEngine) ErrorLogText(text string, fd core.FlowData) string {
	return hide(text, e.leftOut(fd))
}

// KeepErrorLogText gives ErrorLogText for fd as it is now, for an entry that is
// written later. It is for the packages of this module.
func (e *CloudRequestEngine) KeepErrorLogText(_ errortext.Kept, data any) func(text string) string {
	fd, ok := data.(core.FlowData)
	if !ok {
		return func(text string) string { return hide(text, e.licenseKeys) }
	}
	values := e.leftOut(fd)
	return func(text string) string { return hide(text, values) }
}

// leftOut gives the values ErrorLogText leaves out for fd.
func (e *CloudRequestEngine) leftOut(fd core.FlowData) hiding.Values {
	values := e.valuesToHide(fd)
	if data, err := fd.Get(e.DataKey()); err == nil {
		if d, ok := data.(*CloudRequestData); ok {
			values = append(values, d.valuesToHide...)
			if others := d.others.Load(); others != nil {
				values = append(values, *others...)
			}
		}
	}
	keys := e.licenseKeys
	if p := fd.Pipeline(); p != nil {
		for _, other := range enginesIn(p.FlowElements()) {
			keys = keys.And(other.licenseKeys)
			values = append(values, other.keptFor(fd)...)
		}
	}
	return keys.With(values...)
}

// enginesIn returns each Cloud Request Engine among elements, and in any
// parallel group there.
func enginesIn(elements []core.FlowElement) []*CloudRequestEngine {
	var engines []*CloudRequestEngine
	for _, el := range elements {
		if e, ok := el.(*CloudRequestEngine); ok {
			engines = append(engines, e)
		} else if group, ok := el.(interface{ Children() []core.FlowElement }); ok {
			engines = append(engines, enginesIn(group.Children())...)
		}
	}
	return engines
}

// hide returns text with each of secrets, in any letter case and in its
// URL-encoded and JSON-escaped forms, replaced by as many asterisks as it has
// characters.
func hide(text string, secrets hiding.Values) string {
	return secrets.Replace(text, asterisks)
}

// asterisks returns as many asterisks as found has characters.
func asterisks(found string) string {
	return strings.Repeat("*", utf8.RuneCountInString(found))
}

// hideInHeaders returns a copy of an answer's headers, which an error for the
// answer carries, with the License Key hidden in every name and value. Nothing
// else in them changes.
func hideInHeaders(headers http.Header, licenseKeys hiding.Values) http.Header {
	out := make(http.Header, len(headers))
	for name, values := range headers {
		name = hide(name, licenseKeys)
		for _, value := range values {
			out[name] = append(out[name], hide(value, licenseKeys))
		}
	}
	return out
}

// reportPropertiesNotReturned compares the Properties a request asked for
// with the answer, the first time an answer arrives, and logs a warning
// naming any the answer left out. With a License Key, the cloud service drops
// a Property the License Key does not cover without naming it when the
// request also asked for one it covers. With a Resource Key alone, a Property
// no licence grants comes back null, so only a name that is not a Property is
// left out. A Property that is present but null counts as answered,
// because its nullreason explains it. Names are compared in any letter case,
// because the answer is in lower case. The answer cannot change while the
// key and the list stay the same, so the comparison is made once.
// See https://github.com/51Degrees/specifications/blob/e89679e/pipeline-specification/pipeline-elements/cloud-request-engine.md#properties-the-remote-server-did-not-return
func (e *CloudRequestEngine) reportPropertiesNotReturned(body string) {
	if len(e.requestedProperties) == 0 || e.notReturnedReported.Load() {
		return
	}
	answer, ok := lowerKeys([]byte(body))
	if !ok || !e.notReturnedReported.CompareAndSwap(false, true) {
		return
	}
	var missing []string
	for _, name := range e.requestedProperties {
		section, property, _ := strings.Cut(strings.ToLower(name), ".")
		values, ok := lowerKeys(answer[section])
		if _, answered := values[property]; !ok || !answered {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		reason := "They are not covered by the License Key in use"
		if e.licenseKey == "" {
			reason = "The cloud service has no Properties with those names"
		}
		e.Logger().Warn(fmt.Sprintf("The cloud service did not return the "+
			"requested Properties %s in its answer. %s, so they will be "+
			"missing from every result. The other requested Properties came "+
			"back and are usable.", strings.Join(missing, ", "), reason))
	}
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

// engineFields are the form fields that carry what the engine writes itself,
// licence being the service's other name for license. Evidence that strips to
// one of them is left out, whichever keys the cloud service lists, because a
// second field for the same value would leave which one applied undecided.
var engineFields = map[string]bool{
	"resource": true, "license": true, "licence": true, "values": true}

// neverSent lists the keys the request leaves out, matched as the whole key
// or after a ".". The page id is only for the engine.
var neverSent = []string{"header.cookie", "request-query", "request-path",
	pageField}

// sentIfAccepted lists the keys the request leaves out unless a Flow Element
// in the Pipeline accepts that exact key, matched in the same way. The cloud
// service needs them to create a 51Did from a hashed email.
var sentIfAccepted = []string{"id.email", "id.salt"}

// requestMethodHeader is a header the request leaves out, matched as the whole
// key, because the request-method it carries is server.request-method.
const requestMethodHeader = core.PrefixHeader + ".request-method"

// connectionKeys lists the keys that say how the request reached this server.
// They're sent only if the cloud service lists them.
var connectionKeys = []string{core.PrefixServer + ".request-scheme",
	core.PrefixHeader + ".forwarded", core.PrefixHeader + ".x-origin-proto",
	core.PrefixHeader + ".x-forwarded-proto"}

// prefix51D is how the name of a cookie or parameter that 51Degrees sets
// starts, in lower case.
const prefix51D = "51d_"

// isNamed reports whether key, in lower case, is one of names, as the whole
// key or after a ".".
func isNamed(key string, names []string) bool {
	return slices.ContainsFunc(names, func(name string) bool {
		return key == name || strings.HasSuffix(key, "."+name)
	})
}

// isAccepted reports whether a Flow Element in the Pipeline processing fd
// accepts key, this engine included. A Pipeline with no filter accepts
// nothing.
func isAccepted(fd core.FlowData, key string) bool {
	p := fd.Pipeline()
	if p == nil {
		return false
	}
	filter := p.EvidenceKeyFilter()
	return filter != nil && filter.Include(key)
}

// isAlwaysLeftOut reports whether the request leaves the Evidence key out
// whichever Flow Element accepts it, by the rules the specification gives,
// compared without regard to case.
// See https://github.com/51Degrees/specifications/blob/ab2583952447b325b29af1ebd6a87645e31e2e37/pipeline-specification/pipeline-elements/cloud-request-engine.md#processing
func isAlwaysLeftOut(key string) bool {
	lower := strings.ToLower(key)
	if lower == core.EvidenceHTTPRequest || lower == requestMethodHeader ||
		isNamed(lower, neverSent) || core.IsNeverPassedOn(lower) ||
		isOtherResult(lower) {
		return true
	}
	if _, ok := core.PassedOnValue(lower, ""); !ok {
		return true
	}
	prefix, field := core.SplitEvidenceKey(lower)
	return engineFields[field] ||
		prefix == core.PrefixCookie && !strings.HasPrefix(field, prefix51D)
}

// isSent reports whether the request carries the Evidence key of fd, by the
// rules the specification gives for the request, compared without regard to
// case. They leave out the keys isAlwaysLeftOut gives, the sentIfAccepted keys
// no Flow Element accepts, and the parameters whose names don't start 51D_ and
// that no Flow Element accepts. core.PassedOnValue has the rules for the
// values.
// See https://github.com/51Degrees/specifications/blob/4f84037bbbeaa2253681e3f3c0b913b42c244755/pipeline-specification/pipeline-elements/cloud-request-engine.md#processing
func isSent(fd core.FlowData, key string) bool {
	if isAlwaysLeftOut(key) {
		return false
	}
	lower := strings.ToLower(key)
	if isNamed(lower, sentIfAccepted) && !isAccepted(fd, key) {
		return false
	}
	if prefix, field := core.SplitEvidenceKey(lower); prefix == core.PrefixQuery {
		return strings.HasPrefix(field, prefix51D) || isAccepted(fd, key)
	}
	return true
}

// buildForm constructs the URL-encoded form, being the credentials, the
// Requested Properties as values, comma separated, and the Evidence, as
// resolveEvidence gives it, with the Human Confidence fields that
// humanConfidenceFields sets. It gives why a sealed Human Confidence result
// the Flow Data carries isn't redeemed, or "" where it's sent or there's
// none.
// See https://github.com/51Degrees/specifications/blob/4f84037bbbeaa2253681e3f3c0b913b42c244755/pipeline-specification/pipeline-elements/cloud-request-engine.md#processing
func (e *CloudRequestEngine) buildForm(fd core.FlowData) (url.Values, string) {
	form := e.credentials()
	all := fd.Evidence().AsMap()
	evidence := e.resolveEvidence(fd, all)
	transaction, notRedeemed := e.humanConfidenceFields(fd, all, evidence)
	// A sealed request always names both Human Confidence Properties, with
	// or without a configured list, so the answer carries
	// HumanConfidenceSource where the Resource Key alone doesn't include it.
	values := e.requestedProperties
	if transaction != "" {
		values = withProperties(values, humanConfidenceProperties)
	}
	if len(values) > 0 {
		form.Set("values", strings.Join(values, ","))
	}
	for field, value := range evidence {
		form.Set(field, value)
	}
	if transaction != "" {
		form.Set(transactionField, transaction)
	}
	return form, notRedeemed
}

// withProperties gives names with each of more that it doesn't hold, in any
// letter case, added at the end. names is never changed.
func withProperties(names, more []string) []string {
	out := slices.Clip(names)
	for _, name := range more {
		if !slices.ContainsFunc(out, func(n string) bool {
			return strings.EqualFold(n, name)
		}) {
			out = append(out, name)
		}
	}
	return out
}

// isUnlistedConnectionKey reports whether key is one of the connectionKeys, in
// any letter case, and the cloud service doesn't list it.
func (e *CloudRequestEngine) isUnlistedConnectionKey(key string) bool {
	return slices.Contains(connectionKeys, strings.ToLower(key)) &&
		!e.EvidenceKeyFilter().Include(key)
}

// resolveEvidence returns the values of all, the Evidence of fd, that isSent
// lets through, each with its prefix removed and as core.PassedOnValue gives
// it, leaving out the connectionKeys the cloud service does not list. Other
// Evidence is sent whether or not it is listed, as what the service uses
// changes and that Evidence helps it improve.
// Conflicts between prefixes are resolved using
// the defined precedence, so a key with no prefix ranks as a key whose
// prefix is the whole key, giving query the precedence of query Evidence
// and anything else the lowest precedence.
func (e *CloudRequestEngine) resolveEvidence(fd core.FlowData, all map[string]any) map[string]string {
	type choice struct {
		prefix string
		value  string
	}
	best := map[string]choice{}
	for key, raw := range all {
		if !isSent(fd, key) || e.isUnlistedConnectionKey(key) {
			continue
		}
		prefix, field := core.SplitEvidenceKey(key)
		if prefix == "" {
			prefix = key
		}
		val, _ := core.PassedOnValue(key, valueToString(raw))
		if cur, ok := best[field]; ok {
			if core.ComparePrefixes(prefix, cur.prefix) < 0 {
				best[field] = choice{prefix, val}
			}
			continue
		}
		best[field] = choice{prefix, val}
	}
	out := make(map[string]string, len(best))
	for field, c := range best {
		out[field] = c.value
	}
	return out
}

func (e *CloudRequestEngine) setCommonHeaders(req *http.Request) {
	if e.origin != "" {
		req.Header.Set("Origin", e.origin)
	}
}

// maxLoggedContentBytes is how much of a failed response's content its error
// shows.
const maxLoggedContentBytes = 512

// checkResponse implements the error scenarios required of cloud HTTP requests.
// An errors array holding more than one entry gives one CloudRequestError
// whose message joins them, wrapping a CloudRequestErrors that holds one
// error for each.
// The License Key is masked in each message, as the cloud service may write
// it in its answer. The message for a 429 ends with what retryAfter gives.
// See https://github.com/51Degrees/specifications/blob/e89679e/pipeline-specification/pipeline-elements/cloud-request-engine.md#http-requests
func (e *CloudRequestEngine) checkResponse(url string, status int, headers http.Header, raw []byte, secrets hiding.Values) error {
	url = hide(url, secrets)
	if status >= 300 && status < 400 {
		// Any 3xx is a failure, as the engine never follows a redirect and
		// sends no conditional request that a 304 would answer. The body and
		// the Location header are left out, as either can repeat what the
		// request sent.
		return NewCloudResponseError(fmt.Sprintf("Cloud service at '%s' "+
			"returned status code '%d', and the engine never follows a "+
			"redirect", url, status), status, headers)
	}
	if msgs := extractMessages(raw, "errors"); len(msgs) > 0 {
		for i, msg := range msgs {
			msgs[i] = hide(msg, secrets)
		}
		err := NewCloudResponseErrors(msgs, status, headers)
		var cre *CloudRequestError
		if errors.As(err, &cre) {
			cre.Message += retryAfter(status, headers, secrets)
		}
		return err
	}
	if len(raw) == 0 {
		return NewCloudResponseError(fmt.Sprintf("No data in response from cloud service at '%s'", url)+
			retryAfter(status, headers, secrets), status, headers)
	}
	if status != http.StatusOK {
		// The content is masked before it is cut, so a License Key across
		// the cut is still found.
		content := truncate(hide(string(raw), secrets), maxLoggedContentBytes)
		return NewCloudResponseError(
			fmt.Sprintf("Cloud service at '%s' returned status code '%d' with content %s",
				url, status, content)+retryAfter(status, headers, secrets), status, headers)
	}
	return nil
}

// retryAfter gives the Retry-After header of a 429 as the end of its message,
// so the reader knows when to ask again, with secrets hidden. It gives nothing
// for any other status, or where the answer has no such header.
// See https://github.com/51Degrees/specifications/blob/ab2583952/pipeline-specification/features/exception-handling.md#cloud-request-exception
func retryAfter(status int, headers http.Header, secrets hiding.Values) string {
	value := headers.Get("Retry-After")
	if status != http.StatusTooManyRequests || value == "" {
		return ""
	}
	return " (Retry-After: " +
		truncate(hide(value, secrets), maxLoggedContentBytes) + ")"
}

// logWarnings logs each entry of an answer's warnings array as a warning. It
// runs on every answer the engine reads, from discovery and data requests
// alike, with the License Key masked.
func (e *CloudRequestEngine) logWarnings(raw []byte, secrets hiding.Values) {
	for _, w := range extractMessages(raw, "warnings") {
		e.Logger().Warn("cloud service warning", "warning", hide(w, secrets))
	}
}

// --- Discovery -----------------------------------------------------------
// See https://github.com/51Degrees/specifications/blob/e89679e/pipeline-specification/pipeline-elements/cloud-request-engine.md#start-up-activity

// discoverAtBuild makes both discovery requests in parallel, so the build
// waits for one timeout at most. A 4xx answer to either, other than a 429, is
// a configuration error that no retry can fix, so it fails the build. Any
// other failure, being the service unreachable, a timeout, a 429, a 5xx answer
// or a body that cannot be read, is logged as a warning, and the first use
// retries what is missing.
func (e *CloudRequestEngine) discoverAtBuild() error {
	errs := make([]error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); errs[0] = e.loadProducts() }()
	go func() { defer wg.Done(); errs[1] = e.loadEvidenceKeys() }()
	wg.Wait()
	for _, err := range errs {
		if isDefinitive(err) {
			return core.NewConfigurationError("the cloud service refused a "+
				"discovery request, which no retry with this configuration "+
				"can fix", err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		e.Logger().Warn("the cloud request engine could not complete discovery "+
			"when it was built because of a transient failure, and will retry "+
			"when it is first used", "error", err.Error())
	}
	return nil
}

// isDefinitive reports whether err is a 4xx answer from the cloud service
// other than a 429. A 429 means the service is limiting the rate of requests
// for now (RFC 6585 section 4), so a later request can succeed.
func isDefinitive(err error) bool {
	var cre *CloudRequestError
	return errors.As(err, &cre) && cre.StatusCode >= 400 &&
		cre.StatusCode < 500 && cre.StatusCode != http.StatusTooManyRequests
}

// retryDiscovery fetches whichever discovery result the build could not, and
// makes no request once both are known. The evidence keys are fetched first
// and a failure stops there, so while the service is down each use costs one
// failed request. No lock is held across the requests, so a slow service
// cannot queue uses behind one another, and the first result kept wins. A panic
// is returned as an error naming it, as startRequest does.
func (e *CloudRequestEngine) retryDiscovery() (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic processing element '%s': %s",
				e.DataKey(), hide(fmt.Sprint(r), e.licenseKeys))
		}
	}()
	if e.evidenceKeys.Load() == nil {
		if err := e.loadEvidenceKeys(); err != nil {
			return err
		}
	}
	if e.products.Load() == nil {
		if err := e.loadProducts(); err != nil {
			return err
		}
	}
	return nil
}

// loadProducts fetches the accessible Properties and keeps them. A failure
// that says the cloud service is in trouble counts toward the recovery
// period, as it does for any request.
func (e *CloudRequestEngine) loadProducts() error {
	products, err := e.fetchAccessibleProperties()
	if err != nil {
		e.productsFailed.Store(true)
		e.recordFailure(err)
		return err
	}
	e.productsFailed.Store(false)
	e.recordSuccess()
	e.keepProducts(products)
	return nil
}

// loadEvidenceKeys fetches the accepted Evidence keys and keeps them. A
// failure that says the cloud service is in trouble counts toward the
// recovery period, as it does for any request.
func (e *CloudRequestEngine) loadEvidenceKeys() error {
	keys, err := e.fetchEvidenceKeys()
	if err != nil {
		e.recordFailure(err)
		return err
	}
	e.recordSuccess()
	e.evidenceKeys.CompareAndSwap(nil, core.NewWhitelistFilter(keys...))
	return nil
}

// keepProducts stores products unless they are already known. A product list
// the service leaves out is kept as empty, because it is known to be empty.
func (e *CloudRequestEngine) keepProducts(products map[string]ProductMeta) {
	if products == nil {
		products = map[string]ProductMeta{}
	}
	e.products.CompareAndSwap(nil, &products)
}

// useState keeps a copy of a discovery state given to the builder, in place
// of making the discovery requests.
func (e *CloudRequestEngine) useState(s *DiscoveryState) {
	e.keepProducts(cloneProducts(s.Products))
	e.evidenceKeys.CompareAndSwap(nil, core.NewWhitelistFilter(s.EvidenceKeys...))
}

// discoveryState returns a copy of both discovery results, or nil while
// either is not known.
func (e *CloudRequestEngine) discoveryState() *DiscoveryState {
	products, keys := e.products.Load(), e.evidenceKeys.Load()
	if products == nil || keys == nil {
		return nil
	}
	return &DiscoveryState{
		EvidenceKeys: keys.Keys(),
		Products:     cloneProducts(*products),
	}
}

// cloneProducts returns a copy of products that shares no map or slice with
// it, item Properties included. Nil stays nil and empty stays empty.
func cloneProducts(products map[string]ProductMeta) map[string]ProductMeta {
	if products == nil {
		return nil
	}
	out := make(map[string]ProductMeta, len(products))
	for name, product := range products {
		product.Properties = cloneProperties(product.Properties)
		out[name] = product
	}
	return out
}

// cloneProperties returns a copy of properties that shares no slice with it.
func cloneProperties(properties []PropertyMeta) []PropertyMeta {
	if properties == nil {
		return nil
	}
	out := make([]PropertyMeta, len(properties))
	for i, property := range properties {
		property.ItemProperties = cloneProperties(property.ItemProperties)
		property.EvidenceProperties = slices.Clone(property.EvidenceProperties)
		out[i] = property
	}
	return out
}

// acceptedEvidence is the engine's Evidence key filter, holding the keys from
// the evidencekeys endpoint that isAlwaysLeftOut doesn't give, and the sealed
// Human Confidence result with its page id, which the engine reads itself. It
// accepts only those two until the endpoint's keys are known. It reads the keys
// on each call, so a Pipeline that keeps the filter sees them as soon as a
// retry after a transient failure fetches them.
type acceptedEvidence struct {
	e *CloudRequestEngine
}

// redeemEvidence are the Evidence keys the engine redeems a sealed Human
// Confidence result with, which it accepts whatever the cloud service lists.
var redeemEvidence = core.NewWhitelistFilter(HumanConfidenceEvidence, PageEvidence)

// Include reports whether the engine accepts the Evidence key.
func (f acceptedEvidence) Include(key string) bool {
	if redeemEvidence.Include(key) {
		return true
	}
	if keys := f.e.evidenceKeys.Load(); keys != nil {
		return keys.Include(key) && !isAlwaysLeftOut(key)
	}
	return false
}

// Keys returns the Evidence keys the cloud service lists that the engine
// accepts, in sorted order, or none until they are known.
func (f acceptedEvidence) Keys() []string {
	if keys := f.e.evidenceKeys.Load(); keys != nil {
		return slices.DeleteFunc(keys.Keys(), func(key string) bool {
			return !f.Include(key)
		})
	}
	return nil
}

// UnlistedVaryKeys implements core.UnlistedVaryLister.
// See https://github.com/51Degrees/specifications/blob/ab2583952447b325b29af1ebd6a87645e31e2e37/pipeline-specification/features/advertize-accepted-evidence.md#vary-header
func (f acceptedEvidence) UnlistedVaryKeys() []string {
	const cookies = core.PrefixHeader + ".cookie"
	if keys := f.e.evidenceKeys.Load(); keys != nil && keys.Include(cookies) {
		return []string{cookies}
	}
	for _, key := range f.Keys() {
		if prefix, _ := core.SplitEvidenceKey(key); prefix == core.PrefixCookie {
			return []string{cookies}
		}
	}
	return nil
}

// fetchAccessibleProperties asks for the accessible Properties. A Resource
// Key alone goes in the query of a GET. Whenever a License Key is set, the
// credentials are posted in the body instead, so the License Key stays out
// of the URL and of request logs. For a License Key alone the service answers
// with every Property the License Key entitles.
// See https://github.com/51Degrees/specifications/blob/e89679e/pipeline-specification/pipeline-elements/cloud-request-engine.md#discovery-under-a-license-key
func (e *CloudRequestEngine) fetchAccessibleProperties() (map[string]ProductMeta, error) {
	var raw []byte
	var err error
	if e.licenseKey == "" {
		raw, err = e.getEndpoint(e.propertiesEndpoint, true)
	} else {
		raw, _, err = e.postEndpoint(e.propertiesEndpoint, e.credentials())
	}
	if err != nil {
		return nil, err
	}
	var parsed accessiblePropertiesResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, NewCloudRequestError("could not parse accessible properties response", err)
	}
	return parsed.Products, nil
}

func (e *CloudRequestEngine) fetchEvidenceKeys() ([]string, error) {
	// The evidence-keys endpoint does not take the resource key, avoiding
	// sending the key to an endpoint that ignores it.
	raw, err := e.getEndpoint(e.evidenceKeysEndpoint, false)
	if err != nil {
		return nil, err
	}
	var keys []string
	if err := json.Unmarshal(raw, &keys); err != nil {
		return nil, NewCloudRequestError("could not parse evidence keys response", err)
	}
	return keys, nil
}

func (e *CloudRequestEngine) getEndpoint(endpoint string, appendResource bool) ([]byte, error) {
	u := endpoint
	if appendResource && e.resourceKey != "" {
		if strings.Contains(u, "?") {
			u += "&resource=" + url.QueryEscape(e.resourceKey)
		} else {
			u += "?resource=" + url.QueryEscape(e.resourceKey)
		}
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, e.licenseKeys.Error(err, asterisks)
	}
	e.setCommonHeaders(req)
	resp, err := e.httpClient.Do(req)
	if err != nil {
		return nil, NewCloudRequestError(
			hide(fmt.Sprintf("error contacting cloud service at '%s'", endpoint), e.licenseKeys),
			e.licenseKeys.With(e.resourceKey).Error(err, asterisks))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	resp.Header = hideInHeaders(resp.Header, e.licenseKeys)
	e.logWarnings(raw, e.licenseKeys)
	if err := e.checkResponse(endpoint, resp.StatusCode, resp.Header, raw, e.licenseKeys); err != nil {
		return nil, err
	}
	return []byte(e.licenseKeys.ReplaceInJSON(string(raw), asterisks)), nil
}

// --- Recovery mode -------------------------------------------------------

func (e *CloudRequestEngine) inRecovery() (time.Time, bool) {
	if e.recoveryDuration <= 0 {
		return time.Time{}, false
	}
	e.recMu.Lock()
	defer e.recMu.Unlock()
	if e.now().Before(e.recoveryUntil) {
		return e.recoveryUntil, true
	}
	return time.Time{}, false
}

// recordFailure counts a failed request toward the recovery period when it
// says the cloud service is in trouble.
func (e *CloudRequestEngine) recordFailure(err error) {
	if e.recoveryDuration <= 0 || !signalsServiceTrouble(err) {
		return
	}
	now := e.now()
	e.recMu.Lock()
	defer e.recMu.Unlock()
	cutoff := now.Add(-e.failureWindow)
	kept := e.failureTimes[:0]
	for _, t := range e.failureTimes {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	kept = append(kept, now)
	e.failureTimes = kept
	if len(e.failureTimes) >= e.failuresToEnterRecovery {
		e.consecutiveRecoveries++
		e.recoveryUntil = now.Add(e.recoveryDurationFor(e.consecutiveRecoveries))
		e.failureTimes = e.failureTimes[:0]
	}
}

// signalsServiceTrouble reports whether a failed request says the cloud
// service is in trouble, being a request that did not complete, a status of
// 500 or more, a 429, or a success status whose body could not be used. Only
// those count toward the recovery period, because the period stops every
// visitor's requests, and any other status from 400 to 499 answers the
// content of that one request.
// See https://github.com/51Degrees/specifications/blob/e89679e/pipeline-specification/pipeline-elements/cloud-request-engine.md#recovery-mode
func signalsServiceTrouble(err error) bool {
	var cloudErr *CloudRequestError
	if !errors.As(err, &cloudErr) {
		return true
	}
	status := cloudErr.StatusCode
	switch {
	case status == 0, status >= 500, status == http.StatusTooManyRequests:
		return true
	default:
		return status >= 200 && status < 300
	}
}

// recoveryDurationFor returns the recovery duration for the nth consecutive
// trip. With the default multiplier of 1 this is always recoveryDuration; with
// a larger multiplier it grows as recoveryDuration * multiplier^(n-1), capped
// at maxRecoveryDuration when that is positive.
func (e *CloudRequestEngine) recoveryDurationFor(n int) time.Duration {
	if n < 1 || e.recoveryMultiplier <= 1 {
		return e.recoveryDuration
	}
	dur := time.Duration(float64(e.recoveryDuration) * math.Pow(e.recoveryMultiplier, float64(n-1)))
	if e.maxRecoveryDuration > 0 && dur > e.maxRecoveryDuration {
		return e.maxRecoveryDuration
	}
	return dur
}

// recordSuccess is called after a request succeeds so the exponential backoff
// resets to the base recovery duration for any future failures.
func (e *CloudRequestEngine) recordSuccess() {
	if e.recoveryDuration <= 0 {
		return
	}
	e.recMu.Lock()
	e.consecutiveRecoveries = 0
	e.recMu.Unlock()
}

// --- helpers -------------------------------------------------------------

func valueToString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []byte:
		return string(t)
	case []string:
		return strings.Join(t, ",")
	default:
		return fmt.Sprintf("%v", t)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// extractMessages pulls a top-level array of strings (e.g. "errors" or
// "warnings") from a JSON response, tolerating malformed JSON.
func extractMessages(raw []byte, field string) []string {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil
	}
	arr, ok := doc[field]
	if !ok {
		return nil
	}
	var msgs []string
	if err := json.Unmarshal(arr, &msgs); err != nil {
		return nil
	}
	return msgs
}
