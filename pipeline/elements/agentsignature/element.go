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

package agentsignature

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// source is where one request's signature arrived, and so where every other
// part of the request is read from.
type source struct {
	prefix    string
	signature string
	input     string
	agent     string
	host      string
	protocol  string
	method    string
	path      string
	query     string
}

// keys gives the eight Evidence keys of the source.
func (s *source) keys() []string {
	return []string{s.signature, s.input, s.agent, s.host, s.protocol,
		s.method, s.path, s.query}
}

// headerSource is a request that arrived directly.
var headerSource = &source{
	prefix:    core.PrefixHeader,
	signature: EvidenceSignatureKey,
	input:     EvidenceSignatureInputKey,
	agent:     EvidenceSignatureAgentKey,
	host:      EvidenceHostKey,
	protocol:  EvidenceProtocolKey,
	method:    core.EvidenceRequestMethod,
	path:      core.EvidenceRequestPath,
	query:     core.EvidenceRequestQuery,
}

// querySource is a request forwarded by a caller's own Pipeline, which takes
// the prefix off every key it sends on.
var querySource = &source{
	prefix:    core.PrefixQuery,
	signature: "query.signature",
	input:     "query.signature-input",
	agent:     "query.signature-agent",
	host:      "query.host",
	protocol:  "query.protocol",
	method:    "query.request-method",
	path:      "query.request-path",
	query:     "query.request-query",
}

// acceptedEvidence is the filter of the Element. It lists the eight keys of
// headerSource. It accepts more that it does not list, because a caller learns
// from the list what to send:
//   - Under the query prefix, the same eight names where forwarded Evidence is
//     trusted, and otherwise only the two that say a signature was passed on.
//   - Without a fixed scheme, the scheme of the connection and the three headers a
//     gateway gives a scheme in. The Vary header names the three where they count.
//
// No other query string parameter is accepted, so an ordinary one never takes
// part in a cache key or the ETag.
type acceptedEvidence struct {
	*core.WhitelistFilter
	unlisted *core.WhitelistFilter
	vary     []string
}

func newAcceptedEvidence(s settings) *acceptedEvidence {
	unlisted := []string{querySource.signature, querySource.input}
	if s.trustForwardedEvidence {
		unlisted = querySource.keys()
	}
	f := &acceptedEvidence{WhitelistFilter: core.NewWhitelistFilter(headerSource.keys()...)}
	if s.fixedScheme == "" {
		unlisted = append(append(unlisted, core.EvidenceRequestScheme), gatewayKeys...)
		if s.trustForwardedEvidence {
			f.vary = gatewayKeys
		}
	}
	f.unlisted = core.NewWhitelistFilter(unlisted...)
	return f
}

// Include reports whether the Element accepts key.
func (f *acceptedEvidence) Include(key string) bool {
	return f.WhitelistFilter.Include(key) || f.unlisted.Include(key)
}

// UnlistedVaryKeys gives the headers that count for the scheme and are not
// listed.
func (f *acceptedEvidence) UnlistedVaryKeys() []string { return slices.Clone(f.vary) }

// coveredHeaderNames are the headers a signature may cover that the Element
// reads, being those of its accepted Evidence. A header outside the accepted
// Evidence is outside the cache keys, the ETag and the Vary header, so a
// cached answer could otherwise be given to a request that differs only in
// that header.
var coveredHeaderNames = []string{EvidenceSignatureName,
	EvidenceSignatureInputName, EvidenceSignatureAgentName, "host", "protocol"}

// Element is the Agent Signature Element. Build one with NewBuilder.
//
// A request that carries a Web Bot Auth signature, being a tagged Inner List
// in Signature-Input with a Byte Sequence of the same label in Signature,
// verified or not, also has IsCrawler set to true in the device Element
// Data, so add the Element after Device Detection and outside any parallel
// group. The Element shares that
// Element Data, so an Engine with a cache is refused under the device key.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md
type Element struct {
	*core.BaseElement
	settings settings
	client   *http.Client
	fetcher  *fetcher
	// registryFetcher reads the registries and their cards, and remembers the
	// cards it warned of apart from the addresses that requests name.
	registryFetcher *fetcher
	cache           *directoryCache

	cardsOnce sync.Once
	cards     *cardsPending

	loggedMu            sync.Mutex
	sharedSecretsLogged warnedSet
	pendingLogged       warnedSet
	failuresLogged      warnedSet
	cardFailuresLogged  warnedSet

	closeOnce sync.Once
	closed    chan struct{}
}

// warnedSet holds a SHA-256 digest of each key a warning was written for, up to
// maximumLoggedKeys of them, and is emptied every warnedReset. A digest has one
// size, where a key can be as long as what was sent.
type warnedSet struct {
	keys map[string]struct{}
	// since is when the first of the keys was added, with the monotonic
	// reading the clock gave it.
	since time.Time
}

// cardsPending is the read of the registries, which requests wait on for at
// most the wait budget.
type cardsPending struct {
	done  chan struct{}
	cards map[string]*agentCard
}

// propertyTypes are the types of the Properties' values.
var (
	textType = reflect.TypeOf(engines.AspectPropertyValue[string]{})
	timeType = reflect.TypeOf(engines.AspectPropertyValue[time.Time]{})
)

