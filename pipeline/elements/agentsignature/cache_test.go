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

// At most 64 fetches run at once. A request past that reports the directory
// unavailable and logs why.
func TestNoMoreThan64FetchesRun(t *testing.T) {
	hold := make(chan struct{})
	transport := newFakeTransport()
	agent := func(i int) string { return fmt.Sprintf("https://agent%d.test", i) }
	for i := 0; i <= maximumFetchesRunning; i++ {
		r := directoryResponse(testDirectory(""))
		r.hold = hold
		transport.with(agent(i)+DirectoryPath, r)
	}
	h, _ := clockHarness(t, transport, func(b *Builder) *Builder {
		return b.SetWaitBudget(10 * time.Millisecond)
	})
	defer func() {
		close(hold)
		waitForFetches(t, h)
	}()
	for i := 0; i < maximumFetchesRunning; i++ {
		s := newSigner()
		s.agent = agent(i)
		wantOutcome(t, h.process(t, s.signRequest().evidence("header")), StatusTimeout, ReasonDirectoryPending)
	}
	s := newSigner()
	s.agent = agent(maximumFetchesRunning)
	wantOutcome(t, h.process(t, s.signRequest().evidence("header")), StatusUnverified, ReasonDirectoryUnavailable)
	if !strings.Contains(h.log.String(), "64 fetches are already running") {
		t.Errorf("the refused fetch was not logged. The log is:\n%s", h.log)
	}
}
