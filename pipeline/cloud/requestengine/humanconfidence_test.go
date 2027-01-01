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

package requestengine

// How a request that carries a sealed Human Confidence result redeems it
// through the engine's one request, and what that gives.
// See https://github.com/51Degrees/specifications/blob/989cd787712b130bfa2a221011087586676dd9d8/pipeline-specification/features/human-confidence.md#redeeming-through-the-json-call

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// redeemer is a Pipeline holding only a Cloud Request Engine, against cs.
type redeemer struct {
	t  *testing.T
	cs *cloudServer
	e  *CloudRequestEngine
	p  core.Pipeline
}

func newRedeemer(t *testing.T, cs *cloudServer, license string, requested []string,
	setup ...func(*Builder)) *redeemer {
	t.Helper()
	if cs.evidenceKeys == "" {
		cs.evidenceKeys = `["header.user-agent","query.user-agent",` +
			`"query.humanconfidence","query.transaction"]`
	}
	srv := httptest.NewServer(cs.handler())
	t.Cleanup(srv.Close)
	b := NewBuilder().SetResourceKey("test-key").
		SetEndpoint(srv.URL + "/").SetHTTPClient(srv.Client())
	if license != "" {
		b.SetLicenseKey(license)
	}
	if len(requested) > 0 {
		b.SetRequestedProperties(requested...)
	}
	for _, s := range setup {
		s(b)
	}
	e, err := b.Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	p, err := core.NewPipelineBuilder().AddFlowElement(e).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	t.Cleanup(func() { p.Close() })
	return &redeemer{t, cs, e, p}
}

// page issues a page, failing the test where it can't.
func (r *redeemer) page() HumanConfidencePage {
	r.t.Helper()
	page, err := r.e.HumanConfidencePage()
	if err != nil {
		r.t.Fatal(err)
	}
	return page
}

// send processes a request with evidence, in pairs of key and value, and
// gives the Flow Data, once the request has finished. The form sent is
// cs.lastForm.
func (r *redeemer) send(evidence ...string) core.FlowData {
	r.t.Helper()
	fd := r.p.CreateFlowData()
	for i := 0; i+1 < len(evidence); i += 2 {
		fd.AddEvidence(evidence[i], evidence[i+1])
	}
	_ = processAndRead(fd)
	return fd
}

// sealed sends a sealed result with a page id that has a transaction kept,
// and any more evidence, and gives the page.
func (r *redeemer) sealed(result string, evidence ...string) (HumanConfidencePage, core.FlowData) {
	r.t.Helper()
	page := r.page()
	fd := r.send(append([]string{HumanConfidenceEvidence, result,
		PageEvidence, page.ID()}, evidence...)...)
	return page, fd
}

func TestASealedRequestNamesBothProperties(t *testing.T) {
	r := newRedeemer(t, &cloudServer{jsonBody: `{}`}, "test-license",
		[]string{"device.IsMobile"})
	page, _ := r.sealed("sealed")
	if got := r.cs.lastForm.Get("values"); got !=
		"device.IsMobile,derived.HumanConfidence,derived.HumanConfidenceSource" {
		t.Errorf("values is %q", got)
	}
	if got := r.cs.lastForm.Get("humanconfidence"); got != "sealed" {
		t.Errorf("humanconfidence is %q, want the sealed result as it arrived", got)
	}
	if got := r.cs.lastForm["transaction"]; len(got) != 1 || got[0] != page.transaction {
		t.Errorf("transaction is %v, want only the page's", got)
	}
	if r.cs.lastForm.Has("humanconfidencepage") {
		t.Error("the page id was sent")
	}
}

// A list that already names them, in any letter case, is sent as configured.
func TestASealedRequestDoesNotNameThePropertiesTwice(t *testing.T) {
	r := newRedeemer(t, &cloudServer{jsonBody: `{}`}, "test-license",
		[]string{"DERIVED.humanconfidence", "derived.HumanConfidenceSource"})
	r.sealed("sealed")
	if got := r.cs.lastForm.Get("values"); got !=
		"DERIVED.humanconfidence,derived.HumanConfidenceSource" {
		t.Errorf("values is %q", got)
	}
}

