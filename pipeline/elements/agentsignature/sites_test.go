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
	"fmt"
	"math/rand"
	"sort"
	"testing"
	"time"
)

func TestSiteOfAnAddress(t *testing.T) {
	for address, want := range map[string]string{
		"https://a.example.com/k":      "example.com",
		"https://A.B.Example.com.:8/k": "example.com",
		"https://example.com":          "example.com",
		"https://a.example.co.uk":      "example.co.uk",
		"https://a.example.com.au":     "example.com.au",
		"https://co.uk":                "co.uk",
		"https://a.abc.de":             "abc.de",
		"https://a.t.co":               "t.co",
		"https://localhost/k":          "localhost",
		"https://192.0.2.1/k":          addressSite,
		"https://[2001:db8::1]/k":      addressSite,
		"https://127.1/k":              addressSite,
		"https:":                       "",
		"%":                            "",
	} {
		if got := siteOf(address); got != want {
			t.Errorf("the site of %s is %q, want %q", address, got, want)
		}
	}
}

// placesHarness gives a cache with its places to fill, and the time it reads.
// So many may start in a second that only the places matter once it moves.
func placesHarness(t *testing.T) (*directoryCache, *time.Time) {
	now := testNow
	c := newDirectoryCache(&fetcher{}, func() time.Time { return now }, systemTimer, 10, cacheTimes{},
		fetchLimits{running: DefaultMaximumFetches, perSecond: 1e9})
	t.Cleanup(c.close)
	return c, &now
}

func take(c *directoryCache, site string) (*fetchPlace, context.Context) {
	ctx, end := context.WithCancelCause(context.Background())
	return c.takePlace(site, end), ctx
}

func ended(contexts []context.Context) (which []int) {
	for i, ctx := range contexts {
		if ctx.Err() != nil {
			which = append(which, i)
		}
	}
	return which
}

func TestFetchTakesTheOldestPlaceAfterItsFairTime(t *testing.T) {
	c, now := placesHarness(t)
	var all []context.Context
	var first *fetchPlace
	for i := 0; i < DefaultMaximumFetches; i++ {
		place, ctx := take(c, fmt.Sprint(i))
		if place == nil {
			t.Fatalf("there was no place for fetch %d", i)
		}
		if first == nil {
			first = place
		}
		all = append(all, ctx)
	}
	*now = now.Add(fairFetchTime - 1)
	if place, _ := take(c, "new"); place != nil || ended(all) != nil {
		t.Error("a fetch was ended before its fair time")
	}
	*now = now.Add(1)
	if place, _ := take(c, "new"); place == nil {
		t.Error("there was no place after the fair time")
	}
	if got := ended(all); len(got) != 1 || got[0] != 0 {
		t.Errorf("the fetches ended are %v, want the first", got)
	}
	if context.Cause(all[0]) != errPlaceTaken {
		t.Errorf("the cause is %v", context.Cause(all[0]))
	}
	// Its place is gone already, so giving it back changes nothing.
	c.giveBack(first)
	if got := c.running.Load(); got != DefaultMaximumFetches {
		t.Errorf("%d fetches are running, want %d", got, DefaultMaximumFetches)
	}
}

func TestFetchTakesAPlaceOfTheSiteOverItsShare(t *testing.T) {
	c, now := placesHarness(t)
	take(c, "small")
	var busy []context.Context
	for i := 1; i < DefaultMaximumFetches; i++ {
		_, ctx := take(c, "busy")
		busy = append(busy, ctx)
		*now = now.Add(time.Microsecond)
	}
	if place, _ := take(c, "busy"); place != nil {
		t.Error("a site ended its own fetch before its fair time")
	}
	if place, _ := take(c, "new"); place == nil {
		t.Error("there was no place for another site")
	}
	if got := ended(busy); len(got) != 1 || got[0] != 0 {
		t.Errorf("the fetches ended are %v, want the first", got)
	}
	*now = now.Add(fairFetchTime)
	if place, _ := take(c, "busy"); place == nil {
		t.Error("there was no place after the fair time")
	}
}

// startAll gives how many of the fetches start, each of a site of its own or
// all of one, where every one ends at once.
func startAll(c *directoryCache, site string, count int) (started int) {
	for i := 0; i < count; i++ {
		of := site
		if of == "" {
			of = fmt.Sprint(i)
		}
		if place, _ := take(c, of); place != nil {
			started++
			c.giveBack(place)
		}
	}
	return started
}

func TestFetchesStartNoFasterThanTheyMay(t *testing.T) {
	now := testNow
	c := newDirectoryCache(&fetcher{}, func() time.Time { return now }, systemTimer, 10, cacheTimes{},
		fetchLimits{running: 64, perSecond: 32})
	defer c.close()
	for _, step := range []struct {
		after time.Duration
		site  string
		tried int
		want  int
	}{
		{0, "", 1000, 64},
		{500 * time.Millisecond, "", 1000, 16},
		{time.Second, "", 1000, 32},
		// No more than may run at once are saved up. A site has had its share
		// by the time that half are left.
		{time.Hour, "busy", 1000, 33},
		{0, "", 1000, 31},
		{time.Second, "busy", 1, 1},
		{0, "other", 1, 1},
		{0, "busy", 1000, 3},
		{0, "", 1000, 27},
		// A clock set back starts no more.
		{-time.Hour, "", 1000, 0},
		{time.Second, "", 1000, 32},
	} {
		now = now.Add(step.after)
		if got := startAll(c, step.site, step.tried); got != step.want {
			t.Errorf("%v later, %d fetches of site '%s' started, want %d", step.after, got, step.site, step.want)
		}
	}
}

