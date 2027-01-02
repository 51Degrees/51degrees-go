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

package usagesharing

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand"
	"net/http"
	"strings"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// Builder constructs a Usage Sharing Element.
type Builder struct {
	logger           *slog.Logger
	httpClient       *http.Client
	shareAllEvidence bool
	blockedHeaders   []string
	sharePercentage  float64
	minEntries       int
	maxQueueSize     int
	addTimeout       time.Duration
	takeTimeout      time.Duration
	shareURL         string
	repeatInterval   time.Duration

	// maxQueueSizeSet is whether SetMaximumQueueSize was called, so the
	// default can follow the minimum entries per message otherwise.
	maxQueueSizeSet bool
	// recovery holds the back-off options once one is set, and is nil while
	// all are at their defaults.
	recovery *recoveryConfig
	// clock is the time of the machine unless a test sets it.
	clock clock

	trackSession      bool
	sessionCookieName string

	// packages gives the 51Degrees modules in use. It reads the program's
	// build information unless a test sets it.
	packages func() []packageVersion
}

// NewBuilder creates a Usage Sharing Element builder with specification defaults.
func NewBuilder() *Builder {
	return &Builder{
		blockedHeaders:  []string{"cookie"},
		sharePercentage: DefaultSharePercentage,
		minEntries:      DefaultMinEntries,
		maxQueueSize:    DefaultMaxQueueSize,
		addTimeout:      DefaultAddTimeout,
		takeTimeout:     DefaultTakeTimeout,
		shareURL:        DefaultShareURL,
		repeatInterval:  DefaultRepeatInterval,
	}
}

// SetLogger sets the logger.
func (b *Builder) SetLogger(l *slog.Logger) *Builder { b.logger = l; return b }

// SetHTTPClient overrides the HTTP client (mainly for testing).
func (b *Builder) SetHTTPClient(c *http.Client) *Builder { b.httpClient = c; return b }

// SetIncludedQueryStringParameters does nothing. Only query string and form
// parameters whose names start 51D_, or that the Pipeline uses, are shared,
// whatever is set here.
//
// Deprecated: no setting shares any other parameter.
func (b *Builder) SetIncludedQueryStringParameters(params ...string) *Builder {
	return b
}

// SetShareAllQueryStringParameters does nothing. Only query string and form
// parameters whose names start 51D_, or that the Pipeline uses, are shared,
// whatever is set here.
//
// Deprecated: no setting shares any other parameter.
func (b *Builder) SetShareAllQueryStringParameters(v bool) *Builder {
	return b
}

// SetShareAllEvidence shares all Evidence values when true, apart from the
// keys that are never shared, any cookie whose name does not start 51D_, and
// any query string or form parameter whose name does not start 51D_ and that
// the Pipeline does not use.
func (b *Builder) SetShareAllEvidence(v bool) *Builder { b.shareAllEvidence = v; return b }

// SetBlockedHTTPHeaders sets HTTP headers that must not be shared.
func (b *Builder) SetBlockedHTTPHeaders(headers ...string) *Builder {
	b.blockedHeaders = headers
	return b
}

// SetSharePercentage sets the approximate proportion of requests to share.
func (b *Builder) SetSharePercentage(p float64) *Builder { b.sharePercentage = p; return b }

// SetMinimumEntriesPerMessage sets how many entries the queue must hold
// before a message is started. A message holds up to twice this number.
func (b *Builder) SetMinimumEntriesPerMessage(n int) *Builder { b.minEntries = n; return b }

// SetMaximumQueueSize sets the size of the buffering queue. The default is
// DefaultMaxQueueSize, or ten times the minimum entries per message if that
// is larger.
func (b *Builder) SetMaximumQueueSize(n int) *Builder {
	b.maxQueueSize = n
	b.maxQueueSizeSet = true
	return b
}

// SetAddTimeout sets the timeout for adding to the queue.
func (b *Builder) SetAddTimeout(d time.Duration) *Builder { b.addTimeout = d; return b }

// SetTakeTimeout sets how long to wait for each further entry while a
// message is being filled. Zero takes only the entries already queued.
func (b *Builder) SetTakeTimeout(d time.Duration) *Builder { b.takeTimeout = d; return b }

