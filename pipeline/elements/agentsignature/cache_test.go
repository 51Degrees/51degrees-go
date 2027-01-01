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
	"sync"
	"testing"
	"time"
)

// testClock is a clock the test moves forward itself.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock() *testClock { return &testClock{now: testNow} }

func (c *testClock) time() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// otherKeyDirectory is a directory that holds another Ed25519 key and not the
// test key, as a directory reads once the agent has withdrawn the test key.
const otherKeyDirectory = `{"keys":[{"kty":"OKP","crv":"Ed25519",` +
	`"kid":"other-key","x":"11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo"}]}`

// clockHarness gives a harness whose clock the test moves.
func clockHarness(t *testing.T, transport *fakeTransport, configure func(*Builder) *Builder) (*harness, *testClock) {
	t.Helper()
	clock := newTestClock()
	h := newHarness(t, transport, func(b *Builder) *Builder {
		b = b.setClock(clock.time)
		if configure != nil {
			b = configure(b)
		}
		return b
	})
	return h, clock
}

// waitForFetches waits until no fetch is running.
func waitForFetches(t *testing.T, h *harness) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for h.element.cache.running.Load() > 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if h.element.cache.running.Load() > 0 {
		t.Fatal("a fetch was still running after 5 seconds")
	}
}

func signedEvidence() map[string]any {
	return newSigner().signRequest().evidence("header")
}

// A wait takes the timer it is given, for the budget it is given, and starts
// none where the directory is there already.
func TestAWaitUsesTheTimerItIsGiven(t *testing.T) {
	var started []time.Duration
	timer := func(d time.Duration) (<-chan time.Time, func() bool) {
		started = append(started, d)
		fired := make(chan time.Time, 1)
		fired <- testNow
		return fired, func() bool { return false }
	}
	p := newPending()
	if e := p.wait(time.Hour, timer); e != nil {
		t.Errorf("the wait gave %v before there was a directory", e)
	}
	if len(started) != 1 || started[0] != time.Hour {
		t.Errorf("the wait started timers of %v, want one of 1h0m0s", started)
	}
	want := &directoryEntry{}
	p.complete(want)
	if e := p.wait(time.Hour, timer); e != want {
		t.Errorf("the wait gave %v, want the directory that is there", e)
	}
	if len(started) != 1 {
		t.Errorf("the waits started %d timers, want 1", len(started))
	}
}

// A failed fetch is remembered for the negative lifetime, and fetched again
// once that has passed.
func TestAFailedFetchIsFetchedAgainAfterTheNegativeLifetime(t *testing.T) {
	transport := newFakeTransport()
	h, clock := clockHarness(t, transport, nil)
	wantOutcome(t, h.process(t, signedEvidence()), StatusUnverified, ReasonDirectoryUnavailable)
	waitForFetches(t, h)
	clock.advance(DefaultNegativeCacheLifetime - time.Second)
	wantOutcome(t, h.process(t, signedEvidence()), StatusUnverified, ReasonDirectoryUnavailable)
	if got := transport.count(testDirectoryURL); got != 1 {
		t.Fatalf("within the negative lifetime the directory was fetched %d times, want once", got)
	}
	transport.with(testDirectoryURL, directoryResponse(testDirectory("")))
	clock.advance(2 * time.Second)
	wantOutcome(t, h.process(t, signedEvidence()), StatusVerified, ReasonVerified)
	if got := transport.count(testDirectoryURL); got != 2 {
		t.Errorf("after the negative lifetime the directory was fetched %d times, want twice", got)
	}
}

