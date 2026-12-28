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
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// readTestLimit is the limit of a fetch or of the read in the tests where only
// real time ends one. What has to be done within it takes milliseconds, so a
// busy machine has time enough.
const readTestLimit = 10 * time.Second

// readCards reads the registries and gives the cards.
func readCards(e *Element) map[string]*agentCard {
	read := newRegistryRead(e.settings.clock())
	e.loadCards(read)
	return read.cards
}

// waitForRead waits until the read of the registries has ended.
func waitForRead(t *testing.T, h *harness) {
	t.Helper()
	deadline := time.After(30 * time.Second)
	for {
		_, changed := h.element.cards.find("")
		if changed == nil {
			return
		}
		select {
		case <-changed:
		case <-deadline:
			t.Fatal("the registries were still being read after 30 seconds")
		}
	}
}

// wantReading fails t where the read of the registries has ended.
func wantReading(t *testing.T, h *harness) {
	t.Helper()
	if _, changed := h.element.cards.find(""); changed == nil {
		t.Error("the read of the registries ended, want it still going on")
	}
}

// registry is the response of a registry that lists the cards.
func registry(cards ...string) *fakeResponse {
	return &fakeResponse{status: http.StatusOK, contentType: RegistryMediaType, body: strings.Join(cards, "\n")}
}

// deadCardAddresses gives the addresses of n cards that never answer.
func deadCardAddresses(transport *fakeTransport, hold chan struct{}, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("https://dead%d.test/card", i)
		transport.with(out[i], &fakeResponse{hold: hold})
	}
	return out
}

// cardFor is the response of the card at cardURL, with keys at keysURL.
func cardFor(cardURL, keysURL string) *fakeResponse {
	return &fakeResponse{status: http.StatusOK, contentType: JSONMediaType, body: testCard(cardURL, keysURL)}
}

// A card is used as soon as it is read, by the request that waits for it and by
// the ones after, while ten cards that never answer are still to be read.
func TestACardIsUsedWhileTheReadGoesOn(t *testing.T) {
	const first, good, last = "https://first.test/card", "https://good.test/card", "https://last.test/card"
	hold, answer := make(chan struct{}), make(chan struct{})
	defer close(hold)
	transport := newFakeTransport().with(testDirectoryURL, directoryResponse(testDirectory(""))).
		with(first, &fakeResponse{status: http.StatusNotFound, hold: answer}).
		with(good, cardFor(good, testDirectoryURL)).with(last, cardFor(last, "https://last.test/keys"))
	transport.with(testRegistryURL, registry(append(append([]string{first, good}, deadCardAddresses(transport, hold, 10)...), last)...))
	h := newHarness(t, transport, func(b *Builder) *Builder {
		return b.SetRegistry(testRegistryURL).SetWaitBudget(10 * time.Second).SetFetchTimeout(60 * time.Second)
	})
	go func() {
		for i := 0; transport.count(first) == 0 && i < 1000; i++ {
			time.Sleep(5 * time.Millisecond)
		}
		// The request is now waiting, as its directory was read before.
		close(answer)
	}()
	for i := 0; i < 2; i++ {
		d := h.process(t, signedEvidence())
		wantOutcome(t, d, StatusVerified, ReasonVerified)
		wantCard(t, d, good)
		wantReading(t, h)
	}
}

// A request waits for a card only in the first fetch timeout of the read, and
// then takes what has been read.
func TestARequestWaitsForTheReadOnlyInItsFirstFetchTimeout(t *testing.T) {
	const timeout, budget = 20 * time.Second, 10 * time.Second
	h := newHarness(t, newFakeTransport(), func(b *Builder) *Builder {
		return b.SetRegistry(testRegistryURL).SetFetchTimeout(timeout)
	})
	now := h.element.settings.clock()
	read := newRegistryRead(now.Add(-timeout))
	read.add(&agentCard{jwksURI: testDirectoryURL})
	h.element.cardsOnce.Do(func() { h.element.cards = read })

	h.element.settings.newTimer = func(left time.Duration) (<-chan time.Time, func() bool) {
		t.Errorf("the request started to wait %v, want no wait", left)
		fired := make(chan time.Time)
		close(fired)
		return fired, func() bool { return false }
	}
	if h.element.registryCard("https://other.test/keys", now.Add(budget)) != nil {
		t.Error("a card was given for keys that no card names")
	}
	if h.element.registryCard(testDirectoryURL, now) == nil {
		t.Error("the card already read was not given")
	}
}

