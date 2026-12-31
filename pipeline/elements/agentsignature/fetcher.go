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
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/internal/errortext"
)

// userAgentProduct names the product in the User-Agent of every fetch.
const userAgentProduct = "51Degrees-Pipeline-AgentSignature"

// digestSHA256 is the Content-Digest member the Element checks.
const digestSHA256 = "sha-256"

// directoryEntry is what one fetch of a key directory found.
type directoryEntry struct {
	// directory is present when the fetch succeeded.
	directory *keyDirectory
	// card is the agent card the keys came from, for a member of type cimd.
	card *agentCard
	// fetchedAt is when the fetch finished, which the cache ages it from.
	fetchedAt time.Time
	// failure says why the fetch failed.
	failure string
	// maxAge is the max-age the response carried, where it carried one.
	maxAge *time.Duration
}

func (e *directoryEntry) succeeded() bool { return e.directory != nil }

// fetcher fetches and reads the documents an agent publishes, checking every
// address before it is fetched and every response before it is used.
type fetcher struct {
	client           *http.Client
	logger           *slog.Logger
	clock            func() time.Time
	userAgent        string
	maxResponseBytes int
	// closed is closed with the Element, which stops the fetches running.
	// That is an ordinary shutdown rather than an address that cannot be read,
	// so every failure after it is logged at debug level.
	closed <-chan struct{}
	// placeTaken reports whether the fetch was ended because another took its
	// place, so nothing is known of its address. It is nil where none can.
	placeTaken func() bool
	// firstFailure reports whether a failure of the document with the key
	// that documentKey gives is the first one to be logged as a warning in
	// the last warnedReset. It gives false once it has remembered as many
	// documents as it may.
	firstFailure func(key string) bool
	// running counts the fetches running now, for the cache's limit on them.
	// A request the client still has after its fetch ended counts too. The
	// read of the registries has a count of its own, so it never takes a place
	// from a key directory.
	running *runningCount
	// shown gives a text from a request, or from what it led to, as a log line
	// has it. It is nil where no request is involved.
	shown func(text string) string
	// readsRegistries is set where the fetcher reads the registries and the
	// cards they list, whose addresses are logged as shownAddress gives them.
	// A card that a request names is logged with the address in the request.
	readsRegistries bool
}

// runningCount counts the fetches running, and the requests that the HTTP
// client still has after their fetch ended.
type runningCount struct {
	atomic.Int64
	// returned is sent to when the client returns from such a request, where
	// something may wait for that.
	returned chan struct{}
}

// clientReturned takes off a request that outlived its fetch.
func (r *runningCount) clientReturned() {
	r.Add(-1)
	select {
	case r.returned <- struct{}{}:
	default:
	}
}

