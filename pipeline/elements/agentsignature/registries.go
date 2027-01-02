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
	"context"
	"sync"
	"time"
)

// registryLifetime is how long a registry and a card are kept for, each from the
// end of its own fetch.
const registryLifetime = time.Hour

// registrySet is the registries of agent cards, in the order they were
// configured. Each is read on its own.
type registrySet struct {
	clock func() time.Time

	mu  sync.Mutex
	all []*registryCards
	// changed is closed when a card is added or a read ends, and another takes
	// its place.
	changed chan struct{}
}

// registryCards is one registry and the cards it gave, by the address of their
// keys.
type registryCards struct {
	url string
	// fetcher reads the registry and its cards, and counts the requests that the
	// HTTP client still has from them.
	fetcher *fetcher

	// The registrySet's mu guards the rest.

	// started is when the newest read started, zero before the first.
	started time.Time
	// fetched is when the last fetch of the registry ended.
	fetched time.Time
	reading bool
	// cards are those of the newest read, and before those of the read before it
	// while the newest runs.
	cards, before map[string]keptCard
}

// keptCard is a card and when its fetch ended.
type keptCard struct {
	*agentCard
	fetched time.Time
}

func newRegistrySet(clock func() time.Time) *registrySet {
	return &registrySet{clock: clock, changed: make(chan struct{})}
}

// startDue starts a read of every registry that was never read, or whose last
// fetch ended registryLifetime ago, unless one runs already. Each read is on a
// goroutine of its own.
func (s *registrySet) startDue(read func(*registryCards)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock()
	for _, r := range s.all {
		if r.reading || !r.started.IsZero() && now.Sub(r.fetched) < registryLifetime {
			continue
		}
		// Where the read makes no fetch, the hour is from its start.
		r.reading, r.started, r.fetched = true, now, now
		r.cards, r.before = map[string]keptCard{}, r.cards
		go func() {
			defer s.end(r)
			read(r)
		}()
	}
}

// registryFetched sets when the fetch of the registry ended, which is now.
func (s *registrySet) registryFetched(r *registryCards) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r.fetched = s.clock()
}

// add makes a card usable whose fetch ended now, and gives nil. Where a card
// listed before it in the registry names the same keys, that one stands and is
// given.
func (s *registrySet) add(r *registryCards, card *agentCard) *agentCard {
	s.mu.Lock()
	defer s.mu.Unlock()
	if first, found := r.cards[card.jwksURI]; found {
		return first.agentCard
	}
	r.cards[card.jwksURI] = keptCard{agentCard: card, fetched: s.clock()}
	s.tell()
	return nil
}

// end ends the read of a registry, so only the cards it gave are used.
func (s *registrySet) end(r *registryCards) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r.reading, r.before = false, nil
	s.tell()
}

// tell wakes the requests that wait. The caller holds mu.
func (s *registrySet) tell() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// find gives the card for the keys at keyURL from the first registry that has
// one in its hour, or nil. It also gives what is closed when that may have
// changed, which is nil where no registry is being read, and when the newest of
// the reads running started.
func (s *registrySet) find(keyURL string) (card *agentCard, changed <-chan struct{}, started time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock()
	for _, r := range s.all {
		for _, cards := range []map[string]keptCard{r.cards, r.before} {
			if kept, found := cards[keyURL]; found && now.Sub(kept.fetched) < registryLifetime {
				return kept.agentCard, nil, time.Time{}
			}
		}
		if r.reading {
			changed = s.changed
			if r.started.After(started) {
				started = r.started
			}
		}
	}
	return nil, changed, started
}

// readRegistries starts the reads that are due. A signature that names a key
// address asks for them, so nothing is read while none arrives.
func (e *Element) readRegistries() {
	e.registries.startDue(func(r *registryCards) {
		defer func() {
			if recover() != nil {
				withoutPanic(func() { r.fetcher.logRegistry(r.url, "the read did not complete") })
			}
		}()
		e.readCards(r)
	})
}

