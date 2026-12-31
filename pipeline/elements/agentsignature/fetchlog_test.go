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
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/iotest"
	"time"
	"unsafe"
)

// failureLines counts the lines of the log at a level that say a key
// directory or an agent card could not be read.
func failureLines(log, level string) int {
	n := 0
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, "level="+level) && strings.Contains(line, "could not be read because") {
			n++
		}
	}
	return n
}

// Many requests that each name another address write no more than
// maximumLoggedKeys warnings, and the failures after that are logged at debug
// level. Every line has the address cleaned.
func TestFailedFetchesOfManyAddressesAreWarnedOfUpToTheLimit(t *testing.T) {
	const over = 25
	h := newHarness(t, newFakeTransport(), func(b *Builder) *Builder {
		return b.SetWaitBudget(10 * time.Second).SetMaximumFetches(3000)
	})
	for i := 0; i < maximumLoggedKeys+over; i++ {
		s := newSigner()
		s.agent = fmt.Sprintf("https://agent%d.test/x'y", i)
		s.agentParams = ";type=jwks_uri"
		wantOutcome(t, h.process(t, s.signRequest().evidence("header")),
			StatusUnverified, ReasonDirectoryUnavailable)
	}
	if strings.Contains(h.log.String(), "x'y") {
		t.Error("the log holds a quote mark from an address as it was sent")
	}
	if got := failureLines(h.log.String(), "WARN"); got != maximumLoggedKeys {
		t.Errorf("the log has %d warnings, want %d", got, maximumLoggedKeys)
	}
	if got := failureLines(h.log.String(), "DEBUG"); got != over {
		t.Errorf("the log has %d debug lines, want %d", got, over)
	}
}

// One address that keeps failing is warned of once, and each later failure
// is logged at debug level.
func TestARepeatedFailureOfOneAddressIsWarnedOfOnce(t *testing.T) {
	h := newHarness(t, newFakeTransport(), nil)
	for i := 0; i < 5; i++ {
		h.element.fetcher.fetch(context.Background(), testDirectoryURL, AgentTypeDirectory)
	}
	if got := failureLines(h.log.String(), "WARN"); got != 1 {
		t.Errorf("the log has %d warnings, want 1", got)
	}
	if got := failureLines(h.log.String(), "DEBUG"); got != 4 {
		t.Errorf("the log has %d debug lines, want 4", got)
	}
}

// Text from a request or a response is written in a line about a failed fetch
// with each character that does not print, and each quote mark, as an escape,
// with each backslash as two, and cut to maximumLoggedCharacters.
func TestTheTextOfAFailedFetchIsCleanedAndCut(t *testing.T) {
	for _, c := range []struct{ name, address, contentType, want string }{
		{"an address", "https://10.0.0.1/x' could not be read. FAKE\n\\", "",
			`'https://10.0.0.1/x\x27 could not be read. FAKE\x0a\\' could not be read because`},
		{"a long address", "https://a.test/" + strings.Repeat("b", 500), "",
			"'https://a.test/" + strings.Repeat("b", 185) + "...' could not be read because"},
		{"a media type", testDirectoryURL, "c'd\u202e\\",
			`the media type was 'c\x27d\u202e\\'.`},
		{"a long media type", testDirectoryURL, strings.Repeat("e", 500),
			"the media type was '" + strings.Repeat("e", 200) + "...'."},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, newFakeTransport().with(testDirectoryURL, &fakeResponse{
				status: http.StatusOK, contentType: c.contentType, body: testDirectory("")}), nil)
			h.element.fetcher.fetch(context.Background(), c.address, AgentTypeDirectory)
			// The text handler writes the message as a quoted string.
			if want := strings.Trim(strconv.Quote(c.want), `"`); !strings.Contains(h.log.String(), want) {
				t.Errorf("the log has no %s. The log is:\n%s", want, h.log)
			}
		})
	}
}

// An address or a key id in any other line is cleaned and cut in the same
// way, at warning and at debug level.
func TestTheTextOfEveryOtherLineIsCleanedAndCut(t *testing.T) {
	for _, c := range []struct {
		name, level, message string
		write                func(e *Element, text string)
	}{
		{"a shared secret", "level=WARN", "using key id '%s'.", func(e *Element, text string) {
			e.reportUnsupportedAlgorithm(AlgorithmHMACSHA256, text, nil)
		}},
		{"a first Timeout", "level=WARN", "directory at '%s' had not been fetched", func(e *Element, text string) {
			e.logDirectoryPending(text, nil)
		}},
		{"a later Timeout", "level=DEBUG", "directory at '%s' had not been fetched", func(e *Element, text string) {
			e.logDirectoryPending(text, nil)
			e.logDirectoryPending(text, nil)
		}},
		{"key times", "level=DEBUG", "directory at '%s' carried key times", func(e *Element, text string) {
			e.fetcher.reportMilliseconds(text, &keyDirectory{inMilliseconds: true})
		}},
		{"too many fetches", "level=DEBUG", "directory at '%s' was not fetched", func(e *Element, text string) {
			e.cache.running.Add(DefaultMaximumFetches)
			defer e.cache.running.Add(-DefaultMaximumFetches)
			e.cache.lookup(&signatureAgent{keyURL: text, agentType: AgentTypeDirectory}, testNow)
		}},
	} {
		for _, text := range [][2]string{
			{"https://a.test/x' FAKE\n\\", `https://a.test/x\x27 FAKE\x0a\\`},
			{strings.Repeat("b", 500), strings.Repeat("b", 200) + "..."},
		} {
			t.Run(c.name, func(t *testing.T) {
				h := newHarness(t, newFakeTransport(), nil)
				c.write(h.element, text[0])
				// The text handler writes the message as a quoted string.
				want := strings.Trim(strconv.Quote(fmt.Sprintf(c.message, text[1])), `"`)
				for _, line := range strings.Split(h.log.String(), "\n") {
					if strings.Contains(line, c.level) && strings.Contains(line, want) {
						return
					}
				}
				t.Errorf("no line at %s has %s. The log is:\n%s", c.level, want, h.log)
			})
		}
	}
}

// An escape is written whole or not at all, so the text ends before one that
// would pass maximumLoggedCharacters.
func TestAnEscapeIsNeverCut(t *testing.T) {
	letters := strings.Repeat("a", maximumLoggedCharacters-1)
	for _, c := range [][2]string{
		{letters + "\n", letters + "..."},
		{letters + "\\", letters + "..."},
		{letters + "\nb", letters + "..."},
		{letters + "b", letters + "b"},
		{letters + "bc", letters + "b..."},
		{letters[:maximumLoggedCharacters-4] + "\n", letters[:maximumLoggedCharacters-4] + `\x0a`},
	} {
		if got := loggable(c[0]); got != c[1] {
			t.Errorf("%q is logged as %q, want %q", c[0], got, c[1])
		}
	}
}

// Nothing is written out for a line whose level is off.
func TestAFailureAtALevelThatIsOffIsNotFormatted(t *testing.T) {
	f := &fetcher{logger: slog.New(slog.NewTextHandler(io.Discard,
		&slog.HandlerOptions{Level: slog.LevelError}))}
	address := "https://a.test/" + strings.Repeat("'", 500)
	if got := testing.AllocsPerRun(10, func() {
		f.logCard(address, AgentTypeCIMD, "the request was redirected")
	}); got != 0 {
		t.Errorf("a failure that is not logged makes %v allocations, want none", got)
	}
}