// Where few may run at once, a site's share is of those and not of the second.
func TestASiteLeavesStartsToOthersWithFewPlaces(t *testing.T) {
	c := newDirectoryCache(&fetcher{}, func() time.Time { return testNow }, systemTimer, 10, cacheTimes{},
		fetchLimits{running: 16, perSecond: 128})
	defer c.close()
	if busy, others := startAll(c, "busy", 1000), startAll(c, "", 1000); busy != 9 || others != 7 {
		t.Errorf("%d fetches of one site and %d of others started, want 9 and 7", busy, others)
	}
}

// Where many may run at once, a site's share is of a second's starts.
func TestASiteLeavesStartsToOthersWithManyPlaces(t *testing.T) {
	now := testNow
	c := newDirectoryCache(&fetcher{}, func() time.Time { return now }, systemTimer, 10, cacheTimes{},
		fetchLimits{running: 1024, perSecond: 32})
	defer c.close()
	if n := startAll(c, "", 2000); n != 1024 {
		t.Fatalf("%d fetches started, want 1024", n)
	}
	now = now.Add(time.Second)
	if busy, others := startAll(c, "busy", 1000), startAll(c, "", 1000); busy != 4 || others != 28 {
		t.Errorf("%d fetches of one site and %d of others started, want 4 and 28", busy, others)
	}
}

// The requests a client still has count, so no place is taken while there are
// as many as fetches may run.
func TestNoPlaceIsTakenWhileTheClientHasTooManyRequests(t *testing.T) {
	c, now := placesHarness(t)
	take(c, "a")
	*now = now.Add(fairFetchTime)
	c.running.Add(DefaultMaximumFetches)
	if place, _ := take(c, "b"); place != nil {
		t.Error("a place was taken")
	}
	c.running.Add(-1)
	if place, _ := take(c, "b"); place == nil {
		t.Error("no place was taken")
	}
}

// The queue gives the same slot as one that looks through every slot does.
func TestSiteQueueGivesTheSlotToDropFirst(t *testing.T) {
	random := rand.New(rand.NewSource(51))
	const share = 3
	q := newSiteQueue(share)
	var held []*cacheEntry // the least recently used first
	for step := 0; step < 20000; step++ {
		i := 0
		if len(held) > 0 {
			i = random.Intn(len(held))
		}
		switch n := random.Intn(5); {
		case n < 2 && len(held) < 40 || len(held) == 0:
			e := &cacheEntry{site: fmt.Sprint(random.Intn(6))}
			q.add(e)
			held = append(held, e)
		case n < 4:
			e := held[i]
			q.used(e)
			held = append(append(held[:i:i], held[i+1:]...), e)
		default:
			q.remove(held[i])
			held = append(held[:i:i], held[i+1:]...)
		}
		counts := map[string]int{}
		for _, e := range held {
			counts[e.site]++
		}
		sizes := []int{0}
		for _, n := range counts {
			sizes = append(sizes, n)
		}
		sort.Ints(sizes)
		most := sizes[len(sizes)-1]
		got := q.first()
		if q.len() != len(held) || q.most != most || (got == nil) != (len(held) == 0) {
			t.Fatalf("at step %d there are %d slots with %d of one site, want %d and %d",
				step, q.len(), q.most, len(held), most)
		}
		if got == nil {
			continue
		}
		for _, e := range held {
			if most <= share || e.site == got.site {
				if e != got || most > share && counts[got.site] != most {
					t.Fatalf("at step %d the wrong slot goes first", step)
				}
				break
			}
		}
	}
}

// A directory that has given keys is kept while addresses that have given none
// come and go, and so is one whose fetch is running.
func TestAddressesWithoutKeysAreDroppedFirst(t *testing.T) {
	c := newDirectoryCache(&fetcher{}, func() time.Time { return testNow }, systemTimer, 20, cacheTimes{},
		fetchLimits{running: 1, perSecond: 1})
	defer c.close()
	good := c.slot("https://good.test/k", AgentTypeDirectory)
	c.moved(good, false, true)
	running := c.slot("https://running.test/k", AgentTypeDirectory)
	c.moved(running, true, false)
	for i := 0; i < 100; i++ {
		c.slot(fmt.Sprintf("https://a%d.test/k", i), AgentTypeDirectory)
	}
	if c.slot("https://good.test/k", AgentTypeDirectory) != good {
		t.Error("the directory with keys was dropped")
	}
	if c.slot("https://running.test/k", AgentTypeDirectory) != running {
		t.Error("the directory being fetched was dropped")
	}
	if len(c.slots) != 20 {
		t.Errorf("the cache holds %d, want 20", len(c.slots))
	}
	// One that was dropped is not put back when its fetch finishes.
	dropped := &slot{entry: &cacheEntry{key: "gone"}}
	c.moved(dropped, false, true)
	if len(c.slots) != 20 {
		t.Error("a dropped slot was put back")
	}
}
