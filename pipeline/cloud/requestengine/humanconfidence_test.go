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

package requestengine

// A request that carries a sealed Human Confidence result redeems it through
// the engine's one request, which names derived.HumanConfidence and
// derived.HumanConfidenceSource and holds no
// transaction taken from the request.
// See https://github.com/51Degrees/specifications/blob/81c1e4df5c7eb923d88ec3b1926d562b0a754ad3/pipeline-specification/features/human-confidence.md#redeeming-through-the-json-call

import (
	"bytes"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// sealedRequest builds an engine asking for requested, sends fd's Evidence
// through it to cs, and gives the form the cloud service was sent.
func sealedRequest(t *testing.T, cs *cloudServer, requested []string,
	evidence map[string]string) *CloudRequestEngine {
	t.Helper()
	srv := httptest.NewServer(cs.handler())
	t.Cleanup(srv.Close)
	b := NewBuilder().
		SetResourceKey("test-key").
		SetLicenseKey("test-license").
		SetEndpoint(srv.URL + "/").
		SetHTTPClient(srv.Client())
	if len(requested) > 0 {
		b.SetRequestedProperties(requested...)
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
	fd := p.CreateFlowData()
	for key, value := range evidence {
		fd.AddEvidence(key, value)
	}
	// A sealed result comes from a page the engine issued, unless the test
	// names the page itself.
	if _, named := evidence[HumanConfidencePageEvidence]; !named && evidence[HumanConfidenceEvidence] != "" {
		fd.AddEvidence(HumanConfidencePageEvidence, e.IssueHumanConfidencePage().ID)
	}
	if err := processAndRead(fd); err != nil {
		t.Fatalf("process: %v", err)
	}
	return e
}

// bothAdded is the list a call that redeems names, where the configured list
// is device.IsMobile alone.
const bothAdded = "device.IsMobile,derived.HumanConfidence,derived.HumanConfidenceSource"

func TestASealedRequestNamesHumanConfidenceAndItsSource(t *testing.T) {
	cs := &cloudServer{jsonBody: `{"device":{"ismobile":true}}`}
	sealedRequest(t, cs, []string{"device.IsMobile"},
		map[string]string{HumanConfidenceEvidence: "sealed"})
	if got := cs.lastForm.Get("values"); got != bothAdded {
		t.Errorf("values is %q, want %q", got, bothAdded)
	}
	if got := cs.lastForm.Get("humanconfidence"); got != "sealed" {
		t.Errorf("humanconfidence is %q, want the sealed result as it arrived", got)
	}
}

// A list that already names either, in any letter case, is sent with only
// the one it lacks added.
func TestASealedRequestDoesNotNameEitherTwice(t *testing.T) {
	for _, test := range []struct{ configured, want []string }{
		{[]string{"device.IsMobile", "DERIVED.humanconfidence"},
			[]string{"device.IsMobile", "DERIVED.humanconfidence", "derived.HumanConfidenceSource"}},
		{[]string{"device.IsMobile", "derived.humanconfidencesource"},
			[]string{"device.IsMobile", "derived.humanconfidencesource", "derived.HumanConfidence"}},
		{[]string{"derived.HumanConfidenceSource", "derived.HumanConfidence"},
			[]string{"derived.HumanConfidenceSource", "derived.HumanConfidence"}},
	} {
		cs := &cloudServer{jsonBody: `{"device":{"ismobile":true}}`}
		sealedRequest(t, cs, test.configured, map[string]string{HumanConfidenceEvidence: "sealed"})
		if got, want := cs.lastForm.Get("values"), strings.Join(test.want, ","); got != want {
			t.Errorf("%v: values is %q, want %q", test.configured, got, want)
		}
	}
}

// With no configured list, a call that redeems still names
// derived.HumanConfidence and derived.HumanConfidenceSource, as the
// specification says, because the cloud service needs a call with a License
// Key to name its Properties.
// See https://github.com/51Degrees/specifications/blob/7a9ec10/pipeline-specification/features/human-confidence.md#redeeming-through-the-json-call
func TestASealedRequestWithNoListNamesHumanConfidence(t *testing.T) {
	cs := &cloudServer{jsonBody: `{"device":{"ismobile":true}}`}
	sealedRequest(t, cs, nil, map[string]string{HumanConfidenceEvidence: "sealed"})
	if got := cs.lastForm.Get("values"); got != "derived.HumanConfidence,derived.HumanConfidenceSource" {
		t.Errorf("values is %q, want derived.HumanConfidence,derived.HumanConfidenceSource", got)
	}
	cs = &cloudServer{jsonBody: `{"device":{"ismobile":true}}`}
	sealedRequest(t, cs, nil, map[string]string{"header.user-agent": "ua"})
	if cs.lastForm.Has("values") {
		t.Errorf("a call that redeems nothing named values %q", cs.lastForm.Get("values"))
	}
}

func TestARequestWithNoSealedResultIsUnchanged(t *testing.T) {
	for _, sealed := range []string{"", "absent"} {
		cs := &cloudServer{jsonBody: `{"device":{"ismobile":true}}`}
		evidence := map[string]string{"query.transaction": "t1"}
		if sealed == "" {
			evidence[HumanConfidenceEvidence] = ""
		}
		sealedRequest(t, cs, []string{"device.IsMobile"}, evidence)
		if got := cs.lastForm.Get("values"); got != "device.IsMobile" {
			t.Errorf("values is %q", got)
		}
		if got := cs.lastForm.Get("transaction"); got != "t1" {
			t.Errorf("transaction is %q, want it sent as before", got)
		}
	}
}

// The added name is left out of the report of Properties not returned, so
// the report is made for the configured list alone.
func TestTheAddedNameIsNotReported(t *testing.T) {
	// The answer leaves out derived, so a report that counted the added name
	// would name it.
	cs := &cloudServer{jsonBody: `{"device":{"ismobile":true}}`}
	var log bytes.Buffer
	pe := newPageEngine(t, cs, "test-license", func(b *Builder) {
		b.SetRequestedProperties("device.IsMobile").
			SetLogger(slog.New(slog.NewTextHandler(&log, nil)))
	})
	page := pe.e.IssueHumanConfidencePage()
	pe.request(HumanConfidenceEvidence, "sealed", HumanConfidencePageEvidence, page.ID)
	if got := cs.lastForm.Get("values"); got != bothAdded {
		t.Fatalf("values is %q", got)
	}
	if strings.Contains(strings.ToLower(log.String()), "derived.humanconfidence") {
		t.Errorf("the report names the added Property: %s", log.String())
	}
	if len(pe.e.requestedProperties) != 1 || pe.e.requestedProperties[0] != "device.IsMobile" {
		t.Errorf("the configured list became %v", pe.e.requestedProperties)
	}
}

// A transaction or challenge in the request, under any prefix and in any
// letter case, is left out of a call that redeems, because only the
// transaction the package kept may go in it.
func TestASealedRequestCarriesNoTransactionFromTheRequest(t *testing.T) {
	cs := &cloudServer{jsonBody: `{"device":{"ismobile":true}}`}
	fromRequest := map[string]string{
		HumanConfidenceEvidence: "sealed",
		"query.transaction":     "from-the-page",
		"header.Transaction":    "from-a-header",
		"cookie.CHALLENGE":      "from-a-cookie",
		"challenge":             "with-no-prefix",
	}
	sealedRequest(t, cs, nil, fromRequest)
	for field, values := range cs.lastForm {
		switch lower := strings.ToLower(field); {
		case lower == "challenge":
			t.Errorf("the call holds %s = %q", field, values)
		case lower == "transaction":
			if field != "transaction" || len(values) != 1 {
				t.Errorf("the call holds %s = %q, want one transaction", field, values)
			}
			for _, from := range fromRequest {
				if values[0] == from {
					t.Errorf("the call's transaction %q came from the request", from)
				}
			}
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
	fd := p.CreateFlowData()
	fd.AddEvidence(HumanConfidenceEvidence, "")
	if CarriesSealedResult(fd) {
		t.Error("an empty value counts as a sealed result")
	}
	fd = p.CreateFlowData()
	fd.AddEvidence(HumanConfidenceEvidence, nil)
	if CarriesSealedResult(fd) {
		t.Error("a nil value counts as a sealed result")
	}
}

// A value that is empty or only white space, as .NET's
// String.IsNullOrWhiteSpace has it, is not a sealed result, and any other
// value is.
func TestABlankValueIsNotASealedResult(t *testing.T) {
	p, err := core.NewPipelineBuilder().Build()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	// Every character .NET's Char.IsWhiteSpace counts as white space.
	whiteSpace := []rune{'\t', '\n', '\v', '\f', '\r', ' ', '\u0085', '\u00a0',
		'\u1680', '\u2000', '\u2001', '\u2002', '\u2003', '\u2004', '\u2005',
		'\u2006', '\u2007', '\u2008', '\u2009', '\u200a', '\u2028', '\u2029',
		'\u202f', '\u205f', '\u3000'}
	blank := []string{"", " ", "\t ", string(whiteSpace)}
	for _, r := range whiteSpace {
		blank = append(blank, string(r))
	}
	for _, value := range blank {
		fd := p.CreateFlowData()
		fd.AddEvidence(HumanConfidenceEvidence, value)
		if CarriesSealedResult(fd) {
			t.Errorf("%+q counts as a sealed result", value)
		}
	}
	// Characters .NET does not count as white space, among them some that
	// look blank, are a sealed result, alone or among white space.
	for _, value := range []string{"sealed", " x ", "\u200b", "\u180e", "\ufeff",
		"\u0000", "\u001c", " \u200b ", "\xff", "sealed-result-0123456789ABCDEF"} {
		fd := p.CreateFlowData()
		fd.AddEvidence(HumanConfidenceEvidence, value)
		if !CarriesSealedResult(fd) {
			t.Errorf("%+q does not count as a sealed result", value)
		}
	}
}

// A request whose sealed result is only white space is sent as a request with
// no sealed result: the value is not sent, derived.HumanConfidence is not
// added, the request's own transaction goes as before, and the page's
// transaction is not used, so a sealed result from the page still redeems.
func TestABlankSealedResultIsNotSentAndKeepsThePagesTransaction(t *testing.T) {
	for _, blank := range []string{" ", "\t "} {
		pe := newPageEngine(t, &cloudServer{jsonBody: `{}`}, "test-license", func(b *Builder) {
			b.SetRequestedProperties("device.IsMobile")
		})
		page := pe.e.IssueHumanConfidencePage()
		kept := transactionIn(t, page.ScriptURL("https://cloud.example.com/api/v4/", "r"))
		data := pe.request(HumanConfidenceEvidence, blank, HumanConfidencePageEvidence, page.ID,
			"query.transaction", "from-the-page")
		if held := heldUnder(pe.cs.lastForm, "humanconfidence", "humanconfidencepage"); len(held) > 0 {
			t.Errorf("%+q: the call held %v", blank, held)
		}
		if got := pe.cs.lastForm.Get("values"); got != "device.IsMobile" {
			t.Errorf("%+q: values is %q, want the configured list alone", blank, got)
		}
		if got := pe.cs.lastForm["transaction"]; len(got) != 1 || got[0] != "from-the-page" {
			t.Errorf("%+q: the call held transaction %v, want the request's own", blank, got)
		}
		if data.RedeemsHumanConfidence() {
			t.Errorf("%+q: the request redeems", blank)
		}

		data = pe.request(HumanConfidenceEvidence, "sealed-result-0123456789ABCDEF",
			HumanConfidencePageEvidence, page.ID)
		if got := pe.cs.lastForm["transaction"]; len(got) != 1 || got[0] != kept {
			t.Errorf("%+q: the sealed result after it held transaction %v, want the page's", blank, got)
		}
		if got := pe.cs.lastForm.Get("humanconfidence"); got != "sealed-result-0123456789ABCDEF" {
			t.Errorf("%+q: the sealed result after it was sent as %q", blank, got)
		}
		if got := pe.cs.lastForm.Get("values"); got != bothAdded {
			t.Errorf("%+q: the sealed result after it named %q", blank, got)
		}
		if !data.RedeemsHumanConfidence() {
			t.Errorf("%+q: the sealed result after it does not redeem", blank)
		}
	}
}
