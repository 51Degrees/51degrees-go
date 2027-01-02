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

package humanconfidence_test

// The tests the specification requires of a package that redeems a sealed
// Human Confidence result, against a fake of the cloud service's JSON call
// that answers as the service does.
// See https://github.com/51Degrees/specifications/blob/989cd787712b130bfa2a221011087586676dd9d8/pipeline-specification/features/human-confidence.md#required-tests

import (
	"bytes"
	"compress/gzip"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/humanconfidence"
	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/derivedproperty"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/usagesharing"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines/missingproperty"
)

const (
	testResource = "test-resource-key"
	testLicense  = "test-license-key-0123456789"
	// sealedHigh redeems to High once, and is replayed after that.
	sealedHigh = "sealed-High-AAAABBBBCCCCDDDD"
)

// The messages the specification words for each case where a sealed result
// isn't redeemed.
// See https://github.com/51Degrees/specifications/blob/989cd787712b130bfa2a221011087586676dd9d8/pipeline-specification/features/human-confidence.md#where-the-sealed-result-is-not-redeemed
const (
	msgNothingRedeems         = "No value: nothing in the Pipeline redeems the sealed result. Add a Cloud Request Engine with a License Key valid for Human Confidence, as the package documentation shows."
	msgNoLicenseKey           = "No value: the Cloud Request Engine has no License Key. Give it a License Key valid for Human Confidence."
	msgNoTransaction          = "No value: no transaction is kept for this page. Send the sealed result once, with its page id, to the server that served the page."
	msgNoRequest              = "No value: the Cloud Request Engine made no request, because it is in a recovery period. Try again later."
	msgRequestFailed          = "No value: the request to the remote server failed or timed out. Check the connection to the remote server and try again."
	msgNotCovered             = "No value: the License Key does not cover HumanConfidence. Use a License Key valid for Human Confidence."
	msgNoHumanConfidence      = "No value: the remote server returned no HumanConfidence. Check that the cloud endpoint supports Human Confidence."
	msgUnknownHumanConfidence = "No value: the remote server returned a HumanConfidence this package does not know. Update the package."
	msgNoSource               = "No value: the remote server returned a HumanConfidenceSource this package does not know. Update the package."
)

// The cloud service's null reason for HumanConfidenceSource for each status
// but success.
var statusReasons = map[string]string{
	"expired":     "No value: the sealed result expired. Redeem it within 10 seconds of it being made.",
	"replayed":    "No value: the sealed result was replayed. Each one redeems once, so get a new one from the page.",
	"unreadable":  "No value: the sealed result was unreadable. Send it exactly as the page received it, with its transaction.",
	"unconfirmed": "No value: the redemption was unconfirmed. Try again.",
}

// fakeCloud stands in for the cloud service's JSON call. A sealed result
// named sealed-<Value>-... redeems to that Value once, and is replayed after
// that. sealed-expired-... and sealed-unconfirmed-... give those statuses,
// and any other sealed result is unreadable. A sealed result redeems only
// with a transaction: the one madeWith lists for it, or any where it lists
// none. Every answer to a call that holds a sealed result is 200. A success
// gives the Value and HumanConfidenceSource Active. Any other status gives
// Medium, and HumanConfidenceSource null with the reason for the status.
// status and body, where set, replace the answer.
type fakeCloud struct {
	server   *httptest.Server
	requests atomic.Int64
	status   int
	body     string
	passive  string
	delay    time.Duration

	mu       sync.Mutex
	redeemed map[string]bool
	forms    []url.Values
	madeWith map[string]string
}

func newFakeCloud(t *testing.T) *fakeCloud {
	c := &fakeCloud{
		redeemed: map[string]bool{},
		madeWith: map[string]string{},
		passive:  `{"derived":{"humanconfidence":"High","humanconfidencesource":"Passive"}}`,
	}
	c.server = httptest.NewServer(http.HandlerFunc(c.json))
	t.Cleanup(c.server.Close)
	return c
}

