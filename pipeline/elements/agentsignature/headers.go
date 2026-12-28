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
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// signatureCandidate is one signature from a request, with the parameters it
// was made with.
type signatureCandidate struct {
	// covered are the components the signature covers, in the order the
	// signer listed them.
	covered []sfItem
	// params is the strict serialization of the Signature-Input member,
	// which is the last line of the signature base.
	params    string
	signature []byte
	created   *int64
	expires   *int64
	keyID     string
	// tag is the tag parameter where it is a String, which RFC 9421
	// section 2.3 makes it, and empty otherwise.
	tag       string
	nonce     string
	algorithm string
}

// buildCandidates pairs the two headers. Every Signature-Input member must be
// an inner list with a byte sequence under the same label in Signature, and
// the two must hold the same number of members, or neither can be read.
func buildCandidates(input, signature *sfDictionary) ([]signatureCandidate, bool) {
	if len(input.keys) == 0 || len(input.keys) != len(signature.keys) {
		return nil, false
	}
	out := make([]signatureCandidate, 0, len(input.keys))
	for _, label := range input.keys {
		c, ok := candidateOf(input.get(label), signature.get(label))
		if !ok {
			return nil, false
		}
		out = append(out, c)
	}
	return out, true
}

// candidateOf pairs a Signature-Input member with the Signature member of the
// same label. The input must be an inner list and the signature a byte
// sequence, or the pair can't be read.
func candidateOf(member, sig *sfMember) (signatureCandidate, bool) {
	if member == nil || !member.isList || sig == nil || sig.isList {
		return signatureCandidate{}, false
	}
	bytes, ok := sig.item.value.([]byte)
	if !ok {
		return signatureCandidate{}, false
	}
	c := signatureCandidate{
		covered:   member.items,
		params:    serializeMember(member),
		signature: bytes,
	}
	if v, ok := integerParameter(member.parameters, "created"); ok {
		c.created = &v
	}
	if v, ok := integerParameter(member.parameters, "expires"); ok {
		c.expires = &v
	}
	c.keyID, _ = stringParameter(member.parameters, "keyid")
	c.tag, _ = stringParameter(member.parameters, "tag")
	c.nonce, _ = stringParameter(member.parameters, "nonce")
	c.algorithm, _ = stringParameter(member.parameters, "alg")
	return c, true
}

// carriesWebBotAuth reports whether the two headers carry a Web Bot Auth
// signature, as section 5.2 of draft-ietf-webbotauth-httpsig-protocol-01
// has it, whether or not the signature can be checked or checks out. That is
// a Signature-Input member whose value is an Inner List tagged web-bot-auth,
// with a Signature member of the same label whose value is a Byte Sequence.
// RFC 9421 section 4.1 puts the tag, as a signature parameter, on the Inner
// List of covered components, and section 4.2 makes the signature value a
// Byte Sequence, so a member of any other form in either header is no
// signature for its label. Section 2.3 makes the tag a String, so a tag
// written as a Token is not web-bot-auth. One such pair counts whatever other
// members the two headers hold.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L229-L286
// and https://www.rfc-editor.org/rfc/rfc9421#section-2.3
// and https://www.rfc-editor.org/rfc/rfc9421#section-4.1
// and https://www.rfc-editor.org/rfc/rfc9421#section-4.2
func carriesWebBotAuth(input, signature *sfDictionary) bool {
	for _, label := range input.keys {
		m := input.get(label)
		if !m.isList {
			continue
		}
		if tag, _ := parameter(m.parameters, "tag"); tag != TagWebBotAuth {
			continue
		}
		if s := signature.get(label); s != nil && !s.isList {
			if _, ok := s.item.value.([]byte); ok {
				return true
			}
		}
	}
	return false
}