// registryCard gives the card from the configured registries whose jwks_uri is
// keyURL, or nil. A card is used as soon as it is read. Where no registry has
// one and a read runs, the request waits for it until waitEnd, the end of its
// wait budget, and only in the first fetch timeout of the read. It then gets no
// card, because a card never changes whether a signature is valid.
func (e *Element) registryCard(keyURL string, waitEnd time.Time) *agentCard {
	card, changed, started := e.registries.find(keyURL)
	if changed == nil {
		return card
	}
	if end := started.Add(e.settings.fetchTimeout); end.Before(waitEnd) {
		waitEnd = end
	}
	left := waitEnd.Sub(e.settings.clock())
	if left <= 0 {
		return nil
	}
	fired, stopTimer := e.settings.newTimer(left)
	defer stopTimer()
	for changed != nil {
		select {
		case <-changed:
			card, changed, _ = e.registries.find(keyURL)
		case <-fired:
			return nil
		}
	}
	return card
}

// readCards reads a registry and the cards it lists, one after another, each
// within a fetch timeout of its own, so one that fails leaves the ones after it
// to be read. One warning gives how many of the cards could not be, if any. The
// read goes on to the end of the list, however long that takes, and ends early
// only where the HTTP client still has a request clientGrace after its fetch
// timeout, so at most one is ever left with it for each registry. A warning then
// says why. Closing the Element ends the read too, and the lines are then at
// debug level. An address that is listed again is fetched once and counts once.
func (e *Element) readCards(r *registryCards) {
	ctx := e.cache.stop
	ended := ""
	// goesOn reports whether the next fetch may start, and sets why not.
	goesOn := func() bool {
		if ended == "" && ctx.Err() == nil && !r.fetcher.running.ends(ctx, e.settings.clientGrace) {
			ended = "an earlier fetch was still running"
		}
		if ctx.Err() != nil {
			ended = "the element was closed before it was read"
		}
		return ended == ""
	}
	if !goesOn() {
		r.fetcher.logRegistry(r.url, ended)
		return
	}
	var listed []string
	tried := map[string]struct{}{}
	for _, cardURL := range e.fetchRegistry(ctx, r) {
		if _, found := tried[cardURL]; !found {
			tried[cardURL] = struct{}{}
			listed = append(listed, cardURL)
		}
	}
	notRead := len(listed)
	for _, cardURL := range listed {
		if !goesOn() {
			break
		}
		card := e.fetchCard(ctx, r, cardURL)
		if card == nil {
			continue
		}
		notRead--
		if card.jwksURI == "" {
			continue
		}
		if first := e.registries.add(r, card); first != nil {
			r.fetcher.logCardIgnored(card, first)
		}
	}
	// The registry itself, or its last card, may be the fetch that the client
	// does not return from.
	if !goesOn() && ctx.Err() == nil {
		r.fetcher.logReadEnded(r.url, ended)
	}
	if notRead > 0 {
		r.fetcher.logCardsNotRead(r.url, notRead, len(listed))
	}
}

// fetchRegistry gives the cards a registry lists, within one fetch timeout.
func (e *Element) fetchRegistry(ctx context.Context, r *registryCards) []string {
	defer e.registries.registryFetched(r)
	ctx, cancel := e.settings.withTimeout(ctx, e.settings.fetchTimeout)
	defer cancel()
	return r.fetcher.fetchRegistry(ctx, r.url)
}

// fetchCard gives a card a registry lists, or nil, within one fetch timeout.
func (e *Element) fetchCard(ctx context.Context, r *registryCards, cardURL string) *agentCard {
	ctx, cancel := e.settings.withTimeout(ctx, e.settings.fetchTimeout)
	defer cancel()
	card, _ := r.fetcher.fetchCard(ctx, cardURL)
	return card
}
