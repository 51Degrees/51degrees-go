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
	"encoding/base64"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	secondRegistryURL = "https://second.test/registry"
	hourCard          = "https://card.test/card"
	otherCard         = "https://other.test/card"
	otherKeys         = "https://other.test/keys"
)

// hourHarness is a harness on a clock the test moves. It counts the requests
// that wait for a card.
type hourHarness struct {
	*harness
	clock *testClock
	lines *lineLog
	// waiting has one entry for each request that started to wait for a card.
	waiting chan struct{}
}

// newHourHarness gives a harness with the registries, whose client serves the
// test key's directory. The registry at testRegistryURL lists hourCard, which
// has that directory as its keys.
func newHourHarness(t *testing.T, registries ...string) *hourHarness {
	t.Helper()
	transport := newFakeTransport().with(testDirectoryURL, directoryResponse(testDirectory(""))).
		with(testRegistryURL, registry(hourCard)).with(hourCard, cardFor(hourCard, testDirectoryURL))
	lines := &lineLog{}
	h, clock := clockHarness(t, transport, func(b *Builder) *Builder {
		for _, address := range registries {
			b.SetRegistry(address)
		}
		return b.SetLogger(slog.New(lines))
	})
	out := &hourHarness{harness: h, clock: clock, lines: lines, waiting: make(chan struct{}, 100)}
	h.element.settings.newTimer = func(time.Duration) (<-chan time.Time, func() bool) {
		out.waiting <- struct{}{}
		// Only a test that hangs gets to the end of this.
		return systemTimer(longLimit)
	}
	return out
}

// sign processes a signature of an agent of the default type and gives the
// address of its card, or the empty string.
func (h *hourHarness) sign(t *testing.T) string {
	t.Helper()
	d := h.process(t, signedEvidence())
	wantOutcome(t, d, StatusVerified, ReasonVerified)
	return d.AgentSignatureCardUrl().ValueOrDefault("")
}

// wantSigned fails t where a signature has not the card, or waited for it.
func (h *hourHarness) wantSigned(t *testing.T, when, card string) {
	t.Helper()
	before := len(h.waiting)
	if got := h.sign(t); got != card {
		t.Errorf("%s the card is %q, want %q", when, got, card)
	}
	if waited := len(h.waiting) - before; waited != 0 {
		t.Errorf("%s the request waited, want no wait", when)
	}
}

// firstRead has a signature start the first read, and waits for its end.
func (h *hourHarness) firstRead(t *testing.T) {
	t.Helper()
	h.sign(t)
	waitForRead(t, h.harness)
}

// wantFetched fails t where the address was not fetched that many times.
func (h *hourHarness) wantFetched(t *testing.T, when, address string, times int) {
	t.Helper()
	if got := h.transport.count(address); got != times {
		t.Errorf("%s %s was fetched %d times, want %d", when, address, got, times)
	}
}