func newElement(s settings, logger *slog.Logger) *Element {
	// A Builder that NewBuilder didn't make has neither of these.
	if s.clock == nil {
		s.clock = time.Now
	}
	if s.newTimer == nil {
		s.newTimer = systemTimer
	}
	if s.parse == nil {
		s.parse = parseDictionary
	}
	e := &Element{
		BaseElement: core.NewBaseElement(DataKey, newAcceptedEvidence(s), logger),
		settings:    s,
		closed:      make(chan struct{}),
	}
	e.client = s.client
	if e.client == nil {
		// A client the Element makes for itself does not follow redirects,
		// because the address fetched is chosen by whoever sent the request,
		// and a redirect would move the fetch somewhere the checks made
		// before the request never saw.
		// It has a transport of its own, so that closing the Element closes
		// only its own connections, and so that a key directory cannot hold a
		// fetch with megabytes of response headers.
		// The transport resolves each host itself and connects only to an
		// address it checked. It connects directly rather than through a
		// proxy, so the address it connects to is the one it checked.
		transport := &http.Transport{
			DialContext:            newCheckedDialer(s.lookup, s.dial).DialContext,
			ForceAttemptHTTP2:      true,
			IdleConnTimeout:        idleConnectionTimeout,
			MaxResponseHeaderBytes: maximumResponseHeaderBytes,
		}
		if s.rootCAs != nil {
			transport.TLSClientConfig = &tls.Config{RootCAs: s.rootCAs}
		}
		e.client = &http.Client{Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			}}
	}
	e.fetcher = &fetcher{
		client:           e.client,
		logger:           e.Logger(),
		clock:            s.clock,
		userAgent:        userAgentProduct + "/" + version(),
		maxResponseBytes: s.maxResponseBytes,
		closed:           e.closed,
		firstFailure: func(key string) bool {
			return e.rememberOnce(&e.failuresLogged, key)
		},
	}
	e.cache = newDirectoryCache(e.fetcher, s.clock, s.newTimer, s.cacheSize, cacheTimes{
		lifetime:         s.cacheLifetime,
		negativeLifetime: s.negativeCacheLifetime,
		waitBudget:       s.waitBudget,
		fetchTimeout:     s.fetchTimeout,
	})
	registryFetcher := *e.fetcher
	registryFetcher.firstFailure = func(key string) bool {
		return e.rememberOnce(&e.cardFailuresLogged, key)
	}
	e.registryFetcher = &registryFetcher
	var props []core.PropertyMetadata
	for _, name := range []string{PropertyStatus, PropertyReason, PropertyAgent,
		PropertyKeyID, PropertyAlgorithm, PropertyCreated, PropertyExpires,
		PropertyNonce, PropertyPurpose, PropertyName, PropertyProductToken,
		PropertyCardURL} {
		t := textType
		if name == PropertyCreated || name == PropertyExpires {
			t = timeType
		}
		props = append(props, core.PropertyMetadata{Name: name, Element: e,
			Category: "Agent Signature", Type: t, Available: true})
	}
	e.SetProperties(props)
	e.startReachabilityCheck()
	return e
}

// SharedDataKeys gives the key of the device Element Data, in which the
// Element sets IsCrawler.
func (e *Element) SharedDataKeys() []string { return []string{DeviceDataKey} }

// OnPipelineAdded writes one warning where Device Detection comes after the
// Element in the Pipeline, because Device Detection would then replace the
// IsCrawler the Element sets. The Pipeline gives its Flow Elements in the
// order they run, with each parallel group at its place, so the order is read
// with or without a group. Where the Element and Device Detection share a
// group, the two write the device Element Data at the same time, and that
// writes one warning too. The Pipeline is still built.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L312-L319
func (e *Element) OnPipelineAdded(p core.Pipeline) error {
	switch placement(p.FlowElements(), e) {
	case placedAfter:
		e.Logger().Warn(logDeviceDetectionAfter)
	case placedBeside:
		e.Logger().Warn(logDeviceDetectionBeside)
	}
	return e.BaseElement.OnPipelineAdded(p)
}

// Where Device Detection runs, as placement finds it.
const (
	placedBefore = iota
	placedAfter
	placedBeside
)

// placement reports whether a Flow Element with the device key comes after e
// in elements, which run in order, or shares a parallel group with it. A
// group counts at its place in the order, whatever depth e or Device
// Detection is at inside it.
func placement(elements []core.FlowElement, e *Element) int {
	seen := false
	for _, element := range elements {
		if holds(element, e) {
			if writesDevice(element) {
				return placedBeside
			}
			seen = true
			continue
		}
		if seen && writesDevice(element) {
			return placedAfter
		}
	}
	return placedBefore
}

// holds reports whether element is e, or is a group holding e at any depth.
func holds(element core.FlowElement, e *Element) bool {
	if element == core.FlowElement(e) {
		return true
	}
	if group, ok := element.(interface{ Children() []core.FlowElement }); ok {
		for _, child := range group.Children() {
			if holds(child, e) {
				return true
			}
		}
	}
	return false
}

