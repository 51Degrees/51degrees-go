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

package agentsignature

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/derivedproperty"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// The Element gives its own Properties and leaves the Element Data of every
// other Flow Element as it was, whatever the signature headers hold. The
// Pipeline is a stand-in for Device Detection, then one for IP Intelligence,
// then the Element, then the Derived Property Element running the built-in
// Human Confidence script, and every request sends a desktop Chrome
// User-Agent.

// deviceDataKey is the key the Device Detection stand-in gives its data.
const deviceDataKey = "device"

// desktopChrome is a User-Agent Device Detection reads as no crawler's.
const desktopChrome = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) " +
	"AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36"

// deviceValues are what the Device Detection stand-in gives, in the form the
// Device Detection engines give them, with every check of the Human
// Confidence script passing, so a request is High unless it is a crawler's.
func deviceValues() map[string]any {
	text := engines.NewAspectPropertyValue[string]
	return map[string]any{
		"IsCrawler":          text("false"),
		"HasWebDriver":       text("false"),
		"IsHeadless":         text("false"),
		"IsVisible":          text("true"),
		"BrowserReleaseYear": text("2026"),
		"BrowserReleaseAge":  text("1"),
		"BrowserPreviewYear": text("2026"),
		"BrowserPreviewAge":  text("2"),
	}
}

// standIn adds Aspect Data under its key holding fixed values, in place of
// an engine that needs a data file.
type standIn struct {
	*core.BaseElement
	values map[string]any
}

func newStandIn(key string, values map[string]any) *standIn {
	s := &standIn{BaseElement: core.NewBaseElement(key, nil, nil), values: values}
	var props []core.PropertyMetadata
	for name := range values {
		props = append(props, core.PropertyMetadata{Name: name, Element: s, Available: true})
	}
	s.SetProperties(props)
	return s
}

func (s *standIn) Process(fd core.FlowData) error {
	d := fd.GetOrAdd(s.DataKey(), func(core.FlowData) core.ElementData {
		return engines.NewBaseAspectData()
	})
	for name, value := range s.values {
		d.Set(name, value)
	}
	return nil
}

// deviceFixture is the Pipeline of the tests, with the directory of the test
// key served as the outcome under test needs it.
type deviceFixture struct {
	pipeline core.Pipeline
	hold     chan struct{}
	// log holds what the Pipeline and the Element logged.
	log *strings.Builder
}

type outcomeUnderTest string

const (
	invalid    outcomeUnderTest = StatusInvalid
	unverified outcomeUnderTest = StatusUnverified
	timedOut   outcomeUnderTest = StatusTimeout
	verified   outcomeUnderTest = StatusVerified
)

type fixtureOptions struct {
	withoutElement bool
	withoutSources bool
	trustForwarded bool
}

func newDeviceFixture(t *testing.T, outcome outcomeUnderTest, o fixtureOptions) *deviceFixture {
	t.Helper()
	f := &deviceFixture{log: &strings.Builder{}}
	transport := newFakeTransport()
	switch outcome {
	case unverified:
		transport.with(testDirectoryURL, &fakeResponse{status: http.StatusInternalServerError})
	case timedOut:
		f.hold = make(chan struct{})
		r := directoryResponse(testDirectory(""))
		r.hold = f.hold
		transport.with(testDirectoryURL, r)
		t.Cleanup(func() { close(f.hold) })
	default:
		transport.with(testDirectoryURL, directoryResponse(testDirectory("")))
	}
	b := core.NewPipelineBuilder().SetLogger(logTo(f.log))
	if !o.withoutSources {
		b.AddFlowElement(newStandIn(deviceDataKey, deviceValues())).
			AddFlowElement(newStandIn("ip", map[string]any{
				"HumanProbability": engines.NewAspectPropertyValue("9"),
				"ConnectionType":   engines.NewAspectPropertyValue("Broadband"),
			}))
	}
	if !o.withoutElement {
		budget := 5 * time.Second
		if outcome == timedOut {
			budget = 200 * time.Millisecond
		}
		e, err := NewBuilder().SetHTTPClient(&http.Client{Transport: transport}).
			setClock(func() time.Time { return testNow }).SetWaitBudget(budget).
			SetTrustForwardedEvidence(o.trustForwarded).
			SetLogger(logTo(f.log)).Build()
		if err != nil {
			t.Fatal(err)
		}
		b.AddFlowElement(e)
	}
	if !o.withoutSources {
		d, err := derivedproperty.NewBuilder().
			AddBuiltInScript(derivedproperty.HumanConfidence).Build()
		if err != nil {
			t.Fatal(err)
		}
		b.AddFlowElement(d)
	}
	p, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	f.pipeline = p
	return f
}