// SetShareUsageURL sets the destination URL.
func (b *Builder) SetShareUsageURL(url string) *Builder { b.shareURL = url; return b }

// SetRepeatEvidenceInterval sets how long after Evidence is shared that
// identical Evidence is not shared again. A repeat after that is shared and
// starts a new interval. Evidence that is never shared isn't compared, so
// requests that differ only in it count as identical.
func (b *Builder) SetRepeatEvidenceInterval(d time.Duration) *Builder {
	b.repeatInterval = d
	return b
}

// recoveryOptions returns the back-off options to change, starting from the
// defaults.
func (b *Builder) recoveryOptions() *recoveryConfig {
	if b.recovery == nil {
		r := defaultRecovery()
		b.recovery = &r
	}
	return b.recovery
}

// SetFailuresToEnterRecovery sets how many failed sends within the failures
// window pause sending, from 1 to 100.
func (b *Builder) SetFailuresToEnterRecovery(n int) *Builder {
	b.recoveryOptions().failuresToEnterRecovery = n
	return b
}

// SetFailuresWindow sets the time over which failed sends are counted, 1
// second or more.
func (b *Builder) SetFailuresWindow(d time.Duration) *Builder {
	b.recoveryOptions().failuresWindow = d
	return b
}

// SetInitialRecoveryDelay sets the length of the first pause after failed
// sends, more than 0.
func (b *Builder) SetInitialRecoveryDelay(d time.Duration) *Builder {
	b.recoveryOptions().initialDelay = d
	return b
}

// SetMaximumRecoveryDelay sets the longest a pause can be, more than 0.
func (b *Builder) SetMaximumRecoveryDelay(d time.Duration) *Builder {
	b.recoveryOptions().maxDelay = d
	return b
}

// SetRecoveryMultiplier sets what a pause is multiplied by each time the
// trial send when it ends fails, 1 or more.
func (b *Builder) SetRecoveryMultiplier(m float64) *Builder {
	b.recoveryOptions().multiplier = m
	return b
}

// SetTrackSession compares the session cookie along with the Evidence when
// true, so identical Evidence from a new session is shared while a repeat
// within the same session is not. It works the same whether or not all
// Evidence is shared, because a cookie whose name does not start 51D_ is
// never shared.
//
// Track session needs the session cookie's name, set with
// SetSessionCookieName, because Go has no standard session cookie for the
// name to default to. With track session on and no name, the element is
// refused with a *core.ConfigurationError when it is added to a Pipeline,
// and Factory returns that error.
// See https://github.com/51Degrees/specifications/blob/b6fae7fe24e0cde33c5b9d4dd12026c0e7727188/pipeline-specification/pipeline-elements/usage-sharing-element.md#session-tracking
func (b *Builder) SetTrackSession(track bool) *Builder { b.trackSession = track; return b }

// SetSessionCookieName sets the name of the cookie that holds the session
// id. It has no effect unless track session is on, and there is no default,
// because Go has no standard session cookie.
func (b *Builder) SetSessionCookieName(name string) *Builder {
	b.sessionCookieName = name
	return b
}

// queueSize returns the queue size that was set, or the default.
func (b *Builder) queueSize() int {
	if b.maxQueueSizeSet {
		return b.maxQueueSize
	}
	return max(DefaultMaxQueueSize, queueSizePerMinimum*b.minEntries)
}