// With no list, a sealed request still names both Properties, as every
// language's does, so the answer carries HumanConfidenceSource where the
// Resource Key alone doesn't include it.
func TestASealedRequestWithNoListNamesBothProperties(t *testing.T) {
	r := newRedeemer(t, &cloudServer{jsonBody: `{}`}, "test-license", nil)
	r.sealed("sealed")
	if got := r.cs.lastForm.Get("values"); got !=
		"derived.HumanConfidence,derived.HumanConfidenceSource" {
		t.Errorf("values is %q", got)
	}
}

// A request with no sealed result and no list still sends no values.
func TestARequestWithNoListAndNoSealedResultSendsNoValues(t *testing.T) {
	r := newRedeemer(t, &cloudServer{jsonBody: `{}`}, "test-license", nil)
	r.send("header.user-agent", "test")
	if r.cs.lastForm.Has("values") {
		t.Errorf("values is %q, want none", r.cs.lastForm.Get("values"))
	}
}

// The added names are left out of the report of Properties not returned,
// so the report is made for the configured list alone.
func TestTheAddedNamesAreNotReported(t *testing.T) {
	r := newRedeemer(t, &cloudServer{jsonBody: `{}`}, "test-license",
		[]string{"device.IsMobile"})
	r.sealed("sealed")
	if len(r.e.requestedProperties) != 1 || r.e.requestedProperties[0] != "device.IsMobile" {
		t.Errorf("the configured list became %v", r.e.requestedProperties)
	}
}

// A request with no sealed result is sent as before, its own transaction
// included, and the page id is never sent.
func TestARequestWithNoSealedResultIsUnchanged(t *testing.T) {
	r := newRedeemer(t, &cloudServer{jsonBody: `{}`}, "test-license",
		[]string{"device.IsMobile"})
	r.send("query.transaction", "t1", PageEvidence, r.page().ID())
	if got := r.cs.lastForm.Get("values"); got != "device.IsMobile" {
		t.Errorf("values is %q", got)
	}
	if got := r.cs.lastForm.Get("transaction"); got != "t1" {
		t.Errorf("transaction is %q, want it sent as before", got)
	}
	if r.cs.lastForm.Has("humanconfidencepage") {
		t.Error("the page id was sent")
	}
}

// Only a query.humanconfidence that isn't blank is a sealed result. A
// humanconfidence from any other Evidence is left out, and so are the
// request's own transaction and challenge, so the cloud service is never
// asked to redeem with a transaction the request chose. A blank one is left
// out and changes nothing else.
func TestAStraySealedResultIsLeftOut(t *testing.T) {
	for _, key := range []string{"cookie.humanconfidence",
		"header.HumanConfidence", "server.humanconfidence", "humanconfidence"} {
		r := newRedeemer(t, &cloudServer{jsonBody: `{}`}, "test-license", nil)
		r.send(key, "sealed-High-y", "query.transaction", "chosen",
			"cookie.challenge", "chosen-too")
		for field := range r.cs.lastForm {
			switch strings.ToLower(field) {
			case "humanconfidence", "transaction", "challenge":
				t.Errorf("%s: the call holds %s = %q", key, field,
					r.cs.lastForm.Get(field))
			}
		}
	}
	for _, blank := range []string{"", " ", "\t\r\n", "\u00a0", "\u3000"} {
		r := newRedeemer(t, &cloudServer{jsonBody: `{}`}, "test-license", nil)
		r.send(HumanConfidenceEvidence, blank, "query.transaction", "t1")
		if r.cs.lastForm.Has("humanconfidence") {
			t.Errorf("%q: a blank sealed result was sent", blank)
		}
		if r.cs.lastForm.Get("transaction") != "t1" {
			t.Errorf("%q: the request's transaction was left out", blank)
		}
	}
}

