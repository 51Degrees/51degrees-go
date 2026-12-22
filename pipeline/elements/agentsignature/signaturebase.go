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

import "strings"

// signatureParamsName names the last line of every signature base.
const signatureParamsName = "@signature-params"

// componentResolver finds the value of one covered component, and gives
// false where it cannot be rebuilt.
type componentResolver interface {
	resolve(name string, component sfItem) (string, bool)
}

// buildSignatureBase builds the signature base RFC 9421 section 2.5 sets
// out, being one line for each covered component in the order the signer
// listed them, then the @signature-params line. It gives false where a
// component is not a string, is listed twice, or cannot be rebuilt.
// See https://www.rfc-editor.org/rfc/rfc9421.html#section-2.5
func buildSignatureBase(components []sfItem, params string, r componentResolver) (string, bool) {
	var b strings.Builder
	seen := make(map[string]struct{}, len(components))
	for _, component := range components {
		// RFC 9421 section 2.1 requires every component identifier to be a
		// string.
		name, ok := component.asString()
		if !ok {
			return "", false
		}
		// Each identifier is written in its strict serialization, which is
		// how a compliant signer wrote it whatever spelling the header used.
		identifier := serializeItem(component)
		// A component listed twice makes the base ambiguous, which RFC 9421
		// section 2.5 forbids. Comparing the serialized identifiers catches
		// two spellings of one identifier as well as two identical ones.
		if _, dup := seen[identifier]; dup {
			return "", false
		}
		seen[identifier] = struct{}{}
		value, ok := r.resolve(name, component)
		if !ok {
			return "", false
		}
		b.WriteString(identifier)
		b.WriteString(": ")
		b.WriteString(value)
		b.WriteByte('\n')
	}
	b.WriteString(`"` + signatureParamsName + `": `)
	b.WriteString(params)
	return b.String(), true
}

// buildAuthority gives the @authority value RFC 9421 section 2.2.3
// describes, being the host lowercased, with the port removed where it is
// the default one for the scheme. A host in square brackets keeps them, and
// only a port after the closing bracket is removed.
// See https://www.rfc-editor.org/rfc/rfc9421.html#section-2.2.3
func buildAuthority(host, scheme string) (string, bool) {
	if host == "" {
		return "", false
	}
	authority := strings.ToLower(strings.TrimSpace(host))
	defaultPort := ":443"
	if scheme == "http" {
		defaultPort = ":80"
	}
	from := strings.LastIndexByte(authority, ']')
	if from < 0 {
		from = 0
	}
	if i := strings.IndexByte(authority[from:], ':'); i >= 0 &&
		authority[from+i:] == defaultPort {
		authority = authority[:from+i]
	}
	return authority, true
}