// writesDevice reports whether element has the device key, or is a group
// holding one at any depth.
func writesDevice(element core.FlowElement) bool {
	if strings.EqualFold(element.DataKey(), DeviceDataKey) {
		return true
	}
	if group, ok := element.(interface{ Children() []core.FlowElement }); ok {
		for _, child := range group.Children() {
			if writesDevice(child) {
				return true
			}
		}
	}
	return false
}

// Close abandons the fetches still running. The Element does not close an
// HTTP client the caller supplied.
func (e *Element) Close() error {
	e.closeOnce.Do(func() {
		close(e.closed)
		e.cache.close()
		if e.settings.client == nil {
			e.client.CloseIdleConnections()
		}
	})
	return nil
}

// isClosed reports whether Close has been called.
func (e *Element) isClosed() bool {
	select {
	case <-e.closed:
		return true
	default:
		return false
	}
}

// startReachabilityCheck fetches the configured address once in the
// background, where one is set, and says in the log whether this deployment
// can reach an agent's keys at all. A deployment with no outbound access
// answers every signed request Unverified, which otherwise looks like agents
// behaving oddly. Nothing waits for the check and its outcome changes
// nothing.
func (e *Element) startReachabilityCheck() {
	checkURL := e.settings.reachabilityCheckURL
	if checkURL == "" {
		return
	}
	go func() {
		reason := "the check did not complete"
		defer func() {
			if r := recover(); r != nil && !e.isClosed() {
				e.Logger().Error(fmt.Sprintf(logReachabilityBad, checkURL, reason))
			}
		}()
		ctx, cancel := context.WithTimeout(e.cache.stop, e.settings.fetchTimeout)
		defer cancel()
		// The check logs its own outcome below, so the fetch logs nothing,
		// as no request is involved, and it leaves the address's warning to
		// the first request that names it.
		quiet := *e.fetcher
		quiet.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
		quiet.firstFailure = func(string) bool { return false }
		entry := quiet.fetch(ctx, checkURL, AgentTypeDirectory)
		if entry.succeeded() {
			e.Logger().Info(fmt.Sprintf(logReachabilityGood, checkURL))
			return
		}
		// An Element closed while the check ran is an ordinary shutdown,
		// not a deployment that cannot reach the keys.
		if !e.isClosed() {
			e.Logger().Error(fmt.Sprintf(logReachabilityBad, checkURL, entry.failure))
		}
	}()
}

// withoutPanic runs a call to code of the application's HTTP client on a
// goroutine that nothing waits for, where a panic would end the process.
func withoutPanic(call func()) {
	defer func() { _ = recover() }()
	call()
}

// Process adds the Element Data, and sets IsCrawler in the device Element
// Data where the request carries a Web Bot Auth signature. It never fails,
// whatever the headers hold.
func (e *Element) Process(fd core.FlowData) error {
	evidence := fd.Evidence()
	src := e.findSource(evidence)
	signature, hasSignature := signatureText(evidence, src.signature)
	input, hasInput := signatureText(evidence, src.input)
	data := fd.GetOrAdd(DataKey, func(core.FlowData) core.ElementData { return newData() })
	// Nearly every request has no signature at all, so that case is answered
	// before anything is parsed, from values that never change.
	if !hasSignature && !hasInput {
		if wasPassedOn(evidence) {
			forwardedNotTrusted.apply(data)
		} else {
			absent.apply(data)
		}
		return nil
	}
	result, webBotAuth := e.evaluate(fd, evidence, src, signature, hasSignature, input, hasInput)
	result.apply(data)
	if webBotAuth {
		setIsCrawler(fd)
	}
	return nil
}

// crawlerValue is the IsCrawler value the Element sets. Device Detection
// gives IsCrawler as text, so the Element writes the same type.
var crawlerValue = engines.NewAspectPropertyValue("true")

// setIsCrawler sets IsCrawler to true in the device Element Data, and
// changes nothing else there. Where the Pipeline has no Device Detection,
// there is nothing to set, and that is not an error.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L288-L299
func setIsCrawler(fd core.FlowData) {
	device, err := fd.Get(DeviceDataKey)
	if err != nil || device == nil {
		return
	}
	device.Set(PropertyIsCrawler, crawlerValue)
}

// findSource gives the source a request's signature arrived under. Evidence
// under the query prefix is used only where forwarded Evidence is trusted,
// because a web integration turns query string parameters into Evidence
// under that prefix, and a visitor could otherwise put a captured signature,
// a host and a path in the address bar and have those checked in place of
// the request that arrived.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L124-L156
func (e *Element) findSource(evidence core.Evidence) *source {
	if e.settings.trustForwardedEvidence {
		if _, ok := signatureText(evidence, querySource.signature); ok {
			return querySource
		}
		if _, ok := signatureText(evidence, querySource.input); ok {
			return querySource
		}
	}
	return headerSource
}

// wasPassedOn reports whether another server passed on a Web Bot Auth signature
// that this Element does not check. It is asked only where no signature was found
// to check. The text is looked for and nothing is parsed. The input is looked at
// first, as almost no request has it.
func wasPassedOn(evidence core.Evidence) bool {
	input, ok := signatureText(evidence, querySource.input)
	if !ok || !strings.Contains(input, TagWebBotAuth) {
		return false
	}
	_, ok = signatureText(evidence, querySource.signature)
	return ok
}