// unfiltered is a Cloud Request Engine in a Pipeline that gives no Evidence
// key filter, so that Pipeline accepts no key, the engine's own included.
type unfiltered struct{ *CloudRequestEngine }

func (u unfiltered) Process(fd core.FlowData) error {
	return u.CloudRequestEngine.Process(flowDataIn{fd, noFilterPipeline{fd.Pipeline()}})
}

// newUnfilteredRedeemer is newRedeemer with the engine as unfiltered gives it.
func newUnfilteredRedeemer(t *testing.T, cs *cloudServer, setup ...func(*Builder)) *redeemer {
	t.Helper()
	r := newRedeemer(t, cs, "test-license", nil, setup...)
	p, err := core.NewPipelineBuilder().AddFlowElement(unfiltered{r.e}).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	t.Cleanup(func() { p.Close() })
	r.p = p
	return r
}

// Where the Pipeline doesn't accept the sealed result, the request leaves it
// out with any transaction, nothing redeems it, and the page's transaction
// stays kept.
func TestASealedResultNoElementAcceptsIsLeftOut(t *testing.T) {
	r := newUnfilteredRedeemer(t, &cloudServer{jsonBody: `{}`,
		evidenceKeys: `["header.user-agent"]`})
	page, fd := r.sealed("sealed", "header.transaction", "from-a-header")
	for _, field := range []string{"humanconfidence", "transaction"} {
		if r.cs.lastForm.Has(field) {
			t.Errorf("the call holds %s = %q", field, r.cs.lastForm.Get(field))
		}
	}
	wantSealed(t, fd, "Medium", "", msgNothingRedeems)
	if !r.e.transactions.holds(page.ID(), r.e.now()) {
		t.Error("the page's transaction was used by a call that can't redeem")
	}
}

// The reason is the same where the request isn't answered, being one that
// failed and then one a recovery period held back.
func TestASealedResultNoElementAcceptsGivesTheSameReasonUnanswered(t *testing.T) {
	r := newUnfilteredRedeemer(t, &cloudServer{jsonStatus: 500, jsonBody: `boom`,
		evidenceKeys: `["header.user-agent"]`},
		func(b *Builder) { b.SetFailuresToEnterRecovery(1) })
	_, failed := r.sealed("sealed")
	wantSealed(t, failed, "Medium", "", msgNothingRedeems)
	if _, recovering := r.e.inRecovery(); !recovering {
		t.Fatal("the engine isn't in a recovery period")
	}
	_, held := r.sealed("sealed")
	wantSealed(t, held, "Medium", "", msgNothingRedeems)
}

// Until the keys the service lists are known, the engine sends no Evidence, so
// the reason is the request's own.
func TestAFailedDiscoveryGivesTheReasonOfTheRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
	defer srv.Close()
	for failures, want := range map[int]string{
		1: msgNoRequest, 100: msgRequestFailed} {
		e, err := NewBuilder().SetResourceKey("test-key").
			SetLicenseKey("test-license").SetEndpoint(srv.URL + "/").
			SetHTTPClient(srv.Client()).
			SetFailuresToEnterRecovery(failures).Build()
		if err != nil {
			t.Fatalf("build: %v", err)
		}
		p, err := core.NewPipelineBuilder().AddFlowElement(e).Build()
		if err != nil {
			t.Fatalf("build: %v", err)
		}
		defer p.Close()
		r := &redeemer{t: t, e: e, p: p}
		_, fd := r.sealed("sealed")
		wantSealed(t, fd, "Medium", "", want)
	}
}

