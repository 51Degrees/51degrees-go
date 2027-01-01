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
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// pipelineModule is the module the Element is part of, whose version names
// the product in the User-Agent of every fetch.
const pipelineModule = "github.com/51Degrees/51degrees-go/pipeline/v4"

// unknownVersion is the version named where the build carries none.
const unknownVersion = "0.0.0"

// version gives the version of the module the Element was built from.
func version() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, m := range info.Deps {
			if m.Path == pipelineModule && m.Version != "" && m.Version != "(devel)" {
				return strings.TrimPrefix(m.Version, "v")
			}
		}
	}
	return unknownVersion
}

// settings are what the builder sets.
type settings struct {
	client                    *http.Client
	cacheSize                 int
	cacheLifetime             time.Duration
	negativeCacheLifetime     time.Duration
	waitBudget                time.Duration
	fetchTimeout              time.Duration
	clockSkew                 time.Duration
	maxLifetime               time.Duration
	registries                []string
	clientGrace               time.Duration
	trustForwardedEvidence    bool
	fixedScheme               string
	reachabilityCheckURL      string
	allowLegacySignatureAgent bool
	allowInlineDirectory      bool
	maxResponseBytes          int
	maximumFetches            int
	maximumFetchesPerSecond   int
	clock                     func() time.Time
	newTimer                  timerFunc
	// withTimeout gives the time limit of a fetch of a registry or a card.
	withTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
	parse       dictionaryParser
	// lookup, dial and rootCAs replace the resolver, the connection and the
	// trusted roots of the Element's own client, for the tests.
	lookup  lookupFunc
	dial    dialFunc
	rootCAs *x509.CertPool
}

// Builder builds an Element. Every setting has the default the
// specification gives, and a setting out of range is reported by Build.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L810-L836
type Builder struct {
	settings settings
	logger   *slog.Logger
	errs     []error
}

// NewBuilder gives a Builder with every setting at its default.
func NewBuilder() *Builder {
	return &Builder{settings: settings{
		cacheSize:                 DefaultCacheSize,
		cacheLifetime:             DefaultCacheLifetime,
		negativeCacheLifetime:     DefaultNegativeCacheLifetime,
		waitBudget:                DefaultWaitBudget,
		fetchTimeout:              DefaultFetchTimeout,
		clientGrace:               clientGrace,
		clockSkew:                 DefaultClockSkew,
		maxLifetime:               DefaultMaxLifetime,
		allowLegacySignatureAgent: DefaultAllowLegacySignatureAgent,
		allowInlineDirectory:      DefaultAllowInlineDirectory,
		trustForwardedEvidence:    DefaultTrustForwardedEvidence,
		maxResponseBytes:          DefaultMaxResponseBytes,
		maximumFetches:            DefaultMaximumFetches,
		maximumFetchesPerSecond:   DefaultMaximumFetchesPerSecond,
		clock:                     time.Now,
		newTimer:                  systemTimer,
		withTimeout:               context.WithTimeout,
	}}
}

// SetLogger sets the logger, the default logger where it is nil.
func (b *Builder) SetLogger(logger *slog.Logger) *Builder { b.logger = logger; return b }

// SetHTTPClient sets the client that key directories, agent cards and
// registries are fetched with. The Element uses it exactly as it is given,
// so the caller decides whether it follows redirects, and the Element does
// not close it. Without one, the Element makes a client that follows no
// redirects, and that resolves each host itself and connects only to an
// address that is not multicast or site-local, and that the IANA IPv4 and
// IPv6 Special-Purpose Address Registries do not mark as not globally
// reachable. An IPv6 address that carries an IPv4 address is held to the
// rule for that IPv4 address as well.
//
// Whichever client fetches, the Element refuses an address written as an IP
// address that fails that rule, and refuses a document from any address
// other than the one it asked for. A host name is resolved by the client,
// so a client supplied here must apply the same rule when it connects. Its
// transport resolves the name once, checks every address it gets, and
// connects only to an address it checked, or it sends the fetches through a
// proxy that does so.
func (b *Builder) SetHTTPClient(client *http.Client) *Builder {
	b.settings.client = client
	return b
}

// errPeriod is the error of a period that is negative or longer than
// MaximumPeriod.
var errPeriod = fmt.Errorf("the period must not be negative and must not be "+
	"longer than %s", MaximumPeriod)

// period checks a period, recording an error for one out of range.
func (b *Builder) period(name string, value time.Duration, set *time.Duration) *Builder {
	if value < 0 || value > MaximumPeriod {
		b.errs = append(b.errs, fmt.Errorf("%s of %s: %w", name, value, errPeriod))
		return b
	}
	*set = value
	return b
}