// The reachability check logs its own outcome, so an address it could not
// read is still warned of when a request names it.
func TestTheReachabilityCheckUsesNoWarning(t *testing.T) {
	// The check logs from a goroutine of its own, so the test reads the log
	// under the writer's lock.
	log := &lockedWriter{w: &strings.Builder{}}
	read := func() string {
		log.mu.Lock()
		defer log.mu.Unlock()
		return log.w.String()
	}
	h := newHarness(t, newFakeTransport(), func(b *Builder) *Builder {
		return b.SetReachabilityCheckURL(testDirectoryURL).SetLogger(
			slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	})
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(read(), "could NOT reach") && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(read(), "could NOT reach") {
		t.Fatalf("the check logged no outcome. The log is:\n%s", read())
	}
	wantOutcome(t, h.process(t, newSigner().signRequest().evidence("header")),
		StatusUnverified, ReasonDirectoryUnavailable)
	if got := failureLines(read(), "WARN"); got != 1 {
		t.Errorf("the log has %d warnings, want 1. The log is:\n%s", got, read())
	}
}

// An address the Element refuses to fetch is logged at debug level and takes
// no place among the addresses warned of, so a fetch that is tried and fails
// after many of them is still warned of.
func TestARefusedAddressIsNotWarnedOf(t *testing.T) {
	h := newHarness(t, newFakeTransport(), func(b *Builder) *Builder {
		return b.SetWaitBudget(10 * time.Second).SetMaximumFetches(3000)
	})
	process := func(agent, params string) {
		t.Helper()
		s := newSigner()
		s.agent, s.agentParams = agent, params
		wantOutcome(t, h.process(t, s.signRequest().evidence("header")),
			StatusUnverified, ReasonDirectoryUnavailable)
	}
	const refused = maximumLoggedKeys + 25
	for i := 0; i < refused; i++ {
		process(fmt.Sprintf("https://10.0.%d.%d", i/256, i%256), []string{"", ";type=cimd"}[i%2])
	}
	if got := failureLines(h.log.String(), "WARN"); got != 0 {
		t.Errorf("the log has %d warnings, want none", got)
	}
	if got := failureLines(h.log.String(), "DEBUG"); got != refused {
		t.Errorf("the log has %d debug lines, want %d", got, refused)
	}
	process(testAgent, "")
	if got := failureLines(h.log.String(), "WARN"); got != 1 {
		t.Errorf("the log has %d warnings after a failed fetch, want 1", got)
	}
}

// A name that resolves only to addresses the Element does not connect to is
// refused in the same way, for a key directory and for an agent card, while
// one that does not resolve is a fetch that failed.
func TestANameResolvingToARefusedAddressIsNotWarnedOf(t *testing.T) {
	network := &fakeNetwork{names: map[string][]netip.Addr{"signature-agent.test": addrs("10.0.0.1")}}
	h := newOwnClientHarness(t, network, nil)
	for _, c := range []struct {
		agent, params string
		want          int
	}{
		{testAgent, "", 0},
		{testAgent, ";type=cimd", 0},
		{"https://unknown.test", "", 1},
	} {
		s := newSigner()
		s.agent, s.agentParams = c.agent, c.params
		wantOutcome(t, h.process(t, s.signRequest().evidence("header")),
			StatusUnverified, ReasonDirectoryUnavailable)
		if got := failureLines(h.log.String(), "WARN"); got != c.want {
			t.Errorf("the log has %d warnings after %s%s, want %d. The log is:\n%s",
				got, c.agent, c.params, c.want, h.log)
		}
	}
}

// The addresses warned of are forgotten after an hour, so one already warned
// of is warned of again, and so is a new one after the limit was reached.
// Neither is before then.
func TestTheAddressesWarnedOfAreForgottenAfterAnHour(t *testing.T) {
	h, clock := clockHarness(t, newFakeTransport(), nil)
	// warns reports whether a failed fetch of the address is warned of.
	warns := func(address string) bool {
		before := failureLines(h.log.String(), "WARN")
		h.element.fetcher.fetch(context.Background(), address, AgentTypeDirectory)
		return failureLines(h.log.String(), "WARN") > before
	}
	agent := func(i int) string { return fmt.Sprintf("https://agent%d.test", i) }
	for i := 0; i < maximumLoggedKeys; i++ {
		h.element.fetcher.fetch(context.Background(), agent(i), AgentTypeDirectory)
	}
	if got := failureLines(h.log.String(), "WARN"); got != maximumLoggedKeys {
		t.Fatalf("the log has %d warnings, want %d", got, maximumLoggedKeys)
	}
	clock.advance(time.Hour - time.Second)
	if warns(agent(0)) || warns(agent(maximumLoggedKeys)) {
		t.Error("an address was warned of before the reset")
	}
	clock.advance(time.Second)
	if !warns(agent(0)) {
		t.Error("an address warned of before the reset was not warned of after it")
	}
	if !warns(agent(maximumLoggedKeys)) {
		t.Error("a new address was not warned of after the reset")
	}
	if warns(agent(0)) {
		t.Error("an address was warned of twice after the reset")
	}
}

// The key ids of shared secrets and the directories with a Timeout are
// forgotten after an hour in the same way.
func TestTheOtherKeysWarnedOfAreForgottenAfterAnHour(t *testing.T) {
	for _, c := range []struct {
		name  string
		write func(e *Element, key string)
	}{
		{"shared secrets", func(e *Element, key string) { e.reportUnsupportedAlgorithm(AlgorithmHMACSHA256, key, nil) }},
		{"first Timeouts", func(e *Element, key string) { e.logDirectoryPending(key, nil) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, clock := clockHarness(t, newFakeTransport(), nil)
			// warnings gives the number of warnings that writing for each of
			// the keys adds.
			warnings := func(keys ...int) int {
				before := strings.Count(h.log.String(), "level=WARN")
				for _, key := range keys {
					c.write(h.element, fmt.Sprintf("https://agent%d.test", key))
				}
				return strings.Count(h.log.String(), "level=WARN") - before
			}
			all := make([]int, maximumLoggedKeys)
			for i := range all {
				all[i] = i
			}
			if got := warnings(all...); got != maximumLoggedKeys {
				t.Fatalf("the log has %d warnings, want %d", got, maximumLoggedKeys)
			}
			clock.advance(time.Hour - time.Second)
			if got := warnings(0, maximumLoggedKeys); got != 0 {
				t.Errorf("the log has %d warnings before the hour ends, want none", got)
			}
			clock.advance(time.Second)
			if got := warnings(0, maximumLoggedKeys, 0); got != 2 {
				t.Errorf("the log has %d warnings after the hour, want 2", got)
			}
		})
	}
}

// setBack gives t as time.Now would have given it had the system clock been
// set back by d, which leaves the monotonic reading as it was. The seconds of
// the system clock start at bit 30 of the first word of such a time.
func setBack(t time.Time, d time.Duration) time.Time {
	*(*uint64)(unsafe.Pointer(&t)) -= uint64(d/time.Second) << 30
	return t
}

// A system clock set back does not change when the keys warned of are
// forgotten.
func TestASystemClockSetBackKeepsNoWarningBack(t *testing.T) {
	const back = 24 * time.Hour
	for _, c := range []struct {
		name  string
		write func(e *Element)
	}{
		{"failed fetches", func(e *Element) {
			e.fetcher.fetch(context.Background(), "https://agent.test", AgentTypeDirectory)
		}},
		{"shared secrets", func(e *Element) { e.reportUnsupportedAlgorithm(AlgorithmHMACSHA256, "key", nil) }},
		{"first Timeouts", func(e *Element) { e.logDirectoryPending("https://agent.test", nil) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, clock := clockHarness(t, newFakeTransport(), nil)
			// The clock the Element reads where no test gives it another.
			clock.now = NewBuilder().settings.clock()
			set := setBack(clock.now, back)
			if set.Sub(clock.now) != 0 || !set.Round(0).Equal(clock.now.Round(0).Add(-back)) {
				t.Fatalf("%v set back by %v is %v", clock.now, back, set)
			}
			c.write(h.element)
			clock.now = set
			for _, step := range []struct {
				after time.Duration
				want  int
			}{{time.Hour - time.Second, 1}, {time.Second, 2}} {
				clock.advance(step.after)
				c.write(h.element)
				if got := strings.Count(h.log.String(), "level=WARN"); got != step.want {
					t.Errorf("the log has %d warnings, want %d", got, step.want)
				}
			}
		})
	}
}

// An address has a warning for each kind of document it is fetched as, whether
// a request or an agent card names it, and none when it fails as the same kind
// again.
func TestAnAddressIsWarnedOfForEachKindOfDocument(t *testing.T) {
	const address, card = "https://agent.test/a", "https://agent.test/card"
	h := newHarness(t, newFakeTransport().with(card, &fakeResponse{status: http.StatusOK,
		contentType: JSONMediaType, body: testCard(card, address)}), nil)
	fetch := func(address, agentType string) func() {
		return func() { h.element.fetcher.fetch(context.Background(), address, agentType) }
	}
	for _, c := range []struct {
		name string
		run  func()
		want int
	}{
		{"a directory", fetch(address, AgentTypeDirectory), 1},
		{"the directory again", fetch(address, AgentTypeDirectory), 1},
		{"the keys a card names", fetch(card, AgentTypeCIMD), 2},
		{"the same keys named by a request", fetch(address, AgentTypeJWKSURI), 2},
		{"a card", fetch(address, AgentTypeCIMD), 3},
		{"the card again", fetch(address, AgentTypeCIMD), 3},
		{"the directory once more", fetch(address, AgentTypeDirectory), 3},
	} {
		c.run()
		if got := failureLines(h.log.String(), "WARN"); got != c.want {
			t.Errorf("the log has %d warnings after %s, want %d", got, c.name, c.want)
		}
	}
}

// A shared secret under a key id already warned of, or under a new one once
// maximumLoggedKeys were, is logged at debug level.
func TestASharedSecretNotWarnedOfIsLoggedAtDebugLevel(t *testing.T) {
	h := newHarness(t, newFakeTransport(), nil)
	count := func(level string) int {
		n := 0
		for _, line := range strings.Split(h.log.String(), "\n") {
			if strings.Contains(line, "level="+level) && strings.Contains(line, "shared secret algorithm") {
				n++
			}
		}
		return n
	}
	for i := 0; i < maximumLoggedKeys; i++ {
		h.element.reportUnsupportedAlgorithm(AlgorithmHMACSHA256, fmt.Sprintf("key%d", i), nil)
	}
	if warned, debug := count("WARN"), count("DEBUG"); warned != maximumLoggedKeys || debug != 0 {
		t.Fatalf("the log has %d warnings and %d debug lines, want %d and none", warned, debug, maximumLoggedKeys)
	}
	for i, key := range []string{"key0", "another key"} {
		h.element.reportUnsupportedAlgorithm(AlgorithmHMACSHA256, key, nil)
		if warned, debug := count("WARN"), count("DEBUG"); warned != maximumLoggedKeys || debug != i+1 {
			t.Errorf("the log has %d warnings and %d debug lines after %s, want %d and %d",
				warned, debug, key, maximumLoggedKeys, i+1)
		}
	}
}

// The keys warned of are remembered in a digest of one size, however long the
// address or the key id is, and two that differ only at the end stay apart.
func TestTheKeysWarnedOfAreRememberedAsDigests(t *testing.T) {
	h := newHarness(t, newFakeTransport(), nil)
	long := "https://agent.test/" + strings.Repeat("a", 5000)
	for _, key := range []string{long + "1", long + "2"} {
		h.element.fetcher.fetch(context.Background(), key, AgentTypeDirectory)
		h.element.reportUnsupportedAlgorithm(AlgorithmHMACSHA256, key, nil)
		h.element.logDirectoryPending(key, nil)
	}
	for name, set := range map[string]warnedSet{
		"failed fetches": h.element.failuresLogged,
		"shared secrets": h.element.sharedSecretsLogged,
		"first Timeouts": h.element.pendingLogged,
	} {
		if len(set.keys) != 2 {
			t.Errorf("the %s hold %d keys, want 2", name, len(set.keys))
		}
		for key := range set.keys {
			if len(key) != 32 {
				t.Errorf("the %s hold a key of %d bytes, want 32", name, len(key))
			}
		}
	}
}

// A redirected fetch was tried, so it is warned of. A directory carried in the
// header, and a fetch not started because too many are running, were not, so
// each is logged at debug level only.
func TestTheLevelOfAFailureFollowsWhetherAFetchWasTried(t *testing.T) {
	for _, c := range []struct {
		name, agent, line string
		running           int64
		warnings          int
	}{
		{"a redirect", testAgent, "the request was redirected", 0, 1},
		{"an unreadable data: directory", "data:" + DirectoryMediaType + ";base64," +
			base64.StdEncoding.EncodeToString([]byte("{")), "the directory could not be read", 0, 0},
		{"too many fetches", testAgent, "too many fetches have started", DefaultMaximumFetches, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, newFakeTransport().with(testDirectoryURL, &fakeResponse{
				status: http.StatusOK, contentType: DirectoryMediaType, body: testDirectory(""),
				finalURL: "https://elsewhere.test/keys"}), func(b *Builder) *Builder {
				return b.SetAllowInlineDirectory(true).SetWaitBudget(10 * time.Second)
			})
			h.element.cache.running.Add(c.running)
			defer h.element.cache.running.Add(-c.running)
			s := newSigner()
			s.agent = c.agent
			wantOutcome(t, h.process(t, s.signRequest().evidence("header")),
				StatusUnverified, ReasonDirectoryUnavailable)
			if got := strings.Count(h.log.String(), c.line); got != 1 {
				t.Errorf("the log has %d lines with %q, want 1. The log is:\n%s", got, c.line, h.log)
			}
			if got := strings.Count(h.log.String(), "level=WARN"); got != c.warnings {
				t.Errorf("the log has %d warnings, want %d. The log is:\n%s", got, c.warnings, h.log)
			}
		})
	}
}

