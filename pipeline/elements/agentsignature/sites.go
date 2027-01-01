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
	"container/list"
	"context"
	"net/url"
	"strings"
	"time"
)

// addressSite is the site of every host that is written as an IP address.
const addressSite = "address"

// secondLabels are what comes before a country's ending where names are
// registered.
var secondLabels = map[string]bool{"ac": true, "co": true, "com": true,
	"edu": true, "go": true, "gob": true, "gouv": true, "gov": true,
	"ltd": true, "me": true, "mil": true, "ne": true, "net": true,
	"nom": true, "or": true, "org": true, "plc": true, "sch": true}

// siteOf gives the site that an address belongs to, which is the end of its
// host name. That is the last two labels, or the last three where it ends as
// 'co.uk' does. It goes by the shape of the name.
func siteOf(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	name := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	labels := strings.Split(name, ".")
	last := labels[len(labels)-1]
	// A top level domain has no digit first, so this is an address.
	if strings.Contains(name, ":") || (last != "" && last[0] >= '0' && last[0] <= '9') {
		return addressSite
	}
	keep := 2
	if len(labels) > 2 && len(last) == 2 && secondLabels[labels[len(labels)-2]] {
		keep = 3
	}
	return strings.Join(labels[max(len(labels)-keep, 0):], ".")
}

// fetchPlace is the place of one fetch while it runs.
type fetchPlace struct {
	site  string
	since time.Time
	end   context.CancelCauseFunc
}

// fetchPlaces are the places that key directory fetches take while they run.
//
// Once every place is taken, a new fetch takes the place of one that is
// running, which is ended. Where another site has more than its share of the
// places, that is the oldest fetch of the site with the most. Otherwise it is
// the oldest fetch of all, once that has had a fair time to finish.
//
// As many fetches as there are places may start together, and after that a set
// number start in each second. Once fewer than half of them are left, a site
// that has had more than its share of a second's starts waits for the next
// second.
//
// Each fetch has up to two goroutines and a connection. It ends at the fetch
// timeout, but a request the HTTP client still has then counts as one of them
// until the client returns. One that cannot start reports DirectoryUnavailable,
// and a later request tries again. The reads of the registries and their cards
// are not among them. The read of one registry runs one fetch at a time, and
// ends where the client does not return from one.
type fetchPlaces struct {
	// maximum is how many fetches may run at once, and share how many of them
	// one site has before another site's fetch takes the place of one.
	maximum, share int
	// perSecond is how many may start in a second. startsShare is how many of
	// them one site has before others go first, of a second's starts or of half
	// of the places, whichever is fewer.
	perSecond, startsShare int
	// taken holds each *fetchPlace, the oldest first.
	taken list.List
	// starts is how many fetches could start at startsAt.
	starts   float64
	startsAt time.Time
	// startsBySite counts what each site has started since secondAt.
	startsBySite map[string]int
	secondAt     time.Time
}

func newFetchPlaces(limits fetchLimits, now time.Time) fetchPlaces {
	return fetchPlaces{maximum: limits.running, share: max(limits.running/8, 4),
		perSecond: limits.perSecond, startsShare: max(min(limits.perSecond, limits.running/2)/8, 1),
		starts: float64(limits.running), startsAt: now,
		startsBySite: make(map[string]int), secondAt: now}
}

// mayStart says whether a fetch of site may start.
func (p *fetchPlaces) mayStart(site string, now time.Time) bool {
	since := max(now.Sub(p.startsAt), 0)
	p.starts = min(float64(p.maximum), p.starts+since.Seconds()*float64(p.perSecond))
	p.startsAt = now
	if since := now.Sub(p.secondAt); since >= time.Second || since < 0 {
		p.secondAt = now
		clear(p.startsBySite)
	}
	return p.starts >= 1 && (p.starts >= float64(p.maximum)/2 ||
		p.startsBySite[site] < p.startsShare)
}

// started counts a fetch of site that has started.
func (p *fetchPlaces) started(site string) {
	p.starts--
	p.startsBySite[site]++
}

// toEnd gives the place that a fetch of site takes, or nil where it can't take
// one.
func (p *fetchPlaces) toEnd(site string, now time.Time) *list.Element {
	counts := make(map[string]int)
	largest := ""
	for e := p.taken.Front(); e != nil; e = e.Next() {
		s := e.Value.(*fetchPlace).site
		counts[s]++
		if counts[s] > counts[largest] {
			largest = s
		}
	}
	// A site's own fetches don't end each other before their fair time.
	if counts[largest] > p.share && largest != site {
		for e := p.taken.Front(); e != nil; e = e.Next() {
			if e.Value.(*fetchPlace).site == largest {
				return e
			}
		}
	}
	oldest := p.taken.Front()
	if oldest == nil || now.Sub(oldest.Value.(*fetchPlace).since) < fairFetchTime {
		return nil
	}
	return oldest
}

// siteQueue holds the slots of one kind, for the cache to choose the next one
// to drop. That is the one used least recently, of the site with the most where
// a site has more than its share.
type siteQueue struct {
	share int
	all   list.List
	sites map[string]*siteSlots
	// bySize holds the sites with each number of slots.
	bySize map[int]*list.List
	most   int
}

// siteSlots are the slots of one site, the most recently used first.
type siteSlots struct {
	slots list.List
	// place is where the site is in bySize.
	place *list.Element
}

// queued is where a slot is in a siteQueue.
type queued struct {
	queue       *siteQueue
	inAll, inIt *list.Element
}

func newSiteQueue(share int) *siteQueue {
	return &siteQueue{share: share, sites: make(map[string]*siteSlots), bySize: make(map[int]*list.List)}
}

func (q *siteQueue) len() int { return q.all.Len() }

// add puts a slot in the queue as the most recently used one.
func (q *siteQueue) add(e *cacheEntry) {
	site := q.sites[e.site]
	if site == nil {
		site = &siteSlots{}
		q.sites[e.site] = site
	}
	e.at = queued{queue: q, inAll: q.all.PushFront(e), inIt: site.slots.PushFront(e)}
	q.sized(site, site.slots.Len()-1)
}

// used notes that a slot in the queue has been used.
func (q *siteQueue) used(e *cacheEntry) {
	q.all.MoveToFront(e.at.inAll)
	q.sites[e.site].slots.MoveToFront(e.at.inIt)
}

// remove takes a slot out of the queue.
func (q *siteQueue) remove(e *cacheEntry) {
	site := q.sites[e.site]
	q.all.Remove(e.at.inAll)
	site.slots.Remove(e.at.inIt)
	e.at = queued{}
	q.sized(site, site.slots.Len()+1)
	if site.slots.Len() == 0 {
		delete(q.sites, e.site)
	}
}

// sized moves a site whose number of slots was before.
func (q *siteQueue) sized(site *siteSlots, before int) {
	if before > 0 {
		q.bySize[before].Remove(site.place)
		if q.bySize[before].Len() == 0 {
			delete(q.bySize, before)
		}
	}
	size := site.slots.Len()
	if size > 0 {
		if q.bySize[size] == nil {
			q.bySize[size] = list.New()
		}
		site.place = q.bySize[size].PushFront(site)
	}
	// The number changes by one at a time, so the most does too.
	if size > q.most || (before == q.most && q.bySize[before] == nil) {
		q.most = size
	}
}

// first gives the slot to drop first, or nil where there is none.
func (q *siteQueue) first() *cacheEntry {
	from := &q.all
	if q.most > q.share {
		from = &q.bySize[q.most].Back().Value.(*siteSlots).slots
	}
	if from.Len() == 0 {
		return nil
	}
	return from.Back().Value.(*cacheEntry)
}