// signatureText gives the value of a signature header as text, and false
// where it is absent. A value of nothing but spaces and tabs is absent too,
// because a structured field with no members is not sent at all.
// See https://www.rfc-editor.org/rfc/rfc9651#section-3.2
func signatureText(evidence core.Evidence, key string) (string, bool) {
	text, ok := evidenceText(evidence, key)
	if !ok || strings.Trim(text, " \t") == "" {
		return "", false
	}
	return text, true
}

// evidenceText gives an Evidence value as text, and false where it is absent.
func evidenceText(evidence core.Evidence, key string) (string, bool) {
	raw, ok := evidence.Get(key)
	if !ok || raw == nil {
		return "", false
	}
	switch v := raw.(type) {
	case string:
		return v, true
	case fmt.Stringer:
		return v.String(), true
	}
	return fmt.Sprint(raw), true
}

// evaluate decides the outcome of a request that carries at least one of the
// two signature headers, and whether it carries a Web Bot Auth signature.
func (e *Element) evaluate(fd core.FlowData, evidence core.Evidence, src *source, signatureHeader string,
	hasSignature bool, inputHeader string, hasInput bool) (*outcome, bool) {
	o := &outcome{missing: noValueNotSent}
	if !hasSignature || !hasInput {
		return o.fail(StatusInvalid, ReasonMalformed, noValueMalformed), false
	}
	// The signatures of the request share what is read from its headers.
	resolver := &evidenceResolver{evidence: evidence, src: src, settings: &e.settings,
		dictionaries: map[string]*sfDictionary{}, trimmed: map[string]string{}}
	input, ok := resolver.dictionary(EvidenceSignatureInputName, inputHeader)
	if !ok {
		return o.fail(StatusInvalid, ReasonMalformed, noValueMalformed), false
	}
	signature, ok := resolver.dictionary(EvidenceSignatureName, signatureHeader)
	if !ok {
		return o.fail(StatusInvalid, ReasonMalformed, noValueMalformed), false
	}
	webBotAuth := carriesWebBotAuth(input, signature)
	candidates, ok := buildCandidates(input, signature)
	if !ok {
		return o.fail(StatusInvalid, ReasonMalformed, noValueMalformed), webBotAuth
	}
	var agents []signatureAgent
	if header, ok := signatureText(evidence, src.agent); ok {
		if agents, ok = parseSignatureAgents(header, e.settings.allowLegacySignatureAgent,
			func(text string) (*sfDictionary, bool) { return resolver.dictionary(EvidenceSignatureAgentName, text) }); !ok {
			return o.fail(StatusInvalid, ReasonMalformed, noValueMalformed), webBotAuth
		}
		if len(agents) > 0 {
			o.agent = agents[0].value
		}
	}
	// Every signature carrying the Web Bot Auth tag is checked, because the
	// protocol draft has a verifier check each one and its reverse proxy
	// case sends two. The first that verifies answers the request, and where
	// none does the first tagged signature's outcome is reported. The number
	// checked is bounded, because each can cost a directory wait and the
	// header is written by the sender.
	// The request waits for one wait budget in all, across every signature,
	// directory and card, counted from here.
	waitEnd := e.settings.clock().Add(e.settings.waitBudget)
	var first *outcome
	checked := 0
	for i := range candidates {
		if candidates[i].tag != TagWebBotAuth {
			continue
		}
		if checked >= maximumSignaturesChecked {
			break
		}
		checked++
		attempt := &outcome{missing: noValueNotSent, agent: o.agent}
		result := e.evaluateCandidate(fd, resolver, &candidates[i], agents, attempt, waitEnd)
		if result.status == StatusVerified {
			return e.withRegistryCard(result, waitEnd), webBotAuth
		}
		if first == nil {
			first = result
		}
	}
	if first != nil {
		return e.withRegistryCard(first, waitEnd), webBotAuth
	}
	return o.fail(StatusInvalid, ReasonTagMismatch, noValueWrongTag), webBotAuth
}

