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
	"strings"
	"unicode/utf8"
)

// signatureParamsName names the last line of every signature base.
const signatureParamsName = "@signature-params"

// componentResolver finds the value of one covered component, and gives
// false where it cannot be rebuilt.
type componentResolver interface {
	resolve(name string, component sfItem) (string, bool)
}

// maximumSignatureBaseBytes is the longest signature base, in bytes, the
// Element builds. Each covered component puts the value it names on a line
// of its own, and identifiers made distinct by their parameters can name the
// same header many times, so a base could otherwise grow with the square of
// the header's length. A signature whose base would be longer is not checked.
const maximumSignatureBaseBytes = 64 * 1024

// baseStatus says whether a signature base was built.
type baseStatus int

const (
	// baseBuilt is a base that was built.
	baseBuilt baseStatus = iota
	// baseUnavailable is a base with a component that is not a string, is
	// listed twice, cannot be rebuilt, or has a value outside ASCII.
	baseUnavailable
	// baseTooLarge is a base longer than maximumSignatureBaseBytes.
	baseTooLarge
)

// repeatsAnIdentifier reports whether a list of covered components names one
// component identifier more than once, which RFC 9421 section 2.1 forbids,
// saying "each component identifier MUST occur only once". Identifiers are
// compared in their strict serialization, so two spellings of one identifier
// are the same identifier, and identifiers whose parameters differ are not.
// A component that is not a string repeats in the same way, and one that is
// listed once is left for buildSignatureBase to refuse.
// See https://www.rfc-editor.org/rfc/rfc9421.html#section-2.1
func repeatsAnIdentifier(components []sfItem) bool {
	seen := make(map[string]struct{}, len(components))
	for _, component := range components {
		identifier := serializeItem(component)
		if _, dup := seen[identifier]; dup {
			return true
		}
		seen[identifier] = struct{}{}
	}
	return false
}

// isASCII reports whether every character of text is ASCII.
func isASCII(text string) bool {
	for i := 0; i < len(text); i++ {
		if text[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// lowerASCII writes the letters A to Z of text in lower case, and leaves any
// other character as it is, so a character outside ASCII never becomes one
// inside it.
func lowerASCII(text string) string {
	b := []byte(text)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// buildSignatureBase builds the signature base RFC 9421 section 2.5 sets
// out, being one line for each covered component in the order the signer
// listed them, then the @signature-params line. The components are taken in
// that order, in one pass. A component that is not a string, that is listed
// twice, as RFC 9421 section 2.1 says "each component identifier MUST occur
// only once", or that cannot be rebuilt gives no base. The length of its line
// is then added, and the first component to take the total past
// maximumSignatureBaseBytes stops the pass, so nothing after it is looked at.
// See https://www.rfc-editor.org/rfc/rfc9421.html#section-2.1
// and https://www.rfc-editor.org/rfc/rfc9421.html#section-2.5
func buildSignatureBase(components []sfItem, params string, r componentResolver) (string, baseStatus) {
	paramsLine := `"` + signatureParamsName + `": ` + params
	size := len(paramsLine)
	identifiers := make([]string, len(components))
	values := make([]string, len(components))
	seen := make(map[string]struct{}, len(components))
	for i, component := range components {
		// RFC 9421 section 2.1 requires every component identifier to be a
		// string.
		name, ok := component.asString()
		if !ok {
			return "", baseUnavailable
		}
		// Each identifier is written in its strict serialization, which is
		// how a compliant signer wrote it whatever spelling the header used.
		// Comparing the serialized identifiers catches two spellings of one
		// identifier as well as two identical ones, while an identifier with
		// different parameters is another identifier.
		identifiers[i] = serializeItem(component)
		if _, dup := seen[identifiers[i]]; dup {
			return "", baseUnavailable
		}
		seen[identifiers[i]] = struct{}{}
		value, ok := r.resolve(name, component)
		// RFC 9421 section 2.5 builds the base as ASCII, so a value holding
		// any other character cannot be put on its line.
		if !ok || !isASCII(value) {
			return "", baseUnavailable
		}
		size += len(identifiers[i]) + len(": ") + len(value) + len("\n")
		if size > maximumSignatureBaseBytes {
			return "", baseTooLarge
		}
		values[i] = value
	}
	// With no component, the @signature-params line is the whole base.
	if size > maximumSignatureBaseBytes {
		return "", baseTooLarge
	}
	var b strings.Builder
	b.Grow(size)
	for i := range components {
		b.WriteString(identifiers[i])
		b.WriteString(": ")
		b.WriteString(values[i])
		b.WriteByte('\n')
	}
	b.WriteString(paramsLine)
	return b.String(), baseBuilt
}

// trimFieldSpace removes the space and tab around a value, which is all the
// white space RFC 9110 section 5.6.3 allows around a field value.
// See https://www.rfc-editor.org/rfc/rfc9110.html#section-5.6.3
func trimFieldSpace(value string) string { return strings.Trim(value, " \t") }

// buildAuthority gives the @authority value RFC 9421 section 2.2.3
// describes, being the host lowercased, with the port removed where it is
// empty or the default one for the scheme. It gives false where the scheme is not
// known and the port is the default one of either. A host in square brackets keeps
// them, and only a port after the closing bracket is removed.
// See https://www.rfc-editor.org/rfc/rfc9421.html#section-2.2.3
// and https://www.rfc-editor.org/rfc/rfc3986.html#section-6.2.3
// and https://www.rfc-editor.org/rfc/rfc9110.html#section-4.2.3
func buildAuthority(host, scheme string) (string, bool) {
	authority := lowerASCII(trimFieldSpace(host))
	// A value that starts with a colon has no host before the port.
	if authority == "" || authority[0] == ':' {
		return "", false
	}
	from := strings.LastIndexByte(authority, ']')
	if from < 0 {
		from = 0
	}
	if i := strings.IndexByte(authority[from:], ':'); i >= 0 {
		port := authority[from+i:]
		if scheme == "" && (port == ":80" || port == ":443") {
			return "", false
		}
		if port == ":" || scheme == schemeHTTP && port == ":80" || scheme == schemeHTTPS && port == ":443" {
			authority = authority[:from+i]
		}
	}
	return authority, true
}