func (c *fakeCloud) json(w http.ResponseWriter, r *http.Request) {
	c.requests.Add(1)
	r.ParseForm()
	c.mu.Lock()
	c.forms = append(c.forms, r.PostForm)
	c.mu.Unlock()
	if c.delay > 0 {
		time.Sleep(c.delay)
	}
	w.Header().Set("Content-Type", "application/json")
	if c.status != 0 || c.body != "" {
		if c.status != 0 {
			w.WriteHeader(c.status)
		}
		io.WriteString(w, c.body)
		return
	}
	sealed := r.PostForm.Get("humanconfidence")
	if sealed == "" {
		io.WriteString(w, c.passive)
		return
	}
	value, status := c.redeem(sealed, r.PostForm.Get("transaction"))
	if status == "success" {
		io.WriteString(w, `{"derived":{"humanconfidence":"`+value+
			`","humanconfidencesource":"Active"}}`)
		return
	}
	io.WriteString(w, `{"derived":{"humanconfidence":"Medium",`+
		`"humanconfidencesource":null,"humanconfidencesourcenullreason":"`+
		statusReasons[status]+`"}}`)
}

// redeem gives the Value and status the service gives for sealed, sent with
// transaction.
func (c *fakeCloud) redeem(sealed, transaction string) (string, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	parts := strings.SplitN(sealed, "-", 3)
	made, listed := c.madeWith[sealed]
	if len(parts) < 3 || parts[0] != "sealed" || transaction == "" ||
		(listed && made != transaction) {
		return "Medium", "unreadable"
	}
	switch parts[1] {
	case "High", "Medium", "Low":
		if c.redeemed[sealed] {
			return "Medium", "replayed"
		}
		c.redeemed[sealed] = true
		return parts[1], "success"
	case "expired", "unconfirmed":
		return "Medium", parts[1]
	}
	return "Medium", "unreadable"
}

// lastForm is the form of the last call.
func (c *fakeCloud) lastForm() url.Values {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.forms) == 0 {
		return nil
	}
	return c.forms[len(c.forms)-1]
}

// setup configures the Cloud Request Engine before it is built.
type setup func(*requestengine.Builder)

// build makes a Pipeline of a Cloud Request Engine and the Human Confidence
// Engine against c, logging to log.
func build(t *testing.T, c *fakeCloud, log io.Writer, setups ...setup) (core.Pipeline, *humanconfidence.Engine) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	b := requestengine.NewBuilder().
		SetLogger(logger).
		SetResourceKey(testResource).
		SetLicenseKey(testLicense).
		SetDataEndpoint(c.server.URL + "/json").
		SetHTTPClient(c.server.Client()).
		SetDiscoveryState(&requestengine.DiscoveryState{
			EvidenceKeys: []string{"header.user-agent", requestengine.HumanConfidenceEvidence},
			Products:     map[string]requestengine.ProductMeta{},
		})
	for _, s := range setups {
		s(b)
	}
	cre, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	engine := humanconfidence.New(logger)
	p, err := core.NewPipelineBuilder().SetLogger(logger).
		SetSuppressProcessExceptions(true).
		AddFlowElement(cre).AddFlowElement(engine).Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p, engine
}

// newPage issues a page from the Pipeline's Cloud Request Engine, as the
// server does when it serves the page.
func newPage(t *testing.T, p core.Pipeline) requestengine.HumanConfidencePage {
	t.Helper()
	cre, ok := p.GetElement(requestengine.DataKey).(*requestengine.CloudRequestEngine)
	if !ok {
		t.Fatal("the Pipeline has no Cloud Request Engine")
	}
	page, err := cre.HumanConfidencePage()
	if err != nil {
		t.Fatal(err)
	}
	return page
}

// process processes a request carrying sealed, where it is not empty, from
// a page just issued where the Pipeline has a Cloud Request Engine, and the
// evidence given.
func process(t *testing.T, p core.Pipeline, sealed string, evidence ...string) core.FlowData {
	t.Helper()
	if _, ok := p.GetElement(requestengine.DataKey).(*requestengine.CloudRequestEngine); ok && sealed != "" {
		evidence = append([]string{requestengine.PageEvidence, newPage(t, p).ID()}, evidence...)
	}
	return processFrom(t, p, sealed, evidence...)
}