// Build creates the Usage Sharing Element. A back-off option outside its
// range and a negative queue size are each refused with a
// *core.ConfigurationError when the element is added to a Pipeline or
// processes. An add timeout of zero or less builds, with one warning, and
// an entry is then discarded whenever the queue has no room for it.
func (b *Builder) Build() *Element {
	recovery := defaultRecovery()
	if b.recovery != nil {
		recovery = *b.recovery
	}
	cfg := config{
		shareAllEvidence:  b.shareAllEvidence,
		blockedHeaders:    toLowerSet(b.blockedHeaders),
		sharePercentage:   b.sharePercentage,
		minEntries:        b.minEntries,
		maxQueueSize:      b.queueSize(),
		addTimeout:        b.addTimeout,
		takeTimeout:       b.takeTimeout,
		shareURL:          b.shareURL,
		repeatInterval:    b.repeatInterval,
		recovery:          recovery,
		trackSession:      b.trackSession,
		sessionCookieName: strings.TrimSpace(b.sessionCookieName),
	}
	cfg.err = recovery.validate()
	if cfg.err == nil && cfg.trackSession && cfg.sessionCookieName == "" {
		cfg.err = core.NewConfigurationError("usage sharing: track session "+
			"is on but no session cookie name is set, so there is no session "+
			"to compare", nil)
	}
	if cfg.err == nil && cfg.maxQueueSize < 0 {
		cfg.err = core.NewConfigurationError(fmt.Sprintf("usage sharing: the "+
			"maximum queue size %d is negative. Set it to zero or more",
			cfg.maxQueueSize), nil)
	}

	client := b.httpClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}

	clk := b.clock
	if clk == nil {
		clk = systemClock{}
	}
	// A refused configuration still gives an Element, which answers with
	// its error, so the queue is made at a size make accepts.
	queueSize := max(0, cfg.maxQueueSize)
	tr := newTracker(cfg.repeatInterval)
	tr.clock = clk
	sendCtx, cancelSends := context.WithCancel(context.Background())

	packages := b.packages
	if packages == nil {
		packages = linkedPackages
	}

	e := &Element{
		BaseElement: core.NewBaseElement(DataKey, nil, b.logger),
		cfg:         cfg,
		httpClient:  sendingClient(client),
		queue:       make(chan *record, queueSize),
		stop:        make(chan struct{}),
		tracker:     tr,
		rng:         rand.New(rand.NewSource(time.Now().UnixNano())),
		clock:       clk,
		sendCtx:     sendCtx,
		cancelSends: cancelSends,
		packages:    packages(),
		processID:   newProcessID(),
	}
	// An add timeout of zero or less means no wait for room in the queue,
	// so an entry is discarded whenever the queue is full.
	if cfg.addTimeout <= 0 {
		e.Logger().Warn(fmt.Sprintf("usage sharing: the add timeout %s is "+
			"not above zero, so an entry is discarded whenever the queue "+
			"has no room for it at that moment. Set the add timeout above "+
			"zero to wait for room", cfg.addTimeout))
	}
	return e
}

// prefixSession is the Evidence prefix of session values.
const prefixSession = "session"

// neverShared lists the keys that are never shared, matched as the whole key
// or after a ".". "humanconfidence" is a sealed Human Confidence result and
// "humanconfidencepage" the page id it is sent back with, which only the
// server that served the page may use.
var neverShared = []string{"id.email", "id.salt", "request-query",
	"request-path", "header.cookie", "humanconfidence",
	"humanconfidencepage"}

// isNeverShared reports whether key is one of the neverShared keys, one
// core.IsNeverPassedOn gives, or one core.PassedOnValue leaves out.
func isNeverShared(key string) bool {
	if core.IsNeverPassedOn(key) {
		return true
	}
	if _, ok := core.PassedOnValue(key, ""); !ok {
		return true
	}
	key = strings.ToLower(key)
	for _, n := range neverShared {
		if key == n || strings.HasSuffix(key, "."+n) {
			return true
		}
	}
	return false
}

// isShared implements the rules for which of the keys the element finds are
// shared, counting a parameter as used when a Pipeline the element is in
// accepts it. The element accepts no Evidence (its filter is empty), so these
// rules never widen a Pipeline's cache keys or ETag.
// See https://github.com/51Degrees/specifications/blob/d79bbe3b2aef86273570742f6b660f29bfe72816/pipeline-specification/pipeline-elements/usage-sharing-element.md?plain=1#L31-L104
func (e *Element) isShared(key string) bool {
	return e.isSharedIn(key, e.pipelinesAccept)
}

// isSharedFor is isShared for a key of fd, counting a parameter as used when
// the Pipeline processing fd accepts it.
func (e *Element) isSharedFor(fd core.FlowData, key string) bool {
	if p := fd.Pipeline(); p != nil {
		return e.isSharedIn(key, p.EvidenceKeyFilter().Include)
	}
	return e.isSharedIn(key, func(string) bool { return false })
}