// ends reports whether the client has returned from every request, waiting for
// that for at most limit and no longer than ctx.
func (r *runningCount) ends(ctx context.Context, limit time.Duration) bool {
	if r.Load() == 0 {
		return true
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for r.Load() > 0 {
		select {
		case <-r.returned:
		case <-ctx.Done():
			return false
		case <-timer.C:
			return false
		}
	}
	return true
}

// shownFor gives the shown of lines written while data's request is processed.
func shownFor(data core.FlowData) func(text string) string {
	if data == nil {
		return nil
	}
	return func(text string) string { return core.ErrorLogText(text, data) }
}

// keptFor gives the shown of the lines about a fetch of address, which can be
// written at any time. The address is worked out now, and other texts by data as
// it is now.
func keptFor(data core.FlowData, address string) func(text string) string {
	if data == nil {
		return nil
	}
	logged := core.ErrorLogText(address, data)
	shown := errortext.Keeper(data)
	return func(text string) string {
		return shown(strings.ReplaceAll(text, address, logged))
	}
}

// fetch fetches the keys at rawURL for a member of type agentType, within
// the context's deadline. It never panics on what the response holds, and
// gives a failed entry for anything that goes wrong.
func (f *fetcher) fetch(ctx context.Context, rawURL, agentType string) *directoryEntry {
	if !isSafeURL(rawURL) {
		return f.notFetched(rawURL, errRefusedAddress.Error())
	}
	if agentType == AgentTypeCIMD {
		return f.fetchCardAndKeys(ctx, rawURL)
	}
	return f.fetchDirectory(ctx, rawURL, agentType, nil)
}

// readInline reads a directory the agent carried inline in a data: URI.
func (f *fetcher) readInline(value string, content []byte) *directoryEntry {
	d, ok := parseDirectoryText(string(content))
	if !ok {
		return f.notFetched(value, "the directory could not be read")
	}
	f.reportMilliseconds(value, d)
	return &directoryEntry{directory: d, fetchedAt: f.clock()}
}

// fetchCard fetches an agent card, or gives nil where it cannot be read. The
// error is why no fetch was tried, and nil where one was.
func (f *fetcher) fetchCard(ctx context.Context, cardURL string) (*agentCard, error) {
	response, err := f.send(ctx, cardURL, JSONMediaType)
	if notTried(err) {
		f.logCard(cardURL, "", err.Error())
		return nil, err
	}
	if err != nil {
		f.logCard(cardURL, AgentTypeCIMD, f.loggableError(err))
		return nil, nil
	}
	defer func() { response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		f.logCard(cardURL, AgentTypeCIMD, fmt.Sprintf("the response status was %d", response.StatusCode))
		return nil, nil
	}
	// The registry draft says a card is returned directly with a 200, so a
	// card reached through a redirect is not the card asked for.
	if wasRedirected(response, cardURL) {
		f.logCard(cardURL, AgentTypeCIMD, "the request was redirected")
		return nil, nil
	}
	body, failure := f.readBody(ctx, response, "the card was too long to read")
	if failure != "" {
		f.logCard(cardURL, AgentTypeCIMD, failure)
		return nil, nil
	}
	card, ok := parseCard(string(body), cardURL)
	if !ok {
		f.logCard(cardURL, AgentTypeCIMD, "the card could not be read")
		return nil, nil
	}
	return card, nil
}

// fetchRegistry fetches a registry of agent cards and gives the card
// addresses it lists that pass the address checks.
func (f *fetcher) fetchRegistry(ctx context.Context, registryURL string) []string {
	if !isSafeURL(registryURL) {
		f.logRegistry(registryURL, errRefusedAddress.Error())
		return nil
	}
	response, err := f.send(ctx, registryURL, RegistryMediaType)
	if err != nil {
		f.logRegistry(registryURL, f.loggableError(err))
		return nil
	}
	defer func() { response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		f.logRegistry(registryURL, fmt.Sprintf("the response status was %d", response.StatusCode))
		return nil
	}
	body, failure := f.readBody(ctx, response, "the registry was too long to read")
	if failure != "" {
		f.logRegistry(registryURL, failure)
		return nil
	}
	return parseRegistry(string(body))
}

func (f *fetcher) fetchCardAndKeys(ctx context.Context, cardURL string) *directoryEntry {
	card, err := f.fetchCard(ctx, cardURL)
	if err != nil {
		return f.notFetched(cardURL, err.Error())
	}
	if card == nil {
		return f.failed(cardURL, AgentTypeCIMD, "the agent card could not be read")
	}
	if card.jwks != nil {
		return &directoryEntry{directory: card.jwks, card: card, fetchedAt: f.clock()}
	}
	if card.jwksURI == "" {
		return f.failed(cardURL, AgentTypeCIMD, "the agent card names no keys")
	}
	// The card was fetched because of a header the sender wrote, so the
	// address it names is checked as the header's own is.
	if !isSafeURL(card.jwksURI) {
		return f.notFetched(cardURL, "the agent card names an address that may not be fetched")
	}
	return f.fetchDirectory(ctx, card.jwksURI, AgentTypeJWKSURI, card)
}

func (f *fetcher) fetchDirectory(ctx context.Context, rawURL, agentType string, card *agentCard) *directoryEntry {
	response, err := f.send(ctx, rawURL, DirectoryMediaType)
	if notTried(err) {
		return f.notFetched(rawURL, err.Error())
	}
	if err != nil {
		return f.failed(rawURL, agentType, f.loggable(err.Error()))
	}
	defer func() { response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return f.failed(rawURL, agentType, fmt.Sprintf("the response status was %d", response.StatusCode))
	}
	// The well known path is what ties a key set to a domain, so a response
	// from anywhere else is not the document asked for.
	if wasRedirected(response, rawURL) {
		return f.failed(rawURL, agentType, "the request was redirected")
	}
	mediaType, hasType := mediaTypeOf(response)
	if !acceptableMediaType(mediaType, hasType, agentType) {
		shown := mediaType
		if !hasType {
			shown = "absent"
		}
		return f.failed(rawURL, agentType, fmt.Sprintf("the media type was '%s'", f.loggable(shown)))
	}
	body, failure := f.readBody(ctx, response, "the document was too long to read")
	if failure != "" {
		return f.failed(rawURL, agentType, failure)
	}
	d, ok := parseDirectoryText(string(body))
	if !ok {
		return f.failed(rawURL, agentType, "the directory could not be read")
	}
	f.reportMilliseconds(rawURL, d)
	if reason := verifyResponseSignature(rawURL, response, body, d); reason != "" {
		return f.failed(rawURL, agentType, reason)
	}
	return &directoryEntry{directory: d, card: card, fetchedAt: f.clock(),
		maxAge: maxAgeOf(response)}
}

// errTimedOut is the error of a fetch whose time ran out before it started.
var errTimedOut = errors.New("the fetch timed out")

// errClosed is the error of a fetch that the Element was closed before.
var errClosed = errors.New("the element was closed")

// notTried reports whether the error of send means that nothing was sent,
// because the Element refuses the address, no time was left, or the Element was
// closed.
func notTried(err error) bool {
	return errors.Is(err, errRefusedAddress) || errors.Is(err, errTimedOut) || errors.Is(err, errClosed)
}

func (f *fetcher) send(ctx context.Context, rawURL, accept string) (*http.Response, error) {
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil, errClosed
	}
	if ctx.Err() != nil {
		return nil, errTimedOut
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", accept)
	request.Header.Set("User-Agent", f.userAgent)
	response, err := within(ctx, f.running, func() (*http.Response, error) {
		return f.client.Do(request)
	}, func(late *http.Response) {
		if late != nil && late.Body != nil {
			late.Body.Close()
		}
	})
	if errors.Is(err, errRefusedAddress) {
		return nil, errRefusedAddress
	}
	// The client's error starts with the whole address, which each line
	// about a failed fetch already gives, so only what follows is kept.
	var failure *url.Error
	if errors.As(err, &failure) {
		err = failure.Err
	}
	return response, err
}

// within runs call, which is work of an HTTP client that the caller may have
// supplied, on a goroutine of its own and gives what it returns. A panic in it
// is given as an error, so it fails that request and no other. Where ctx ends
// first it gives the error of ctx at once, so a client that does not stop at
// the time limit cannot hold up the fetch or the line that logs it. What call
// returns after that goes to late, and until then the call counts as running.
func within[T any](ctx context.Context, running *runningCount, call func() (T, error), late func(T)) (T, error) {
	type outcome struct {
		value    T
		err      error
		panicked any
	}
	// taken is set by whichever comes first, the outcome or the end of ctx.
	var taken atomic.Bool
	outcomes := make(chan outcome, 1)
	go func() {
		var o outcome
		func() {
			defer func() { o.panicked = recover() }()
			o.value, o.err = call()
		}()
		if !taken.Swap(true) {
			outcomes <- o
			return
		}
		defer running.clientReturned()
		withoutPanic(func() { late(o.value) })
	}()
	var o outcome
	select {
	case o = <-outcomes:
	case <-ctx.Done():
		running.Add(1)
		if !taken.Swap(true) {
			return o.value, ctx.Err()
		}
		running.Add(-1)
		o = <-outcomes
	}
	if o.panicked != nil {
		return o.value, clientPanic{o.panicked}
	}
	return o.value, o.err
}

// clientPanic is the error of a request whose HTTP client panicked.
type clientPanic struct{ value any }

func (p clientPanic) Error() string {
	return fmt.Sprintf("the HTTP client panicked with %v", p.value)
}

// readBody gives the body, or why it could not be read, which is tooLong where
// it is longer than the limit, whether the response declared the length or not.
// No more than one byte beyond the limit is read, because the address is chosen
// by whoever sent the request being checked.
func (f *fetcher) readBody(ctx context.Context, response *http.Response, tooLong string) ([]byte, string) {
	if response.ContentLength > int64(f.maxResponseBytes) {
		return nil, tooLong
	}
	// The goroutine that reads the body closes it, as closing one that is
	// still being read can wait for the read.
	stream := response.Body
	response.Body = http.NoBody
	body, err := within(ctx, f.running, func() ([]byte, error) {
		defer stream.Close()
		return io.ReadAll(io.LimitReader(stream, int64(f.maxResponseBytes)+1))
	}, func([]byte) {})
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err().Error()
	}
	if err != nil {
		return nil, f.loggableError(err)
	}
	if len(body) > f.maxResponseBytes {
		return nil, tooLong
	}
	return body, ""
}