// The element that gives the redeemed value accepts the sealed result, so it
// is redeemed whatever the cloud service lists.
func TestASealedResultAnotherElementAcceptsIsRedeemed(t *testing.T) {
	r := newRedeemer(t, &cloudServer{jsonBody: `{"derived":{` +
		`"humanconfidence":"High","humanconfidencesource":"Active"}}`,
		evidenceKeys: `["header.user-agent"]`}, "test-license", nil)
	p, err := core.NewPipelineBuilder().AddFlowElement(r.e).
		AddFlowElement(newAccepting(HumanConfidenceEvidence, PageEvidence)).Build()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	r.p = p
	_, fd := r.sealed("sealed")
	wantSealed(t, fd, "High", "Active", "")
	for field, want := range map[string]bool{"humanconfidence": true,
		"transaction": true, "humanconfidencepage": false} {
		if got := r.cs.lastForm.Has(field); got != want {
			t.Errorf("%s was sent = %v, want %v", field, got, want)
		}
	}
}

// A transaction or challenge in the request, under any prefix and in any
// letter case, is left out of a call that redeems, because only the
// transaction the engine kept may go in it.
func TestASealedRequestCarriesNoTransactionFromTheRequest(t *testing.T) {
	r := newRedeemer(t, &cloudServer{jsonBody: `{}`}, "test-license", nil)
	page, _ := r.sealed("sealed",
		"query.transaction", "from-the-page",
		"header.Transaction", "from-a-header",
		"cookie.CHALLENGE", "from-a-cookie",
		"challenge", "with-no-prefix")
	for field, values := range r.cs.lastForm {
		lower := strings.ToLower(field)
		if lower == "challenge" || lower == "transaction" &&
			(len(values) != 1 || values[0] != page.transaction) {
			t.Errorf("the call holds %s = %v", field, values)
		}
	}
}

func TestCarriesSealedResult(t *testing.T) {
	p, err := core.NewPipelineBuilder().Build()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for evidence, want := range map[string]bool{
		"":                       false,
		"query.humanconfidence":  true,
		"QUERY.HumanConfidence":  true,
		"header.humanconfidence": false,
		"cookie.humanconfidence": false,
	} {
		fd := p.CreateFlowData()
		if evidence != "" {
			fd.AddEvidence(evidence, "sealed")
		}
		if got := CarriesSealedResult(fd); got != want {
			t.Errorf("%q gives %v, want %v", evidence, got, want)
		}
	}
	for _, blank := range []string{"", " ", "\t", "\u0085", "\u2028", "\u3000"} {
		fd := p.CreateFlowData()
		fd.AddEvidence(HumanConfidenceEvidence, blank)
		if CarriesSealedResult(fd) {
			t.Errorf("%q counts as a sealed result", blank)
		}
	}
	for _, value := range []string{"x", "\u200b", "\ufeff", " x "} {
		fd := p.CreateFlowData()
		fd.AddEvidence(HumanConfidenceEvidence, value)
		if !CarriesSealedResult(fd) {
			t.Errorf("%q doesn't count as a sealed result", value)
		}
	}
}

// wantSealed fails t unless fd's sealed result gives value and source, or
// Medium and no source with message where source is "".
func wantSealed(t *testing.T, fd core.FlowData, value, source, message string) {
	t.Helper()
	gotValue, gotSource, ok := SealedHumanConfidence(fd)
	if !ok {
		t.Fatal("no sealed result was found")
	}
	if gotValue != value {
		t.Errorf("HumanConfidence is %q, want %q", gotValue, value)
	}
	text, err := gotSource.Value()
	switch {
	case source != "" && (err != nil || text != source):
		t.Errorf("HumanConfidenceSource is %q, %v, want %q", text, err, source)
	case source == "" && gotSource.HasValue():
		t.Errorf("HumanConfidenceSource is %q, want no value", text)
	case source == "" && gotSource.NoValueMessage() != message:
		t.Errorf("HumanConfidenceSource's message is %q, want %q",
			gotSource.NoValueMessage(), message)
	}
}

// A redeemed sealed result gives the answer's Value and source.
func TestARedeemedSealedResultGivesTheValueAndSource(t *testing.T) {
	for _, source := range []string{"Passive", "Active"} {
		for _, value := range []string{"High", "Medium", "Low"} {
			r := newRedeemer(t, &cloudServer{jsonBody: `{"derived":{` +
				`"humanconfidence":"` + value + `",` +
				`"humanconfidencesource":"` + source + `"}}`}, "test-license", nil)
			_, fd := r.sealed("sealed")
			wantSealed(t, fd, value, source, "")
		}
	}
}

