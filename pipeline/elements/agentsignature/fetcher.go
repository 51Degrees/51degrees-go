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
	"net/url"
	"strconv"
	"strings"
	"time"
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
}

// fetch fetches the keys at rawURL for a member of type agentType, within
// the context's deadline. It never panics on what the response holds, and
// gives a failed entry for anything that goes wrong.
func (f *fetcher) fetch(ctx context.Context, rawURL, agentType string) *directoryEntry {
	if !isSafeURL(rawURL) {
		return f.failed(rawURL, "the address may not be fetched")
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
		return f.failed(value, "the directory could not be read")
	}
	f.reportMilliseconds(value, d)
	return &directoryEntry{directory: d, fetchedAt: f.clock()}
}

// fetchCard fetches an agent card, or gives nil where it cannot be read.
func (f *fetcher) fetchCard(ctx context.Context, cardURL string) *agentCard {
	response, err := f.send(ctx, cardURL, JSONMediaType)
	if err != nil {
		f.logCard(cardURL, err.Error())
		return nil
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		f.logCard(cardURL, fmt.Sprintf("the response status was %d", response.StatusCode))
		return nil
	}
	// The registry draft says a card is returned directly with a 200, so a
	// card reached through a redirect is not the card asked for.
	if wasRedirected(response, cardURL) {
		f.logCard(cardURL, "the request was redirected")
		return nil
	}
	body, ok := f.readBody(response)
	if !ok {
		f.logCard(cardURL, "the card was too long to read")
		return nil
	}
	card, ok := parseCard(string(body), cardURL)
	if !ok {
		f.logCard(cardURL, "the card could not be read")
		return nil
	}
	return card
}

// fetchRegistry fetches a registry of agent cards and gives the card
// addresses it lists that pass the address checks.
func (f *fetcher) fetchRegistry(ctx context.Context, registryURL string) []string {
	if !isSafeURL(registryURL) {
		f.logRegistry(registryURL, "the address may not be fetched")
		return nil
	}
	response, err := f.send(ctx, registryURL, RegistryMediaType)
	if err != nil {
		f.logRegistry(registryURL, err.Error())
		return nil
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		f.logRegistry(registryURL, fmt.Sprintf("the response status was %d", response.StatusCode))
		return nil
	}
	body, ok := f.readBody(response)
	if !ok {
		f.logRegistry(registryURL, "the registry was too long to read")
		return nil
	}
	return parseRegistry(string(body))
}

func (f *fetcher) fetchCardAndKeys(ctx context.Context, cardURL string) *directoryEntry {
	card := f.fetchCard(ctx, cardURL)
	if card == nil {
		return f.failed(cardURL, "the agent card could not be read")
	}
	if card.jwks != nil {
		return &directoryEntry{directory: card.jwks, card: card, fetchedAt: f.clock()}
	}
	if card.jwksURI == "" {
		return f.failed(cardURL, "the agent card names no keys")
	}
	// The card was fetched because of a header the sender wrote, so the
	// address it names is checked as the header's own is.
	if !isSafeURL(card.jwksURI) {
		return f.failed(cardURL, "the agent card names an address that may not be fetched")
	}
	return f.fetchDirectory(ctx, card.jwksURI, AgentTypeJWKSURI, card)
}

func (f *fetcher) fetchDirectory(ctx context.Context, rawURL, agentType string, card *agentCard) *directoryEntry {
	response, err := f.send(ctx, rawURL, DirectoryMediaType)
	if err != nil {
		return f.failed(rawURL, err.Error())
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return f.failed(rawURL, fmt.Sprintf("the response status was %d", response.StatusCode))
	}
	// The well known path is what ties a key set to a domain, so a response
	// from anywhere else is not the document asked for.
	if wasRedirected(response, rawURL) {
		return f.failed(rawURL, "the request was redirected")
	}
	mediaType, hasType := mediaTypeOf(response)
	if !acceptableMediaType(mediaType, hasType, agentType) {
		shown := mediaType
		if !hasType {
			shown = "absent"
		}
		return f.failed(rawURL, fmt.Sprintf("the media type was '%s'", shown))
	}
	body, ok := f.readBody(response)
	if !ok {
		return f.failed(rawURL, "the document was too long to read")
	}
	d, ok := parseDirectoryText(string(body))
	if !ok {
		return f.failed(rawURL, "the directory could not be read")
	}
	f.reportMilliseconds(rawURL, d)
	if reason := verifyResponseSignature(rawURL, response, body, d); reason != "" {
		return f.failed(rawURL, reason)
	}
	return &directoryEntry{directory: d, card: card, fetchedAt: f.clock(),
		maxAge: maxAgeOf(response)}
}

// errTimedOut is the error of a fetch whose time ran out before it started.
var errTimedOut = errors.New("the fetch timed out")

func (f *fetcher) send(ctx context.Context, rawURL, accept string) (*http.Response, error) {
	if ctx.Err() != nil {
		return nil, errTimedOut
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", accept)
	request.Header.Set("User-Agent", f.userAgent)
	return f.client.Do(request)
}

// readBody gives the body, or false where it is longer than the limit,
// whether the response declared the length or not. No more than one byte
// beyond the limit is read, because the address is chosen by whoever sent
// the request being checked.
func (f *fetcher) readBody(response *http.Response) ([]byte, bool) {
	if response.ContentLength > int64(f.maxResponseBytes) {
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, int64(f.maxResponseBytes)+1))
	if err != nil || len(body) > f.maxResponseBytes {
		return nil, false
	}
	return body, true
}

func (f *fetcher) failed(rawURL, reason string) *directoryEntry {
	f.logger.Warn(fmt.Sprintf(logDirectoryFetchFailed, rawURL, reason))
	return &directoryEntry{fetchedAt: f.clock(), failure: reason}
}

