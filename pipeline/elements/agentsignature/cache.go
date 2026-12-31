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
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// pending is a result being worked out on a goroutine of its own, which any
// number of requests can wait on for a limited time.
type pending struct {
	done   chan struct{}
	once   sync.Once
	result *directoryEntry
}

func newPending() *pending { return &pending{done: make(chan struct{})} }

// complete records the result and wakes every waiter. Only the first result
// is kept.
func (p *pending) complete(e *directoryEntry) {
	p.once.Do(func() {
		p.result = e
		close(p.done)
	})
}

// get gives the result, or nil while it is being worked out.
func (p *pending) get() *directoryEntry {
	select {
	case <-p.done:
		return p.result
	default:
		return nil
	}
}

// timerFunc starts a timer that sends on the channel it gives once d has
// passed, and gives a function that stops the timer.
type timerFunc func(d time.Duration) (<-chan time.Time, func() bool)

// systemTimer is the timerFunc of the machine's own time.
func systemTimer(d time.Duration) (<-chan time.Time, func() bool) {
	t := time.NewTimer(d)
	return t.C, t.Stop
}

// wait gives the result, waiting for at most budget, or nil where it is
// still being worked out after that. The work carries on either way.
func (p *pending) wait(budget time.Duration, newTimer timerFunc) *directoryEntry {
	if e := p.get(); e != nil || budget <= 0 {
		return e
	}
	fired, stopTimer := newTimer(budget)
	defer stopTimer()
	select {
	case <-p.done:
		return p.result
	case <-fired:
		return nil
	}
}

// cacheTimes are the periods the cache works to.
type cacheTimes struct {
	lifetime         time.Duration
	negativeLifetime time.Duration
	waitBudget       time.Duration
	fetchTimeout     time.Duration
}

// fetchLimits are how many fetches the cache runs at once, and how many it
// starts in a second.
type fetchLimits struct{ running, perSecond int }

// directoryCache holds the key directories, keyed on the member type and the
// key address.
//
// The cache holds at most its size. It drops an address that has given no keys
// before one that has, while those are over a tenth of its size, and then
// goes by the address used least recently, as siteQueue describes. Requests
// never queue behind a fetch. The
// first request for a directory starts one fetch on a goroutine of its own,
// every request that arrives while it runs waits on that same fetch for at
// most the wait budget, and a request whose budget runs out reports Timeout
// while the fetch carries on for the next request.
//
// The cache ages entries itself rather than letting the least recently used
// order drop them, so a stale directory keeps answering while a fresh copy
// is fetched. A failed fetch is remembered for the shorter negative lifetime,
// and keys already held answer for at most one further lifetime while
// refreshes keep failing, because taking a directory offline is how an agent
// withdraws a stolen key. No network call is made while a lock is held.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L568-L614
type directoryCache struct {
	fetcher  *fetcher
	clock    func() time.Time
	newTimer timerFunc
	times    cacheTimes
	size     int
	// running counts the fetches running now, and the requests that the HTTP
	// client still has after their fetch ended at its time limit.
	running runningCount
	// fetches counts the fetches started, for the tests.
	fetches atomic.Int64
	// stop is canceled when the Element is closed, which abandons every
	// fetch still running.
	stop     context.Context
	stopFunc context.CancelFunc

	// placesMu guards places. It is never held together with mu.
	placesMu sync.Mutex
	places   fetchPlaces

	mu    sync.Mutex
	slots map[string]*cacheEntry
	// withKeys, withoutKeys and fetching hold the slots that have given keys,
	// those that have not, and those of the latter whose fetch is running.
	withKeys, withoutKeys, fetching *siteQueue
}

// cacheEntry is a slot with its place in the order they are dropped in.
type cacheEntry struct {
	key  string
	site string
	slot *slot
	at   queued
}

func newDirectoryCache(f *fetcher, clock func() time.Time, newTimer timerFunc, size int, times cacheTimes, limits fetchLimits) *directoryCache {
	stop, stopFunc := context.WithCancel(context.Background())
	c := &directoryCache{
		fetcher:  f,
		clock:    clock,
		newTimer: newTimer,
		times:    times,
		size:     max(size, 1),
		stop:     stop,
		stopFunc: stopFunc,
		places:   newFetchPlaces(limits, clock()),
		slots:    make(map[string]*cacheEntry),
	}
	c.withKeys = newSiteQueue(max(c.size/2, 1))
	c.withoutKeys = newSiteQueue(max(c.size/withoutKeysPart/2, 1))
	c.fetching = newSiteQueue(max(c.size/withoutKeysPart/2, 1))
	f.running = &c.running
	return c
}

// close abandons every fetch still running.
func (c *directoryCache) close() { c.stopFunc() }

// lookup finds the directory for an agent, or gives nil where the fetch had
// not finished by waitEnd, the end of the request's wait budget.
func (c *directoryCache) lookup(agent *signatureAgent, waitEnd time.Time) *directoryEntry {
	if agent.inline != nil {
		// The agent carried the directory in the header itself, so there is
		// nothing to fetch and nothing to cache.
		f := *c.fetcher
		f.shown = shownFor(agent.data)
		return f.readInline(agent.value, agent.inline)
	}
	return c.slot(agent.keyURL, agent.agentType).resolve(c, waitEnd, agent.data)
}