// A stale directory answers at once while one refresh runs.
func TestAStaleDirectoryAnswersWhileOneRefreshRuns(t *testing.T) {
	transport := newFakeTransport().with(testDirectoryURL, directoryResponse(testDirectory("")))
	h, clock := clockHarness(t, transport, nil)
	wantOutcome(t, h.process(t, signedEvidence()), StatusVerified, ReasonVerified)
	waitForFetches(t, h)
	hold := make(chan struct{})
	held := directoryResponse(testDirectory(""))
	held.hold = hold
	transport.with(testDirectoryURL, held)
	clock.advance(DefaultCacheLifetime + time.Second)
	for i := 0; i < 3; i++ {
		wantOutcome(t, h.process(t, signedEvidence()), StatusVerified, ReasonVerified)
	}
	// The refresh runs on its own goroutine, so it may not have reached the
	// transport yet. The cache counts each fetch as it starts it.
	if got := h.element.cache.fetches.Load(); got != 2 {
		t.Errorf("the stale directory started %d fetches in all, want two", got)
	}
	close(hold)
	waitForFetches(t, h)
	if got := transport.count(testDirectoryURL); got != 2 {
		t.Errorf("the directory was fetched %d times in all, want twice", got)
	}
}

// Keys already held answer for one further lifetime while refreshes fail, and
// then stop.
func TestHeldKeysAnswerForOneFurtherLifetimeThenStop(t *testing.T) {
	transport := newFakeTransport().with(testDirectoryURL, directoryResponse(testDirectory("")))
	h, clock := clockHarness(t, transport, nil)
	wantOutcome(t, h.process(t, signedEvidence()), StatusVerified, ReasonVerified)
	waitForFetches(t, h)
	transport.with(testDirectoryURL, &fakeResponse{status: http.StatusInternalServerError})
	clock.advance(DefaultCacheLifetime + time.Second)
	wantOutcome(t, h.process(t, signedEvidence()), StatusVerified, ReasonVerified)
	waitForFetches(t, h)
	clock.advance(DefaultCacheLifetime / 2)
	wantOutcome(t, h.process(t, signedEvidence()), StatusVerified, ReasonVerified)
	waitForFetches(t, h)
	clock.advance(DefaultCacheLifetime / 2)
	wantOutcome(t, h.process(t, signedEvidence()), StatusUnverified, ReasonDirectoryUnavailable)
}

// A directory older than two lifetimes doesn't answer the request that starts
// its refresh, which gets the fresh copy instead.
func TestADirectoryOlderThanTwoLifetimesWaitsForItsRefresh(t *testing.T) {
	transport := newFakeTransport().with(testDirectoryURL, directoryResponse(testDirectory("")))
	h, clock := clockHarness(t, transport, nil)
	wantOutcome(t, h.process(t, signedEvidence()), StatusVerified, ReasonVerified)
	waitForFetches(t, h)
	transport.with(testDirectoryURL, directoryResponse(otherKeyDirectory))
	clock.advance(10 * DefaultCacheLifetime)
	wantOutcome(t, h.process(t, signedEvidence()), StatusInvalid, ReasonUnknownKey)
}

// A max-age shorter than the cache lifetime makes the directory stale sooner.
func TestAShortMaxAgeIsTheDirectorysLifetime(t *testing.T) {
	response := directoryResponse(testDirectory(""))
	response.headers = map[string]string{"Cache-Control": "max-age=60"}
	transport := newFakeTransport().with(testDirectoryURL, response)
	h, clock := clockHarness(t, transport, nil)
	wantOutcome(t, h.process(t, signedEvidence()), StatusVerified, ReasonVerified)
	waitForFetches(t, h)
	clock.advance(59 * time.Second)
	wantOutcome(t, h.process(t, signedEvidence()), StatusVerified, ReasonVerified)
	if got := transport.count(testDirectoryURL); got != 1 {
		t.Fatalf("within max-age the directory was fetched %d times, want once", got)
	}
	clock.advance(2 * time.Second)
	wantOutcome(t, h.process(t, signedEvidence()), StatusVerified, ReasonVerified)
	waitForFetches(t, h)
	if got := transport.count(testDirectoryURL); got != 2 {
		t.Errorf("past max-age the directory was fetched %d times, want twice", got)
	}
}

