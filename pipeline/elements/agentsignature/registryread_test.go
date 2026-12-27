package agentsignature

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// readCards reads the registries and gives the cards.
func readCards(e *Element) map[string]*agentCard {
	read := newRegistryRead()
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
	read := newRegistryRead()
	read.started = time.Now().Add(-timeout)
	read.add(&agentCard{jwksURI: testDirectoryURL})
	h.element.cardsOnce.Do(func() { h.element.cards = read })

	start := time.Now()
	if h.element.registryCard("https://other.test/keys", start.Add(budget)) != nil {
		t.Error("a card was given for keys that no card names")
	}
	if took := time.Since(start); took >= budget {
		t.Errorf("the request waited %v, want no wait", took)
	}
	if h.element.registryCard(testDirectoryURL, start) == nil {
		t.Error("the card already read was not given")
	}
}