// failed gives the failed entry of an address fetched as agentType.
func (f *fetcher) failed(rawURL, agentType, reason string) *directoryEntry {
	f.logFailure(logDirectoryFetchFailed, rawURL, agentType, reason)
	return &directoryEntry{fetchedAt: f.clock(), failure: reason}
}

// notFetched gives the failed entry of an address no fetch was tried for,
// because the Element refuses it, the keys came in the header itself, no time
// was left, or the Element was closed, or of an agent card whose keys are at an
// address the Element refuses.
func (f *fetcher) notFetched(rawURL, reason string) *directoryEntry {
	f.logFailure(logDirectoryFetchFailed, rawURL, "", reason)
	return &directoryEntry{fetchedAt: f.clock(), failure: reason}
}

// logCard logs a card that could not be read, with its address as
// loggableAddress gives it.
func (f *fetcher) logCard(rawURL, agentType, reason string) {
	f.logFailureAs(logCardFetchFailed, f.loggableAddress, rawURL, agentType, reason)
}

// logFailure logs the first failure of each address and what it was fetched as
// at warning level, for as many of them as may be remembered, and every other
// one at debug level. Where no fetch was tried agentType is empty, and it logs
// at debug level and remembers nothing, as it does once the Element is closed.
// The address can come from a request or a response, so it is written by
// loggable, as each caller writes such text in the reason.
func (f *fetcher) logFailure(format, rawURL, agentType, reason string) {
	f.logFailureAs(format, f.loggable, rawURL, agentType, reason)
}