// waitForFetch waits until the address was fetched that many times.
func (h *hourHarness) waitForFetch(t *testing.T, address string, times int) {
	t.Helper()
	for i := 0; h.transport.count(address) < times; i++ {
		if i == 6000 {
			t.Fatalf("%s was not fetched %d times in 30 seconds", address, times)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// held gives a copy of the response that comes once release is called.
func held(r *fakeResponse) (response *fakeResponse, release func()) {
	hold := make(chan struct{})
	out := *r
	out.hold = hold
	return &out, sync.OnceFunc(func() { close(hold) })
}

// firstReadWithALaterCard does the first read, where the fetch of hourCard ends
// one minute after that of the registry. The card is so in its hour as the
// registry is read again.
func (h *hourHarness) firstReadWithALaterCard(t *testing.T) {
	t.Helper()
	response, release := held(cardFor(hourCard, testDirectoryURL))
	defer release()
	h.transport.with(hourCard, response)
	h.element.readRegistries()
	h.waitForFetch(t, hourCard, 1)
	h.clock.advance(time.Minute)
	release()
	waitForRead(t, h.harness)
	h.transport.with(hourCard, cardFor(hourCard, testDirectoryURL))
	h.wantSigned(t, "after the first read", hourCard)
}

// A registry and its cards are read again after an hour, and only as a signature
// arrives.
func TestTheRegistryIsReadAgainAfterAnHour(t *testing.T) {
	h := newHourHarness(t, testRegistryURL)
	h.clock.advance(3 * time.Hour)
	h.wantFetched(t, "with no signature", testRegistryURL, 0)
	h.firstRead(t)
	h.wantFetched(t, "after the first signature", testRegistryURL, 1)

	h.clock.advance(59 * time.Minute)
	h.wantSigned(t, "after 59 minutes", hourCard)
	h.wantFetched(t, "after 59 minutes", testRegistryURL, 1)

	h.clock.advance(time.Minute)
	if got := h.sign(t); got != hourCard {
		t.Errorf("after 60 minutes the card is %q, want %q", got, hourCard)
	}
	waitForRead(t, h.harness)
	h.wantFetched(t, "after 60 minutes", testRegistryURL, 2)
	h.wantFetched(t, "after 60 minutes", hourCard, 2)

	h.clock.advance(3 * time.Hour)
	h.wantFetched(t, "with no signature for three hours", testRegistryURL, 2)
}

// A signature asks for the read where it names a key address that a card could
// match, whatever is then found out about it. No other does.
func TestOnlyASignatureACardCouldMatchStartsTheRead(t *testing.T) {
	const cimdCard, cimdKeys = testAgent + "/card.json", testAgent + "/keys.json"
	inline := "data:" + DirectoryMediaType + ";base64," + base64.StdEncoding.EncodeToString([]byte(testDirectory("")))
	for _, c := range []struct {
		name           string
		change         func(*signer)
		status, reason string
		read           bool
	}{
		{"a directory", func(*signer) {}, StatusVerified, ReasonVerified, true},
		{"a jwks_uri", func(s *signer) { s.agent, s.agentParams = cimdKeys, ";type=jwks_uri" }, StatusVerified, ReasonVerified, true},
		{"a directory that cannot be read", func(s *signer) { s.agent = "https://gone.test" }, StatusUnverified, ReasonDirectoryUnavailable, true},
		{"a card", func(s *signer) { s.agent, s.agentParams = cimdCard, ";type=cimd" }, StatusVerified, ReasonVerified, false},
		{"an inline directory", func(s *signer) { s.agent = inline }, StatusVerified, ReasonVerified, false},
		{"an expired signature", func(s *signer) { s.expires = ptr[int64](testCreated + 1) }, StatusInvalid, ReasonExpired, false},
		{"no agent covered", func(s *signer) { s.agent = "" }, StatusUnverified, ReasonNoAgent, false},
		{"no authority covered", func(s *signer) { s.coverAuthority = false }, StatusInvalid, ReasonUnboundSignature, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHourHarness(t, testRegistryURL)
			h.element.settings.allowInlineDirectory = true
			h.transport.with(cimdCard, cardFor(cimdCard, cimdKeys)).with(cimdKeys, &fakeResponse{
				status: http.StatusOK, contentType: JSONMediaType, body: testDirectory("")})
			h.firstRead(t)
			h.clock.advance(time.Hour)
			s := newSigner()
			c.change(s)
			wantOutcome(t, h.process(t, s.signRequest().evidence("header")), c.status, c.reason)
			waitForRead(t, h.harness)
			want := 1
			if c.read {
				want = 2
			}
			h.wantFetched(t, "after 60 minutes", testRegistryURL, want)
		})
	}
}

// The card of a cimd member is kept with its keys for the cache lifetime.
func TestTheCardOfACIMDMemberIsNotReadAgainWithTheRegistries(t *testing.T) {
	const card, keys = testAgent + "/card.json", testAgent + "/keys.json"
	h := newHourHarness(t, testRegistryURL)
	h.transport.with(testRegistryURL, registry(hourCard, card)).with(card, cardFor(card, keys)).with(keys,
		&fakeResponse{status: http.StatusOK, contentType: JSONMediaType, body: testDirectory("")})
	s := newSigner()
	s.agent, s.agentParams = card, ";type=cimd"
	for _, when := range []string{"at first", "after 60 minutes"} {
		wantCard(t, h.process(t, s.signRequest().evidence("header")), card)
		h.wantFetched(t, when, card, 1)
		h.wantFetched(t, when, testRegistryURL, 0)
		h.clock.advance(time.Hour)
	}
}

// However many signatures arrive at once, a registry has one read.
func TestTenSignaturesAtOnceStartOneRead(t *testing.T) {
	h := newHourHarness(t, testRegistryURL)
	h.firstRead(t)
	h.clock.advance(time.Hour)
	response, release := held(registry(hourCard))
	defer release()
	h.transport.with(testRegistryURL, response)
	var all sync.WaitGroup
	before := len(h.waiting)
	for range 10 {
		all.Add(1)
		go func() {
			defer all.Done()
			if got := h.sign(t); got != hourCard {
				t.Errorf("the card is %q, want %q", got, hourCard)
			}
		}()
	}
	for i := 0; len(h.waiting)-before < 10 && i < 6000; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	release()
	all.Wait()
	waitForRead(t, h.harness)
	h.wantFetched(t, "after 10 signatures", testRegistryURL, 2)
	h.wantFetched(t, "after 10 signatures", hourCard, 2)
}

// Each registry has an hour of its own.
func TestOnlyTheRegistryWhoseHourIsOverIsReadAgain(t *testing.T) {
	h := newHourHarness(t, testRegistryURL, secondRegistryURL)
	response, release := held(registry(otherCard))
	defer release()
	h.transport.with(secondRegistryURL, response).with(otherCard, cardFor(otherCard, otherKeys))
	h.sign(t)
	h.waitForFetch(t, secondRegistryURL, 1)
	h.clock.advance(30 * time.Minute)
	release()
	waitForRead(t, h.harness)
	h.clock.advance(30 * time.Minute)
	h.sign(t)
	waitForRead(t, h.harness)
	h.wantFetched(t, "after 60 minutes", testRegistryURL, 2)
	h.wantFetched(t, "after 30 minutes", secondRegistryURL, 1)
}

// While a registry is read again, the card of the read before is used in its
// hour, and then the new one as soon as it is there.
func TestTheCardOfTheReadBeforeIsUsedUntilTheNewOneIsThere(t *testing.T) {
	h := newHourHarness(t, testRegistryURL)
	h.firstReadWithALaterCard(t)
	h.clock.advance(59 * time.Minute)
	renamed := cardFor(hourCard, testDirectoryURL)
	renamed.body = strings.Replace(renamed.body, "Test Agent", "New Name", 1)
	card, releaseCard := held(renamed)
	defer releaseCard()
	last, releaseLast := held(cardFor(otherCard, otherKeys))
	defer releaseLast()
	h.transport.with(testRegistryURL, registry(hourCard, otherCard)).with(hourCard, card).with(otherCard, last)
	h.wantSigned(t, "as the second read starts", hourCard)
	h.waitForFetch(t, hourCard, 2)
	h.wantSigned(t, "before the card is fetched again", hourCard)
	releaseCard()
	h.waitForFetch(t, otherCard, 1)
	d := h.process(t, signedEvidence())
	if got := d.AgentSignatureName().ValueOrDefault(""); got != "New Name" {
		t.Errorf("the name is %q while the read goes on, want the new one", got)
	}
	wantReading(t, h.harness)
	h.wantFetched(t, "in the second read", testRegistryURL, 2)
}

// A card whose hour is over is not used while the registry is read again. The
// request waits for the new one.
func TestARequestWaitsWhereTheHourOfTheCardIsOver(t *testing.T) {
	h := newHourHarness(t, testRegistryURL)
	h.firstReadWithALaterCard(t)
	for range 3 {
		h.clock.advance(2 * time.Hour)
		response, release := held(cardFor(hourCard, testDirectoryURL))
		defer release()
		h.transport.with(hourCard, response)
		before := len(h.waiting)
		card := make(chan string)
		go func() { card <- h.sign(t) }()
		select {
		case <-card:
			t.Fatal("the request did not wait for the card")
		case <-h.waited(before):
		}
		release()
		if got := <-card; got != hourCard {
			t.Errorf("the card is %q, want %q", got, hourCard)
		}
		waitForRead(t, h.harness)
	}
	h.wantFetched(t, "after three quiet times", testRegistryURL, 4)
}

// waited is closed once more requests than before have started to wait.
func (h *hourHarness) waited(before int) <-chan struct{} {
	out := make(chan struct{})
	go func() {
		for len(h.waiting) <= before {
			time.Sleep(time.Millisecond)
		}
		close(out)
	}()
	return out
}

// Of two cards of one registry with the same keys, the later one is used while
// it is the only one there, and the first one listed once that was read.
func TestTheFirstListedCardStandsOnceItWasRead(t *testing.T) {
	h := newHourHarness(t, testRegistryURL)
	h.transport.with(testRegistryURL, registry(otherCard, hourCard))
	h.firstReadWithALaterCard(t)
	h.clock.advance(59 * time.Minute)
	first, release := held(cardFor(otherCard, testDirectoryURL))
	defer release()
	h.transport.with(otherCard, first)
	h.wantSigned(t, "before the first card is fetched", hourCard)
	release()
	waitForRead(t, h.harness)
	h.wantSigned(t, "after the read", otherCard)
}

// Where more than one registry has a card for the keys, the first registry's is
// used, unless only a later one has it in its hour.
func TestTheCardOfTheFirstRegistryThatHasOneIsUsed(t *testing.T) {
	h := newHourHarness(t, testRegistryURL, secondRegistryURL)
	response, release := held(registry(otherCard))
	defer release()
	h.transport.with(secondRegistryURL, response).with(otherCard, cardFor(otherCard, testDirectoryURL))
	h.sign(t)
	h.waitForFetch(t, secondRegistryURL, 1)
	h.clock.advance(30 * time.Minute)
	release()
	waitForRead(t, h.harness)
	h.wantSigned(t, "with both in their hour", hourCard)

	h.clock.advance(30 * time.Minute)
	again, releaseAgain := held(registry(hourCard))
	defer releaseAgain()
	h.transport.with(testRegistryURL, again)
	h.wantSigned(t, "while the first registry is read again", otherCard)
	h.waitForFetch(t, testRegistryURL, 2)
	releaseAgain()
	waitForRead(t, h.harness)
	h.wantSigned(t, "after the read", hourCard)
}

// Two registries are read at once, so in the first read the card of the second is
// used until the first has one.
func TestTheCardOfALaterRegistryIsUsedUntilAnEarlierHasOne(t *testing.T) {
	h := newHourHarness(t, testRegistryURL, secondRegistryURL)
	first, release := held(registry(hourCard))
	defer release()
	h.transport.with(testRegistryURL, first).with(secondRegistryURL, registry(otherCard)).
		with(otherCard, cardFor(otherCard, testDirectoryURL))
	if got := h.sign(t); got != otherCard {
		t.Errorf("before the first registry answers the card is %q, want %q", got, otherCard)
	}
	release()
	waitForRead(t, h.harness)
	h.wantSigned(t, "after the first read", hourCard)
}

// A read that takes more than an hour goes on to the last card, and no second one
// starts beside it. Each card has a value only in its own hour.
func TestAReadOfMoreThanAnHourGoesOn(t *testing.T) {
	h := newHourHarness(t, testRegistryURL)
	slow, release := held(cardFor(otherCard, otherKeys))
	defer release()
	h.transport.with(testRegistryURL, registry(hourCard, otherCard)).with(otherCard, slow)
	if got := h.sign(t); got != hourCard {
		t.Errorf("the card is %q, want %q", got, hourCard)
	}
	h.waitForFetch(t, otherCard, 1)
	h.clock.advance(59 * time.Minute)
	h.wantSigned(t, "after 59 minutes", hourCard)
	h.clock.advance(time.Minute)
	h.wantSigned(t, "after 60 minutes of the read", "")
	h.wantFetched(t, "while the first read runs", testRegistryURL, 1)
	release()
	waitForRead(t, h.harness)
	if card, _, _ := h.element.registries.find(otherKeys); card == nil {
		t.Error("the last card was not read")
	}
	h.wantFetched(t, "after the first read", testRegistryURL, 1)
	if got := h.sign(t); got != hourCard {
		t.Errorf("after the first read the card is %q, want %q", got, hourCard)
	}
	waitForRead(t, h.harness)
	h.wantFetched(t, "after the next signature", testRegistryURL, 2)
}

// What the second read does not give is used until that read ends, and then no
// more. It is tried again only as the registry is read again.
func TestACardTheSecondReadDoesNotGiveIsUsedUntilItEnds(t *testing.T) {
	failed := &fakeResponse{status: http.StatusNotFound}
	for _, c := range []struct {
		name           string
		registry, card *fakeResponse
	}{
		{"no longer listed", registry(otherCard), cardFor(hourCard, testDirectoryURL)},
		{"the card cannot be fetched", registry(hourCard, otherCard), failed},
		{"the registry cannot be fetched", failed, cardFor(hourCard, testDirectoryURL)},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHourHarness(t, testRegistryURL)
			h.firstReadWithALaterCard(t)
			h.clock.advance(59 * time.Minute)
			again, releaseAgain := held(c.registry)
			defer releaseAgain()
			last, releaseLast := held(cardFor(otherCard, otherKeys))
			defer releaseLast()
			h.transport.with(testRegistryURL, again).with(hourCard, c.card).with(otherCard, last)
			h.wantSigned(t, "as the second read starts", hourCard)
			h.waitForFetch(t, testRegistryURL, 2)
			releaseAgain()
			if c.registry != failed {
				h.waitForFetch(t, otherCard, 1)
				h.wantSigned(t, "before the second read ends", hourCard)
			}
			releaseLast()
			waitForRead(t, h.harness)
			h.wantSigned(t, "after the second read", "")
			cards := h.transport.count(hourCard)
			h.clock.advance(59 * time.Minute)
			h.wantSigned(t, "59 minutes later", "")
			h.wantFetched(t, "59 minutes later", testRegistryURL, 2)
			h.wantFetched(t, "59 minutes later", hourCard, cards)
			h.transport.with(testRegistryURL, registry(hourCard)).with(hourCard, cardFor(hourCard, testDirectoryURL))
			h.clock.advance(time.Minute)
			if got := h.sign(t); got != hourCard {
				t.Errorf("after 60 minutes the card is %q, want %q", got, hourCard)
			}
		})
	}
}