// processFrom processes a request carrying sealed, where it is not empty,
// and the evidence given, with no page id of its own.
func processFrom(t *testing.T, p core.Pipeline, sealed string, evidence ...string) core.FlowData {
	t.Helper()
	fd := p.CreateFlowData()
	if sealed != "" {
		fd.AddEvidence("query.humanconfidence", sealed)
	}
	for i := 0; i+1 < len(evidence); i += 2 {
		fd.AddEvidence(evidence[i], evidence[i+1])
	}
	if err := fd.Process(); err != nil {
		t.Fatal(err)
	}
	return fd
}

// read reads a Property of the derived Element Data, failing the test where
// the read fails.
func read(t *testing.T, fd core.FlowData, name string) engines.AspectPropertyValue[string] {
	t.Helper()
	data, err := core.Get[*derivedproperty.Data](fd)
	if err != nil {
		t.Fatalf("reading derived: %v", err)
	}
	value, err := derivedproperty.GetAs[engines.AspectPropertyValue[string]](data, name)
	if err != nil {
		t.Fatalf("reading %s: %v", name, err)
	}
	return value
}

// want checks both Properties, and that the engine added no error. A source
// of "" wants HumanConfidenceSource to have no value, with message where
// one is given.
func want(t *testing.T, fd core.FlowData, engine core.FlowElement, level, source string, message ...string) {
	t.Helper()
	if got, _ := read(t, fd, humanconfidence.HumanConfidence).Value(); got != level {
		t.Errorf("HumanConfidence is %q, want %q", got, level)
	}
	got := read(t, fd, humanconfidence.HumanConfidenceSource)
	text, _ := got.Value()
	switch {
	case source != "" && (!got.HasValue() || text != source):
		t.Errorf("HumanConfidenceSource is %q (%q), want %q", text, got.NoValueMessage(), source)
	case source == "" && got.HasValue():
		t.Errorf("HumanConfidenceSource is %q, want no value", text)
	case source == "" && len(message) > 0 && got.NoValueMessage() != message[0]:
		t.Errorf("HumanConfidenceSource's message is %q, want %q", got.NoValueMessage(), message[0])
	}
	for _, fe := range fd.Errors() {
		if fe.Element == engine {
			t.Errorf("the engine added an error: %v", fe.Err)
		}
	}
}

func TestASealedResultThatRedeemsGivesItsValue(t *testing.T) {
	for _, level := range []string{"High", "Medium", "Low"} {
		c := newFakeCloud(t)
		p, engine := build(t, c, io.Discard)
		fd := process(t, p, "sealed-"+level+"-x")
		want(t, fd, engine, level, humanconfidence.Active)
		if got := c.lastForm().Get("humanconfidence"); got != "sealed-"+level+"-x" {
			t.Errorf("the call held %q, want the sealed result as it arrived", got)
		}
		if got := c.lastForm().Get("license"); got != testLicense {
			t.Error("the call did not hold the configured License Key")
		}
	}
}

// The source is the one the answer gives, Passive or Active, and never one
// the package makes up.
func TestTheSourceIsTheAnswers(t *testing.T) {
	for _, source := range []string{humanconfidence.Passive, humanconfidence.Active} {
		c := newFakeCloud(t)
		c.body = `{"derived":{"humanconfidence":"Low","humanconfidencesource":"` + source + `"}}`
		p, engine := build(t, c, io.Discard)
		want(t, process(t, p, sealedHigh), engine, "Low", source)
	}
}