func (f *deviceFixture) process(t *testing.T, evidence map[string]any) core.FlowData {
	t.Helper()
	fd := f.pipeline.CreateFlowData()
	t.Cleanup(func() { fd.Close() })
	fd.AddEvidenceMap(evidence)
	if err := fd.Process(); err != nil {
		t.Fatal(err)
	}
	return fd
}

// plain is the Evidence of a desktop Chrome request with no signature.
func plain() map[string]any {
	return map[string]any{"header.user-agent": desktopChrome,
		"header.host": "example.com", "header.protocol": "https"}
}

// signedRequest is plain with the signature s makes.
func signedRequest(s *signer) map[string]any {
	return merged(plain(), s.signRequest().evidence("header"))
}

// humanConfidence gives the HumanConfidence value.
func humanConfidence(t *testing.T, fd core.FlowData) string {
	t.Helper()
	d, err := fd.Get(derivedproperty.DataKey)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := d.Get("HumanConfidence")
	if err != nil {
		t.Fatal(err)
	}
	v, ok := raw.(engines.PropertyValueAccessor)
	if !ok || !v.HasValue() {
		t.Fatalf("HumanConfidence has no value: %v", raw)
	}
	return v.AsInterface().(string)
}

// statusOf gives the AgentSignature status.
func statusOf(t *testing.T, fd core.FlowData) string {
	t.Helper()
	d, err := core.Get[*Data](fd)
	if err != nil {
		t.Fatal(err)
	}
	status, _ := outcomeOf(t, d)
	return status
}

// A request with a Web Bot Auth signature leaves the device data as Device
// Detection added it, whatever the outcome of checking the signature.
func TestASignedRequestLeavesTheDeviceData(t *testing.T) {
	for _, outcome := range []outcomeUnderTest{invalid, unverified, timedOut, verified} {
		t.Run(string(outcome), func(t *testing.T) {
			f := newDeviceFixture(t, outcome, fixtureOptions{})
			s := newSigner()
			if outcome == invalid {
				s.expires = ptr[int64](testCreated + 10)
			}
			fd := f.process(t, signedRequest(s))
			if got := statusOf(t, fd); got != string(outcome) {
				t.Fatalf("the request reached %s, want %s", got, outcome)
			}
			wantUnchanged(t, fd)
		})
	}
}

// wantUnchanged fails t unless the device data holds the values the stand-in
// added and no others, and Human Confidence reads them as before.
func wantUnchanged(t *testing.T, fd core.FlowData) {
	t.Helper()
	d, err := fd.Get(deviceDataKey)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range deviceValues() {
		if got, err := d.Get(name); err != nil || got != want {
			t.Errorf("%s is %v (%v), want %v as Device Detection added it", name, got, err, want)
		}
	}
	if got, want := len(d.AsMap()), len(deviceValues()); got != want {
		t.Errorf("the device data holds %d values, want %d", got, want)
	}
	if got := humanConfidence(t, fd); got != "High" {
		t.Errorf("HumanConfidence is %s, want High", got)
	}
}

// A request with no signature is left as Device Detection found it, with the
// Human Confidence a Pipeline without the Element gives.
func TestAnUnsignedDesktopChromeIsUnchanged(t *testing.T) {
	with := newDeviceFixture(t, verified, fixtureOptions{})
	without := newDeviceFixture(t, verified, fixtureOptions{withoutElement: true})
	fd := with.process(t, plain())
	if got := statusOf(t, fd); got != StatusAbsent {
		t.Errorf("the request is %s, want Absent", got)
	}
	wantUnchanged(t, fd)
	reference := humanConfidence(t, without.process(t, plain()))
	if reference != "High" {
		t.Errorf("HumanConfidence without the Element is %s, want High", reference)
	}
	if got := humanConfidence(t, fd); got != reference {
		t.Errorf("HumanConfidence is %s, want %s as without the Element", got, reference)
	}
}