// The cache holds at most its size, dropping the address used least recently.
func TestTheCacheDropsTheLeastRecentlyUsedAddressAtItsSize(t *testing.T) {
	other := "https://other-agent.test"
	transport := newFakeTransport().
		with(testDirectoryURL, directoryResponse(testDirectory(""))).
		with(other+DirectoryPath, directoryResponse(testDirectory("")))
	h, _ := clockHarness(t, transport, func(b *Builder) *Builder { return b.SetCacheSize(1) })
	otherSigner := newSigner()
	otherSigner.agent = other
	for _, evidence := range []map[string]any{signedEvidence(),
		otherSigner.signRequest().evidence("header"), signedEvidence()} {
		wantOutcome(t, h.process(t, evidence), StatusVerified, ReasonVerified)
		waitForFetches(t, h)
	}
	if got := transport.count(testDirectoryURL); got != 2 {
		t.Errorf("with a cache of one, the first address was fetched %d times, want twice", got)
	}
}

// No more than a set number of fetches run at once. A request past that, before
// any of them has had its fair time, reports the directory
// unavailable and logs why.
func TestNoMoreThanTheMostFetchesRun(t *testing.T) {
	hold := make(chan struct{})
	transport := newFakeTransport()
	agent := func(i int) string { return fmt.Sprintf("https://agent%d.test", i) }
	for i := 0; i <= DefaultMaximumFetches; i++ {
		r := directoryResponse(testDirectory(""))
		r.hold = hold
		transport.with(agent(i)+DirectoryPath, r)
	}
	h, clock := clockHarness(t, transport, func(b *Builder) *Builder {
		return b.SetWaitBudget(10 * time.Millisecond)
	})
	defer func() {
		close(hold)
		waitForFetches(t, h)
	}()
	for i := 0; i < DefaultMaximumFetches; i++ {
		s := newSigner()
		s.agent = agent(i)
		wantOutcome(t, h.process(t, s.signRequest().evidence("header")), StatusTimeout, ReasonDirectoryPending)
	}
	// Long enough for another to start, were there a place for it.
	clock.advance(10 * time.Millisecond)
	s := newSigner()
	s.agent = agent(DefaultMaximumFetches)
	wantOutcome(t, h.process(t, s.signRequest().evidence("header")), StatusUnverified, ReasonDirectoryUnavailable)
	if !strings.Contains(h.log.String(), "too many fetches have started") {
		t.Errorf("the refused fetch was not logged. The log is:\n%s", h.log)
	}
}

