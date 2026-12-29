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
	"testing"
)

// A type that is not one of the three names, whatever kind of value it is
// written as, makes the Signature-Agent header unreadable. A member with no
// type is a directory.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L444-L449
func TestATypeThatIsNotANameIsMalformed(t *testing.T) {
	for params, want := range map[string]string{
		"":                  ReasonVerified,
		";type=directory":   ReasonVerified,
		`;type="directory"`: ReasonVerified,
		";type":             ReasonMalformed,
		";type=?0":          ReasonMalformed,
		";type=1":           ReasonMalformed,
		";type=1.5":         ReasonMalformed,
		";type=:YWJj:":      ReasonMalformed,
		`;type=""`:          ReasonMalformed,
	} {
		t.Run("type"+params, func(t *testing.T) {
			s := newSigner()
			s.agentParams = params
			status := StatusVerified
			if want == ReasonMalformed {
				status = StatusInvalid
			}
			wantOutcome(t, withTestKey(t).process(t, s.signRequest().evidence("header")), status, want)
		})
	}
}

// wantRead fails t unless a member naming the address is read, or is not,
// for every type.
func wantRead(t *testing.T, address string, want bool) {
	t.Helper()
	for _, agentType := range []string{AgentTypeDirectory, AgentTypeJWKSURI, AgentTypeCIMD} {
		_, ok := parseSignatureAgents(`a="`+address+`";type=`+agentType, true, parseDictionary)
		if ok != want {
			t.Errorf("%s of type %s is read %v, want %v", address, agentType, ok, want)
		}
	}
}

// The host of an agent's address is an IPv6 address in square brackets, or
// labels of letters, digits, hyphens, and underscores, each starting with a
// letter or a digit and no longer than 63 characters.
func TestAnAgentHostIsHeldToItsForm(t *testing.T) {
	for host, want := range map[string]bool{
		"signer.example": true, "signer.example.": true, "localhost": true,
		"a_1.example": true, "a-.example": true, "8.8.8.8": true, "127.1": true, "0x7f.1": true,
		"[2001:db8::1]": true, "[::ffff:8.8.8.8]": true, "[2001:db8::1]:8443": true,
		"1.2.3.256": true, "xn--a": true, "a.": true, "a-": true, "a_b": true, "A.Example": true,
		strings.Repeat("a", 63) + ".example": true, strings.Repeat("a", 64) + ".example": false,
		"a." + strings.Repeat("b", 64): false, strings.Repeat("a.", 200) + "example": true,
		"-a": false, "_a": false, "-a.example": false, "a.-b": false, "a._b": false, "a.b.-c": false, "-": false,
		".": false, "a..b": false, ".a": false, "a..": false, ":443": false,
		"*": false, "*.example": false, "a%67ent.example": false, "a%C3%A9.example": false,
		"a<b.example": false, "a>b.example": false, "a(b.example": false, "a=b.example": false,
		"a,b.example": false, "a+b": false, "a;b.example": false, "a~b.example": false, "a]b.example": false,
		"[fe80::1%25eth0]": false, "[2001:db8::1%25a]": false, "[8.8.8.8]": false,
		"[v1.a]": false, "[]": false,
	} {
		wantRead(t, "https://"+host, want)
	}
}

// A host with a label that starts with a hyphen, or that is longer than 63
// characters, reports Invalid with the reason Malformed in every form of the
// member.
func TestAHostWithALabelOutOfFormIsMalformed(t *testing.T) {
	h := withTestKey(t)
	for _, host := range []string{"-a.example", strings.Repeat("a", 64) + ".example"} {
		address := `"https://` + host + `"`
		for _, header := range []string{address, "agent1=" + address,
			"agent1=" + address + ";type=directory", "agent1=" + address + `;type="directory"`,
			"agent1=" + address + ";type=jwks_uri", "agent1=" + address + ";type=cimd"} {
			evidence := newSigner().signRequest().evidence("header")
			evidence["header.signature-agent"] = header
			t.Run(header, func(t *testing.T) {
				wantOutcome(t, h.process(t, evidence), StatusInvalid, ReasonMalformed)
			})
		}
	}
}

// An address holding a character RFC 3986 does not allow is not a URI, so the
// member cannot be read, whatever its type.
// See https://www.rfc-editor.org/rfc/rfc3986.html#appendix-A
func TestAnAgentAddressHoldsOnlyURICharacters(t *testing.T) {
	for rest, want := range map[string]bool{
		"/keys.json": true, "/a%7Cb": true, "/a;b=c,d": true, "/@:!$&'()*+~": true,
		"/a?b=c/d?e": true, "/a#b?c/d": true, "?a": true, "#a": true,
		"/a|b": false, "/%": false, "/%2": false, "/%zz": false, "/a?b=%zz": false,
		"/a#%zz": false, "/ ": false, " ": false, "/a b": false, "/a?b c": false,
		"/a<b": false, "/a>b": false, "/a^b": false, "/a`b": false, "/a{b": false, "/a}b": false,
		"/a[b": false, "/a]b": false, "/a?b[]=c": false, "/a#b#c": false, "/a#[": false,
	} {
		header := `a="https://signer.example` + rest + `";type=`
		for _, agentType := range []string{AgentTypeJWKSURI, AgentTypeCIMD} {
			if _, ok := parseSignatureAgents(header+agentType, true, parseDictionary); ok != want {
				t.Errorf("%s%s is read %v, want %v", header, agentType, ok, want)
			}
		}
	}
	wantRead(t, " https://signer.example", false)
}

// A port is a number no more than 65535.
func TestAnAgentPortIsHeldToItsRange(t *testing.T) {
	for port, want := range map[string]bool{"": true, "0": true, "443": true, "65535": true,
		"65536": false, "99999": false, "99999999999999999999": false} {
		wantRead(t, "https://signer.example:"+port, want)
	}
}

// A port is compared as a number, so a default port written with a zero in
// front is still the default one, which the key address leaves out.
func TestAnAgentPortIsReadAsANumber(t *testing.T) {
	for port, want := range map[string]string{"": "", ":": "", ":443": "", ":0443": "",
		":8443": ":8443", ":08443": ":8443", ":80": ":80"} {
		agents, ok := parseSignatureAgents(`a="https://signer.example`+port+`"`, true, parseDictionary)
		if !ok || agents[0].keyURL != "https://signer.example"+want+DirectoryPath {
			t.Errorf("the port %q resolves to %+v", port, agents)
		}
	}
}

// A data: URI states the directory media type exactly, with nothing after it
// but parameters.
// See https://www.rfc-editor.org/rfc/rfc2397.html#section-3
func TestADataURIStatesTheDirectoryMediaType(t *testing.T) {
	for after, want := range map[string]bool{
		",a": true, ";base64,YQ==": true, ";charset=utf-8,a": true, ";charset=utf-8;base64,YQ==": true,
		"x,a": false, "x;base64,YQ==": false, " ,a": false, " ;base64,YQ==": false,
		" ;charset=utf-8,a": false, "-x,a": false,
	} {
		header := `a="data:` + DirectoryMediaType + after + `"`
		if _, ok := parseSignatureAgents(header, true, parseDictionary); ok != want {
			t.Errorf("%s is read %v, want %v", header, ok, want)
		}
	}
}