// signatureAgent is one Signature-Agent member.
type signatureAgent struct {
	// label is the dictionary key, empty for the older bare string form.
	label string
	// value is the member value exactly as the agent sent it.
	value string
	// agentType is one of directory, jwks_uri and cimd.
	agentType string
	// keyURL is the address the keys are fetched from, empty for a key set
	// carried inline.
	keyURL string
	// inline is a key set carried in a data: URI.
	inline []byte
	// data is the Flow Data of the request that names the agent, whose Flow
	// Elements give the text of a log line. It is nil where there is none.
	data core.FlowData
}

// parseSignatureAgents reads the Signature-Agent header. It gives false
// where the header, or any member of it, cannot be read, which reports
// Malformed. A dictionary is read with parse.
func parseSignatureAgents(header string, allowLegacy bool, parse dictionaryParser) ([]signatureAgent, bool) {
	trimmed := strings.TrimSpace(header)
	if strings.HasPrefix(trimmed, `"`) {
		// The bare quoted string form the earlier drafts used.
		if !allowLegacy {
			return nil, false
		}
		item, ok := parseItem(trimmed)
		if !ok {
			return nil, false
		}
		agent, ok := newSignatureAgent("", item)
		if !ok {
			return nil, false
		}
		return []signatureAgent{agent}, true
	}
	d, ok := parse(header)
	if !ok {
		return nil, false
	}
	agents := make([]signatureAgent, 0, len(d.keys))
	for _, label := range d.keys {
		m := d.get(label)
		if m.isList {
			return nil, false
		}
		agent, ok := newSignatureAgent(label, m.item)
		if !ok {
			return nil, false
		}
		agents = append(agents, agent)
	}
	return agents, true
}

// The parts of a data: URI.
const (
	dataSchemePrefix = "data:"
	base64Marker     = ";base64"
)

// defaultHTTPSPort is the port an https address names when it names none.
const defaultHTTPSPort = 443

func newSignatureAgent(label string, item sfItem) (signatureAgent, bool) {
	value, ok := item.asString()
	if !ok {
		return signatureAgent{}, false
	}
	agentType := AgentTypeDirectory
	if _, typed := parameter(item.parameters, "type"); typed {
		// A type that is not a String or a Token names none of the types.
		if agentType, ok = stringOrTokenParameter(item.parameters, "type"); !ok {
			return signatureAgent{}, false
		}
	}
	if agentType != AgentTypeDirectory && agentType != AgentTypeJWKSURI &&
		agentType != AgentTypeCIMD {
		return signatureAgent{}, false
	}
	u, err := url.Parse(value)
	if err != nil || !u.IsAbs() {
		return signatureAgent{}, false
	}
	agent := signatureAgent{label: label, value: value, agentType: agentType}
	// A directory may be carried inline in a data: URI, which needs no
	// fetch at all.
	if u.Scheme == "data" {
		if agentType != AgentTypeDirectory {
			return signatureAgent{}, false
		}
		inline, ok := decodeDataURI(value)
		if !ok {
			return signatureAgent{}, false
		}
		agent.inline = inline
		return agent, true
	}
	// A key fetched over plain HTTP proves nothing about the agent, so HTTPS
	// is required even though the protocol draft allows HTTP.
	if u.Scheme != "https" || !isURIText(value) || !isAgentHost(u) {
		return signatureAgent{}, false
	}
	port, ok := portOf(u)
	if !ok {
		return signatureAgent{}, false
	}
	if agentType != AgentTypeDirectory {
		agent.keyURL = value
		return agent, true
	}
	// The member carries an origin and nothing else. The well known path is
	// joined on as text, so a member ending in '?' or '#' would otherwise
	// turn it into a query or a fragment and let the sender choose the whole
	// address fetched.
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery ||
		strings.Contains(value, "#") || u.User != nil {
		return signatureAgent{}, false
	}
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != defaultHTTPSPort {
		host += ":" + strconv.FormatUint(port, 10)
	}
	agent.keyURL = "https://" + host + DirectoryPath
	return agent, true
}