// How long a document is kept is measured on a clock that setting the system
// time doesn't move, for a directory, for a card that points to one, and for a
// card with keys of its own. So is how long an address is not tried again for,
// whatever its fetch ended with.
func TestSettingTheSystemTimeDoesNotChangeHowLongADocumentIsKept(t *testing.T) {
	const cardURL = "https://agent.test/card"
	failed := &fakeResponse{status: http.StatusInternalServerError}
	directory := directoryResponse(testDirectory(""))
	card := func(body string) *fakeResponse {
		return &fakeResponse{status: http.StatusOK, contentType: JSONMediaType, body: body}
	}
	ownKeys := strings.Replace(testCard(cardURL, ""), `"jwks_uri":""`, `"jwks":`+testDirectory(""), 1)
	for _, document := range []struct {
		name, address, agentType string
		// read is the response that gives keys, or nil where none does.
		read, failed *fakeResponse
		// prepare changes the Element before its first fetch.
		prepare func(e *Element)
	}{
		{"a directory", testDirectoryURL, AgentTypeDirectory, directory, failed, nil},
		{"a card", cardURL, AgentTypeCIMD, card(testCard(cardURL, testDirectoryURL)), failed, nil},
		{"a card with its own keys", cardURL, AgentTypeCIMD, card(ownKeys), failed, nil},
		{"a card whose keys are at an address the Element refuses", cardURL, AgentTypeCIMD, nil,
			card(testCard(cardURL, "https://127.0.0.1/keys")), nil},
		{"a fetch that panics", testDirectoryURL, AgentTypeDirectory, nil, failed, func(e *Element) {
			e.cache.fetcher.clock = func() time.Time { panic("the fetch failed") }
		}},
	} {
		for _, c := range []struct {
			name  string
			first *fakeResponse
			// forward is how far the system time is set forward, or back where
			// it is negative.
			forward time.Duration
			// kept is how long the first fetch answers for.
			kept time.Duration
		}{
			{"a failed fetch, set back an hour", document.failed, -time.Hour, DefaultNegativeCacheLifetime},
			{"a failed fetch, set forward an hour", document.failed, time.Hour, DefaultNegativeCacheLifetime},
			{"keys, set back an hour", document.read, -time.Hour, DefaultCacheLifetime},
			{"keys, set forward three lifetimes", document.read, 3 * DefaultCacheLifetime, DefaultCacheLifetime},
		} {
			if c.first == nil {
				continue
			}
			t.Run(document.name+", "+c.name, func(t *testing.T) {
				transport := newFakeTransport().with(testDirectoryURL, directory).
					with(document.address, c.first)
				h, clock := clockHarness(t, transport, nil)
				// The clock the Element reads where no test gives it another.
				clock.now = NewBuilder().settings.clock()
				if document.prepare != nil {
					document.prepare(h.element)
				}
				agent := &signatureAgent{keyURL: document.address, agentType: document.agentType}
				// fetches looks the document up, and gives how many times it
				// has been fetched in all.
				fetches := func() int {
					t.Helper()
					entry := h.element.cache.lookup(agent, h.waitEnd())
					if entry == nil || entry.succeeded() != (c.first == document.read) {
						t.Errorf("the lookup gave %v, want what the fetch gave", entry)
					}
					waitForFetches(t, h)
					return transport.count(document.address)
				}
				if got := fetches(); got != 1 {
					t.Fatalf("the document was fetched %d times at first, want once", got)
				}
				set := setBack(clock.now, -c.forward)
				if set.Sub(clock.now) != 0 || !set.Round(0).Equal(clock.now.Round(0).Add(c.forward)) {
					t.Fatalf("%v set forward by %v is %v", clock.now, c.forward, set)
				}
				clock.now = set
				if got := fetches(); got != 1 {
					t.Errorf("once the time was set, the document had been fetched %d times, want once", got)
				}
				clock.advance(c.kept - time.Second)
				if got := fetches(); got != 1 {
					t.Errorf("a second before %v had passed, the document had been fetched %d times, want once", c.kept, got)
				}
				clock.advance(time.Second)
				if got := fetches(); got != 2 {
					t.Errorf("after %v, the document had been fetched %d times, want twice", c.kept, got)
				}
			})
		}
	}
}

// Keys still answer for one further lifetime while refreshes fail, and no
// longer, whatever the system time is set to.
func TestSettingTheSystemTimeDoesNotChangeHowLongHeldKeysAnswer(t *testing.T) {
	for _, forward := range []time.Duration{-time.Hour, 3 * DefaultCacheLifetime} {
		t.Run(forward.String(), func(t *testing.T) {
			transport := newFakeTransport().with(testDirectoryURL, directoryResponse(testDirectory("")))
			h, clock := clockHarness(t, transport, nil)
			clock.now = NewBuilder().settings.clock()
			agent := &signatureAgent{keyURL: testDirectoryURL, agentType: AgentTypeDirectory}
			answers := func() bool {
				entry := h.element.cache.lookup(agent, h.waitEnd())
				waitForFetches(t, h)
				return entry != nil && entry.succeeded()
			}
			if !answers() {
				t.Fatal("the directory was not read")
			}
			transport.with(testDirectoryURL, &fakeResponse{status: http.StatusInternalServerError})
			clock.now = setBack(clock.now, -forward)
			clock.advance(2*DefaultCacheLifetime - time.Second)
			if !answers() {
				t.Error("the keys did not answer a second before two lifetimes had passed")
			}
			clock.advance(time.Second)
			if answers() {
				t.Error("the keys answered after two lifetimes")
			}
		})
	}
}