// logFailureAs is logFailure where written gives the address as the line has
// it. The whole address is what is remembered.
func (f *fetcher) logFailureAs(format string, written func(string) string, rawURL, agentType, reason string) {
	ctx := context.Background()
	if f.placeTaken != nil && f.placeTaken() {
		agentType, reason = "", errPlaceTaken.Error()
	}
	warn := agentType != "" && !f.isClosed() && f.logger.Enabled(ctx, slog.LevelWarn)
	debug := f.logger.Enabled(ctx, slog.LevelDebug)
	if !warn && !debug {
		return
	}
	address := written(rawURL)
	if warn && f.firstFailure(documentKey(agentType, rawURL)) {
		f.logger.Warn(fmt.Sprintf(format, address, reason))
	} else if debug {
		f.logger.Debug(fmt.Sprintf(format, address, reason))
	}
}

// loggable gives text as a log line holds it, with each value to hide left out
// before it is cut.
func (f *fetcher) loggable(text string) string {
	if f.shown != nil {
		text = f.shown(text)
	}
	return loggable(text)
}

// loggableAddress gives the address of a registry, or of an agent card, as a
// log line holds it, which is without its query and fragment where the fetcher
// reads the registries.
func (f *fetcher) loggableAddress(rawURL string) string {
	if !f.readsRegistries {
		return f.loggable(rawURL)
	}
	return f.loggable(shownAddress(rawURL))
}

// loggableError gives the error of a fetch as a log line holds it. For a
// registry and the cards it lists that is a text that never has an address,
// which is one of the Element's own or of the operating system, or the type of
// the error, because the client can write the address in its error in any form.
func (f *fetcher) loggableError(err error) string {
	if !f.readsRegistries {
		return f.loggable(err.Error())
	}
	for _, fixed := range []error{errRefusedAddress, errTimedOut, errClosed,
		context.DeadlineExceeded, context.Canceled} {
		if errors.Is(err, fixed) {
			return fixed.Error()
		}
	}
	if text := systemErrorText(err); text != "" {
		return text
	}
	var lookup *net.DNSError
	if errors.As(err, &lookup) {
		if lookup.IsNotFound {
			return "the host name was not found"
		}
		return "the host name could not be looked up"
	}
	var panicked clientPanic
	if errors.As(err, &panicked) {
		return "the HTTP client panicked"
	}
	return fmt.Sprintf("the HTTP client gave an error of type %T", err)
}