// panickingHandler is a log handler that panics on every line while it is on.
type panickingHandler struct {
	slog.Handler
	on *atomic.Bool
}

func (p panickingHandler) Handle(ctx context.Context, r slog.Record) error {
	if p.on.Load() {
		panic("the log handler failed")
	}
	return p.Handler.Handle(ctx, r)
}

// A logger that panics on a line about a fetch leaves no fetch unfinished and
// no place taken, so the address is fetched once the logger works.
func TestALoggerThatPanicsLeavesNoFetchUnfinished(t *testing.T) {
	for _, c := range []struct {
		name    string
		running int64
	}{
		{"a failed fetch", 0},
		{"too many fetches", DefaultMaximumFetches},
	} {
		t.Run(c.name, func(t *testing.T) {
			on := &atomic.Bool{}
			h, clock := clockHarness(t, newFakeTransport(), func(b *Builder) *Builder {
				return b.SetLogger(slog.New(panickingHandler{logTo(&strings.Builder{}).Handler(), on}))
			})
			agent := &signatureAgent{keyURL: testDirectoryURL, agentType: AgentTypeDirectory}
			lookup := func() *directoryEntry {
				return h.element.cache.lookup(agent, h.waitEnd())
			}
			h.element.cache.running.Add(c.running)
			on.Store(true)
			func() {
				defer func() { _ = recover() }()
				lookup()
			}()
			on.Store(false)
			h.element.cache.running.Add(-c.running)
			waitForFetches(t, h)
			h.transport.with(testDirectoryURL, directoryResponse(testDirectory("")))
			clock.advance(time.Hour)
			if entry := lookup(); entry == nil || !entry.succeeded() {
				t.Errorf("the next lookup gave %v, want the directory", entry)
			}
		})
	}
}