// Of two cards that name the same keys, the first stands, by the order of the
// registries and their lines, so an agent has the same card while the read goes
// on and after it. The other has a debug line.
func TestTheFirstOfTwoCardsForTheSameKeysStands(t *testing.T) {
	const second = "https://second.test/registry"
	const first, same, later = "https://first.test/card", "https://same.test/card", "https://later.test/card"
	answer := make(chan struct{})
	held := cardFor(same, testDirectoryURL)
	held.hold = answer
	log := &lineLog{}
	h := newHarness(t, newFakeTransport().with(testDirectoryURL, directoryResponse(testDirectory(""))).
		with(testRegistryURL, registry(first, same)).with(second, registry(later)).
		with(first, cardFor(first, testDirectoryURL)).with(same, held).with(later, cardFor(later, testDirectoryURL)),
		func(b *Builder) *Builder {
			return b.SetRegistry(testRegistryURL).SetRegistry(second).SetLogger(slog.New(log)).
				SetWaitBudget(30 * time.Second).SetFetchTimeout(30 * time.Second)
		})
	wantCard(t, h.process(t, signedEvidence()), first)
	wantReading(t, h)
	close(answer)
	waitForRead(t, h)
	wantCard(t, h.process(t, signedEvidence()), first)
	for _, card := range []string{same, later} {
		if lines := log.with("DEBUG The agent card at '" + card + "' is ignored, because the agent card at '" + first + "' names the same keys and was read first."); len(lines) != 1 {
			t.Errorf("the lines of %s are %q, want one at debug level", card, lines)
		}
	}
	if lines := log.with("WARN "); len(lines) != 0 {
		t.Errorf("the warnings are %q, want none", lines)
	}
}

// A card that is listed again, in the same registry or in a later one, is
// fetched once and counts once, whether or not it could be read.
func TestACardThatIsListedTwiceIsFetchedOnce(t *testing.T) {
	const second = "https://second.test/registry"
	const good, bad, gone = "https://good.test/card", "https://bad.test/card", "https://gone.test/card"
	transport := newFakeTransport().with(testRegistryURL, registry(good, bad, good, bad)).
		with(second, registry(bad, good, gone)).with(good, cardFor(good, testDirectoryURL))
	log := &lineLog{}
	h := newHarness(t, transport, func(b *Builder) *Builder {
		return b.SetRegistry(testRegistryURL).SetRegistry(second).SetLogger(slog.New(log))
	})
	if readCards(h.element)[testDirectoryURL] == nil {
		t.Error("the good card was not read")
	}
	for _, card := range []string{good, bad, gone} {
		if got := transport.count(card); got != 1 {
			t.Errorf("%s was fetched %d times, want once", card, got)
		}
	}
	lines := log.with("WARN ")
	if len(lines) != 4 {
		t.Fatalf("the warnings are %q, want one for each failed card and each registry", lines)
	}
	for i, want := range []string{
		"The agent card at '" + bad + "'",
		"1 of the 2 agent cards in the registry at '" + testRegistryURL + "'",
		"The agent card at '" + gone + "'",
		"1 of the 1 agent cards in the registry at '" + second + "'",
	} {
		if !strings.Contains(lines[i], want) {
			t.Errorf("warning %d is %q, want %q", i+1, lines[i], want)
		}
	}
	if lines := log.with("DEBUG The agent card at"); len(lines) != 0 {
		t.Errorf("the debug lines of cards are %q, want none", lines)
	}
}