// evaluateCandidate takes one signature through the checks, from its
// parameters to the check against the key the agent publishes.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L337-L438
func (e *Element) evaluateCandidate(fd core.FlowData, resolver *evidenceResolver,
	c *signatureCandidate, agents []signatureAgent, o *outcome, waitEnd time.Time) *outcome {
	o.keyID, o.nonce, o.algorithm = c.keyID, c.nonce, c.algorithm
	// A list of covered components that names one identifier twice breaks
	// RFC 9421 section 2.1, so it is refused before anything else about the
	// signature is read.
	if repeatsAnIdentifier(c.covered) {
		return o.fail(StatusInvalid, ReasonMalformed, noValueMalformed)
	}
	// A time outside the range the Element can hold is not a time at all.
	// Carrying it forward as the nearest time that can be held would make a
	// created far in the future read as one long ago, which would then pass
	// the check below rather than fail it.
	if c.created != nil {
		t, ok := fromUnixSeconds(*c.created)
		if !ok {
			return o.fail(StatusInvalid, ReasonMalformed, noValueMalformed)
		}
		o.created = &t
	}
	if c.expires != nil {
		t, ok := fromUnixSeconds(*c.expires)
		if !ok {
			return o.fail(StatusInvalid, ReasonMalformed, noValueMalformed)
		}
		o.expires = &t
	}
	if o.created == nil || o.expires == nil || c.keyID == "" {
		return o.fail(StatusInvalid, ReasonMissingParameter, noValueNotSent)
	}
	if reason := e.checkTimes(*o.created, *o.expires); reason != "" {
		return o.fail(StatusInvalid, reason, noValueNotSent)
	}
	agent := findAgent(c, agents)
	if agent == nil {
		return o.fail(StatusUnverified, ReasonNoAgent, noValueNoAgent)
	}
	o.agent = agent.value
	// A key set carried in the header is chosen by whoever sent the request,
	// so a signature that checks out against it shows only that the sender
	// holds the matching private key.
	if agent.inline != nil && !e.settings.allowInlineDirectory {
		return o.fail(StatusUnverified, ReasonInlineDirectory, noValueInlineDirectory)
	}
	// A signature covering neither @authority nor @target-uri would check
	// out just as well against a request to any other site, so one captured
	// anywhere could be replayed here.
	if !coversTheRequest(c) {
		return o.fail(StatusInvalid, ReasonUnboundSignature, noValueUnbound)
	}
	base, built := buildSignatureBase(c.covered, c.params, resolver)
	switch built {
	case baseUnavailable:
		return o.fail(StatusUnverified, ReasonComponentUnavailable, noValueNotSent)
	case baseTooLarge:
		return o.fail(StatusUnverified, ReasonBaseTooLarge, noValueNotSent)
	}
	agent.data = fd
	entry := e.cache.lookup(agent, waitEnd)
	if entry == nil {
		e.logDirectoryPending(agent.keyURL, fd)
		return o.fail(StatusTimeout, ReasonDirectoryPending, noValueNotSent)
	}
	if !entry.succeeded() {
		return o.fail(StatusUnverified, ReasonDirectoryUnavailable, noValueNotSent)
	}
	// Once the directory has been read, what the agent publishes about
	// itself is reported whatever the later checks decide.
	o.directoryRead = true
	o.purpose = entry.directory.purpose
	if entry.card != nil {
		o.applyCard(entry.card)
	} else if agent.keyURL != "" {
		o.cardKeyURL = agent.keyURL
	}
	key := entry.directory.findKey(c.keyID)
	if key == nil {
		return o.fail(StatusInvalid, ReasonUnknownKey, noValueNotSent)
	}
	if !key.validAt(*c.created) {
		return o.fail(StatusInvalid, ReasonKeyExpired, noValueNotSent)
	}
	algorithm := resolveAlgorithm(key, c.algorithm)
	o.algorithm = algorithm.name
	if !algorithm.supported {
		e.reportUnsupportedAlgorithm(algorithm.name, c.keyID, fd)
		return o.fail(StatusUnverified, ReasonUnsupportedAlgorithm, noValueNotSent)
	}
	if !verify(algorithm.name, key, []byte(base), c.signature) {
		return o.fail(StatusInvalid, ReasonSignatureMismatch, noValueNotSent)
	}
	o.status, o.reason = StatusVerified, ReasonVerified
	return o
}

// checkTimes gives the reason a signature's times rule it out, or the empty
// string where they do not.
func (e *Element) checkTimes(created, expires time.Time) string {
	now := e.settings.clock()
	skew := e.settings.clockSkew
	if created.Add(-skew).After(now) {
		return ReasonNotYetValid
	}
	if expires.Add(skew).Before(now) {
		return ReasonExpired
	}
	if e.settings.maxLifetime > 0 && expires.Sub(created) > e.settings.maxLifetime {
		return ReasonExpired
	}
	return ""
}

// withRegistryCard fills the card Properties of the outcome the request
// reports from the configured registries, once every signature's directory
// has been waited for. It waits only for what is left of the wait budget,
// and where that runs out the card Properties have no value. A card never
// changes the outcome's status.
func (e *Element) withRegistryCard(o *outcome, waitEnd time.Time) *outcome {
	if o.cardKeyURL == "" {
		return o
	}
	if card := e.registryCard(o.cardKeyURL, waitEnd); card != nil {
		o.applyCard(card)
	}
	return o
}

// registryCard gives the card from the configured registries whose jwks_uri
// is keyURL, or nil. The registries are read once, on a goroutine of its own,
// the first time a request needs them. A request that arrives before the
// read finishes waits for it until waitEnd, the end of the request's wait
// budget, and then gets no card, because a card never changes whether a
// signature is valid.
func (e *Element) registryCard(keyURL string, waitEnd time.Time) *agentCard {
	if len(e.settings.registries) == 0 {
		return nil
	}
	e.cardsOnce.Do(func() {
		p := &cardsPending{done: make(chan struct{})}
		e.cards = p
		go func() {
			defer close(p.done)
			defer func() {
				if r := recover(); r != nil {
					p.cards = nil
					e.fetcher.logRegistry(strings.Join(e.settings.registries, ", "),
						"the read did not complete")
				}
			}()
			p.cards = e.loadCards()
		}()
	})
	select {
	case <-e.cards.done:
		return e.cards.cards[keyURL]
	default:
	}
	left := waitEnd.Sub(e.settings.clock())
	if left <= 0 {
		return nil
	}
	fired, stopTimer := e.settings.newTimer(left)
	defer stopTimer()
	select {
	case <-e.cards.done:
		return e.cards.cards[keyURL]
	case <-fired:
		return nil
	}
}