// pipelinesAccept reports whether a Pipeline the element is in accepts key.
func (e *Element) pipelinesAccept(key string) bool {
	for _, p := range e.Pipelines() {
		if p.EvidenceKeyFilter().Include(key) {
			return true
		}
	}
	return false
}

// isSharedIn is isShared with used saying whether the Pipeline uses a key.
func (e *Element) isSharedIn(key string, used func(string) bool) bool {
	if isNeverShared(key) {
		return false
	}
	prefix, field := core.SplitEvidenceKey(key)
	field = strings.ToLower(field)
	// Only the 51D_ cookies are shared, and only the query string and form
	// parameters whose names start 51D_ or that the Pipeline uses, whatever
	// the configuration, so a name a site uses for itself, such as its
	// session cookie or a password, is not.
	if prefix == core.PrefixCookie {
		return strings.HasPrefix(field, "51d_")
	}
	if prefix == core.PrefixQuery {
		return strings.HasPrefix(field, "51d_") || used(key)
	}
	if e.cfg.shareAllEvidence {
		return true
	}
	switch prefix {
	case core.PrefixHeader:
		_, blocked := e.cfg.blockedHeaders[field]
		return !blocked
	case prefixSession:
		return strings.HasPrefix(field, "51d_")
	default:
		return true
	}
}

// Factory builds a Usage Sharing Element from configuration.
func Factory(params map[string]any, logger *slog.Logger) (core.FlowElement, error) {
	b := NewBuilder().SetLogger(logger)
	if v, ok := core.BoolParam(params, "ShareAllEvidence"); ok {
		b.SetShareAllEvidence(v)
	}
	if v, ok := core.StringListParam(params, "BlockedHTTPHeaders"); ok {
		b.SetBlockedHTTPHeaders(v...)
	}
	if v, ok := core.FloatParam(params, "SharePercentage"); ok {
		b.SetSharePercentage(v)
	}
	if v, ok := core.IntParam(params, "MinimumEntriesPerMessage"); ok {
		b.SetMinimumEntriesPerMessage(v)
	}
	if v, ok := core.IntParam(params, "MaximumQueueSize"); ok {
		b.SetMaximumQueueSize(v)
	}
	if v, ok := core.IntParam(params, "AddTimeoutMilliseconds"); ok {
		b.SetAddTimeout(time.Duration(v) * time.Millisecond)
	}
	if v, ok := core.IntParam(params, "TakeTimeoutMilliseconds"); ok {
		b.SetTakeTimeout(time.Duration(v) * time.Millisecond)
	}
	if v, ok := core.StringParam(params, "ShareUsageUrl"); ok {
		b.SetShareUsageURL(v)
	}
	if v, ok := core.IntParam(params, "RepeatEvidenceIntervalMinutes"); ok {
		b.SetRepeatEvidenceInterval(time.Duration(v) * time.Minute)
	}
	if v, ok := core.IntParam(params, "FailuresToEnterRecovery"); ok {
		b.SetFailuresToEnterRecovery(v)
	}
	if v, ok := core.FloatParam(params, "FailuresWindowSeconds"); ok {
		b.SetFailuresWindow(seconds(v))
	}
	if v, ok := core.FloatParam(params, "InitialRecoveryDelaySeconds"); ok {
		b.SetInitialRecoveryDelay(seconds(v))
	}
	if v, ok := core.FloatParam(params, "MaximumRecoveryDelaySeconds"); ok {
		b.SetMaximumRecoveryDelay(seconds(v))
	}
	if v, ok := core.FloatParam(params, "RecoveryMultiplier"); ok {
		b.SetRecoveryMultiplier(v)
	}
	if v, ok := core.BoolParam(params, "TrackSession"); ok {
		b.SetTrackSession(v)
	}
	if v, ok := core.StringParam(params, "SessionCookieName"); ok {
		b.SetSessionCookieName(v)
	}
	e := b.Build()
	if e.cfg.err != nil {
		return nil, e.cfg.err
	}
	return e, nil
}

// seconds converts a number of seconds from configuration to a duration.
func seconds(v float64) time.Duration {
	return time.Duration(v * float64(time.Second))
}

func toLowerSet(items []string) map[string]struct{} {
	set := make(map[string]struct{}, len(items))
	for _, item := range items {
		set[strings.ToLower(item)] = struct{}{}
	}
	return set
}