// The read ends where the client does not return from a fetch, so a registry
// with more cards like that than there are places for fetches leaves every place
// to the key directories. What was left has one line for each registry, and what
// the client returns later writes none.
func TestTheReadEndsWhereTheClientDoesNotReturn(t *testing.T) {
	t.Parallel()
	const second = "https://second.test/registry"
	cards := make([]string, maximumFetchesRunning+16)
	for i := range cards {
		cards[i] = fmt.Sprintf("https://stuck%d.test/card", i)
	}
	released := make(chan struct{})
	var stuck atomic.Int64
	transport := newFakeTransport().with(testDirectoryURL, directoryResponse(testDirectory(""))).
		with(testRegistryURL, registry(cards...)).with(second, registry("https://good.test/card"))
	log := &lineLog{}
	h := newHarness(t, transport, func(b *Builder) *Builder {
		return b.SetRegistry(testRegistryURL).SetRegistry(second).SetLogger(slog.New(log)).
			SetWaitBudget(30 * time.Second).SetFetchTimeout(30 * time.Second).
			SetHTTPClient(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				if strings.HasPrefix(r.URL.Host, "stuck") {
					stuck.Add(1)
					<-released
				}
				return transport.RoundTrip(r)
			})})
	})
	// Only the read has this limit.
	h.element.settings.fetchTimeout = readTestLimit
	read := newRegistryRead(time.Now())
	h.element.loadCards(read)
	if took, want := time.Since(read.started), readTestLimit+time.Second; took < want {
		t.Errorf("the read took %v, want the limit of the fetch and one second for the client, %v", took, want)
	}
	read.end()
	h.element.cardsOnce.Do(func() { h.element.cards = read })

	if got := stuck.Load(); got != 1 {
		t.Errorf("%d cards were fetched from a client that does not return, want 1", got)
	}
	if got := h.element.cache.running.Load(); got != 0 {
		t.Errorf("the read holds %d places of the key directories, want none", got)
	}
	wantOutcome(t, h.process(t, signedEvidence()), StatusVerified, ReasonVerified)
	lines := log.with("WARN ")
	for i, want := range []string{
		"The agent card at '" + cards[0] + "' could not be read because context deadline exceeded",
		"The read of the registry at '" + testRegistryURL + "' ended early because an earlier fetch was still running.",
		fmt.Sprintf("%d of the %[1]d agent cards in the registry at '%s'", len(cards), testRegistryURL),
		"The agent card registry at '" + second + "' could not be read because an earlier fetch was still running.",
	} {
		if len(lines) <= i || !strings.Contains(lines[i], want) {
			t.Fatalf("the warnings are %q, want number %d with %q", lines, i+1, want)
		}
	}
	close(released)
	if !h.element.registryFetcher.running.ends(context.Background(), 30*time.Second) {
		t.Fatal("the client had not returned after 30 seconds")
	}
	if got := log.with(cards[0]); len(got) != 1 {
		t.Errorf("the lines of the card are %q, want the one before the client returned", got)
	}
}

// A client that returns after the limit of a fetch leaves the read going, and
// what it returned is left out.
func TestTheReadGoesOnWhereTheClientReturnsLate(t *testing.T) {
	t.Parallel()
	const late, next = "https://late.test/card", "https://next.test/card"
	const lateKeys, nextKeys = "https://late.test/keys", "https://next.test/keys"
	transport := newFakeTransport().with(testRegistryURL, registry(late, next)).
		with(late, cardFor(late, lateKeys)).with(next, cardFor(next, nextKeys))
	released := make(chan struct{})
	// The line about the fetch is written after its limit, and the client
	// returns then.
	log := eventLog{&lineLog{}, "'" + late + "'", &sync.Once{}, func() { close(released) }}
	h := newHarness(t, transport, func(b *Builder) *Builder {
		return b.SetRegistry(testRegistryURL).SetLogger(slog.New(log)).SetFetchTimeout(readTestLimit).
			SetHTTPClient(&http.Client{Transport: stuckTransport{transport, late, false, released}})
	})
	h.element.settings.clientGrace = 30 * time.Second
	cards := readCards(h.element)
	if cards[lateKeys] != nil {
		t.Error("the card that came after its limit was used")
	}
	if cards[nextKeys] == nil {
		t.Error("the card after it was not read")
	}
}