// loadCards reads every configured registry and the cards it lists, one after
// another, all within one fetch timeout. Where the timeout runs out, each
// registry left unread is logged. A registry that was read has one warning
// that gives how many of its cards could not be, if any, with the cards left
// when the timeout ran out among them. Once the Element is closed these lines
// are at debug level, and a registry left unread says that it was closed.
func (e *Element) loadCards() map[string]*agentCard {
	ctx, cancel := context.WithTimeout(e.cache.stop, e.settings.fetchTimeout)
	defer cancel()
	cards := map[string]*agentCard{}
	for _, registry := range e.settings.registries {
		if ctx.Err() != nil {
			reason := "the fetch timeout ran out before it was read"
			if e.isClosed() {
				reason = "the element was closed before it was read"
			}
			e.registryFetcher.logRegistry(registry, reason)
			continue
		}
		listed := e.registryFetcher.fetchRegistry(ctx, registry)
		notRead := len(listed)
		for _, cardURL := range listed {
			if ctx.Err() != nil {
				break
			}
			card, _ := e.registryFetcher.fetchCard(ctx, cardURL)
			if card == nil {
				continue
			}
			notRead--
			if card.jwksURI != "" {
				cards[card.jwksURI] = card
			}
		}
		if notRead > 0 {
			e.registryFetcher.logCardsNotRead(registry, notRead, len(listed))
		}
	}
	return cards
}

// reportUnsupportedAlgorithm logs a shared secret arriving from an agent,
// which points at a misconfigured agent, at warning level once for each key in
// warnedReset and at debug level after that. The key id is chosen by whoever
// holds the directory, so the set remembered is bounded.
func (e *Element) reportUnsupportedAlgorithm(algorithm, keyID string, fd core.FlowData) {
	if algorithm != AlgorithmHMACSHA256 {
		return
	}
	level := slog.LevelDebug
	if e.Logger().Enabled(context.Background(), slog.LevelWarn) &&
		e.rememberOnce(&e.sharedSecretsLogged, keyID) {
		level = slog.LevelWarn
	}
	if e.Logger().Enabled(context.Background(), level) {
		e.Logger().Log(context.Background(), level, fmt.Sprintf(logSharedSecretAlgorithm,
			algorithm, loggable(core.ErrorLogText(keyID, fd))))
	}
}

// logDirectoryPending logs the first Timeout for each directory in
// warnedReset at warning level, so a slow or unreachable directory shows in
// production logs, and every later one at debug level, so a popular agent's
// slow directory does not drown the log.
func (e *Element) logDirectoryPending(keyURL string, fd core.FlowData) {
	level := slog.LevelDebug
	if e.Logger().Enabled(context.Background(), slog.LevelWarn) &&
		e.rememberOnce(&e.pendingLogged, keyURL) {
		level = slog.LevelWarn
	}
	if e.Logger().Enabled(context.Background(), level) {
		e.Logger().Log(context.Background(), level, fmt.Sprintf(logDirectoryPending,
			loggable(core.ErrorLogText(keyURL, fd)), e.settings.waitBudget.Milliseconds()))
	}
}

// rememberOnce adds key to set, giving true the first time and false
// afterwards, or once the set holds as many as it may. A set whose
// warnedReset has passed is emptied first.
func (e *Element) rememberOnce(set *warnedSet, key string) bool {
	now := e.settings.clock()
	sum := sha256.Sum256([]byte(key))
	digest := string(sum[:])
	e.loggedMu.Lock()
	defer e.loggedMu.Unlock()
	if set.keys == nil || now.Sub(set.since) >= warnedReset {
		set.keys, set.since = map[string]struct{}{}, now
	}
	if _, seen := set.keys[digest]; seen || len(set.keys) >= maximumLoggedKeys {
		return false
	}
	set.keys[digest] = struct{}{}
	return true
}

// coversTheRequest reports whether the signature covers something that ties
// it to the request it arrived on.
func coversTheRequest(c *signatureCandidate) bool {
	for _, component := range c.covered {
		if name, ok := component.asString(); ok && (name == "@authority" || name == "@target-uri") {
			return true
		}
	}
	return false
}

// findAgent gives the Signature-Agent member the signature covers. A member
// the signature does not cover says nothing about the agent, because anyone
// can add a header to a request.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L473-L486
func findAgent(c *signatureCandidate, agents []signatureAgent) *signatureAgent {
	if len(agents) == 0 {
		return nil
	}
	for _, component := range c.covered {
		if name, ok := component.asString(); !ok || name != EvidenceSignatureAgentName {
			continue
		}
		label, ok := stringParameter(component.parameters, "key")
		if _, keyed := parameter(component.parameters, "key"); keyed && !ok {
			// A key that is not a String names no member.
			return nil
		}
		if !ok {
			// The whole header is covered, so it has to name one agent for
			// there to be no doubt which one signed.
			if len(agents) == 1 {
				return &agents[0]
			}
			return nil
		}
		for i := range agents {
			if agents[i].label == label {
				return &agents[i]
			}
		}
		return nil
	}
	return nil
}