// The service answers a sealed result it does not redeem with 200, Medium,
// and HumanConfidenceSource null with its reason for the status, which the
// package passes on unchanged.
func TestEachStatusButSuccessGivesMediumAndTheServicesReason(t *testing.T) {
	c := newFakeCloud(t)
	p, engine := build(t, c, io.Discard)
	process(t, p, sealedHigh)
	for status, sealed := range map[string]string{
		"replayed":    sealedHigh,
		"expired":     "sealed-expired-x",
		"unconfirmed": "sealed-unconfirmed-x",
		"unreadable":  "not a sealed result",
	} {
		t.Run(status, func(t *testing.T) {
			want(t, process(t, p, sealed), engine, "Medium", "", statusReasons[status])
		})
	}
}

// Each case where the sealed result is not redeemed gives Medium and no
// source, with the message for the case, and the read adds no error of its
// own.
func TestEachCaseNotRedeemedGivesMediumAndSaysWhy(t *testing.T) {
	answers := map[string]struct {
		status  int
		body    string
		message string
	}{
		"the request failed":                 {http.StatusInternalServerError, `{"error":"broken"}`, msgRequestFailed},
		"the service said HC is not covered": {http.StatusOK, `{"errors":["HumanConfidence is not covered by the License Key"]}`, msgNotCovered},
		"no derived member":                  {http.StatusOK, `{"device":{"ismobile":true}}`, msgNoHumanConfidence},
		"derived holds no humanconfidence":   {http.StatusOK, `{"derived":{"humanconfidencesource":"Active"}}`, msgNoHumanConfidence},
		"humanconfidence is null":            {http.StatusOK, `{"derived":{"humanconfidence":null}}`, msgUnknownHumanConfidence},
		"humanconfidence is Unknown":         {http.StatusOK, `{"derived":{"humanconfidence":"Unknown","humanconfidencesource":"Active"}}`, msgUnknownHumanConfidence},
		"humanconfidence is another word":    {http.StatusOK, `{"derived":{"humanconfidence":"high","humanconfidencesource":"Active"}}`, msgUnknownHumanConfidence},
		"humanconfidence is not text":        {http.StatusOK, `{"derived":{"humanconfidence":3}}`, msgUnknownHumanConfidence},
		"the source is another word":         {http.StatusOK, `{"derived":{"humanconfidence":"High","humanconfidencesource":"Both"}}`, msgNoSource},
		"the answer is not JSON":             {http.StatusOK, `High`, msgRequestFailed},
	}
	for name, answer := range answers {
		t.Run(name, func(t *testing.T) {
			c := newFakeCloud(t)
			c.status, c.body = answer.status, answer.body
			p, engine := build(t, c, io.Discard)
			want(t, process(t, p, sealedHigh), engine, "Medium", "", answer.message)
		})
	}

	t.Run("the request did not complete in time", func(t *testing.T) {
		c := newFakeCloud(t)
		c.delay = 300 * time.Millisecond
		p, engine := build(t, c, io.Discard, func(b *requestengine.Builder) {
			b.SetHTTPClient(&http.Client{Timeout: 50 * time.Millisecond})
		})
		want(t, process(t, p, sealedHigh), engine, "Medium", "", msgRequestFailed)
	})

	t.Run("the service could not be reached", func(t *testing.T) {
		c := newFakeCloud(t)
		c.server.Close()
		p, engine := build(t, c, io.Discard)
		want(t, process(t, p, sealedHigh), engine, "Medium", "", msgRequestFailed)
	})

	t.Run("no request was made, in a recovery period", func(t *testing.T) {
		c := newFakeCloud(t)
		c.status, c.body = http.StatusServiceUnavailable, `{"error":"down"}`
		p, engine := build(t, c, io.Discard, func(b *requestengine.Builder) {
			b.SetFailuresToEnterRecovery(1).SetRecoveryDuration(time.Hour)
		})
		process(t, p, sealedHigh)
		c.status, c.body = 0, ""
		before := c.requests.Load()
		fd := process(t, p, "sealed-Low-y")
		if c.requests.Load() != before {
			t.Fatal("a request was made in the recovery period")
		}
		want(t, fd, engine, "Medium", "", msgNoRequest)
	})

	t.Run("the Cloud Request Engine has no License Key", func(t *testing.T) {
		c := newFakeCloud(t)
		p, engine := build(t, c, io.Discard, func(b *requestengine.Builder) {
			b.SetLicenseKey("")
		})
		fd := process(t, p, sealedHigh)
		want(t, fd, engine, "Medium", "", msgNoLicenseKey)
		waitForRequest(t, fd)
		if c.lastForm().Has("humanconfidence") {
			t.Error("the sealed result was sent with no License Key")
		}
	})

	t.Run("no transaction is kept for the page", func(t *testing.T) {
		c := newFakeCloud(t)
		p, engine := build(t, c, io.Discard)
		fd := processFrom(t, p, sealedHigh)
		want(t, fd, engine, "Medium", "", msgNoTransaction)
		waitForRequest(t, fd)
		if c.lastForm().Has("humanconfidence") || c.lastForm().Has("transaction") {
			t.Errorf("a sealed result with no kept transaction was sent: %v", c.lastForm())
		}
	})

	t.Run("the Pipeline has no Cloud Request Engine", func(t *testing.T) {
		engine := humanconfidence.New(nil)
		p, err := core.NewPipelineBuilder().AddFlowElement(engine).Build()
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		want(t, process(t, p, sealedHigh), engine, "Medium", "", msgNothingRedeems)
	})
}