// panickingLoggerEnv is set for the child process of the test below.
const panickingLoggerEnv = "_51DEGREES_AGENT_SIGNATURE_LOGGER_CHILD"

// A logger that panics on every line of a read of the registries or of the
// reachability check ends that work and not the process, so the work is done in
// a process of its own.
func TestALoggerThatPanicsEndsNoProcess(t *testing.T) {
	if os.Getenv(panickingLoggerEnv) == "" {
		command := exec.Command(os.Args[0], "-test.run=^TestALoggerThatPanicsEndsNoProcess$")
		command.Env = append(os.Environ(), panickingLoggerEnv+"=1")
		if output, err := command.CombinedOutput(); err != nil {
			t.Errorf("the process ended with %v. Its output is:\n%.300s", err, output)
		}
		return
	}
	on := &atomic.Bool{}
	on.Store(true)
	h := newHarness(t, newFakeTransport().
		with(testDirectoryURL, directoryResponse(testDirectory(""))), func(b *Builder) *Builder {
		return b.SetRegistry("https://cards.test/registry.txt").
			SetReachabilityCheckURL("https://check.test/keys").
			SetWaitBudget(10 * time.Second).
			SetLogger(slog.New(panickingHandler{logTo(&strings.Builder{}).Handler(), on}))
	})
	wantOutcome(t, h.process(t, newSigner().signRequest().evidence("header")),
		StatusVerified, ReasonVerified)
	waitForRead(t, h)
	for i := 0; h.transport.count("https://check.test/keys") == 0 && i < 1000; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	// The line about the check is written just after its fetch.
	time.Sleep(200 * time.Millisecond)
}

// A fetch whose time was up before anything was sent was not tried, so it is
// logged at debug level only and the address keeps its warning.
func TestAFetchWithNoTimeLeftIsNotWarnedOf(t *testing.T) {
	for _, agentType := range []string{AgentTypeDirectory, AgentTypeJWKSURI, AgentTypeCIMD} {
		t.Run(agentType, func(t *testing.T) {
			h := newHarness(t, newFakeTransport(), nil)
			ended, cancel := context.WithTimeout(context.Background(), 0)
			defer cancel()
			entry := h.element.fetcher.fetch(ended, testDirectoryURL, agentType)
			if entry.failure != "the fetch timed out" {
				t.Errorf("the reason is %q, want that the fetch timed out", entry.failure)
			}
			if warned, debug := failureLines(h.log.String(), "WARN"), failureLines(h.log.String(), "DEBUG"); warned != 0 || debug == 0 {
				t.Errorf("the log has %d warnings and %d debug lines, want none and at least one", warned, debug)
			}
			if got := h.transport.count(testDirectoryURL); got != 0 {
				t.Errorf("the address was asked for %d times, want none", got)
			}
			h.element.fetcher.fetch(context.Background(), testDirectoryURL, agentType)
			if got := failureLines(h.log.String(), "WARN"); got != 1 {
				t.Errorf("the log has %d warnings after a fetch that was tried, want 1", got)
			}
		})
	}
}

const testRegistryURL = "https://cards.test/registry.txt"

// registryHarness gives a harness whose client serves a registry of the lines
// and the cards among them.
func registryHarness(t *testing.T, client http.RoundTripper, transport *fakeTransport, lines, cards []string) *harness {
	t.Helper()
	transport.with(testRegistryURL, &fakeResponse{status: http.StatusOK,
		contentType: RegistryMediaType, body: strings.Join(lines, "\n")})
	for i, card := range cards {
		transport.with(card, &fakeResponse{status: http.StatusOK, contentType: JSONMediaType,
			body: testCard(card, fmt.Sprintf("https://keys%d.test/keys", i))})
	}
	return newHarness(t, transport, func(b *Builder) *Builder {
		return b.SetRegistry(testRegistryURL).SetHTTPClient(&http.Client{Transport: client}).
			SetFetchTimeout(30 * time.Second).SetWaitBudget(30 * time.Second)
	})
}

// lines counts the lines of the log at a level that hold the text.
func (h *harness) lines(level, text string) int {
	n := 0
	for _, line := range strings.Split(h.log.String(), "\n") {
		if strings.Contains(line, "level="+level) && strings.Contains(line, text) {
			n++
		}
	}
	return n
}

// Each card a registry lists that cannot be read is warned of once an hour,
// and each read of the registry ends with one warning that gives how many
// there were.
func TestARegistryReadEndsWithTheNumberOfCardsNotRead(t *testing.T) {
	cards := []string{"https://good1.test/card", "https://good2.test/card"}
	transport := newFakeTransport()
	h := registryHarness(t, transport, transport, append([]string{"https://bad1.test/card",
		"https://bad2.test/card", "https://bad3.test/card"}, cards...), cards)
	for i, want := range []struct{ warned, debug, closing int }{{3, 0, 1}, {3, 3, 2}} {
		readCards(h.element)
		if warned, debug := h.lines("WARN", "The agent card at"), h.lines("DEBUG", "The agent card at"); warned != want.warned || debug != want.debug {
			t.Errorf("the log has %d warnings and %d debug lines of cards after read %d, want %d and %d",
				warned, debug, i+1, want.warned, want.debug)
		}
		if got := h.lines("WARN", "3 of the 5 agent cards in the registry at '"+testRegistryURL+"' could not be read."); got != want.closing {
			t.Errorf("the log gives the number %d times after read %d, want %d. The log is:\n%s", got, i+1, want.closing, h.log)
		}
	}
}

// givesTheAddress is a client whose error gives the address of the request,
// for a host whose name starts with "error" from the request and for one that
// starts with "body" from the read of the body.
type givesTheAddress struct{ http.RoundTripper }

