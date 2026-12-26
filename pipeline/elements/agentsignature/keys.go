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
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// millisecondThreshold is the nbf or exp above which a time is more than a
// thousand years away, so it is read as milliseconds. At least one published
// directory serves milliseconds.
const millisecondThreshold = 100_000_000_000

// millisecondsPerSecond converts the milliseconds a directory may serve.
const millisecondsPerSecond = 1000

// The earliest and latest times a signature or a key may name, in Unix
// seconds, being the start of the year 1 and the end of the year 9999. The
// .NET package holds no time outside them, so both refuse the same values.
const (
	earliestUnixSeconds = -62_135_596_800
	latestUnixSeconds   = 253_402_300_799
)

// jsonWebKey is one public key from a key directory.
type jsonWebKey struct {
	keyType   string
	keyID     string
	algorithm string
	curve     string
	// hasAlgorithm and hasCurve are true where alg and crv are strings,
	// empty or not, which decides the algorithm name reported.
	hasAlgorithm bool
	hasCurve     bool
	x            string
	y            string
	modulus      string
	exponent     string
	// notBefore and expires are Unix seconds, where the key gives them.
	notBefore *int64
	expires   *int64
	// inMilliseconds is true where nbf or exp was given in milliseconds.
	inMilliseconds bool
	// thumbprint is the RFC 7638 thumbprint, empty for a key type it is not
	// defined for.
	thumbprint string
}

// parseKey reads a key, or gives false where it has no kty.
func parseKey(source map[string]any) (*jsonWebKey, bool) {
	kty := jsonString(source, "kty")
	if kty == "" {
		return nil, false
	}
	k := &jsonWebKey{
		keyType:   kty,
		keyID:     jsonString(source, "kid"),
		algorithm: jsonString(source, "alg"),
		curve:     jsonString(source, "crv"),
		x:         jsonString(source, "x"),
		y:         jsonString(source, "y"),
		modulus:   jsonString(source, "n"),
		exponent:  jsonString(source, "e"),
	}
	_, k.hasAlgorithm = source["alg"].(string)
	_, k.hasCurve = source["crv"].(string)
	k.notBefore = k.readTime(source, "nbf")
	k.expires = k.readTime(source, "exp")
	if canonical, ok := canonicalJSON(k); ok {
		sum := sha256.Sum256([]byte(canonical))
		k.thumbprint = encodeURLSafe(sum[:])
	}
	return k, true
}

// readTime reads nbf or exp as Unix seconds, dividing a value given in
// milliseconds, and gives nil for a time outside the years 1 to 9999.
func (k *jsonWebKey) readTime(source map[string]any, name string) *int64 {
	seconds, ok := jsonLong(source, name)
	if !ok {
		return nil
	}
	if seconds > millisecondThreshold {
		seconds /= millisecondsPerSecond
		k.inMilliseconds = true
	}
	if seconds < earliestUnixSeconds || seconds > latestUnixSeconds {
		return nil
	}
	return &seconds
}

// validAt reports whether the key was valid at the time, in Unix seconds.
func (k *jsonWebKey) validAt(seconds int64) bool {
	if k.notBefore != nil && seconds < *k.notBefore {
		return false
	}
	return k.expires == nil || seconds <= *k.expires
}

// keyDirectory is a key directory, or the keys an agent card carries inline.
type keyDirectory struct {
	keys           []*jsonWebKey
	purpose        string
	inMilliseconds bool
}

// parseDirectoryText reads a directory from its JSON text.
func parseDirectoryText(text string) (*keyDirectory, bool) {
	root, ok := jsonObject(text)
	if !ok {
		return nil, false
	}
	return parseDirectory(root)
}

// parseDirectory reads a directory, which must hold at least one key with a
// kty.
func parseDirectory(root map[string]any) (*keyDirectory, bool) {
	items, ok := root["keys"].([]any)
	if !ok {
		return nil, false
	}
	d := &keyDirectory{purpose: jsonString(root, "purpose")}
	for _, item := range items {
		source, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if k, ok := parseKey(source); ok {
			d.keys = append(d.keys, k)
			d.inMilliseconds = d.inMilliseconds || k.inMilliseconds
		}
	}
	if len(d.keys) == 0 {
		return nil, false
	}
	return d, true
}

// findKey gives the key the keyid names, matched first against each key's
// thumbprint and then against each key's kid, because the protocol draft
// says keyid carries the thumbprint while some directories use the
// thumbprint as the kid as well.
func (d *keyDirectory) findKey(keyID string) *jsonWebKey {
	if keyID == "" {
		return nil
	}
	for _, k := range d.keys {
		if k.thumbprint == keyID {
			return k
		}
	}
	for _, k := range d.keys {
		if k.keyID == keyID {
			return k
		}
	}
	return nil
}