// A Derived Property Element whose script gives HumanConfidence from the
// request runs before the engine, and the sealed result's Value replaces it.
// Without a sealed result, the script's value is kept.
func TestASealedResultReplacesAValueWorkedOutElsewhere(t *testing.T) {
	c := newFakeCloud(t)
	c.passive = `{"derived":{"humanconfidence":"Low","humanconfidencesource":"Passive"}}`
	cre, err := requestengine.NewBuilder().
		SetResourceKey(testResource).SetLicenseKey(testLicense).
		SetDataEndpoint(c.server.URL + "/json").SetHTTPClient(c.server.Client()).
		SetDiscoveryState(&requestengine.DiscoveryState{EvidenceKeys: []string{}, Products: map[string]requestengine.ProductMeta{}}).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	script := &setsHigh{BaseElement: core.NewBaseElement("script", nil, nil)}
	engine := humanconfidence.New(nil)
	p, err := core.NewPipelineBuilder().AddFlowElement(cre).
		AddFlowElement(script).AddFlowElement(engine).Build()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	want(t, process(t, p, "sealed-Low-z"), engine, "Low", humanconfidence.Active)
	want(t, process(t, p, "sealed-Low-z"), engine, "Medium", "", statusReasons["replayed"])
	if got, _ := read(t, process(t, p, ""), humanconfidence.HumanConfidence).Value(); got != "High" {
		t.Errorf("with no sealed result HumanConfidence is %q, want the value given before", got)
	}
}

// setsHigh writes HumanConfidence High into the derived Element Data, as a
// Derived Property Element's script does.
type setsHigh struct{ *core.BaseElement }

func (s *setsHigh) Process(fd core.FlowData) error {
	data := fd.GetOrAdd(derivedproperty.DataKey,
		func(core.FlowData) core.ElementData { return derivedproperty.NewData() })
	data.(*derivedproperty.Data).Set("HumanConfidence", engines.NewAspectPropertyValue("High"))
	return nil
}

func TestTwoReadsMakeOneRequest(t *testing.T) {
	c := newFakeCloud(t)
	p, _ := build(t, c, io.Discard)
	fd := process(t, p, sealedHigh)
	first, _ := read(t, fd, humanconfidence.HumanConfidence).Value()
	second, _ := read(t, fd, humanconfidence.HumanConfidence).Value()
	if first != "High" || second != "High" {
		t.Errorf("the reads gave %q and %q", first, second)
	}
	if n := c.requests.Load(); n != 1 {
		t.Errorf("%d requests were made, want 1", n)
	}
}

// Two requests with the same sealed result each go to the service, so the
// second is not served the first one's Value from a cache.
func TestASealedRequestIsNotCached(t *testing.T) {
	c := newFakeCloud(t)
	p, engine := build(t, c, io.Discard)
	want(t, process(t, p, sealedHigh), engine, "High", humanconfidence.Active)
	want(t, process(t, p, sealedHigh), engine, "Medium", "", statusReasons["replayed"])
	if n := c.requests.Load(); n != 2 {
		t.Errorf("%d requests were made, want 2", n)
	}
}