// documentKey is the key of a document in the cache, and among the documents a
// failed fetch was warned of. It is what the address is fetched as, then the
// address.
func documentKey(agentType, rawURL string) string { return agentType + " " + rawURL }

// slot gives the slot for an address. The key carries the member type as
// well as the address, because what a fetch does with the address depends
// on the type and the sender writes both, so a request naming another
// agent's address under the wrong type must not cache a failure that answers
// the real agent.
func (c *directoryCache) slot(keyURL, agentType string) *slot {
	key := documentKey(agentType, keyURL)
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.slots[key]; ok {
		e.at.queue.used(e)
		return e.slot
	}
	s := &slot{url: keyURL, agentType: agentType}
	s.entry = &cacheEntry{key: key, site: siteOf(keyURL), slot: s}
	c.slots[key] = s.entry
	c.withoutKeys.add(s.entry)
	for len(c.slots) > c.size {
		dropped := c.toDrop(s.entry)
		dropped.at.queue.remove(dropped)
		delete(c.slots, dropped.key)
	}
	return s
}

// withoutKeysPart is the part of the cache that addresses without keys keep
// while the others are dropped.
const withoutKeysPart = 10

// toDrop gives the slot to drop, which is the one just added only where it is
// the only one.
func (c *directoryCache) toDrop(added *cacheEntry) *cacheEntry {
	known := c.withKeys.first()
	if known != nil && c.withoutKeys.len()+c.fetching.len() <= max(c.size/withoutKeysPart, 1) {
		return known
	}
	for _, e := range []*cacheEntry{c.withoutKeys.first(), c.fetching.first(), known} {
		if e != nil && e != added {
			return e
		}
	}
	return added
}

// moved puts a slot in the queue it now belongs in, unless it was dropped.
func (c *directoryCache) moved(s *slot, fetching, gaveKeys bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := s.entry
	if c.slots[e.key] != e {
		return
	}
	to := c.withoutKeys
	if gaveKeys || e.at.queue == c.withKeys {
		to = c.withKeys
	} else if fetching {
		to = c.fetching
	}
	if to != e.at.queue {
		e.at.queue.remove(e)
		to.add(e)
	}
}

// errPlaceTaken is why a fetch ended where a newer one took its place.
var errPlaceTaken = errors.New("another fetch took its place")

// takePlace takes a place for a fetch of site, ending another where that is
// needed. end ends the fetch that takes it. It gives nil where there is none,
// or where too many fetches have started.
func (c *directoryCache) takePlace(site string, end context.CancelCauseFunc) *fetchPlace {
	var ended *fetchPlace
	maximum := int64(c.places.maximum)
	c.placesMu.Lock()
	now := c.clock()
	if !c.places.mayStart(site, now) {
		c.placesMu.Unlock()
		return nil
	}
	if c.running.Load() >= maximum {
		// The requests the client still has count here as they do there, so
		// places are taken only while there are fewer of them.
		if c.running.Load()-int64(c.places.taken.Len()) < maximum {
			if e := c.places.toEnd(site, now); e != nil {
				ended = c.places.taken.Remove(e).(*fetchPlace)
				c.running.Add(-1)
			}
		}
		if ended == nil {
			c.placesMu.Unlock()
			return nil
		}
	}
	c.running.Add(1)
	place := &fetchPlace{site: site, since: now, end: end}
	c.places.taken.PushBack(place)
	c.places.started(site)
	c.placesMu.Unlock()
	if ended != nil {
		ended.end(errPlaceTaken)
	}
	return place
}

// giveBack gives a place back. One that another fetch took is already gone.
func (c *directoryCache) giveBack(place *fetchPlace) {
	c.placesMu.Lock()
	defer c.placesMu.Unlock()
	for e := c.places.taken.Front(); e != nil; e = e.Next() {
		if e.Value.(*fetchPlace) == place {
			c.places.taken.Remove(e)
			c.running.Add(-1)
			return
		}
	}
}

// start starts the fetch that completes p. A fetch that cannot start,
// because too many have started, completes it with a failure dated the
// earliest time there is, so the entry counts as old at once and the next
// request tries again.
//
// data is the Flow Data of the request that starts it. The fetch can outlast
// the request, so it logs by a copy.
func (c *directoryCache) start(s *slot, p *pending, data core.FlowData) {
	f := *c.fetcher
	stop, end := context.WithCancelCause(c.stop)
	place := c.takePlace(s.entry.site, end)
	if place == nil {
		end(nil)
		// The fetch is completed before the line is written, so a logger that
		// panics leaves nothing waiting on it.
		p.complete(&directoryEntry{failure: "too many fetches have started"})
		f.shown = shownFor(data)
		f.logger.Debug(fmt.Sprintf("The key directory at '%s' was "+
			"not fetched because too many fetches have started.", f.loggable(s.url)))
		return
	}
	f.shown = keptFor(data, s.url)
	f.placeTaken = func() bool { return context.Cause(stop) == errPlaceTaken }
	c.fetches.Add(1)
	c.moved(s, true, false)
	go func() {
		defer end(nil)
		defer c.giveBack(place)
		entry := c.load(stop, &f, s)
		c.moved(s, false, entry.succeeded())
		p.complete(entry)
	}()
}

