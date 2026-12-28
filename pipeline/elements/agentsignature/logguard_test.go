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
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// failingHandler keeps each line and then panics, or panics as soon as it is
// asked whether a level is on.
type failingHandler struct {
	*lineLog
	onEnabled bool
}

func (f failingHandler) Enabled(context.Context, slog.Level) bool {
	if f.onEnabled {
		panic("the log handler failed")
	}
	return true
}

func (f failingHandler) Handle(ctx context.Context, r slog.Record) error {
	_ = f.lineLog.Handle(ctx, r)
	panic("the log handler failed")
}

func (f failingHandler) WithAttrs([]slog.Attr) slog.Handler { panic("the log handler failed") }
func (f failingHandler) WithGroup(string) slog.Handler      { panic("the log handler failed") }

// recovered runs f and gives what it panicked with, or nil.
func recovered(f func()) (panicked any) {
	defer func() { panicked = recover() }()
	f()
	return nil
}

// A logger that panics on every line leaves each request the answer it has with
// a logger that works, whichever line it is.
func TestALoggerThatPanicsLeavesTheRequestItsAnswer(t *testing.T) {
	stuck := make(chan struct{})
	defer close(stuck)
	held := directoryResponse(testDirectory(""))
	held.hold = stuck
	for _, c := range []struct {
		name           string
		response       *fakeResponse
		registry       bool
		running        int64
		waitBudget     time.Duration
		sign           func(*signer)
		status, reason string
		line           string
	}{
		{name: "a failed fetch", response: &fakeResponse{status: http.StatusInternalServerError},
			status: StatusUnverified, reason: ReasonDirectoryUnavailable, line: "could not be read because"},
		{name: "too many fetches", response: held, running: maximumFetchesRunning,
			status: StatusUnverified, reason: ReasonDirectoryUnavailable, line: "fetches are already running"},
		{name: "a Timeout", response: held, waitBudget: time.Millisecond,
			status: StatusTimeout, reason: ReasonDirectoryPending, line: "had not been"},
		{name: "a shared secret", response: directoryResponse(`{"keys":[{"kty":"oct","kid":"secret"}]}`),
			sign:   func(s *signer) { s.keyID, s.algorithm = ptr("secret"), ptr(AlgorithmHMACSHA256) },
			status: StatusUnverified, reason: ReasonUnsupportedAlgorithm, line: "shared secret algorithm"},
		{name: "a registry", response: directoryResponse(testDirectory("")), registry: true,
			status: StatusVerified, reason: ReasonVerified, line: "The agent card registry at"},
	} {
		for _, onEnabled := range []bool{false, true} {
			name := c.name + " on the line"
			if onEnabled {
				name = c.name + " on the level"
			}
			t.Run(name, func(t *testing.T) {
				log := &lineLog{}
				h := newHarness(t, newFakeTransport().with(testDirectoryURL, c.response), func(b *Builder) *Builder {
					budget := c.waitBudget
					if budget == 0 {
						budget = 10 * time.Second
					}
					if c.registry {
						b.SetRegistry(testRegistryURL)
					}
					return b.SetWaitBudget(budget).SetLogger(slog.New(failingHandler{log, onEnabled}))
				})
				h.element.cache.running.Add(c.running)
				defer h.element.cache.running.Add(-c.running)
				s := newSigner()
				if c.sign != nil {
					c.sign(s)
				}
				if panicked := recovered(func() {
					wantOutcome(t, h.process(t, s.signRequest().evidence("header")), c.status, c.reason)
				}); panicked != nil {
					t.Errorf("the request ended with a panic, %v", panicked)
				}
				if got := log.with(c.line); (len(got) == 0) != onEnabled {
					t.Errorf("the log was given %q with %q, want a line only where the level is on", got, c.line)
				}
			})
		}
	}
}

// A logger that panics on the lines written as the Pipeline is built leaves it
// built, and its requests answered.
func TestALoggerThatPanicsLeavesThePipelineBuilt(t *testing.T) {
	log := &lineLog{}
	panicked := recovered(func() {
		e, err := NewBuilder().SetLogger(slog.New(failingHandler{log, false})).SetHTTPClient(&http.Client{
			Transport: newFakeTransport().with(testDirectoryURL, directoryResponse(testDirectory("")))}).
			SetRegistry("http://cards.test/registry.txt").
			SetWaitBudget(longLimit).SetFetchTimeout(longLimit).
			setClock(func() time.Time { return testNow }).Build()
		if err != nil {
			t.Fatal(err)
		}
		p, err := core.NewPipelineBuilder().SetLogger(logTo(&strings.Builder{})).AddFlowElement(e).
			AddFlowElement(newStandIn(DeviceDataKey, deviceValues())).Build()
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		fd := p.CreateFlowData()
		defer fd.Close()
		fd.AddEvidenceMap(signedRequest(newSigner()))
		if err := fd.Process(); err != nil {
			t.Fatal(err)
		}
		if got := statusOf(t, fd); got != StatusVerified {
			t.Errorf("the request is %s, want Verified", got)
		}
		// A logger made from the Element's keeps the guard.
		e.Logger().With("name", "value").WithGroup("group").Info("a line of the application")
	})
	if panicked != nil {
		t.Errorf("building ended with a panic, %v", panicked)
	}
	for _, line := range []string{"is ignored", "added before Device Detection", "a line of the application"} {
		if got := log.with(line); len(got) != 1 {
			t.Errorf("the log was given %q, want one line with %q", got, line)
		}
	}
}