// No log entry and no error message holds the sealed result, the
// transaction or the License Key, whether the request works or fails.
func TestNoLogOrErrorHoldsTheSealedResultTheTransactionOrTheLicenseKey(t *testing.T) {
	for name, fail := range map[string]func(*fakeCloud, string){
		"redeemed":   func(*fakeCloud, string) {},
		"status 500": func(c *fakeCloud, echo string) { c.status, c.body = 500, `{"echo":"`+echo+`"}` },
		"errors list": func(c *fakeCloud, echo string) {
			c.body = `{"errors":["refused ` + echo + `"]}`
		},
		"unreachable": func(c *fakeCloud, _ string) { c.server.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			c := newFakeCloud(t)
			var log bytes.Buffer
			p, _ := build(t, c, &log)
			page := newPage(t, p)
			transaction := transactionOf(t, page)
			fail(c, transaction+" "+sealedHigh+" "+testLicense)
			fd := processFrom(t, p, sealedHigh, requestengine.PageEvidence, page.ID())
			read(t, fd, humanconfidence.HumanConfidence)
			var text strings.Builder
			text.Write(log.Bytes())
			for _, fe := range fd.Errors() {
				text.WriteString(fe.Err.Error())
			}
			for _, secret := range []string{sealedHigh, "AAAABBBB", testLicense,
				"0123456789", transaction, transaction[len(transaction)-6:]} {
				if strings.Contains(text.String(), secret) {
					t.Errorf("a log entry or error holds %q:\n%s", secret, text.String())
				}
			}
		})
	}
}

// waitForRequest waits for the Cloud Request Engine's request for fd.
func waitForRequest(t *testing.T, fd core.FlowData) {
	t.Helper()
	data, err := fd.Get(requestengine.DataKey)
	if err != nil {
		t.Fatal(err)
	}
	data.(*requestengine.CloudRequestData).JSONResponse()
}

// transactionOf gives the transaction a page's script address carries.
func transactionOf(t *testing.T, page requestengine.HumanConfidencePage) string {
	t.Helper()
	u, err := url.Parse(page.ScriptURL("https://cloud.example.test/api/v4/", testResource))
	if err != nil {
		t.Fatal(err)
	}
	transaction := u.Query().Get("transaction")
	if transaction == "" {
		t.Fatal("the script address carries no transaction")
	}
	return transaction
}

// Without a sealed result the two Properties are the answer's, and a
// credential that does not carry one gives no value and the service's reason.
func TestWithNoSealedResultThePropertiesAreTheAnswers(t *testing.T) {
	c := newFakeCloud(t)
	p, engine := build(t, c, io.Discard)
	want(t, process(t, p, ""), engine, "High", "Passive")
	if form := c.lastForm(); form.Has("humanconfidence") {
		t.Error("a request with no sealed result sent one")
	}

	c.passive = `{"derived":{"humanconfidence":null,` +
		`"humanconfidencenullreason":"Not in this key.",` +
		`"humanconfidencesource":null,` +
		`"humanconfidencesourcenullreason":"Not in this key either."}}`
	fd := process(t, p, "")
	for name, reason := range map[string]string{
		humanconfidence.HumanConfidence:       "Not in this key.",
		humanconfidence.HumanConfidenceSource: "Not in this key either.",
	} {
		value := read(t, fd, name)
		if value.HasValue() || value.NoValueMessage() != reason {
			t.Errorf("%s has a value %v, or the reason %q, want no value and %q",
				name, value.HasValue(), value.NoValueMessage(), reason)
		}
	}
}