// SetCacheSize sets the number of key directories held in the cache, at
// least one.
func (b *Builder) SetCacheSize(size int) *Builder {
	if size < 1 {
		b.errs = append(b.errs, fmt.Errorf("a cache size of %d: the cache must "+
			"be allowed to hold at least one key directory", size))
		return b
	}
	b.settings.cacheSize = size
	return b
}

// SetCacheLifetime sets how long a fetched key directory is reused for.
func (b *Builder) SetCacheLifetime(lifetime time.Duration) *Builder {
	return b.period("CacheLifetime", lifetime, &b.settings.cacheLifetime)
}

// SetNegativeCacheLifetime sets how long a failed fetch is remembered for.
func (b *Builder) SetNegativeCacheLifetime(lifetime time.Duration) *Builder {
	return b.period("NegativeCacheLifetime", lifetime, &b.settings.negativeCacheLifetime)
}

// SetWaitBudget sets how long a request waits for a key directory fetch
// before it reports Timeout.
func (b *Builder) SetWaitBudget(budget time.Duration) *Builder {
	return b.period("WaitBudget", budget, &b.settings.waitBudget)
}

// SetFetchTimeout sets the time limit on a single fetch, where each registry
// and each card is a fetch of its own.
func (b *Builder) SetFetchTimeout(timeout time.Duration) *Builder {
	return b.period("FetchTimeout", timeout, &b.settings.fetchTimeout)
}

// SetClockSkew sets the tolerance on the created and expires parameters.
func (b *Builder) SetClockSkew(skew time.Duration) *Builder {
	return b.period("ClockSkew", skew, &b.settings.clockSkew)
}

// SetMaxLifetime sets the longest a signature may be valid for, where zero
// is no limit. A signature valid for longer reports Invalid with the reason
// Expired.
func (b *Builder) SetMaxLifetime(lifetime time.Duration) *Builder {
	return b.period("MaxLifetime", lifetime, &b.settings.maxLifetime)
}

// SetRegistry adds the address of a registry of agent cards. A registry and
// each card it lists are kept for one hour from the end of their own fetch. The
// registry and its cards are then read again, once a signature arrives that names
// a key address, and one that could not be fetched is not tried again before
// that. Each registry and each card has a fetch timeout of its own, so one that is
// slow leaves the ones after it to be read. A card is used as soon as it is read.
// Until then the one that the read before gave is used, and requests with neither
// wait only in the first fetch timeout of the read. Of two cards that name the
// same keys, the first one listed is used, and the first registry added comes
// first. A later registry's card is used until an earlier registry has given
// its own. A read ends early only where a client given to SetHTTPClient does not
// stop at the time limit of a fetch, or where the Element is closed. Only the card Properties are affected. An
// address that was added before is not added again.
func (b *Builder) SetRegistry(registryURL string) *Builder {
	if registryURL != "" && !slices.Contains(b.settings.registries, registryURL) {
		b.settings.registries = append(b.settings.registries, registryURL)
	}
	return b
}

// SetTrustForwardedEvidence sets whether a signature forwarded under the
// query. prefix is checked, and whether the scheme a gateway gives in Forwarded,
// X-Origin-Proto, or X-Forwarded-Proto counts. Turn it on only in a service of
// your own that only your own servers can call. A public site behind a gateway
// uses SetFixedScheme instead.
func (b *Builder) SetTrustForwardedEvidence(trust bool) *Builder {
	b.settings.trustForwardedEvidence = trust
	return b
}

// SetFixedScheme sets the scheme of every request to the site, exactly http or
// https. With none set, which is the default, the scheme comes from the Evidence
// of each request. Set it to https for a site whose gateway takes HTTPS and calls
// it over HTTP.
func (b *Builder) SetFixedScheme(scheme string) *Builder {
	if scheme != schemeHTTP && scheme != schemeHTTPS {
		b.errs = append(b.errs, errors.New("the fixed scheme must be 'http' or "+
			"'https', in lower case, or left out"))
		return b
	}
	b.settings.fixedScheme = scheme
	return b
}

// SetReachabilityCheckURL sets an address fetched once in the background
// when the Element is built, to log whether this deployment can reach an
// agent's keys at all.
func (b *Builder) SetReachabilityCheckURL(checkURL string) *Builder {
	b.settings.reachabilityCheckURL = checkURL
	return b
}

// SetAllowLegacySignatureAgent sets whether the bare quoted string form of
// the Signature-Agent header, which the earlier drafts used, is accepted.
func (b *Builder) SetAllowLegacySignatureAgent(allow bool) *Builder {
	b.settings.allowLegacySignatureAgent = allow
	return b
}