// fromUnixSeconds gives a signature time, or false where it names a time
// outside the years 1 to 9999.
func fromUnixSeconds(seconds int64) (time.Time, bool) {
	if seconds < earliestUnixSeconds || seconds > latestUnixSeconds {
		return time.Time{}, false
	}
	return time.Unix(seconds, 0).UTC(), true
}

// evidenceResolver rebuilds the covered components of a request signature
// from the Evidence, reading only the source the signature arrived under,
// because a base built from two different requests is one no agent signed.
type evidenceResolver struct {
	evidence core.Evidence
	src      *source
	settings *settings
	// scheme is settled once, for "@scheme", the default port of "@authority",
	// and the start of "@target-uri". It is empty where it is not known.
	scheme        string
	schemeSettled bool
	// dictionaries holds what each header, by its name in lowercase, was read
	// as, nil where it is no dictionary, so a header is read once however many
	// signatures and components need it.
	dictionaries map[string]*sfDictionary
	// trimmed holds each header, by its name in lowercase, without the space
	// around it, and authority the request's "@authority", empty where there is
	// none. Each is worked out once.
	trimmed          map[string]string
	authority        string
	authoritySettled bool
}

// dictionary reads the header with the name, which holds text, as a dictionary.
func (r *evidenceResolver) dictionary(name, text string) (*sfDictionary, bool) {
	d, found := r.dictionaries[name]
	if !found {
		d, _ = r.settings.parse(text)
		r.dictionaries[name] = d
	}
	return d, d != nil
}

func (r *evidenceResolver) get(key string) (string, bool) { return evidenceText(r.evidence, key) }

func (r *evidenceResolver) resolve(name string, component sfItem) (string, bool) {
	if name == "" {
		return "", false
	}
	// A component of a related request, which only arises when signing a
	// response.
	if _, req := parameter(component.parameters, "req"); req {
		return "", false
	}
	// The strict, byte sequence and trailer forms need the value written
	// again, which the Element does not do, for a header or for a derived
	// component, with or without a key.
	for _, flag := range []string{"sf", "bs", "tr"} {
		if _, ok := parameter(component.parameters, flag); ok {
			return "", false
		}
	}
	if name[0] == '@' {
		return r.derived(name)
	}
	if !isCoveredHeader(name) {
		return "", false
	}
	header, ok := r.get(r.src.prefix + "." + name)
	if !ok {
		return "", false
	}
	if _, keyed := parameter(component.parameters, "key"); keyed {
		if _, ok := stringParameter(component.parameters, "key"); !ok {
			// A key that is not a String names no member to rebuild.
			return "", false
		}
	}
	if label, ok := stringParameter(component.parameters, "key"); ok {
		// RFC 9421 section 2.1.2 puts the strict serialization of the member
		// value on the line, not the text the sender wrote.
		d, ok := r.dictionary(strings.ToLower(name), header)
		if !ok {
			return "", false
		}
		m := d.get(label)
		if m == nil {
			return "", false
		}
		return serializeMember(m), true
	}
	name = strings.ToLower(name)
	value, found := r.trimmed[name]
	if !found {
		value = trimFieldSpace(header)
		r.trimmed[name] = value
	}
	return value, true
}

// requestAuthority gives the authority of the request the signature describes.
func (r *evidenceResolver) requestAuthority() (string, bool) {
	if !r.authoritySettled {
		r.authoritySettled = true
		if host, ok := r.get(r.src.host); ok {
			if authority, ok := buildAuthority(host, r.requestScheme()); ok {
				r.authority = authority
			}
		}
	}
	return r.authority, r.authority != ""
}

// isCoveredHeader reports whether the Element reads a covered header.
func isCoveredHeader(name string) bool {
	for _, accepted := range coveredHeaderNames {
		if strings.EqualFold(accepted, name) {
			return true
		}
	}
	return false
}

// requestScheme gives the scheme of the request the signature describes, or the
// empty string where it is not known.
func (r *evidenceResolver) requestScheme() string {
	if !r.schemeSettled {
		r.schemeSettled = true
		if r.src == querySource {
			r.scheme = givenScheme(r.evidence, r.src.protocol)
		} else {
			r.scheme = requestScheme(r.evidence, r.settings.fixedScheme, r.settings.trustForwardedEvidence)
		}
	}
	return r.scheme
}

func (r *evidenceResolver) derived(name string) (string, bool) {
	switch name {
	case "@authority":
		return r.requestAuthority()
	case "@scheme":
		scheme := r.requestScheme()
		return scheme, scheme != ""
	case "@method":
		// RFC 9421 section 2.2.1 takes the method as the request carried
		// it, with no change to its case.
		method, ok := r.get(r.src.method)
		return method, ok && method != ""
	case "@path":
		// RFC 9421 section 2.2.6. An empty path is the single slash.
		path, ok := r.get(r.src.path)
		if ok && path == "" {
			path = "/"
		}
		return path, ok
	case "@query":
		// RFC 9421 section 2.2.7. A request with no query still has the
		// question mark on its own.
		query, ok := r.get(r.src.query)
		return "?" + query, ok
	case "@target-uri":
		return r.targetURI()
	}
	return "", false
}