func (g givesTheAddress) RoundTrip(r *http.Request) (*http.Response, error) {
	failure := fmt.Errorf("nothing at %s", r.URL)
	switch {
	case strings.HasPrefix(r.URL.Host, "error"):
		return nil, failure
	case strings.HasPrefix(r.URL.Host, "body"):
		return &http.Response{StatusCode: http.StatusOK, ContentLength: -1, Header: http.Header{}, Request: r,
			Body: io.NopCloser(iotest.ErrReader(failure))}, nil
	case strings.HasPrefix(r.URL.Host, "refused"):
		return nil, errRefusedAddress
	}
	return g.RoundTripper.RoundTrip(r)
}

// Each line about a registry or a card it lists gives its address without the
// query and the fragment, however the client writes it in an error. The whole
// address is what is counted, so two cards that differ only in the query are
// each warned of.
func TestTheLinesOfARegistryGiveAddressesWithoutTheQuery(t *testing.T) {
	const registry = testRegistryURL + "?part=one#part=two"
	const first, second = "https://good1.test/card?part=1", "https://good2.test/card?part=2"
	const typed = "because the HTTP client gave an error of type *errors.errorString."
	lines := []string{"https://bad.test/card?part=1", "https://bad.test/card?part=2", "https://error.test/card?part=1",
		"HTTPS://error2.test/card?part=1", "https://error3.test/a card?part=1", "https://body.test/card?part=1",
		"https://refused.test/card?part=1", first, second}
	transport := newFakeTransport()
	for _, card := range lines[:2] {
		transport.with(card, &fakeResponse{status: http.StatusNotFound})
	}
	for _, card := range []string{first, second} {
		transport.with(card, &fakeResponse{status: http.StatusOK, contentType: JSONMediaType,
			body: testCard(card, "https://keys.test/keys")})
	}
	transport.with(registry, &fakeResponse{status: http.StatusOK, contentType: RegistryMediaType,
		body: strings.Join(lines, "\n")})
	h := newHarness(t, transport, func(b *Builder) *Builder {
		return b.SetRegistry(registry).SetRegistry("HTTPS://error.test/list?part=1#part=2").
			SetRegistry("https://body.test/list?part=1#part=2").
			SetHTTPClient(&http.Client{Transport: givesTheAddress{transport}}).
			SetFetchTimeout(30 * time.Second).SetWaitBudget(30 * time.Second)
	})
	readCards(h.element)
	h.element.registries.all[0].fetcher.logReadEnded(registry, "of a reason")
	for _, want := range []struct {
		level, text string
		count       int
	}{
		{"WARN", "The agent card at 'https://bad.test/card' could not be read because the response status was 404.", 2},
		{"WARN", "The agent card at 'https://error.test/card' could not be read " + typed, 1},
		{"WARN", "The agent card at 'https://error2.test/card' could not be read " + typed, 1},
		{"WARN", "The agent card at 'https://error3.test/a%20card' could not be read " + typed, 1},
		{"WARN", "The agent card at 'https://body.test/card' could not be read " + typed, 1},
		{"DEBUG", "The agent card at 'https://refused.test/card' could not be read because " + errRefusedAddress.Error() + ".", 1},
		{"DEBUG", "The agent card at 'https://good2.test/card' is ignored, because the agent card at 'https://good1.test/card' names", 1},
		{"WARN", "7 of the 9 agent cards in the registry at '" + testRegistryURL + "' could not be read.", 1},
		{"WARN", "The agent card registry at 'https://error.test/list' could not be read " + typed, 1},
		{"WARN", "The agent card registry at 'https://body.test/list' could not be read " + typed, 1},
		{"WARN", "The read of the registry at '" + testRegistryURL + "' ended early because of a reason.", 1},
	} {
		if got := h.lines(want.level, want.text); got != want.count {
			t.Errorf("%d lines at %s have %q, want %d", got, want.level, want.text, want.count)
		}
	}
	if strings.Contains(h.log.String(), "part") {
		t.Errorf("the log has a query or a fragment. The log is:\n%s", h.log)
	}
	// A card that a request names keeps the address the request gave.
	h.element.fetcher.fetch(context.Background(), lines[2], AgentTypeCIMD)
	if got := h.lines("WARN", "The agent card at '"+lines[2]+"' could not be read because nothing at "+lines[2]); got != 1 {
		t.Errorf("%d lines give the whole address of a card a request names, want 1", got)
	}
}

func TestARegistryWithEveryCardReadHasNoWarning(t *testing.T) {
	cards := []string{"https://good1.test/card", "https://good2.test/card"}
	transport := newFakeTransport()
	h := registryHarness(t, transport, transport, cards, cards)
	if got := len(readCards(h.element)); got != 2 {
		t.Errorf("%d cards were read, want 2", got)
	}
	if got := h.lines("WARN", ""); got != 0 {
		t.Errorf("the log has %d warnings, want none. The log is:\n%s", got, h.log)
	}
}

// refusingTransport refuses one address, as the Element's own client does where
// a name has only addresses that may not be fetched.
type refusingTransport struct {
	*fakeTransport
	refused string
}

func (r refusingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.String() == r.refused {
		return nil, errRefusedAddress
	}
	return r.fakeTransport.RoundTrip(request)
}

// fetchLimit ends the fetch timeout of a harness where the test chooses, and
// not once the time has passed. The Element then sees its fetch timeout run
// out. It keeps the end of the fetch timeout that each request came with, so
// the test sees which fetch timeout that was.
type fetchLimit struct {
	context.Context
	done    chan struct{}
	end     func()
	timeout time.Duration
	started time.Time

	mu       sync.Mutex
	requests map[string]limitedRequest
}

// limitedRequest is when a request came, and the end of its fetch timeout,
// which is the zero time where it had none.
type limitedRequest struct{ came, end time.Time }

func newFetchLimit() *fetchLimit {
	done := make(chan struct{})
	return &fetchLimit{Context: context.Background(), done: done,
		end: sync.OnceFunc(func() { close(done) }), requests: map[string]limitedRequest{}}
}

func (l *fetchLimit) Done() <-chan struct{} { return l.done }