func (f *fetcher) logCard(rawURL, reason string) {
	f.logger.Warn(fmt.Sprintf(logCardFetchFailed, rawURL, reason))
}

func (f *fetcher) logRegistry(rawURL, reason string) {
	f.logger.Warn(fmt.Sprintf(logRegistryFetchFailed, rawURL, reason))
}

func (f *fetcher) reportMilliseconds(rawURL string, d *keyDirectory) {
	if d.inMilliseconds {
		f.logger.Debug(fmt.Sprintf(logMillisecondKeyTimes, rawURL))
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
// no user information, and a host written as an IP address must not be in a
// range that only appears inside a network, because a sender-chosen address
// in one is how a server is made to fetch its own internal services.
// See https://github.com/51Degrees/specifications/blob/b44a483/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L612-L636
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
		ip := net.ParseIP(host)
		return ip != nil && !isPrivate(ip)
	}
	if ip, numeric, ok := parseIPv4Host(host); numeric {
		return ok && !isPrivate(ip)
	}
	return true
}

// parseIPv4Host reads a host the way a URL parser does when its last label
// is a number, so that 127.1, 2130706433 and 0x7f.0.0.1 are all read as the
// loopback address they connect to. numeric is false for a host name, and ok
// is false for a numeric host that is no IPv4 address, which is not fetched.
func parseIPv4Host(host string) (ip net.IP, numeric, ok bool) {
	labels := strings.Split(strings.TrimSuffix(host, "."), ".")
	if !isNumber(labels[len(labels)-1]) {
		return nil, false, false
	}
	if len(labels) > 4 {
		return nil, true, false
	}
	parts := make([]uint64, len(labels))
	for i, label := range labels {
		n, ok := parseIPv4Number(label)
		if !ok {
			return nil, true, false
		}
		parts[i] = n
	}
	for _, n := range parts[:len(parts)-1] {
		if n > 255 {
			return nil, true, false
		}
	}
	last := parts[len(parts)-1]
	if last >= 1<<(8*(5-len(parts))) {
		return nil, true, false
	}
	value := last
	for i, n := range parts[:len(parts)-1] {
		value |= n << (8 * (3 - i))
	}
	return net.IPv4(byte(value>>24), byte(value>>16), byte(value>>8), byte(value)), true, true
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

// isPrivate reports loopback, private, link local, site local, carrier
// grade, unique local and the unspecified address, and an IPv4 address
// mapped into IPv6, which is checked as the IPv4 address it carries.
func isPrivate(ip net.IP) bool {
	if v4 := ip.To4(); v4 != nil {
		return v4.IsUnspecified() || v4[0] == 10 || v4[0] == 127 ||
			(v4[0] == 172 && v4[1] >= 16 && v4[1] <= 31) ||
			(v4[0] == 192 && v4[1] == 168) ||
			(v4[0] == 169 && v4[1] == 254) ||
			(v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127)
	}
	return ip.IsLoopback() || ip.IsUnspecified() ||
		// fe80::/10 is link local, fec0::/10 is site local and fc00::/7 is
		// held back for use inside one network.
		(ip[0] == 0xfe && ip[1]&0xc0 == 0x80) ||
		(ip[0] == 0xfe && ip[1]&0xc0 == 0xc0) ||
		ip[0]&0xfe == 0xfc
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

// verifyResponseSignature checks the signature a key directory response
// carries under the directory tag, with the key in the body its keyid names,
// and gives the reason it fails, or the empty string. A response with no
// signature headers is accepted, because the directory draft only recommends
// them, and one signed under another tag says nothing about the directory.
func verifyResponseSignature(rawURL string, response *http.Response, body []byte, d *keyDirectory) string {
	_, hasSignature := response.Header[http.CanonicalHeaderKey("signature")]
	_, hasInput := response.Header[http.CanonicalHeaderKey("signature-input")]
	if !hasSignature && !hasInput {
		return ""
	}
	if !hasSignature || !hasInput {
		return "the response signature headers were incomplete"
	}
	input, okInput := parseDictionary(headerOf(response, "signature-input"))
	signature, okSignature := parseDictionary(headerOf(response, "signature"))
	var candidates []signatureCandidate
	ok := okInput && okSignature
	if ok {
		candidates, ok = buildCandidates(input, signature)
	}
	if !ok {
		return "the response signature headers could not be read"
	}
	var candidate *signatureCandidate
	for i := range candidates {
		if candidates[i].tag == TagDirectory {
			candidate = &candidates[i]
			break
		}
	}
	if candidate == nil {
		return ""
	}
	if _, ok := response.Header[http.CanonicalHeaderKey("content-digest")]; ok &&
		!digestMatches(headerOf(response, "content-digest"), body) {
		return "the content digest did not match the body"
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
	if !algorithm.supported || !verify(algorithm.name, key, asciiBytes(base), candidate.signature) {
		return "the response signature did not check out"
	}
	return ""
}

// digestMatches reports whether a Content-Digest header's sha-256 member
// matches the body. Only SHA-256 is checked, because that is what the
// directory draft uses, and a digest of any other kind is not evidence
// against the response.
func digestMatches(header string, body []byte) bool {
	d, ok := parseDictionary(header)
	if !ok {
		return false
	}
	m := d.get(digestSHA256)
	if m == nil || m.isList {
		return true
	}
	expected, ok := m.item.value.([]byte)
	if !ok {
		return true
	}
	actual := sha256.Sum256(body)
	return subtle.ConstantTimeCompare(actual[:], expected) == 1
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
	return strings.TrimSpace(headerOf(r.response, name)), true
}