// targetURI gives the whole address the request was made to, as RFC 9421
// section 2.2.2 describes. Every part has to be there, because an address
// missing its path or its query is a different address. The Evidence holds
// the query without its '?', so a request with no query and one with an
// empty query look the same, and the common case, no query at all, is what
// is built.
func (r *evidenceResolver) targetURI() (string, bool) {
	scheme := r.requestScheme()
	authority, okAuthority := r.requestAuthority()
	path, okPath := r.get(r.src.path)
	query, okQuery := r.get(r.src.query)
	if scheme == "" || !okAuthority || !okPath || !okQuery {
		return "", false
	}
	if path == "" {
		path = "/"
	}
	if query != "" {
		query = "?" + query
	}
	return scheme + "://" + authority + path + query, true
}

// outcome is what the Element worked out about one request, before it
// becomes the Element Data.
type outcome struct {
	status, reason              string
	agent, keyID, algorithm     string
	nonce, purpose              string
	name, productToken, cardURL string
	created, expires            *time.Time
	directoryRead               bool
	// cardKeyURL is the key address whose card the registries may give,
	// looked for once the request's outcome is decided.
	cardKeyURL string
	// missing is the message a detail Property carries with no value.
	missing string
}

func (o *outcome) fail(status, reason, missing string) *outcome {
	o.status, o.reason, o.missing = status, reason, missing
	return o
}

// applyCard fills the card Properties, and the purpose where the directory
// does not give one.
func (o *outcome) applyCard(c *agentCard) {
	o.name, o.productToken, o.cardURL = c.clientName, c.productToken, c.clientID
	if o.purpose == "" {
		o.purpose = c.purpose
	}
}

// apply writes the outcome into the Element Data.
func (o *outcome) apply(d core.ElementData) {
	text := func(v string) engines.AspectPropertyValue[string] {
		if v == "" {
			return engines.NoValue[string](o.missing)
		}
		return engines.NewAspectPropertyValue(v)
	}
	when := func(v *time.Time) engines.AspectPropertyValue[time.Time] {
		if v == nil {
			return engines.NoValue[time.Time](o.missing)
		}
		return engines.NewAspectPropertyValue(*v)
	}
	card := func(v string) engines.AspectPropertyValue[string] {
		if v == "" {
			return noCard
		}
		return engines.NewAspectPropertyValue(v)
	}
	purpose := engines.NewAspectPropertyValue(o.purpose)
	if o.purpose == "" {
		purpose = purposeNotRead
		if o.directoryRead {
			purpose = purposeNotStated
		}
	}
	d.Set(PropertyStatus, engines.NewAspectPropertyValue(o.status))
	d.Set(PropertyReason, engines.NewAspectPropertyValue(o.reason))
	d.Set(PropertyAgent, text(o.agent))
	d.Set(PropertyKeyID, text(o.keyID))
	d.Set(PropertyAlgorithm, text(o.algorithm))
	d.Set(PropertyCreated, when(o.created))
	d.Set(PropertyExpires, when(o.expires))
	d.Set(PropertyNonce, text(o.nonce))
	d.Set(PropertyPurpose, purpose)
	d.Set(PropertyName, card(o.name))
	d.Set(PropertyProductToken, card(o.productToken))
	d.Set(PropertyCardURL, card(o.cardURL))
}

// noDetail is the values of a request whose signature was not looked at, which
// never change.
type noDetail struct {
	status, reason, text engines.AspectPropertyValue[string]
	time                 engines.AspectPropertyValue[time.Time]
}

func newNoDetail(status, reason, missing string) *noDetail {
	return &noDetail{engines.NewAspectPropertyValue(status), engines.NewAspectPropertyValue(reason),
		engines.NoValue[string](missing), engines.NoValue[time.Time](missing)}
}

var (
	absent              = newNoDetail(StatusAbsent, ReasonNoSignature, noValueAbsent)
	forwardedNotTrusted = newNoDetail(StatusUnverified, ReasonForwardedNotTrusted, noValueForwarded)

	purposeNotRead   = engines.NoValue[string](noValuePurposeNotRead)
	purposeNotStated = engines.NoValue[string](noValuePurposeNotStated)
	noCard           = engines.NoValue[string](noValueNoCard)
)

// apply writes the values into the Element Data.
func (v *noDetail) apply(d core.ElementData) {
	d.Set(PropertyStatus, v.status)
	d.Set(PropertyReason, v.reason)
	d.Set(PropertyAgent, v.text)
	d.Set(PropertyKeyID, v.text)
	d.Set(PropertyAlgorithm, v.text)
	d.Set(PropertyCreated, v.time)
	d.Set(PropertyExpires, v.time)
	d.Set(PropertyNonce, v.text)
	d.Set(PropertyPurpose, purposeNotRead)
	d.Set(PropertyName, noCard)
	d.Set(PropertyProductToken, noCard)
	d.Set(PropertyCardURL, noCard)
}