func (l *fetchLimit) Err() error {
	select {
	case <-l.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

// endedAt gives a client that ends the fetch timeout once the address is asked
// for, or once its body is read where the client is stuck on that.
func (l *fetchLimit) endedAt(address string, client http.RoundTripper) http.RoundTripper {
	return transportFunc(func(r *http.Request) (*http.Response, error) {
		end, _ := r.Context().Deadline()
		l.mu.Lock()
		l.requests[r.URL.String()] = limitedRequest{time.Now(), end}
		l.mu.Unlock()
		if r.URL.String() != address {
			return client.RoundTrip(r)
		}
		if stuck, ok := client.(stuckTransport); !ok || !stuck.body {
			l.end()
		}
		response, err := client.RoundTrip(r)
		if err == nil {
			if body, ok := response.Body.(*stuckBody); ok {
				body.reached = l.end
			}
		}
		return response, err
	})
}

// start puts the limit on the fetches of the harness from here on.
func (l *fetchLimit) start(h *harness) {
	h.element.cache.stop = l
	l.timeout, l.started = h.element.settings.fetchTimeout, time.Now()
}

// wantOneTimeout fails t unless the requests for the addresses, the first one
// first, share one fetch timeout, and it started before the first of them.
func (l *fetchLimit) wantOneTimeout(t *testing.T, addresses ...string) {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	first := l.requests[addresses[0]]
	if first.end.Before(l.started.Add(l.timeout)) || first.end.After(first.came.Add(l.timeout)) {
		t.Errorf("the fetch timeout of %s ends at %v, want %v after its start, which was between %v and %v",
			addresses[0], first.end, l.timeout, l.started, first.came)
	}
	for _, address := range addresses[1:] {
		if got := l.requests[address].end; !got.Equal(first.end) {
			t.Errorf("the fetch timeout of %s ends at %v, want %v, as for %s", address, got, first.end, addresses[0])
		}
	}
}

// requestTimes is a client that keeps when each request came and the end of its
// fetch timeout. It answers for the late addresses as a client does once the
// fetch timeout has run out, without waiting for that.
type requestTimes struct {
	http.RoundTripper
	late []string

	mu       sync.Mutex
	requests map[string]limitedRequest
}

func newRequestTimes(client http.RoundTripper, late ...string) *requestTimes {
	return &requestTimes{RoundTripper: client, late: late, requests: map[string]limitedRequest{}}
}

func (r *requestTimes) RoundTrip(request *http.Request) (*http.Response, error) {
	address := request.URL.String()
	end, _ := request.Context().Deadline()
	r.mu.Lock()
	r.requests[address] = limitedRequest{time.Now(), end}
	r.mu.Unlock()
	if slices.Contains(r.late, address) {
		return nil, context.DeadlineExceeded
	}
	return r.RoundTripper.RoundTrip(request)
}

// wantOwnTimeouts fails t unless each request for the addresses, in the order
// they were made, has a fetch timeout that started after the request before it
// came.
func (r *requestTimes) wantOwnTimeouts(t *testing.T, timeout time.Duration, addresses ...string) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	var before time.Time
	for _, address := range addresses {
		got := r.requests[address]
		if start := got.end.Add(-timeout); start.Before(before) || start.After(got.came) {
			t.Errorf("the fetch timeout of %s started at %v, want between %v and %v", address, start, before, got.came)
		}
		before = got.came
	}
}

// A registry with a line of each kind. A card counts where it was read, where
// it used up its fetch timeout, where its name has only addresses the Element
// refuses, and where it answered with an error. An address refused as it is
// written and a comment do not count. The cards are read one after another, so
// none can fail to start because too many fetches are running.
func TestTheCardsNotReadAreCountedByKindOfLine(t *testing.T) {
	const good, refused = "https://good.test/card", "https://refused.test/card"
	const slow, missing = "https://slow.test/card", "https://missing.test/card"
	hold := make(chan struct{})
	defer close(hold)
	transport := newFakeTransport()
	times := newRequestTimes(refusingTransport{transport, refused}, slow)
	h := registryHarness(t, times, transport, []string{
		"# cards", "", good, "https://10.0.0.1/card", refused, slow, missing}, []string{good})
	readCards(h.element)
	times.wantOwnTimeouts(t, h.element.settings.fetchTimeout, testRegistryURL, good, refused, slow, missing)
	for _, want := range []struct {
		level, text string
		lines       int
	}{
		{"WARN", "", 3},
		{"WARN", "The agent card at '" + slow + "'", 1},
		{"WARN", "The agent card at '" + missing + "'", 1},
		{"WARN", "3 of the 4 agent cards in the registry at '" + testRegistryURL + "' could not be read.", 1},
		{"DEBUG", "The agent card at", 1},
		{"DEBUG", "The agent card at '" + refused + "'", 1},
	} {
		if got := h.lines(want.level, want.text); got != want.lines {
			t.Errorf("the log has %d %s lines with %q, want %d. The log is:\n%s",
				got, want.level, want.text, want.lines, h.log)
		}
	}
}

// The cards a registry names have a limit of their own, so more than
// maximumLoggedKeys of them that cannot be read leave the warning of a card a
// request names, and that warning leaves theirs.
func TestRegistryCardsHaveALimitOfTheirOwn(t *testing.T) {
	const over = 10
	lines := make([]string, maximumLoggedKeys+over)
	for i := range lines {
		lines[i] = fmt.Sprintf("https://bad%d.test/card", i)
	}
	transport := newFakeTransport()
	h := registryHarness(t, transport, transport, lines, nil)
	request := func(address string) {
		h.element.fetcher.fetch(context.Background(), address, AgentTypeCIMD)
	}
	request(lines[0])
	if got := h.lines("WARN", ""); got != 1 {
		t.Fatalf("the log has %d warnings after a request, want 1", got)
	}
	before := h.lines("DEBUG", "The agent card at")
	readCards(h.element)
	if got := h.lines("WARN", ""); got != maximumLoggedKeys+2 {
		t.Errorf("the log has %d warnings after the registry, want %d", got, maximumLoggedKeys+2)
	}
	if got := h.lines("DEBUG", "The agent card at") - before; got != over {
		t.Errorf("the registry added %d debug lines, want %d", got, over)
	}
	if got := h.lines("WARN", fmt.Sprintf("%d of the %[1]d agent cards", len(lines))); got != 1 {
		t.Errorf("the log gives the number of cards %d times, want once", got)
	}
	request(lines[1])
	if got := h.lines("WARN", ""); got != maximumLoggedKeys+3 {
		t.Errorf("the log has %d warnings after the second request, want %d", got, maximumLoggedKeys+3)
	}
}

// lineLog is a log handler that keeps the level and text of each line, for a
// test that reads them while a fetch is running.
type lineLog struct {
	mu    sync.Mutex
	lines []string
}

func (l *lineLog) Enabled(context.Context, slog.Level) bool { return true }
func (l *lineLog) WithAttrs([]slog.Attr) slog.Handler       { return l }
func (l *lineLog) WithGroup(string) slog.Handler            { return l }

func (l *lineLog) Handle(_ context.Context, r slog.Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, r.Level.String()+" "+r.Message)
	return nil
}

// with gives the lines that hold the text.
func (l *lineLog) with(text string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var found []string
	for _, line := range l.lines {
		if strings.Contains(line, text) {
			found = append(found, line)
		}
	}
	return found
}

// stuckTransport is a client that ignores the time limit for one address. It
// returns, or its response's body can be read, only once released is closed.
type stuckTransport struct {
	*fakeTransport
	address  string
	body     bool
	released chan struct{}
}

func (s stuckTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.String() != s.address {
		return s.fakeTransport.RoundTrip(request)
	}
	if !s.body {
		<-s.released
	}
	response, err := s.fakeTransport.RoundTrip(request.WithContext(context.Background()))
	if err == nil && s.body {
		response.Body = &stuckBody{ReadCloser: response.Body, released: s.released}
	}
	return response, err
}

// stuckBody waits in Close for a Read, as the body of net/http can.
type stuckBody struct {
	io.ReadCloser
	mu       sync.Mutex
	released chan struct{}
	// reached is called once a Read waits, where it is set.
	reached func()
}

func (s *stuckBody) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reached != nil {
		s.reached()
	}
	<-s.released
	return s.ReadCloser.Read(p)
}