// The wait for a client ends as the client returns from its last request.
func TestTheWaitForTheClientEndsAsItReturns(t *testing.T) {
	running := &runningCount{returned: make(chan struct{})}
	running.Add(2)
	ended := make(chan bool, 1)
	go func() { ended <- running.ends(context.Background(), 30*time.Second) }()
	running.Add(-1)
	// The channel has no room, so a send to it goes on only where the wait
	// takes from it. The second send goes on only where the wait goes on after
	// the first, as a request is still with the client.
	for range 2 {
		select {
		case running.returned <- struct{}{}:
		case <-ended:
			t.Fatal("the wait ended while the client still had a request")
		}
	}
	running.Add(-1)
	select {
	case running.returned <- struct{}{}:
	case got := <-ended:
		ended <- got
	}
	if !<-ended {
		t.Error("the client is given as not returned")
	}
}

// Closing the Element ends the wait for a client that has not returned.
func TestClosingEndsTheWaitForTheClient(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	running := &runningCount{returned: make(chan struct{}, 1)}
	running.Add(1)
	cancel()
	start := time.Now()
	if running.ends(ctx, 30*time.Second) {
		t.Error("the client is given as returned")
	}
	if took := time.Since(start); took >= 30*time.Second {
		t.Errorf("the wait took %v after the close, want none", took)
	}
}

// A close while the read waits for the client ends the read. No fetch starts
// after it, and what was left has no warning.
func TestClosingTheElementWhileTheReadWaitsForTheClientEndsIt(t *testing.T) {
	t.Parallel()
	const second = "https://second.test/registry"
	const stuck, next = "https://stuck.test/card", "https://next.test/card"
	released := make(chan struct{})
	defer close(released)
	transport := newFakeTransport().with(testRegistryURL, registry(stuck, next)).with(second, registry())
	log := &lineLog{}
	h := newHarness(t, transport, func(b *Builder) *Builder {
		return b.SetRegistry(testRegistryURL).SetRegistry(second).SetLogger(slog.New(log)).
			SetFetchTimeout(readTestLimit).
			SetHTTPClient(&http.Client{Transport: stuckTransport{transport, stuck, false, released}})
	})
	h.element.settings.clientGrace = 30 * time.Second
	// The channel has no room, so a send to it goes on only once the read waits.
	waiting := make(chan struct{})
	h.element.registryFetcher.running.returned = waiting
	readEnded := make(chan struct{})
	go func() {
		defer close(readEnded)
		h.element.loadCards(newRegistryRead(time.Now()))
	}()
	select {
	case waiting <- struct{}{}:
	case <-readEnded:
	}
	h.element.Close()
	<-readEnded
	for _, address := range []string{next, second} {
		if got := transport.count(address); got != 0 {
			t.Errorf("%d requests for %s, want none after the close", got, address)
		}
	}
	if lines := log.with("WARN "); len(lines) != 1 || !strings.Contains(lines[0], "'"+stuck+"'") {
		t.Errorf("the warnings are %q, want the one for the card", lines)
	}
	for _, want := range []string{
		"2 of the 2 agent cards in the registry at '" + testRegistryURL + "'",
		"registry at '" + second + "' could not be read because the element was closed before it was read",
	} {
		if lines := log.with(want); len(lines) != 1 || !strings.HasPrefix(lines[0], "DEBUG ") {
			t.Errorf("the lines with %q are %q, want one at debug level", want, lines)
		}
	}
}