// Requests with a part of a Web Bot Auth signature missing or unreadable
// leave the device data as Device Detection added it.
func TestARequestWithNoWebBotAuthSignatureIsUnchanged(t *testing.T) {
	good := newSigner().signRequest()
	for name, evidence := range map[string]func() map[string]any{
		"Signature alone": func() map[string]any {
			return merged(plain(), map[string]any{"header.signature": good.signature})
		},
		"Signature-Input alone": func() map[string]any {
			return merged(plain(), map[string]any{"header.signature-input": good.input})
		},
		"Signature-Agent alone": func() map[string]any {
			return merged(plain(), map[string]any{"header.signature-agent": good.agent})
		},
		"another tag": func() map[string]any {
			s := newSigner()
			s.tag = ptr("other")
			return signedRequest(s)
		},
		"the tag as a Token": func() map[string]any {
			s := newSigner()
			s.tagAsToken = true
			return signedRequest(s)
		},
		"no tag": func() map[string]any {
			s := newSigner()
			s.tag = nil
			return signedRequest(s)
		},
		"an unreadable Signature-Input": func() map[string]any {
			return merged(signedRequest(newSigner()),
				map[string]any{"header.signature-input": good.input + ",("})
		},
		"an unreadable Signature": func() map[string]any {
			return merged(signedRequest(newSigner()),
				map[string]any{"header.signature": good.signature + ",("})
		},
		"a tagged label not in Signature": func() map[string]any {
			return merged(signedRequest(newSigner()), map[string]any{
				"header.signature": strings.Replace(good.signature, "sig1=", "sig2=", 1)})
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newDeviceFixture(t, verified, fixtureOptions{})
			fd := f.process(t, evidence())
			wantUnchanged(t, fd)
		})
	}
}

// A Web Bot Auth signature with a Signature-Agent header that cannot be read
// is Invalid.
func TestAnUnreadableSignatureAgentIsInvalid(t *testing.T) {
	f := newDeviceFixture(t, verified, fixtureOptions{})
	fd := f.process(t, merged(signedRequest(newSigner()),
		map[string]any{"header.signature-agent": "("}))
	if got := statusOf(t, fd); got != StatusInvalid {
		t.Errorf("the request is %s, want Invalid", got)
	}
	wantUnchanged(t, fd)
}

// wantSameData fails t unless every Property of got has the value, or the
// message of no value, that it has in want.
func wantSameData(t *testing.T, got, want core.FlowData) {
	t.Helper()
	g, err := core.Get[*Data](got)
	if err != nil {
		t.Fatal(err)
	}
	w, err := core.Get[*Data](want)
	if err != nil {
		t.Fatal(err)
	}
	values := g.AsMap()
	for name, value := range w.AsMap() {
		if values[name] != value {
			t.Errorf("%s is %v, want %v", name, values[name], value)
		}
	}
}