// loggable gives text as a log line holds it. A character that does not
// print is written as an escape, and so is the quote mark the line puts around
// the text. A backslash is written as two, so an escape and the same
// characters sent as text read apart. The text is written one character at a
// time, and ends with "..." before the first one that would pass
// maximumLoggedCharacters, so an escape is never cut.
func loggable(text string) string {
	var b strings.Builder
	length := 0
	for _, r := range text {
		written := string(r)
		switch {
		case r == '\\':
			written = `\\`
		case r != '\'' && unicode.IsPrint(r):
		case r < 0x100:
			written = fmt.Sprintf(`\x%02x`, r)
		case r < 0x10000:
			written = fmt.Sprintf(`\u%04x`, r)
		default:
			written = fmt.Sprintf(`\U%08x`, r)
		}
		length += utf8.RuneCountInString(written)
		if length > maximumLoggedCharacters {
			return b.String() + "..."
		}
		b.WriteString(written)
	}
	return b.String()
}

// isClosed reports whether the Element has been closed.
func (f *fetcher) isClosed() bool {
	select {
	case <-f.closed:
		return true
	default:
		return false
	}
}

// registryLevel is the level of a line about a registry. The operator
// configured it, so it is a warning every time until the Element is closed.
func (f *fetcher) registryLevel() slog.Level {
	if f.isClosed() {
		return slog.LevelDebug
	}
	return slog.LevelWarn
}

func (f *fetcher) logRegistry(rawURL, reason string) {
	f.logger.Log(context.Background(), f.registryLevel(), fmt.Sprintf(logRegistryFetchFailed, f.loggableAddress(rawURL), reason))
}

// logCardIgnored logs a card whose keys a card read before it names.
func (f *fetcher) logCardIgnored(card, first *agentCard) {
	if f.logger.Enabled(context.Background(), slog.LevelDebug) {
		f.logger.Debug(fmt.Sprintf(logCardIgnored, f.loggableAddress(card.clientID), f.loggableAddress(first.clientID)))
	}
}

// logReadEnded logs why the read of a registry ended before every card it lists
// was fetched.
func (f *fetcher) logReadEnded(rawURL, reason string) {
	f.logger.Log(context.Background(), f.registryLevel(), fmt.Sprintf(logRegistryReadEnded, f.loggableAddress(rawURL), reason))
}

// logCardsNotRead logs how many of the cards a registry lists could not be
// read, once its read has ended.
func (f *fetcher) logCardsNotRead(rawURL string, notRead, listed int) {
	f.logger.Log(context.Background(), f.registryLevel(), fmt.Sprintf(logRegistryCardsNotRead, notRead, listed, f.loggableAddress(rawURL)))
}

func (f *fetcher) reportMilliseconds(rawURL string, d *keyDirectory) {
	if d.inMilliseconds && f.logger.Enabled(context.Background(), slog.LevelDebug) {
		f.logger.Debug(fmt.Sprintf(logMillisecondKeyTimes, f.loggable(rawURL)))
	}
}

// parseRegistry gives the card addresses a registry lists, one to a line,
// where a '#' starts a comment and blank lines are skipped. A line that fails
// the address checks is dropped, because the lines are whatever the registry
// served.
func parseRegistry(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line != "" && isSafeURL(line) {
			out = append(out, line)
		}
	}
	return out
}

// isSafeURL reports whether an address may be fetched. It must be HTTPS with
// no user information, and a host written as an IP address must be one
// refusedAddress allows. A host name is checked when the connection is made.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L616-L647
func isSafeURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	// Anything before an '@' in the authority names a user rather than a
	// host, and is a well worn way of writing an address that reads as one
	// host and connects to another.
	if err != nil || u.Scheme != "https" || u.User != nil || u.Host == "" ||
		strings.Contains(u.Host, "@") {
		return false
	}
	host := u.Hostname()
	if host == "" {
		return false
	}
	if strings.HasPrefix(u.Host, "[") {
		ip, err := netip.ParseAddr(host)
		return err == nil && !refusedAddress(ip)
	}
	if ip, numeric, ok := parseIPv4Host(host); numeric {
		return ok && !refusedAddress(ip)
	}
	return true
}