// The whole read has one hour. Where that runs out, the read ends, each
// registry left unread says why, and the cards already read stay.
func TestTheWholeReadHasALimit(t *testing.T) {
	t.Parallel()
	const second = "https://second.test/registry"
	const good, keys = "https://good.test/card", "https://good.test/keys"
	hold := make(chan struct{})
	defer close(hold)
	transport := newFakeTransport().with(good, cardFor(good, keys)).with(second, registry())
	transport.with(testRegistryURL, registry(append([]string{good}, deadCardAddresses(transport, hold, 2)...)...))
	log := &lineLog{}
	h := newHarness(t, transport, func(b *Builder) *Builder {
		return b.SetRegistry(testRegistryURL).SetRegistry(second).SetLogger(slog.New(log)).
			SetFetchTimeout(60 * time.Second)
	})
	if got := h.element.settings.registryReadLimit; got != time.Hour {
		t.Errorf("the limit on the read is %v, want one hour", got)
	}
	h.element.settings.registryReadLimit = readTestLimit
	start := time.Now()
	cards := readCards(h.element)
	if took := time.Since(start); took >= 60*time.Second {
		t.Errorf("the read took %v, want its limit", took)
	}
	if cards[keys] == nil {
		t.Error("the card read before the limit was not kept")
	}
	if got := transport.count("https://dead1.test/card") + transport.count(second); got != 0 {
		t.Errorf("%d fetches started after the limit, want none", got)
	}
	lines := log.with("WARN ")
	if len(lines) != 4 || !strings.Contains(lines[1], "'"+testRegistryURL+"' ended early because the time to read the registries ran out.") ||
		!strings.Contains(lines[2], "2 of the 3 agent cards") || !strings.Contains(lines[3], "'"+second+"' could not be read because the time to read the registries ran out.") {
		t.Errorf("the warnings are %q, want one for the card, two for the first registry, and one for the second", lines)
	}
}

// Where the read ends early in the only registry, one warning says why, before
// the one that counts the cards. A registry that did not arrive has none to
// count.
func TestAReadThatEndsEarlySaysWhy(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, reason string
		cards        int
		stuck        string
		set          func(*settings)
	}{
		{"the client does not return from a card", "an earlier fetch was still running", 3, "https://dead0.test/card",
			func(s *settings) { s.fetchTimeout = readTestLimit }},
		{"the client does not return from the last card", "an earlier fetch was still running", 1, "https://dead0.test/card",
			func(s *settings) { s.fetchTimeout = readTestLimit }},
		{"the client does not return from the registry", "an earlier fetch was still running", 0, testRegistryURL,
			func(s *settings) { s.fetchTimeout = readTestLimit }},
		{"no time is left", "the time to read the registries ran out", 3, "",
			func(s *settings) { s.registryReadLimit = readTestLimit }},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			hold := make(chan struct{})
			defer close(hold)
			transport := newFakeTransport()
			cards := deadCardAddresses(transport, hold, c.cards)
			transport.with(testRegistryURL, registry(cards...))
			log := &lineLog{}
			h := newHarness(t, transport, func(b *Builder) *Builder {
				return b.SetRegistry(testRegistryURL).SetLogger(slog.New(log)).SetFetchTimeout(60 * time.Second).
					SetHTTPClient(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
						if r.URL.String() == c.stuck {
							<-hold
						}
						return transport.RoundTrip(r)
					})})
			})
			c.set(&h.element.settings)
			readCards(h.element)
			failed := "The agent card registry at '" + testRegistryURL + "' could not be read because"
			if c.cards > 0 {
				failed = "The agent card at '" + cards[0] + "' could not be read because"
			}
			want := []string{failed,
				"The read of the registry at '" + testRegistryURL + "' ended early because " + c.reason + "."}
			if c.cards > 0 {
				want = append(want, fmt.Sprintf("%d of the %[1]d agent cards in the registry at '%s' could not be read.",
					c.cards, testRegistryURL))
			}
			lines := log.with("WARN ")
			if len(lines) != len(want) {
				t.Fatalf("the warnings are %q, want %d", lines, len(want))
			}
			for i := range want {
				if !strings.Contains(lines[i], want[i]) {
					t.Errorf("warning %d is %q, want %q", i+1, lines[i], want[i])
				}
			}
		})
	}
}