// A Signature or a Signature-Input whose whole value is empty, once the
// spaces and tabs at its ends are taken off, is read as if it was not sent,
// under the header keys and under the query keys where they are trusted. Two
// empty lines are a comma, which is not empty.
// See https://www.rfc-editor.org/rfc/rfc9651#section-3.2
func TestAnEmptySignatureHeaderIsReadAsNotSent(t *testing.T) {
	good := newSigner().signRequest()
	const notSent = "not sent"
	for _, prefix := range []string{"header", "query"} {
		f := newDeviceFixture(t, verified, fixtureOptions{trustForwarded: prefix == "query"})
		unsigned := f.process(t, plain())
		for _, empty := range []string{"", " \t"} {
			for _, c := range []struct{ name, signature, input, status string }{
				{"both empty", empty, empty, StatusAbsent},
				{"Signature empty, no Signature-Input", empty, notSent, StatusAbsent},
				{"no Signature, Signature-Input empty", notSent, empty, StatusAbsent},
				{"Signature empty, Signature-Input good", empty, good.input, StatusInvalid},
				{"Signature good, Signature-Input empty", good.signature, empty, StatusInvalid},
				{"Signature a comma, Signature-Input good", "," + empty, good.input, StatusInvalid},
				{"Signature a comma, Signature-Input empty", "," + empty, empty, StatusInvalid},
				{"Signature a comma, no Signature-Input", "," + empty, notSent, StatusInvalid},
				{"both a comma", "," + empty, "," + empty, StatusInvalid},
				{"both two empty lines", ", " + empty, ", " + empty, StatusInvalid},
			} {
				t.Run(fmt.Sprintf("%s/%q/%s", prefix, empty, c.name), func(t *testing.T) {
					evidence := merged(plain(), good.evidence(prefix))
					for name, value := range map[string]string{".signature": c.signature, ".signature-input": c.input} {
						evidence[prefix+name] = value
						if value == notSent {
							delete(evidence, prefix+name)
						}
					}
					fd := f.process(t, evidence)
					d, err := core.Get[*Data](fd)
					if err != nil {
						t.Fatal(err)
					}
					if c.status == StatusAbsent {
						wantOutcome(t, d, StatusAbsent, ReasonNoSignature)
						wantSameData(t, fd, unsigned)
					} else {
						wantOutcome(t, d, StatusInvalid, ReasonMalformed)
					}
					wantUnchanged(t, fd)
				})
			}
		}
	}
}

// An empty Signature-Agent gives what a request without one gives.
func TestAnEmptySignatureAgentIsReadAsNotSent(t *testing.T) {
	for _, prefix := range []string{"header", "query"} {
		f := newDeviceFixture(t, verified, fixtureOptions{trustForwarded: prefix == "query"})
		evidence := merged(plain(), newSigner().signRequest().evidence(prefix))
		delete(evidence, prefix+".signature-agent")
		without := f.process(t, evidence)
		for _, empty := range []string{"", " \t"} {
			evidence[prefix+".signature-agent"] = empty
			fd := f.process(t, evidence)
			d, err := core.Get[*Data](fd)
			if err != nil {
				t.Fatal(err)
			}
			wantOutcome(t, d, StatusUnverified, ReasonNoAgent)
			wantSameData(t, fd, without)
			wantUnchanged(t, fd)
		}
	}
}

// Where forwarded Evidence is trusted, empty query keys leave the request to
// the header keys, and one query key that is not empty does not.
func TestEmptyQueryKeysLeaveTheHeaderKeys(t *testing.T) {
	f := newDeviceFixture(t, verified, fixtureOptions{trustForwarded: true})
	good := newSigner().signRequest()
	for _, empty := range []string{"", " \t"} {
		for input, want := range map[string]string{empty: StatusVerified, good.input: StatusInvalid} {
			fd := f.process(t, merged(signedRequest(newSigner()), map[string]any{
				"query.signature": empty, "query.signature-input": input}))
			if got := statusOf(t, fd); got != want {
				t.Errorf("query.signature-input %q: the request is %s, want %s", input, got, want)
			}
		}
	}
}

// Where forwarded Evidence is trusted, a signature under the query keys is
// checked.
func TestAForwardedSignatureIsVerified(t *testing.T) {
	f := newDeviceFixture(t, verified, fixtureOptions{trustForwarded: true})
	fd := f.process(t, merged(map[string]any{"header.user-agent": desktopChrome},
		newSigner().signRequest().evidence("query")))
	if got := statusOf(t, fd); got != StatusVerified {
		t.Errorf("the request is %s, want Verified", got)
	}
	wantUnchanged(t, fd)
}

// Anyone can write a signature in an address or a form, so one that was passed
// on is not checked.
func TestAPassedOnSignatureIsNotChecked(t *testing.T) {
	f := newDeviceFixture(t, verified, fixtureOptions{})
	fd := f.process(t, merged(plain(), newSigner().signRequest().evidence("query")))
	if got := statusOf(t, fd); got != StatusUnverified {
		t.Errorf("the status is %s, want %s", got, StatusUnverified)
	}
	wantUnchanged(t, fd)
}