func (s *stuckBody) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ReadCloser.Close()
}

// A fetch whose client ignores the time limit ends at the limit, with one
// warning that names the request that stalled. The client keeps its place among
// the fetches running until it returns, and what it returns then changes nothing
// and writes no line.
func TestAClientThatIgnoresTheTimeLimitIsWarnedOfAtTheLimit(t *testing.T) {
	const card, keys = "https://agent.test/card", "https://agent.test/keys"
	for _, c := range []struct {
		name, address, agentType, stuck string
		body                            bool
	}{
		{"a directory", testDirectoryURL, AgentTypeDirectory, testDirectoryURL, false},
		{"the body of a directory", testDirectoryURL, AgentTypeDirectory, testDirectoryURL, true},
		{"an agent card", card, AgentTypeCIMD, card, false},
		{"the keys a card names", card, AgentTypeCIMD, keys, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			log, released := &lineLog{}, make(chan struct{})
			client := stuckTransport{newFakeTransport().
				with(testDirectoryURL, directoryResponse(testDirectory(""))).
				with(keys, directoryResponse(testDirectory(""))).
				with(card, &fakeResponse{status: http.StatusOK, contentType: JSONMediaType,
					body: testCard(card, keys)}), c.stuck, c.body, released}
			limit := newFetchLimit()
			h := newHarness(t, client.fakeTransport, func(b *Builder) *Builder {
				return b.SetHTTPClient(&http.Client{Transport: limit.endedAt(c.stuck, client)}).
					SetLogger(slog.New(log))
			})
			limit.start(h)
			agent := &signatureAgent{keyURL: c.address, agentType: c.agentType}
			entry := h.element.cache.lookup(agent, h.waitEnd())
			if entry == nil || entry.succeeded() {
				t.Errorf("the lookup gave %v, want a failure at the time limit", entry)
			}
			limit.wantOneTimeout(t, c.address, c.stuck)
			warned := func() {
				t.Helper()
				lines := log.with("WARN ")
				if len(lines) != 1 || !strings.Contains(lines[0], "'"+c.stuck+"' could not be read because context deadline exceeded") {
					t.Errorf("the warnings are %q, want one that '%s' ran out of time", lines, c.stuck)
				}
			}
			warned()
			before := len(log.with(""))
			waitFor := func(running int64) {
				t.Helper()
				for i := 0; h.element.cache.running.Load() != running && i < 1000; i++ {
					time.Sleep(5 * time.Millisecond)
				}
				if got := h.element.cache.running.Load(); got != running {
					t.Errorf("%d fetches count as running, want %d", got, running)
				}
			}
			waitFor(1)
			close(released)
			waitFor(0)
			warned()
			if got := len(log.with("")); got != before {
				t.Errorf("the client's return wrote %d lines, want none", got-before)
			}
			if entry := h.element.cache.lookup(agent, testNow); entry == nil || entry.succeeded() {
				t.Errorf("the lookup after the client returned gave %v, want the same failure", entry)
			}
		})
	}
}

// While a client that ignores the time limit is still running, a request before
// the limit is a Timeout, and one after it reports the failed fetch.
func TestARequestAfterTheTimeLimitReportsTheFailureOfAClientStillRunning(t *testing.T) {
	log, released := &lineLog{}, make(chan struct{})
	defer close(released)
	client := stuckTransport{newFakeTransport(), testDirectoryURL, false, released}
	h := newHarness(t, client.fakeTransport, func(b *Builder) *Builder {
		return b.SetHTTPClient(&http.Client{Transport: client}).SetLogger(slog.New(log)).
			SetWaitBudget(20 * time.Millisecond).SetFetchTimeout(500 * time.Millisecond)
	})
	wantOutcome(t, h.process(t, signedEvidence()), StatusTimeout, ReasonDirectoryPending)
	const failed = "'" + testDirectoryURL + "' could not be read because context deadline exceeded"
	for i := 0; len(log.with(failed)) == 0 && i < 600; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	wantOutcome(t, h.process(t, signedEvidence()), StatusUnverified, ReasonDirectoryUnavailable)
	if lines := log.with(failed); len(lines) != 1 || !strings.HasPrefix(lines[0], "WARN ") {
		t.Errorf("the lines of the failed fetch are %q, want one warning", lines)
	}
	if got := h.element.cache.fetches.Load(); got != 1 {
		t.Errorf("%d fetches started, want 1", got)
	}
}

// Closing the Element stops the fetches running, and each is logged at debug
// level, because a shutdown says nothing about the address.
func TestClosingTheElementWritesNoWarningForAFetchItStops(t *testing.T) {
	log, released, reached := &lineLog{}, make(chan struct{}), make(chan struct{})
	defer close(released)
	client := stuckTransport{newFakeTransport(), testDirectoryURL, false, released}
	h := newHarness(t, client.fakeTransport, func(b *Builder) *Builder {
		return b.SetHTTPClient(&http.Client{Transport: reachedTransport{client, testDirectoryURL, reached}}).
			SetLogger(slog.New(log)).
			SetWaitBudget(20 * time.Millisecond).SetFetchTimeout(30 * time.Second)
	})
	wantOutcome(t, h.process(t, signedEvidence()), StatusTimeout, ReasonDirectoryPending)

	<-reached
	h.element.Close()

	const failed = "'" + testDirectoryURL + "' could not be read because context canceled"
	for i := 0; len(log.with(failed)) == 0 && i < 600; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	if lines := log.with(failed); len(lines) != 1 || !strings.HasPrefix(lines[0], "DEBUG ") {
		t.Errorf("the lines of the stopped fetch are %q, want one at debug level", lines)
	}
	h.element.loggedMu.Lock()
	defer h.element.loggedMu.Unlock()
	if len(h.element.failuresLogged.keys) != 0 {
		t.Error("the stopped fetch took a place among the warnings")
	}
}

// Closing the Element while a registry is read, or a card it lists, ends the
// read. No further card or registry is fetched, and there is no warning for the
// registry, its cards, or a registry left unread.
func TestClosingTheElementWritesNoWarningForARegistryItStops(t *testing.T) {
	const card, nextCard = "https://stuck.test/card", "https://next.test/card"
	const next = "https://next.test/registry"
	for _, c := range []struct {
		name, stuck string
		lines       []string
	}{
		{"on the registry", testRegistryURL, []string{
			"The agent card registry at '" + testRegistryURL + "'",
			"The agent card registry at '" + next + "' could not be read because the element was closed"}},
		{"on a card", card, []string{
			"The agent card at '" + card + "'",
			"2 of the 2 agent cards in the registry at '" + testRegistryURL + "'",
			"The agent card registry at '" + next + "' could not be read because the element was closed"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			log, released, reached := &lineLog{}, make(chan struct{}), make(chan struct{})
			defer close(released)
			client := stuckTransport{newFakeTransport().with(testRegistryURL, &fakeResponse{
				status: http.StatusOK, contentType: RegistryMediaType, body: card + "\n" + nextCard}),
				c.stuck, false, released}
			h := newHarness(t, client.fakeTransport, func(b *Builder) *Builder {
				return b.SetHTTPClient(&http.Client{Transport: reachedTransport{client, c.stuck, reached}}).
					SetLogger(slog.New(log)).SetRegistry(testRegistryURL).SetRegistry(next).
					SetFetchTimeout(longLimit)
			})
			ended := make(chan struct{})
			go func() {
				defer close(ended)
				readCards(h.element)
			}()
			<-reached
			h.element.Close()
			select {
			case <-ended:
			case <-time.After(longLimit):
				t.Fatalf("the registries were still being read %v after the close", longLimit)
			}
			for _, address := range []string{nextCard, next} {
				if got := client.count(address); got != 0 {
					t.Errorf("%d requests for %s, want none after the close", got, address)
				}
			}
			if lines := log.with("WARN "); len(lines) != 0 {
				t.Errorf("the warnings are %q, want none", lines)
			}
			for _, line := range c.lines {
				if got := log.with("DEBUG " + line); len(got) != 1 {
					t.Errorf("the debug lines of %q are %q, want one", line, got)
				}
			}
			// The next card was never tried, so the registry's line counts it
			// and it has none of its own.
			if lines := log.with(nextCard); len(lines) != 0 {
				t.Errorf("the lines of %s are %q, want none", nextCard, lines)
			}
		})
	}
}