// A fetch that a close comes just before says so, and one with no time left
// says that it timed out. Neither is a warning.
func TestAFetchThatDidNotStartSaysWhy(t *testing.T) {
	const card = "https://good.test/card"
	for _, c := range []struct {
		name, reason string
		timeout      time.Duration
	}{
		{"closed", "the element was closed", time.Hour},
		{"no time", "the fetch timed out", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			log := &lineLog{}
			h := newHarness(t, newFakeTransport(), func(b *Builder) *Builder { return b.SetLogger(slog.New(log)) })
			ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
			defer cancel()
			if c.timeout > 0 {
				cancel()
			}
			h.element.registryFetcher.fetchCard(ctx, card)
			lines := log.with("'" + card + "'")
			if len(lines) != 1 || !strings.HasPrefix(lines[0], "DEBUG ") || !strings.Contains(lines[0], "because "+c.reason+".") {
				t.Errorf("the lines are %q, want one at debug level that says %q", lines, c.reason)
			}
			if got := h.transport.count(card); got != 0 {
				t.Errorf("%d requests were sent, want none", got)
			}
		})
	}
}

// eventLog calls then once, as the line that holds text is written. What writes
// the line goes on after that.
type eventLog struct {
	*lineLog
	text string
	once *sync.Once
	then func()
}

func (l eventLog) Handle(ctx context.Context, r slog.Record) error {
	err := l.lineLog.Handle(ctx, r)
	if strings.Contains(r.Message, l.text) {
		l.once.Do(l.then)
	}
	return err
}

// A close before the first registry, or between two cards, ends the read. No
// fetch starts after it, and what was left has no warning.
func TestClosingTheElementBetweenTwoFetchesEndsTheRead(t *testing.T) {
	const second = "https://second.test/registry"
	const missing, next = "https://missing.test/card", "https://next.test/card"
	const closed = "' could not be read because the element was closed before it was read"
	for _, c := range []struct {
		name            string
		before          bool
		warnings, debug []string
		unread          []string
	}{
		{"before the first", true, nil,
			[]string{"registry at '" + testRegistryURL + closed, "registry at '" + second + closed},
			[]string{testRegistryURL, missing, next, second}},
		{"between two cards", false, []string{"The agent card at '" + missing + "'"},
			[]string{"2 of the 2 agent cards in the registry at '" + testRegistryURL + "'", "registry at '" + second + closed},
			[]string{next, second}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var h *harness
			log := eventLog{&lineLog{}, "'" + missing + "'", &sync.Once{}, func() { h.element.Close() }}
			h = newHarness(t, newFakeTransport().with(testRegistryURL, registry(missing, next)).with(second, registry()),
				func(b *Builder) *Builder {
					return b.SetRegistry(testRegistryURL).SetRegistry(second).SetLogger(slog.New(log)).
						SetFetchTimeout(30 * time.Second)
				})
			if c.before {
				h.element.Close()
			}
			readCards(h.element)
			for _, address := range c.unread {
				if got := h.transport.count(address); got != 0 {
					t.Errorf("%d requests for %s, want none after the close", got, address)
				}
			}
			for level, want := range map[string][]string{"WARN ": c.warnings, "DEBUG ": c.debug} {
				lines := log.with(level)
				if len(lines) != len(want) {
					t.Fatalf("the %slines are %q, want %d", level, lines, len(want))
				}
				for i := range want {
					if !strings.Contains(lines[i], want[i]) {
						t.Errorf("%sline %d is %q, want %q", level, i+1, lines[i], want[i])
					}
				}
			}
		})
	}
}

// A registry that is added twice is read once.
func TestARegistryAddedTwiceIsReadOnce(t *testing.T) {
	transport := newFakeTransport().with(testRegistryURL, registry("https://good.test/card")).
		with("https://good.test/card", cardFor("https://good.test/card", "https://good.test/keys"))
	h := newHarness(t, transport, func(b *Builder) *Builder {
		return b.SetRegistry(testRegistryURL).SetRegistry(testRegistryURL)
	})
	if readCards(h.element)["https://good.test/keys"] == nil {
		t.Error("the card was not read")
	}
	if got := transport.count(testRegistryURL); got != 1 {
		t.Errorf("the registry was fetched %d times, want once", got)
	}
}