// isURIText reports whether an https address holds only the characters
// RFC 3986 allows in a URI. A '%' must start two hexadecimal digits, a '#'
// may appear once, and square brackets belong to the host alone.
// See https://www.rfc-editor.org/rfc/rfc3986.html#appendix-A
func isURIText(value string) bool {
	_, afterScheme, _ := strings.Cut(value, "//")
	if i := strings.IndexAny(afterScheme, "/?#"); i >= 0 &&
		strings.ContainsAny(afterScheme[i:], "[]") {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] == '%' && (i+2 >= len(value) || !isHex(value[i+1]) || !isHex(value[i+2])) {
			return false
		}
	}
	return !strings.ContainsAny(value, " \"<>\\^`{|}") && strings.Count(value, "#") <= 1
}

// maximumLabelLength is the longest label of a host name, in characters.
const maximumLabelLength = 63

// isAgentHost reports whether the address names a host as every 51Degrees
// package reads one. That is an IPv6 address in square brackets with no zone
// id, or one or more labels of ASCII letters, digits, '-' and '_' separated by
// single dots, with or without a dot after the last. Each label starts with a
// letter or a digit and is no longer than maximumLabelLength. An IPv4 address
// is labels of digits.
func isAgentHost(u *url.URL) bool {
	host := u.Hostname()
	if strings.HasPrefix(u.Host, "[") {
		a, err := netip.ParseAddr(host)
		return err == nil && a.Is6() && a.Zone() == ""
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if label == "" || len(label) > maximumLabelLength ||
			(!isAlpha(label[0]) && !isDigit(label[0])) {
			return false
		}
		for i := 0; i < len(label); i++ {
			if c := label[i]; !isAlpha(c) && !isDigit(c) && c != '-' && c != '_' {
				return false
			}
		}
	}
	return true
}

// portOf gives the port of an https address as a number, however many zeros
// it is written with, or the default one where the address names none. It
// gives false for a port above 65535.
func portOf(u *url.URL) (uint64, bool) {
	port := u.Port()
	if port == "" {
		return defaultHTTPSPort, true
	}
	number, err := strconv.ParseUint(port, 10, 16)
	return number, err == nil
}

// decodeDataURI gives the content of a data: URI, which must state the key
// directory media type, because an empty one means text/plain.
func decodeDataURI(value string) ([]byte, bool) {
	comma := strings.IndexByte(value, ',')
	if comma < len(dataSchemePrefix) {
		return nil, false
	}
	metadata := value[len(dataSchemePrefix):comma]
	payload := value[comma+1:]
	isBase64 := len(metadata) >= len(base64Marker) &&
		strings.EqualFold(metadata[len(metadata)-len(base64Marker):], base64Marker)
	if isBase64 {
		metadata = metadata[:len(metadata)-len(base64Marker)]
	}
	if len(metadata) < len(DirectoryMediaType) ||
		!strings.EqualFold(metadata[:len(DirectoryMediaType)], DirectoryMediaType) {
		return nil, false
	}
	// RFC 2397 has the media type end at the comma, or at the ';' before a
	// parameter, so a longer type or a space after it is another type.
	// See https://www.rfc-editor.org/rfc/rfc2397.html#section-3
	if rest := metadata[len(DirectoryMediaType):]; rest != "" && rest[0] != ';' {
		return nil, false
	}
	if isBase64 {
		return decodeStandard(payload)
	}
	return []byte(unescapePercent(payload)), true
}

// unescapePercent decodes each %XX in text and leaves any other '%' as it
// is, as .NET's Uri.UnescapeDataString does.
func unescapePercent(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '%' && i+2 < len(text) && isHex(text[i+1]) && isHex(text[i+2]) {
			b.WriteByte(unhex(text[i+1])<<4 | unhex(text[i+2]))
			i += 2
			continue
		}
		b.WriteByte(text[i])
	}
	return b.String()
}

func isHex(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func unhex(c byte) byte {
	switch {
	case isDigit(c):
		return c - '0'
	case c >= 'a':
		return c - 'a' + 10
	}
	return c - 'A' + 10
}