// load fetches the directory. Anything at all that goes wrong becomes an
// entry saying the directory could not be had, which reads as Unverified
// rather than as evidence against the agent. A fetch that ended because another
// took its place is dated as one that never started, so the next request tries
// again.
func (c *directoryCache) load(stop context.Context, f *fetcher, s *slot) (entry *directoryEntry) {
	defer func() {
		if r := recover(); r != nil {
			entry = &directoryEntry{fetchedAt: c.clock(),
				failure: "the fetch did not complete"}
		}
		if !entry.succeeded() && f.placeTaken() {
			entry = &directoryEntry{failure: errPlaceTaken.Error()}
		}
	}()
	ctx, cancel := context.WithTimeout(stop, c.times.fetchTimeout)
	defer cancel()
	return f.fetch(ctx, s.url, s.agentType)
}

// slot is what the cache holds for one address.
type slot struct {
	url       string
	agentType string
	// entry is the slot's own place in the cache.
	entry *cacheEntry

	mu sync.Mutex
	// current is the latest fetch, finished or not, nil until the first
	// request.
	current *pending
	// lastSuccess is the last fetch that read the directory, which answers
	// while a refresh runs or keeps failing.
	lastSuccess *directoryEntry
}

// resolve gives the directory to answer with, or nil where the fetch had not
// finished by waitEnd. data is the Flow Data of the request that asks.
func (s *slot) resolve(c *directoryCache, waitEnd time.Time, data core.FlowData) *directoryEntry {
	current, started := s.currentOrStart(c, data)
	entry := current.get()
	// The request that starts a fetch answers from it, whatever its age.
	if entry == nil || started {
		return s.wait(c, current, waitEnd)
	}
	s.remember(entry)
	limit := c.times.negativeLifetime
	if entry.succeeded() {
		limit = c.times.lifetime
		if entry.maxAge != nil && *entry.maxAge < limit {
			limit = *entry.maxAge
		}
	}
	if c.clock().Sub(entry.fetchedAt) < limit {
		return s.answer(c, entry)
	}
	s.startRefresh(c, current, data)
	// Answer from keys already held, while they are less than two lifetimes
	// old, as the fresh copy is fetched. Older keys wait for that copy.
	if known := s.usableKnown(c); known != nil {
		return known
	}
	current, _ = s.currentOrStart(c, data)
	return s.wait(c, current, waitEnd)
}

func (s *slot) wait(c *directoryCache, p *pending, waitEnd time.Time) *directoryEntry {
	// Keys already held answer at once, which serves every request that
	// arrives while a refresh of a stale directory runs.
	if known := s.usableKnown(c); known != nil {
		return known
	}
	entry := p.wait(waitEnd.Sub(c.clock()), c.newTimer)
	if entry == nil {
		return nil
	}
	s.remember(entry)
	return s.answer(c, entry)
}

func (s *slot) answer(c *directoryCache, entry *directoryEntry) *directoryEntry {
	if entry.succeeded() {
		return entry
	}
	if known := s.usableKnown(c); known != nil {
		return known
	}
	return entry
}

// usableKnown gives the keys last read, where they are less than two
// lifetimes old.
func (s *slot) usableKnown(c *directoryCache) *directoryEntry {
	s.mu.Lock()
	known := s.lastSuccess
	s.mu.Unlock()
	if known == nil || c.clock().Sub(known.fetchedAt) >= 2*c.times.lifetime {
		return nil
	}
	return known
}

func (s *slot) remember(entry *directoryEntry) {
	if entry.succeeded() {
		s.mu.Lock()
		s.lastSuccess = entry
		s.mu.Unlock()
	}
}

// currentOrStart gives the current fetch, starting the first one where there
// is none, and says whether it did. The fetch is started after the lock is let
// go.
func (s *slot) currentOrStart(c *directoryCache, data core.FlowData) (*pending, bool) {
	s.mu.Lock()
	p := s.current
	fresh := p == nil
	if fresh {
		p = newPending()
		s.current = p
	}
	s.mu.Unlock()
	if fresh {
		c.start(s, p, data)
	}
	return p, fresh
}

// startRefresh starts a fresh fetch in place of observed, unless another
// request already has.
func (s *slot) startRefresh(c *directoryCache, observed *pending, data core.FlowData) {
	s.mu.Lock()
	var fresh *pending
	if s.current == observed {
		fresh = newPending()
		s.current = fresh
	}
	s.mu.Unlock()
	if fresh != nil {
		c.start(s, fresh, data)
	}
}