// reachedTransport closes reached when a request for the address arrives.
type reachedTransport struct {
	http.RoundTripper
	address string
	reached chan struct{}
}

func (r reachedTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.String() == r.address {
		close(r.reached)
	}
	return r.RoundTripper.RoundTrip(request)
}

// A client that panics fails its fetch, and the process goes on.
func TestAClientThatPanicsFailsTheFetch(t *testing.T) {
	h := newHarness(t, newFakeTransport(), func(b *Builder) *Builder {
		return b.SetHTTPClient(&http.Client{Transport: panickingTransport{}})
	})
	agent := &signatureAgent{keyURL: testDirectoryURL, agentType: AgentTypeDirectory}
	entry := h.element.cache.lookup(agent, h.waitEnd())
	if entry == nil || entry.failure != "the HTTP client panicked with the client failed" {
		t.Errorf("the lookup gave %v, want that the client panicked", entry)
	}
	waitForFetches(t, h)
}

type panickingTransport struct{}

func (panickingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	panic("the client failed")
}

// A client that panics on a key directory, an agent card, or the keys a card
// names has one warning with that address, and the request is answered as for
// any other failed fetch.
func TestAClientThatPanicsIsWarnedOfAtTheAddress(t *testing.T) {
	const card, keys = "https://agent.test/card", "https://agent.test/keys"
	for _, c := range []struct{ name, agent, params, failing string }{
		{"a directory", testAgent, "", testDirectoryURL},
		{"an agent card", card, ";type=cimd", card},
		{"the keys a card names", card, ";type=cimd", keys},
	} {
		t.Run(c.name, func(t *testing.T) {
			transport := newFakeTransport().
				with(testDirectoryURL, directoryResponse(testDirectory(""))).
				with(keys, directoryResponse(testDirectory(""))).
				with(card, &fakeResponse{status: http.StatusOK, contentType: JSONMediaType, body: testCard(card, keys)})
			log := &lineLog{}
			h := newHarness(t, transport, func(b *Builder) *Builder {
				return b.SetLogger(slog.New(log)).SetWaitBudget(10 * time.Second).
					SetHTTPClient(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
						if r.URL.String() == c.failing {
							panic("the client failed")
						}
						return transport.RoundTrip(r)
					})})
			})
			s := newSigner()
			s.agent, s.agentParams = c.agent, c.params
			wantOutcome(t, h.process(t, s.signRequest().evidence("header")),
				StatusUnverified, ReasonDirectoryUnavailable)
			lines := log.with("WARN ")
			if len(lines) != 1 || !strings.Contains(lines[0], "'"+c.failing+"' could not be read because the HTTP client panicked with the client failed") {
				t.Errorf("the warnings are %q, want one with '%s'", lines, c.failing)
			}
		})
	}
}

// transportFunc is a client's transport made of a function.
type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// failingBody is a response's body that cannot be read.
type failingBody struct{}

func (failingBody) Read([]byte) (int, error) { return 0, errors.New("the body broke off") }
func (failingBody) Close() error             { return nil }

// A client that fails in any way on the first registry, or on a card it lists,
// leaves the registry after it to be read, with a warning that names what
// failed and why.
func TestARegistryIsReadWhereTheClientFailsOnTheOneBefore(t *testing.T) {
	const second, bad, good = "https://second.test/registry.txt", "https://bad.test/card", "https://good.test/card"
	const keys = "https://good.test/keys"
	for _, failure := range []struct {
		name, cause string
		fail        transportFunc
	}{
		{"no response", "because the HTTP client gave an error of type *errors.errorString.", func(*http.Request) (*http.Response, error) { return nil, nil }},
		{"an error", "because the HTTP client gave an error of type *errors.errorString.", func(*http.Request) (*http.Response, error) {
			return nil, errors.New("the client gave up")
		}},
		{"a panic", "because the HTTP client panicked.", panickingTransport{}.RoundTrip},
		{"a body that cannot be read", "because the HTTP client gave an error of type *errors.errorString.", func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: failingBody{}, Request: r}, nil
		}},
		{"a host name that is not found", "because the host name was not found.", func(*http.Request) (*http.Response, error) {
			return nil, &net.OpError{Op: "dial", Err: &net.DNSError{Err: "no such host", IsNotFound: true}}
		}},
		{"a host name that cannot be looked up", "because the host name could not be looked up.", func(*http.Request) (*http.Response, error) {
			return nil, &net.DNSError{Err: "server misbehaving"}
		}},
		{"a refused connection", "because " + syscall.ECONNREFUSED.Error() + ".", func(*http.Request) (*http.Response, error) {
			return nil, &net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
		}},
	} {
		for _, failing := range []string{testRegistryURL, bad} {
			t.Run(failure.name+" for "+failing, func(t *testing.T) {
				registry := func(line string) *fakeResponse {
					return &fakeResponse{status: http.StatusOK, contentType: RegistryMediaType, body: line}
				}
				transport := newFakeTransport().with(testRegistryURL, registry(bad)).with(second, registry(good)).
					with(good, &fakeResponse{status: http.StatusOK, contentType: JSONMediaType, body: testCard(good, keys)})
				log := &lineLog{}
				h := newHarness(t, transport, func(b *Builder) *Builder {
					return b.SetLogger(slog.New(log)).SetRegistry(testRegistryURL).SetRegistry(second).
						SetHTTPClient(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
							if r.URL.String() == failing {
								return failure.fail(r)
							}
							return transport.RoundTrip(r)
						})})
				})
				h.element.readRegistries()
				waitForRead(t, h)
				if h.element.registryCard(keys, h.waitEnd()) == nil {
					t.Error("the card of the second registry was not read")
				}
				lines, want := log.with("WARN "), 1
				if failing == bad {
					// The registry of the card has a line that gives how many
					// of its cards were not read.
					want = 2
				}
				if len(lines) != want || !strings.Contains(lines[0], "'"+failing+"' could not be read because") ||
					!strings.Contains(lines[0], failure.cause) || strings.Contains(strings.Join(lines, " "), second) {
					t.Errorf("the warnings are %q, want %d, the first with '%s' and %q", lines, want, failing, failure.cause)
				}
			})
		}
	}
}