// SetAllowInlineDirectory sets whether a key set carried inline in a data:
// URI is accepted. Turn it on only where every caller is already trusted,
// such as a test harness, because an inline key set is chosen by whoever
// sent the request.
func (b *Builder) SetAllowInlineDirectory(allow bool) *Builder {
	b.settings.allowInlineDirectory = allow
	return b
}

// SetMaxResponseBytes sets the most read from a key directory, an agent card
// or a registry before the fetch is abandoned, at least one.
func (b *Builder) SetMaxResponseBytes(bytes int) *Builder {
	if bytes < 1 {
		b.errs = append(b.errs, fmt.Errorf("a response limit of %d: the "+
			"response limit must allow at least one byte to be read", bytes))
		return b
	}
	b.settings.maxResponseBytes = bytes
	return b
}

// SetMaximumFetches sets the most key directory and agent card fetches that run
// at once, from 1 to MostFetches. Each takes a connection while it runs. Once
// this many are running, a new one takes the place of an older one or doesn't
// start. A request whose fetch doesn't start, or is ended, reports Unverified,
// and a later request for the same agent tries again. An agent whose key
// directory is held needs no fetch.
func (b *Builder) SetMaximumFetches(maximum int) *Builder {
	b.settings.maximumFetches = b.checkFetches(maximum)
	return b
}

// SetMaximumFetchesPerSecond sets the most key directory and agent card fetches
// that start in a second, from 1 to MostFetches. As many as SetMaximumFetches
// allows may start together before this applies. A request whose fetch doesn't
// start reports Unverified, and a later request for the same agent tries again.
func (b *Builder) SetMaximumFetchesPerSecond(maximum int) *Builder {
	b.settings.maximumFetchesPerSecond = b.checkFetches(maximum)
	return b
}

func (b *Builder) checkFetches(maximum int) int {
	if maximum < 1 || maximum > MostFetches {
		b.errs = append(b.errs, fmt.Errorf("%d fetches: the number of "+
			"fetches must be from 1 to %d", maximum, MostFetches))
	}
	return maximum
}

// setClock sets the clock the Element reads the time from, for the tests.
func (b *Builder) setClock(clock func() time.Time) *Builder {
	b.settings.clock = clock
	return b
}

// setTimer sets what starts the timer of each wait of a request, for the
// tests.
func (b *Builder) setTimer(newTimer timerFunc) *Builder {
	b.settings.newTimer = newTimer
	return b
}

// setDialing replaces the resolver, the connection and the trusted roots of
// the Element's own client, for the tests.
func (b *Builder) setDialing(lookup lookupFunc, dial dialFunc, rootCAs *x509.CertPool) *Builder {
	b.settings.lookup, b.settings.dial, b.settings.rootCAs = lookup, dial, rootCAs
	return b
}

// Build gives the Element, or the errors of every setting out of range. A
// registry at an address the Element does not fetch is left out with a
// warning.
func (b *Builder) Build() (*Element, error) {
	if len(b.errs) > 0 {
		return nil, core.NewConfigurationError("the Agent Signature Element "+
			"cannot be built", errors.Join(b.errs...))
	}
	logger := b.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger = guarded(logger)
	s := b.settings
	s.registries = nil
	for _, registry := range b.settings.registries {
		if isSafeURL(registry) {
			s.registries = append(s.registries, registry)
		} else {
			logger.Warn(fmt.Sprintf(logRegistryIgnored, shownAddress(registry)))
		}
	}
	return newElement(s, logger), nil
}

// shownAddress gives an address with its user information, query, and
// fragment left out. One that is no address, and has an '@', gives no more
// than its scheme.
func shownAddress(address string) string {
	if u, err := url.Parse(address); err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https") {
		return u.Scheme + "://" + u.Host + u.EscapedPath()
	}
	if strings.Contains(address, "@") {
		scheme, _, _ := strings.Cut(address, "://")
		if u, err := url.Parse(scheme + "://host"); err == nil && strings.EqualFold(u.Scheme, scheme) {
			return scheme + "://..."
		}
		return "..."
	}
	if end := strings.IndexAny(address, "?#"); end >= 0 {
		return address[:end]
	}
	return address
}

// BuilderName is the name to register NewFromConfiguration under, so that a
// Pipeline configuration can name the Element AgentSignatureElementBuilder,
// as the other languages' files do, or AgentSignatureElement.
const BuilderName = "AgentSignatureElementBuilder"