// agentCard is an agent card, which the registry draft calls a Signature
// Agent Card.
type agentCard struct {
	clientID     string
	clientName   string
	jwksURI      string
	jwks         *keyDirectory
	productToken string
	purpose      string
}

// parseCard reads a card fetched from cardURL. A card whose client_id is not
// that address, or that carries both jwks and jwks_uri, is refused.
func parseCard(text, cardURL string) (*agentCard, bool) {
	root, ok := jsonObject(text)
	if !ok {
		return nil, false
	}
	clientID := jsonString(root, "client_id")
	if clientID == "" || clientID != cardURL {
		return nil, false
	}
	c := &agentCard{
		clientID:   clientID,
		clientName: jsonString(root, "client_name"),
		jwksURI:    jsonString(root, "jwks_uri"),
	}
	jwks, hasJWKS := root["jwks"].(map[string]any)
	if c.jwksURI != "" && hasJWKS {
		return nil, false
	}
	if hasJWKS {
		if c.jwks, ok = parseDirectory(jwks); !ok {
			return nil, false
		}
	}
	if w, ok := root["web_bot_auth"].(map[string]any); ok {
		c.productToken = jsonString(w, "rfc9309-product-token")
		c.purpose = jsonString(w, "purpose")
	}
	return c, true
}

// canonicalJSON gives the members a thumbprint is worked out from, in the
// order and form RFC 7638 section 3 fixes. RFC 8037 Appendix A.3 names the
// members of an OKP key.
// See https://www.rfc-editor.org/rfc/rfc7638.html#section-3
func canonicalJSON(k *jsonWebKey) (string, bool) {
	var members [][2]string
	switch k.keyType {
	case "OKP":
		members = [][2]string{{"crv", k.curve}, {"kty", k.keyType}, {"x", k.x}}
	case "EC":
		members = [][2]string{{"crv", k.curve}, {"kty", k.keyType}, {"x", k.x}, {"y", k.y}}
	case "RSA":
		members = [][2]string{{"e", k.exponent}, {"kty", k.keyType}, {"n", k.modulus}}
	default:
		return "", false
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, m := range members {
		if m[1] == "" {
			return "", false
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`"` + m[0] + `":"`)
		for _, r := range m[1] {
			switch {
			case r == '"':
				b.WriteString(`\"`)
			case r == '\\':
				b.WriteString(`\\`)
			case r < 0x20:
				fmt.Fprintf(&b, `\u%04x`, r)
			default:
				b.WriteRune(r)
			}
		}
		b.WriteByte('"')
	}
	b.WriteByte('}')
	return b.String(), true
}

// maximumJSONDepth is the most levels a JSON document may nest, counting the
// outermost object or array as one. A document that nests further is not
// read.
const maximumJSONDepth = 64

// nestsTooDeep reports whether JSON text nests more than maximumJSONDepth
// levels. A bracket inside a string opens and closes nothing.
func nestsTooDeep(text string) bool {
	depth, quoted := 0, false
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case quoted && c == '\\':
			// The next character is escaped, so it does not end the string.
			i++
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '{' || c == '[':
			if depth++; depth > maximumJSONDepth {
				return true
			}
		case c == '}' || c == ']':
			depth--
		}
	}
	return false
}

// jsonObject reads JSON text whose top level is an object, with numbers
// kept as written so that whole numbers stay exact.
func jsonObject(text string) (map[string]any, bool) {
	if nestsTooDeep(text) {
		return nil, false
	}
	d := json.NewDecoder(strings.NewReader(text))
	d.UseNumber()
	var root map[string]any
	if err := d.Decode(&root); err != nil || root == nil {
		return nil, false
	}
	// Anything after the object but space makes the text unreadable.
	if d.More() {
		return nil, false
	}
	var rest bytes.Buffer
	if _, err := rest.ReadFrom(d.Buffered()); err == nil &&
		strings.TrimSpace(rest.String()) != "" {
		return nil, false
	}
	return root, true
}

// jsonString gives the named member where it is a string.
func jsonString(source map[string]any, name string) string {
	s, _ := source[name].(string)
	return s
}

// jsonLong gives the named member as a whole number, given as a JSON number,
// a fraction cut to its whole part, or text.
func jsonLong(source map[string]any, name string) (int64, bool) {
	switch v := source[name].(type) {
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return i, true
		}
		f, err := v.Float64()
		if err != nil || math.IsNaN(f) || f >= math.MaxInt64 || f <= math.MinInt64 {
			return 0, false
		}
		return int64(f), true
	case string:
		i, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return i, err == nil
	}
	return 0, false
}