// In a Pipeline with no Device Detection, the Element adds no error and
// reports its own Properties as it does with one.
func TestNoDeviceDetectionIsNoError(t *testing.T) {
	f := newDeviceFixture(t, verified, fixtureOptions{withoutSources: true})
	fd := f.process(t, signedRequest(newSigner()))
	if fd.HasErrors() {
		t.Errorf("processing gave the errors %v", fd.Errors())
	}
	if _, err := fd.Get(deviceDataKey); err == nil {
		t.Error("the Flow Data holds device Element Data")
	}
	if got := statusOf(t, fd); got != StatusVerified {
		t.Errorf("the request is %s, want Verified", got)
	}
	without, _ := core.Get[*Data](fd)
	with, _ := core.Get[*Data](newDeviceFixture(t, verified, fixtureOptions{}).
		process(t, signedRequest(newSigner())))
	withValues := with.AsMap()
	for name, value := range without.AsMap() {
		if withValues[name] != value {
			t.Errorf("%s is %v, want %v as with Device Detection", name, value, withValues[name])
		}
	}
	if len(withValues) != len(without.AsMap()) {
		t.Errorf("%d Properties, want %d as with Device Detection", len(without.AsMap()), len(withValues))
	}
	if strings.Contains(f.log.String(), "level=WARN") || strings.Contains(f.log.String(), "level=ERROR") {
		t.Errorf("a warning or an error was logged:\n%s", f.log)
	}
}

// The Element gives the same Properties before Device Detection, beside it in
// a parallel group, and after it, and logs nothing about the order.
func TestTheElementRunsAnywhereInThePipeline(t *testing.T) {
	for _, layout := range []string{"before", "beside", "after"} {
		t.Run(layout, func(t *testing.T) {
			log := &strings.Builder{}
			e, err := NewBuilder().SetLogger(logTo(log)).SetHTTPClient(&http.Client{
				Transport: newFakeTransport().with(testDirectoryURL,
					directoryResponse(testDirectory("")))}).
				SetWaitBudget(longLimit).SetFetchTimeout(longLimit).
				setClock(func() time.Time { return testNow }).Build()
			if err != nil {
				t.Fatal(err)
			}
			device := newStandIn(deviceDataKey, deviceValues())
			b := core.NewPipelineBuilder().SetLogger(logTo(log))
			switch layout {
			case "before":
				b.AddFlowElement(e).AddFlowElement(device)
			case "beside":
				b.AddParallel(e, device)
			default:
				b.AddFlowElement(device).AddFlowElement(e)
			}
			d, err := derivedproperty.NewBuilder().
				AddBuiltInScript(derivedproperty.HumanConfidence).Build()
			if err != nil {
				t.Fatal(err)
			}
			p, err := b.AddFlowElement(newStandIn("ip", map[string]any{
				"HumanProbability": engines.NewAspectPropertyValue("9"),
				"ConnectionType":   engines.NewAspectPropertyValue("Broadband"),
			})).AddFlowElement(d).Build()
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			fd := p.CreateFlowData()
			defer fd.Close()
			fd.AddEvidenceMap(signedRequest(newSigner()))
			if err := fd.Process(); err != nil {
				t.Fatal(err)
			}
			if got := statusOf(t, fd); got != StatusVerified {
				t.Errorf("the request is %s, want Verified", got)
			}
			wantUnchanged(t, fd)
			if strings.Contains(log.String(), "level=WARN") || strings.Contains(log.String(), "level=ERROR") {
				t.Errorf("a warning or an error was logged:\n%s", log)
			}
		})
	}
}