// NewFromConfiguration builds an Element from the build parameters of a
// Pipeline configuration. Each parameter is named as its Builder method is,
// with or without Set. A period is written as a .NET TimeSpan, such as
// 00:00:00.350 or 1.00:00:00, or as a Go duration, such as 350ms. Registry
// takes one address or a comma separated list. The HTTP client is set in
// code only. Register it with core.BuilderRegistry under BuilderName.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L833-L836
func NewFromConfiguration(params map[string]any, logger *slog.Logger) (core.FlowElement, error) {
	b := NewBuilder().SetLogger(logger)
	periods := map[string]func(time.Duration) *Builder{
		"cachelifetime":         b.SetCacheLifetime,
		"negativecachelifetime": b.SetNegativeCacheLifetime,
		"waitbudget":            b.SetWaitBudget,
		"fetchtimeout":          b.SetFetchTimeout,
		"clockskew":             b.SetClockSkew,
		"maxlifetime":           b.SetMaxLifetime,
	}
	flags := map[string]func(bool) *Builder{
		"trustforwardedevidence":    b.SetTrustForwardedEvidence,
		"allowlegacysignatureagent": b.SetAllowLegacySignatureAgent,
		"allowinlinedirectory":      b.SetAllowInlineDirectory,
	}
	counts := map[string]func(int) *Builder{
		"cachesize":               b.SetCacheSize,
		"maxresponsebytes":        b.SetMaxResponseBytes,
		"maximumfetches":          b.SetMaximumFetches,
		"maximumfetchespersecond": b.SetMaximumFetchesPerSecond,
	}
	for key, value := range params {
		name := strings.TrimPrefix(strings.ToLower(key), "set")
		single := map[string]any{key: value}
		switch {
		case periods[name] != nil:
			text, _ := core.StringParam(single, key)
			d, err := parsePeriod(text)
			if err != nil {
				return nil, fmt.Errorf("build parameter '%s' %w", key, err)
			}
			periods[name](d)
		case flags[name] != nil:
			v, ok := core.BoolParam(single, key)
			if !ok {
				return nil, fmt.Errorf("build parameter '%s' is '%v' where true or false is needed", key, value)
			}
			flags[name](v)
		case counts[name] != nil:
			v, ok := core.IntParam(single, key)
			if !ok {
				return nil, fmt.Errorf("build parameter '%s' is '%v' where a whole number is needed", key, value)
			}
			counts[name](v)
		case name == "registry" || name == "registries":
			list, _ := core.StringListParam(single, key)
			for _, registry := range list {
				b.SetRegistry(registry)
			}
		case name == "reachabilitycheckurl":
			v, _ := core.StringParam(single, key)
			b.SetReachabilityCheckURL(v)
		case name == "fixedscheme":
			v, _ := core.StringParam(single, key)
			b.SetFixedScheme(v)
		case name == "httpclient":
			return nil, fmt.Errorf("'%s' can only be set in code, with SetHTTPClient", key)
		default:
			return nil, fmt.Errorf("'%s' is not a build parameter of the Agent Signature Element", key)
		}
	}
	e, err := b.Build()
	if err != nil {
		return nil, err
	}
	return e, nil
}

// parsePeriod reads a period written as a .NET TimeSpan, [-][d.]hh:mm:ss[.f],
// or as a Go duration.
func parsePeriod(text string) (time.Duration, error) {
	text = strings.TrimSpace(text)
	if !strings.Contains(text, ":") {
		d, err := time.ParseDuration(text)
		if err != nil {
			return 0, fmt.Errorf("is '%s', which is not a period such as 00:00:00.350 or 350ms", text)
		}
		return d, nil
	}
	invalid := fmt.Errorf("is '%s', which is not a period such as 00:00:00.350 or 350ms", text)
	negative := strings.HasPrefix(text, "-")
	text = strings.TrimPrefix(text, "-")
	var days int64
	if dot := strings.IndexByte(text, '.'); dot >= 0 && dot < strings.IndexByte(text, ':') {
		n, err := strconv.ParseInt(text[:dot], 10, 64)
		if err != nil {
			return 0, invalid
		}
		days, text = n, text[dot+1:]
	}
	clock, fraction, _ := strings.Cut(text, ".")
	parts := strings.Split(clock, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, invalid
	}
	limits := []int64{24, 60, 60}
	var total time.Duration
	for i, part := range parts {
		n, err := strconv.ParseInt(part, 10, 64)
		if err != nil || n < 0 || n >= limits[i] {
			return 0, invalid
		}
		total = total*60 + time.Duration(n)
		if i == 0 {
			total = time.Duration(n)
		}
	}
	if len(parts) == 2 {
		total *= 60
	}
	total = total*time.Second + time.Duration(days)*24*time.Hour
	if fraction != "" {
		if len(fraction) > 7 {
			return 0, invalid
		}
		n, err := strconv.ParseInt(fraction+strings.Repeat("0", 7-len(fraction)), 10, 64)
		if err != nil {
			return 0, invalid
		}
		total += time.Duration(n) * 100 * time.Nanosecond
	}
	if negative {
		total = -total
	}
	return total, nil
}
