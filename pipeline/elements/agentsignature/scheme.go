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
	"strings"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

const (
	schemeHTTP  = "http"
	schemeHTTPS = "https"
)

const (
	forwardedKey      = "header.forwarded"
	originProtoKey    = "header.x-origin-proto"
	forwardedProtoKey = "header.x-forwarded-proto"
)

// gatewayKeys are the headers a gateway can give the scheme it was called with
// in.
var gatewayKeys = []string{forwardedKey, originProtoKey, forwardedProtoKey}

// given is what one source of the scheme says. Where settled is false it gives
// none, so the next source is read. Where it is true and scheme is empty, the
// source is there and the scheme is not known.
type given struct {
	scheme  string
	settled bool
}

var (
	givesNothing = given{}
	givesUnknown = given{settled: true}
)

// exactScheme gives the scheme text names in any ASCII letter case.
func exactScheme(text string) given {
	for _, scheme := range []string{schemeHTTP, schemeHTTPS} {
		if len(text) == len(scheme) && lowerASCII(text) == scheme {
			return given{scheme, true}
		}
	}
	return givesUnknown
}

// schemeOf is exactScheme without regard to the spaces and tabs around text.
func schemeOf(text string) given { return exactScheme(trimFieldSpace(text)) }

// requestScheme gives the scheme of a request that arrived here with its own
// signature, or the empty string where it is not known. RFC 9112 section 3.3
// has a server use the scheme its configuration fixes or the one a trusted
// gateway gives, and otherwise the scheme of the connection.
// See https://www.rfc-editor.org/rfc/rfc9112#section-3.3
func requestScheme(evidence core.Evidence, fixed string, trustForwarded bool) string {
	if fixed != "" {
		return fixed
	}
	if trustForwarded {
		if gateway := gatewayScheme(evidence); gateway.settled {
			return gateway.scheme
		}
	}
	if connection, ok := evidenceText(evidence, core.EvidenceRequestScheme); ok {
		return schemeOf(connection).scheme
	}
	// A web integration can take the protocol from one of these headers, so
	// beside one of them it does not say what the connection was.
	for _, key := range gatewayKeys {
		if _, ok := evidenceText(evidence, key); ok {
			return ""
		}
	}
	return givenScheme(evidence, EvidenceProtocolKey)
}

// givenScheme gives the scheme of one Evidence value, or the empty string where
// it is missing or is neither scheme. A forwarded signature is checked with its
// query.protocol read this way and nothing else, because the rest describes the
// request to this server.
func givenScheme(evidence core.Evidence, key string) string {
	text, _ := evidenceText(evidence, key)
	return schemeOf(text).scheme
}

// gatewayScheme gives what the headers that are there say together. Two
// different schemes settle nothing, and neither does a header that gives none
// it should have.
func gatewayScheme(evidence core.Evidence) given {
	result := givesNothing
	for _, header := range []struct {
		key  string
		read func(string) given
	}{
		{forwardedKey, forwardedScheme},
		// A list is neither scheme.
		{originProtoKey, schemeOf},
		// Each gateway adds its value after those there already, so the last is
		// the one the nearest gateway wrote, an empty one included.
		{forwardedProtoKey, func(list string) given {
			return schemeOf(list[strings.LastIndexByte(list, ',')+1:])
		}},
	} {
		text, ok := evidenceText(evidence, header.key)
		if !ok {
			continue
		}
		says := header.read(text)
		if !says.settled {
			continue
		}
		if result.settled && result != says {
			return givesUnknown
		}
		result = says
	}
	return result
}

// forwardedScheme gives the scheme of the last element of a Forwarded header.
// RFC 7239 section 4 has each proxy add its element after those already there,
// so the last is the one the nearest gateway wrote. Empty elements are ignored,
// as RFC 9110 section 5.6.1.2 has it. The header is read once from its start to
// its end, and one that is empty or cannot be read settles nothing.
// See https://www.rfc-editor.org/rfc/rfc7239#section-4
func forwardedScheme(header string) given {
	last := givesUnknown
	rest := header
	for {
		rest = strings.TrimLeft(rest, " \t")
		start := len(rest)
		element := givesNothing
		names := map[string]struct{}{}
		for {
			if name, value, after, ok := forwardedPair(rest); ok {
				name = lowerASCII(name)
				if _, repeated := names[name]; repeated {
					return givesUnknown
				}
				names[name] = struct{}{}
				if name == "proto" {
					// White space inside quotes is part of the value.
					element = exactScheme(value)
				}
				rest = after
			}
			if !strings.HasPrefix(rest, ";") {
				break
			}
			rest = rest[1:]
		}
		if len(rest) < start {
			last = element
		}
		rest = strings.TrimLeft(rest, " \t")
		if rest == "" {
			return last
		}
		if rest[0] != ',' {
			return givesUnknown
		}
		rest = rest[1:]
	}
}

// forwardedPair gives the name and value of the forwarded-pair text starts
// with, and the text after it. The value is a token or a quoted string, with
// nothing around the equals sign.
func forwardedPair(text string) (name, value, rest string, ok bool) {
	name, rest = cutToken(text)
	if name == "" || !strings.HasPrefix(rest, "=") {
		return "", "", "", false
	}
	rest = rest[1:]
	if !strings.HasPrefix(rest, `"`) {
		value, rest = cutToken(rest)
		return name, value, rest, value != ""
	}
	var unquoted strings.Builder
	for i := 1; i < len(rest); i++ {
		c := rest[i]
		if c == '"' {
			return name, unquoted.String(), rest[i+1:], true
		}
		if c == '\\' {
			if i++; i == len(rest) {
				break
			}
			c = rest[i]
		}
		// What RFC 9110 section 5.6.4 allows between the quotes.
		if c != '\t' && c < ' ' || c == 0x7f {
			break
		}
		unquoted.WriteByte(c)
	}
	return "", "", "", false
}

// cutToken gives the token of RFC 9110 section 5.6.2 that text starts with, and
// the text after it.
func cutToken(text string) (token, rest string) {
	for i := 0; i < len(text); i++ {
		c := text[i]
		letter := c|0x20 >= 'a' && c|0x20 <= 'z'
		if !letter && (c < '0' || c > '9') && strings.IndexByte("!#$%&'*+-.^_`|~", c) < 0 {
			return text[:i], text[i:]
		}
	}
	return text, ""
}