// parseIPv4Host reads a host the way a URL parser does when its last label
// is a number, so that 127.1, 2130706433 and 0x7f.0.0.1 are all read as the
// loopback address they connect to. numeric is false for a host name, and ok
// is false for a numeric host that is no IPv4 address, which is not fetched.
func parseIPv4Host(host string) (ip netip.Addr, numeric, ok bool) {
	labels := strings.Split(strings.TrimSuffix(host, "."), ".")
	if !isNumber(labels[len(labels)-1]) {
		return netip.Addr{}, false, false
	}
	if len(labels) > 4 {
		return netip.Addr{}, true, false
	}
	parts := make([]uint64, len(labels))
	for i, label := range labels {
		n, ok := parseIPv4Number(label)
		if !ok {
			return netip.Addr{}, true, false
		}
		parts[i] = n
	}
	for _, n := range parts[:len(parts)-1] {
		if n > 255 {
			return netip.Addr{}, true, false
		}
	}
	last := parts[len(parts)-1]
	if last >= 1<<(8*(5-len(parts))) {
		return netip.Addr{}, true, false
	}
	value := last
	for i, n := range parts[:len(parts)-1] {
		value |= n << (8 * (3 - i))
	}
	return netip.AddrFrom4([4]byte{byte(value >> 24), byte(value >> 16), byte(value >> 8), byte(value)}), true, true
}

// isNumber reports whether a label is written as a number, in decimal, in
// octal with a leading 0, or in hexadecimal with a leading 0x.
func isNumber(label string) bool {
	_, ok := parseIPv4Number(label)
	return ok
}

func parseIPv4Number(label string) (uint64, bool) {
	if label == "" {
		return 0, false
	}
	base := 10
	switch {
	case len(label) >= 2 && (label[:2] == "0x" || label[:2] == "0X"):
		label, base = label[2:], 16
		if label == "" {
			return 0, true
		}
	case len(label) >= 2 && label[0] == '0':
		label, base = label[1:], 8
	}
	n, err := strconv.ParseUint(label, base, 64)
	return n, err == nil
}

// wasRedirected reports whether the response came from an address other than
// the one asked for, ignoring a fragment. An address that cannot be read
// counts as another address.
func wasRedirected(response *http.Response, asked string) bool {
	if response.Request == nil || response.Request.URL == nil {
		return true
	}
	want, err := url.Parse(asked)
	if err != nil {
		return true
	}
	got := *response.Request.URL
	got.Fragment, got.RawFragment = "", ""
	want.Fragment, want.RawFragment = "", ""
	return got.String() != want.String()
}

// mediaTypeOf gives the media type of the response without its parameters,
// and whether the response named one.
func mediaTypeOf(response *http.Response) (string, bool) {
	value, ok := response.Header["Content-Type"]
	if !ok || len(value) == 0 {
		return "", false
	}
	mediaType, _, _ := strings.Cut(value[0], ";")
	return strings.TrimSpace(mediaType), true
}

// acceptableMediaType reports whether a directory carries the directory media
// type. A set of keys named directly is an ordinary JSON document, so plain
// JSON is accepted for it.
func acceptableMediaType(mediaType string, has bool, agentType string) bool {
	if !has {
		return false
	}
	return strings.EqualFold(mediaType, DirectoryMediaType) ||
		(agentType == AgentTypeJWKSURI && strings.EqualFold(mediaType, JSONMediaType))
}

// maxAgeOf gives the max-age of the Cache-Control header.
func maxAgeOf(response *http.Response) *time.Duration {
	for _, directive := range strings.Split(headerOf(response, "Cache-Control"), ",") {
		name, value, ok := strings.Cut(strings.TrimSpace(directive), "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(name), "max-age") {
			continue
		}
		seconds, err := strconv.ParseUint(strings.Trim(strings.TrimSpace(value), `"`), 10, 32)
		if err != nil {
			continue
		}
		age := time.Duration(seconds) * time.Second
		return &age
	}
	return nil
}