// A signature is checked where a Signature-Input member is an Inner List
// tagged web-bot-auth with a Byte Sequence under its label in Signature, and
// each header has a member for every label of the other.
// See https://www.rfc-editor.org/rfc/rfc9421#section-4.1
func TestOnlyATaggedInnerListIsChecked(t *testing.T) {
	good := newSigner().signRequest()
	untagged := newSigner()
	untagged.tag = nil
	for _, c := range []struct {
		name           string
		evidence       map[string]any
		status, reason string
	}{
		{"a bare item with the tag", map[string]any{
			"header.signature-input": `sig1=?1;tag="web-bot-auth"`}, StatusInvalid, ReasonMalformed},
		{"an Inner List with the tag", map[string]any{
			"header.signature-input": good.input}, StatusVerified, ReasonVerified},
		{"an Inner List without the tag", map[string]any{
			"header.signature-input": untagged.signRequest().input}, StatusInvalid, ReasonTagMismatch},
		{"an extra Signature member with no input", map[string]any{
			"header.signature": good.signature + ", sig2=:YWJj:"}, StatusInvalid, ReasonMalformed},
		{"an extra Signature-Input member with no signature", map[string]any{
			"header.signature-input": good.input + `, sig2=("@authority")`}, StatusInvalid, ReasonMalformed},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newDeviceFixture(t, verified, fixtureOptions{})
			fd := f.process(t, merged(signedRequest(newSigner()), c.evidence))
			d, err := core.Get[*Data](fd)
			if err != nil {
				t.Fatal(err)
			}
			wantOutcome(t, d, c.status, c.reason)
			wantUnchanged(t, fd)
		})
	}
}

// "Its value is a Byte Sequence containing the signature value for the
// message signature identified by the label." A Signature member of any
// other form is no signature for its label.
// See https://www.rfc-editor.org/rfc/rfc9421#section-4.2
func TestOnlyAByteSequenceIsASignature(t *testing.T) {
	good := newSigner().signRequest()
	for _, c := range []struct {
		name, signature, status, reason string
	}{
		{"a Byte Sequence", good.signature, StatusVerified, ReasonVerified},
		{"a Boolean", "sig1=?1", StatusInvalid, ReasonMalformed},
		{"a Token", "sig1=abc", StatusInvalid, ReasonMalformed},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newDeviceFixture(t, verified, fixtureOptions{})
			fd := f.process(t, merged(signedRequest(newSigner()),
				map[string]any{"header.signature": c.signature}))
			d, err := core.Get[*Data](fd)
			if err != nil {
				t.Fatal(err)
			}
			wantOutcome(t, d, c.status, c.reason)
			wantUnchanged(t, fd)
		})
	}
}

// A signature whose covered components are "host";x=1 to "host";x=3000,
// all distinct, has a base over maximumSignatureBaseBytes. It is not
// checked, and reports Unverified with the reason BaseTooLarge. The same
// signature with "host";x=1 to "host";x=100 has a base under the limit and
// is checked as before.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L515-L523
// and https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/automated-testing.md?plain=1#L391-L396
func TestASignatureBaseOverTheLimitIsNotChecked(t *testing.T) {
	for _, c := range []struct {
		components     int
		status, reason string
	}{
		{3000, StatusUnverified, ReasonBaseTooLarge},
		{100, StatusVerified, ReasonVerified},
	} {
		t.Run(fmt.Sprintf("%d components", c.components), func(t *testing.T) {
			s := newSigner()
			for i := 1; i <= c.components; i++ {
				s.extra = append(s.extra, [2]string{fmt.Sprintf(`"host";x=%d`, i), "example.com"})
			}
			if over := len(s.signRequest().base) > maximumSignatureBaseBytes; over != (c.status == StatusUnverified) {
				t.Fatalf("the base is %d bytes, which is not what the case needs",
					len(s.signRequest().base))
			}
			f := newDeviceFixture(t, verified, fixtureOptions{})
			fd := f.process(t, signedRequest(s))
			d, err := core.Get[*Data](fd)
			if err != nil {
				t.Fatal(err)
			}
			wantOutcome(t, d, c.status, c.reason)
			wantUnchanged(t, fd)
		})
	}
}

// A signature whose covered components name "@authority" twice reports
// Invalid with the reason Malformed.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L370-L378
// and https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/automated-testing.md?plain=1#L388-L390
func TestARepeatedIdentifierIsMalformed(t *testing.T) {
	s := newSigner()
	s.extra = [][2]string{{`"@authority"`, "example.com"}}
	f := newDeviceFixture(t, verified, fixtureOptions{})
	fd := f.process(t, signedRequest(s))
	d, err := core.Get[*Data](fd)
	if err != nil {
		t.Fatal(err)
	}
	wantOutcome(t, d, StatusInvalid, ReasonMalformed)
	wantUnchanged(t, fd)
}