// Where the client has not returned from the fetch that ended a read, the next
// read makes no fetch and says why, so the client never has more than one from a
// registry. The registry is then tried again after another hour.
func TestTheNextReadMakesNoFetchWhereTheClientHasNotReturned(t *testing.T) {
	released := make(chan struct{})
	defer close(released)
	transport := newFakeTransport().with(testDirectoryURL, directoryResponse(testDirectory(""))).
		with(testRegistryURL, registry(hourCard, otherCard))
	lines := &lineLog{}
	limit := &readLimit{}
	h, clock := clockHarness(t, transport, func(b *Builder) *Builder {
		return b.SetRegistry(testRegistryURL).SetLogger(slog.New(lines)).SetHTTPClient(
			limit.endedAt(hourCard, stuckTransport{transport, hourCard, false, released}))
	})
	h.element.settings.withTimeout, h.element.settings.clientGrace = limit.with, 0
	const why = "' could not be read because an earlier fetch was still running."
	for i := range 3 {
		h.element.readRegistries()
		waitForRead(t, h)
		if got := transport.count(testRegistryURL); got != 1 {
			t.Errorf("the registry was fetched %d times after read %d, want once", got, i+1)
		}
		if got := len(lines.with("WARN The agent card registry at '" + testRegistryURL + why)); got != i {
			t.Errorf("the log says why %d times after read %d, want %d", got, i+1, i)
		}
		clock.advance(59 * time.Minute)
		h.element.readRegistries()
		waitForRead(t, h)
		clock.advance(time.Minute)
	}
}

// Where two registries are being read, a request waits in the first fetch timeout
// of the read that started last.
func TestARequestWaitsInTheFirstFetchTimeoutOfTheNewestRead(t *testing.T) {
	h := newHourHarness(t, testRegistryURL, secondRegistryURL)
	now, timeout := h.clock.time(), h.element.settings.fetchTimeout
	var waits []time.Duration
	h.element.settings.newTimer = func(left time.Duration) (<-chan time.Time, func() bool) {
		waits = append(waits, left)
		fired := make(chan time.Time)
		close(fired)
		return fired, func() bool { return false }
	}
	for i, ago := range []time.Duration{timeout, time.Minute} {
		r := h.element.registries.all[i]
		r.reading, r.started = true, now.Add(-ago)
	}
	h.element.registryCard(otherKeys, now.Add(time.Hour))
	if want := timeout - time.Minute; len(waits) != 1 || waits[0] != want {
		t.Errorf("the waits are %v, want one of %v", waits, want)
	}
}