// Without a sealed result, a HumanConfidence other than High, Medium or Low,
// such as Unknown or a sealed result the cloud service seals on every call,
// is never the Value. It reads as left out, with the reason Missing
// Properties gives.
func TestWithNoSealedResultOnlyHighMediumOrLowIsAValue(t *testing.T) {
	reason := missingproperty.ForPropertyNotInResourceKey("HumanConfidence",
		"derived", "derived", nil).Error()
	for _, given := range []string{"Unknown", "eyJzZWFsZWQiOnRydWV9.AAAA", "high", ""} {
		c := newFakeCloud(t)
		c.passive = `{"derived":{"humanconfidence":"` + given +
			`","humanconfidencesource":"Passive"}}`
		p, _ := build(t, c, io.Discard)
		value := read(t, process(t, p, ""), humanconfidence.HumanConfidence)
		if value.HasValue() || value.NoValueMessage() != reason {
			text, _ := value.Value()
			t.Errorf("%q gives %q (%q), want no value and %q", given, text,
				value.NoValueMessage(), reason)
		}
	}
}

// A Property the answer leaves out, as for a credential that does not carry
// it, reads as no value with the reason Missing Properties gives, and so does
// one whose request failed.
// See https://github.com/51Degrees/specifications/blob/989cd787712b130bfa2a221011087586676dd9d8/pipeline-specification/features/human-confidence.md#what-a-consumer-reads
func TestAPropertyTheAnswerLeavesOutGivesTheMissingReason(t *testing.T) {
	c := newFakeCloud(t)
	c.passive = `{"derived":{"humanconfidence":"Medium"},"device":{}}`
	p, _ := build(t, c, io.Discard)
	value := read(t, process(t, p, ""), humanconfidence.HumanConfidenceSource)
	reason := missingproperty.ForPropertyNotInResourceKey("HumanConfidenceSource",
		"derived", "derived", nil).Error()
	if value.HasValue() || value.NoValueMessage() != reason {
		t.Errorf("a Property left out gives %v, %q, want no value and %q",
			value.HasValue(), value.NoValueMessage(), reason)
	}

	c.passive = `{"device":{}}`
	value = read(t, process(t, p, ""), humanconfidence.HumanConfidence)
	reason = missingproperty.ForPropertyNotInResourceKey("HumanConfidence",
		"derived", "derived", nil).Error()
	if value.HasValue() || value.NoValueMessage() != reason {
		t.Errorf("an answer with no derived member gives %q, want %q", value.NoValueMessage(), reason)
	}

	c.status, c.body = http.StatusInternalServerError, `{"error":"broken"}`
	value = read(t, process(t, p, ""), humanconfidence.HumanConfidence)
	reason = missingproperty.ForCloudRequestFailed("HumanConfidence", "derived").Error()
	if value.HasValue() || value.NoValueMessage() != reason {
		t.Errorf("a failed request gives %q, want %q", value.NoValueMessage(), reason)
	}
}

func TestTheEngineMustFollowTheCloudRequestEngine(t *testing.T) {
	c := newFakeCloud(t)
	cre, err := requestengine.NewBuilder().
		SetResourceKey(testResource).SetDataEndpoint(c.server.URL + "/json").
		SetHTTPClient(c.server.Client()).
		SetDiscoveryState(&requestengine.DiscoveryState{EvidenceKeys: []string{}, Products: map[string]requestengine.ProductMeta{}}).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	_, err = core.NewPipelineBuilder().
		AddFlowElement(humanconfidence.New(nil)).AddFlowElement(cre).Build()
	if err == nil {
		t.Error("a Pipeline with the engine before the Cloud Request Engine was built")
	}
}

// The engine accepts no Evidence, as no Cloud Aspect Engine does. The Cloud
// Request Engine accepts the sealed result and the page id.
func TestTheEngineAcceptsNoEvidence(t *testing.T) {
	filter := humanconfidence.New(nil).EvidenceKeyFilter()
	for _, key := range []string{"query.humanconfidence", "query.humanconfidencepage"} {
		if filter.Include(key) {
			t.Errorf("the engine accepts %s", key)
		}
	}
	if keys := filter.(interface{ Keys() []string }).Keys(); len(keys) != 0 {
		t.Errorf("the engine lists the keys %v, want none", keys)
	}
}