// headerOf gives the values of a response header joined with ", ", or the
// empty string where the response does not carry it.
func headerOf(response *http.Response, name string) string {
	return strings.Join(response.Header.Values(name), ", ")
}

// verifyResponseSignature checks a key directory response's Content-Digest
// and the signature it carries under the directory tag, and gives the reason
// it fails, or the empty string. A readable sha-256 digest is checked
// whenever the header is there. A signature is checked where a
// Signature-Input member that can be read is an inner list under the
// directory tag, so a response with no Signature-Input, one that can't be
// read, or one signed only under another tag is accepted, as the directory
// draft only recommends the signature. Under the directory tag, a Signature
// header or member that can't be read is a signature that can't be checked,
// so the response fails. The directory tag is a String, so a tag written as
// a Token is another tag.
func verifyResponseSignature(rawURL string, response *http.Response, body []byte, d *keyDirectory) string {
	if _, ok := response.Header[http.CanonicalHeaderKey("content-digest")]; ok &&
		digestDiffers(headerOf(response, "content-digest"), body) {
		return "the content digest did not match the body"
	}
	input, ok := parseDictionary(headerOf(response, "signature-input"))
	if !ok {
		return ""
	}
	label := ""
	for _, l := range input.keys {
		member := input.get(l)
		if tag, _ := parameter(member.parameters, "tag"); member.isList && tag == TagDirectory {
			label = l
			break
		}
	}
	if label == "" {
		return ""
	}
	signature, ok := parseDictionary(headerOf(response, "signature"))
	if !ok {
		return "the response signature could not be read"
	}
	candidate, ok := candidateOf(input.get(label), signature.get(label))
	if !ok {
		return "the response signature could not be read"
	}
	base, built := buildSignatureBase(candidate.covered, candidate.params,
		responseResolver{authority: requestAuthority(rawURL), response: response})
	if built != baseBuilt {
		return "a covered component of the response signature could not be rebuilt, or its signature base is too long"
	}
	key := d.findKey(candidate.keyID)
	if key == nil {
		return "the response signature named a key the directory does not hold"
	}
	algorithm := resolveAlgorithm(key, candidate.algorithm)
	if !algorithm.supported || !verify(algorithm.name, key, []byte(base), candidate.signature) {
		return "the response signature did not check out"
	}
	return ""
}

// digestDiffers reports whether a Content-Digest header's sha-256 member
// differs from the digest of the body. Only SHA-256 is checked, because that
// is what the directory draft uses. A header or a sha-256 member that can't
// be read, or a digest of any other kind, is not evidence against the
// response.
func digestDiffers(header string, body []byte) bool {
	d, ok := parseDictionary(header)
	if !ok {
		return false
	}
	m := d.get(digestSHA256)
	if m == nil || m.isList {
		return false
	}
	expected, ok := m.item.value.([]byte)
	if !ok {
		return false
	}
	actual := sha256.Sum256(body)
	return subtle.ConstantTimeCompare(actual[:], expected) != 1
}

// requestAuthority gives the @authority of the request that fetched the
// directory.
func requestAuthority(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	authority, _ := buildAuthority(u.Host, u.Scheme)
	return authority
}

// responseResolver finds the components of a key directory response
// signature.
type responseResolver struct {
	authority string
	response  *http.Response
}

func (r responseResolver) resolve(name string, component sfItem) (string, bool) {
	// The strict, byte sequence and trailer forms, and a named member of a
	// dictionary header, need the value written again, which the Element
	// does not do, for a header or for the authority.
	for _, flag := range []string{"sf", "bs", "tr", "key"} {
		if _, ok := parameter(component.parameters, flag); ok {
			return "", false
		}
	}
	_, req := parameter(component.parameters, "req")
	if name == "@authority" {
		// The directory draft has the response signature cover the
		// authority of the request, written with ';req'.
		return r.authority, req && r.authority != ""
	}
	// A request header or any other derived component, which the Element
	// does not carry back from the request it sent.
	if strings.HasPrefix(name, "@") || req {
		return "", false
	}
	if _, ok := r.response.Header[http.CanonicalHeaderKey(name)]; !ok {
		return "", false
	}
	return trimFieldSpace(headerOf(r.response, name)), true
}