// Each case where the sealed result isn't redeemed gives Medium and no
// source, with the message for the case.
// See https://github.com/51Degrees/specifications/blob/989cd787712b130bfa2a221011087586676dd9d8/pipeline-specification/features/human-confidence.md#where-the-sealed-result-is-not-redeemed
func TestEachCaseNotRedeemedSaysWhy(t *testing.T) {
	answer := func(derived string) *cloudServer {
		return &cloudServer{jsonBody: `{"derived":{` + derived + `}}`}
	}
	const redeemed = `"humanconfidence":"High","humanconfidencesource":"Active"`
	for _, tc := range []struct {
		name    string
		cs      *cloudServer
		license string
		page    bool
		message string
	}{
		{"no License Key", answer(redeemed), "", true, msgNoLicenseKey},
		{"no transaction kept", answer(redeemed), "test-license", false, msgNoTransaction},
		{"the request failed", &cloudServer{jsonStatus: 500, jsonBody: `boom`},
			"test-license", true, msgRequestFailed},
		{"HumanConfidence not covered", &cloudServer{jsonBody: `{"errors":` +
			`["The License Key does not cover HumanConfidence."]}`},
			"test-license", true, msgNotCovered},
		{"another error", &cloudServer{jsonBody: `{"errors":["Broken."]}`},
			"test-license", true, msgRequestFailed},
		{"no derived", &cloudServer{jsonBody: `{"device":{}}`}, "test-license",
			true, msgNoHumanConfidence},
		{"no humanconfidence", answer(`"humanconfidencesource":"Active"`),
			"test-license", true, msgNoHumanConfidence},
		{"Unknown", answer(`"humanconfidence":"Unknown","humanconfidencesource":"Active"`),
			"test-license", true, msgUnknownHumanConfidence},
		{"null humanconfidence", answer(`"humanconfidence":null`),
			"test-license", true, msgUnknownHumanConfidence},
		{"high in lower case", answer(`"humanconfidence":"high","humanconfidencesource":"Active"`),
			"test-license", true, msgUnknownHumanConfidence},
		{"an unknown source", answer(`"humanconfidence":"High","humanconfidencesource":"Both"`),
			"test-license", true, msgNoSource},
		{"no source", answer(`"humanconfidence":"High"`), "test-license", true, msgNoSource},
		{"the cloud's null reason", answer(`"humanconfidence":"Medium",` +
			`"humanconfidencesource":null,"humanconfidencesourcenullreason":` +
			`"No value: the sealed result was replayed. Each one redeems once, ` +
			`so get a new one from the page."`), "test-license", true,
			"No value: the sealed result was replayed. Each one redeems once, " +
				"so get a new one from the page."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRedeemer(t, tc.cs, tc.license, nil)
			// Not a word, because a reason has the sealed result left out.
			evidence := []string{HumanConfidenceEvidence, "q1Z-9_xK.sealed"}
			if tc.page {
				evidence = append(evidence, PageEvidence, r.page().ID())
			}
			wantSealed(t, r.send(evidence...), "Medium", "", tc.message)
		})
	}
}

// With no Cloud Request Engine data, nothing redeems.
func TestNothingRedeemsWithNoCloudRequestEngine(t *testing.T) {
	p, err := core.NewPipelineBuilder().Build()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	fd := p.CreateFlowData()
	fd.AddEvidence(HumanConfidenceEvidence, "sealed")
	_ = fd.Process()
	wantSealed(t, fd, "Medium", "", msgNothingRedeems)
	fd = p.CreateFlowData()
	if _, _, ok := SealedHumanConfidence(fd); ok {
		t.Error("a request with no sealed result gave the sealed Properties")
	}
}