// A sealed result made with its page's transaction redeems with it, once,
// and the call holds that transaction alone, whatever transaction or
// challenge the request holds.
// See https://github.com/51Degrees/specifications/blob/989cd787712b130bfa2a221011087586676dd9d8/pipeline-specification/features/human-confidence.md#the-transaction
func TestASealedResultRedeemsWithItsPagesTransaction(t *testing.T) {
	c := newFakeCloud(t)
	p, engine := build(t, c, io.Discard)
	page := newPage(t, p)
	transaction := transactionOf(t, page)
	c.madeWith["sealed-High-a"] = transaction
	fd := processFrom(t, p, "sealed-High-a", requestengine.PageEvidence, page.ID(),
		"query.transaction", "from-the-page", "cookie.Challenge", "from-a-cookie")
	want(t, fd, engine, "High", humanconfidence.Active)
	form := c.lastForm()
	if got := form["transaction"]; len(got) != 1 || got[0] != transaction {
		t.Errorf("the call held transaction %v, want only the kept %q", got, transaction)
	}
	for field := range form {
		if strings.EqualFold(field, "challenge") || strings.EqualFold(field, "humanconfidencepage") {
			t.Errorf("the call held %s", field)
		}
	}
}

// A sealed result redeems with a Usage Sharing Element in the Pipeline, which
// shares neither it nor its page id.
func TestASealedResultRedeemsWithUsageSharingInThePipeline(t *testing.T) {
	var mu sync.Mutex
	var shared strings.Builder
	receiver := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, err := gzip.NewReader(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if _, err := io.Copy(&shared, body); err != nil {
			t.Error(err)
		}
	}))
	defer receiver.Close()
	c := newFakeCloud(t)
	first, engine := build(t, c, io.Discard)
	p, err := core.NewPipelineBuilder().
		AddFlowElement(first.GetElement(requestengine.DataKey)).
		AddFlowElement(engine).
		AddFlowElement(usagesharing.NewBuilder().
			SetSharePercentage(1).
			SetMinimumEntriesPerMessage(1).
			SetShareUsageURL(receiver.URL).
			Build()).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	page := newPage(t, p)
	fd := processFrom(t, p, sealedHigh, requestengine.PageEvidence, page.ID(),
		"query.51D_answer", "the-answer")
	want(t, fd, engine, "High", humanconfidence.Active)
	if got := c.lastForm().Get("humanconfidence"); got != sealedHigh {
		t.Errorf("the call held the sealed result %q", got)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(shared.String(), "the-answer") {
		t.Errorf("the answer isn't shared: %s", shared.String())
	}
	for _, value := range []string{sealedHigh, page.ID()} {
		if strings.Contains(shared.String(), value) {
			t.Errorf("%s is shared", value)
		}
	}
}

// Each page id works once, and another page's transaction never redeems a
// sealed result made with this page's.
func TestATransactionRedeemsForItsOwnPageOnce(t *testing.T) {
	c := newFakeCloud(t)
	p, engine := build(t, c, io.Discard)
	pageA, pageB := newPage(t, p), newPage(t, p)
	c.madeWith["sealed-High-a"] = transactionOf(t, pageA)
	want(t, processFrom(t, p, "sealed-High-a", requestengine.PageEvidence, pageB.ID()),
		engine, "Medium", "", statusReasons["unreadable"])
	want(t, processFrom(t, p, "sealed-High-a", requestengine.PageEvidence, pageA.ID()),
		engine, "High", humanconfidence.Active)
	before := c.requests.Load()
	fd := processFrom(t, p, "sealed-Low-a", requestengine.PageEvidence, pageA.ID())
	want(t, fd, engine, "Medium", "", msgNoTransaction)
	waitForRequest(t, fd)
	if c.requests.Load() != before+1 || c.lastForm().Has("transaction") ||
		c.lastForm().Has("humanconfidence") {
		t.Errorf("a used page id redeemed again: %v", c.lastForm())
	}
}
