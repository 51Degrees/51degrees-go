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
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// schemeCases are the cases of the specification page, one to a line.
//
//go:embed testdata/scheme_cases.tsv
var schemeCases string

// schemeCase is a line of the cases, each value by the name of its column.
type schemeCase map[string]string

// casesOf gives the lines of one kind, and fails t where there are not as many
// as the page has.
func casesOf(t *testing.T, kind string, want int) []schemeCase {
	t.Helper()
	lines := strings.Split(strings.TrimRight(schemeCases, "\r\n"), "\n")
	columns := strings.Split(strings.TrimRight(lines[0], "\r"), "\t")
	var out []schemeCase
	for _, line := range lines[1:] {
		values := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(values) != len(columns) {
			t.Fatalf("the line %q has %d values, want %d", line, len(values), len(columns))
		}
		c := schemeCase{}
		for i, column := range columns {
			c[column] = values[i]
		}
		if c["kind"] == kind {
			out = append(out, c)
		}
	}
	if len(out) != want {
		t.Fatalf("there are %d cases of the kind %s, want %d", len(out), kind, want)
	}
	return out
}

// add sets the key to what the column gives, where it gives a value.
func (c schemeCase) add(evidence map[string]any, column, key string) {
	switch value := c[column]; value {
	case "<none>":
	case "<empty>":
		evidence[key] = ""
	default:
		evidence[key] = value
	}
}

// schemeHarness is a harness with the two settings the scheme depends on.
func schemeHarness(t *testing.T, fixed string, trusted bool) *harness {
	return newHarness(t, newFakeTransport().with(testDirectoryURL, directoryResponse(testDirectory(""))),
		func(b *Builder) *Builder {
			if fixed != "" {
				b.SetFixedScheme(fixed)
			}
			return b.SetTrustForwardedEvidence(trusted)
		})
}

// wantScheme checks a signature made for each scheme against the Evidence. Only
// the one for the scheme wanted verifies, and where the scheme is not known
// neither can be rebuilt.
func wantScheme(t *testing.T, h *harness, prefix string, evidence map[string]any, want string) {
	t.Helper()
	for _, scheme := range []string{"http", "https"} {
		s := newSigner()
		s.extra = [][2]string{{`"@scheme"`, scheme}}
		signed := s.signRequest().evidence(prefix)
		delete(signed, prefix+".protocol")
		status, reason := StatusInvalid, ReasonSignatureMismatch
		switch want {
		case "<unknown>":
			status, reason = StatusUnverified, ReasonComponentUnavailable
		case scheme:
			status, reason = StatusVerified, ReasonVerified
		}
		if gotStatus, gotReason := outcomeOf(t, h.process(t, merged(signed, evidence))); gotStatus != status || gotReason != reason {
			t.Errorf("made for %s with %v the outcome is %s %s, want %s %s",
				scheme, evidence, gotStatus, gotReason, status, reason)
		}
	}
}

func TestTheSchemeOfARequestWithItsOwnSignature(t *testing.T) {
	for _, c := range casesOf(t, "direct", 52) {
		fixed := c["fixed-scheme"]
		if fixed == "<none>" {
			fixed = ""
		}
		evidence := map[string]any{}
		for _, key := range []string{"header.forwarded", "header.x-origin-proto",
			"header.x-forwarded-proto", "server.request-scheme", "header.protocol"} {
			c.add(evidence, key, key)
		}
		wantScheme(t, schemeHarness(t, fixed, c["trusted"] == "yes"), "header", evidence, c["scheme"])
	}
}

// A forwarded signature has the scheme of query.protocol and of nothing else.
func TestTheSchemeOfAForwardedSignature(t *testing.T) {
	for _, fixed := range []string{"", "http", "https"} {
		h := schemeHarness(t, fixed, true)
		for _, c := range casesOf(t, "forwarded", 6) {
			evidence := map[string]any{"server.request-scheme": "http", "header.protocol": "http",
				"header.forwarded": "proto=http", "query.request-scheme": "http"}
			c.add(evidence, "query.protocol", "query.protocol")
			wantScheme(t, h, "query", evidence, c["scheme"])
		}
	}
}

func TestTheAuthorityInEachScheme(t *testing.T) {
	for _, prefix := range []string{"header", "query"} {
		h := schemeHarness(t, "", prefix == "query")
		for _, c := range casesOf(t, "authority", 15) {
			t.Run(fmt.Sprintf("%s %s over %s", prefix, c["host"], c["scheme"]), func(t *testing.T) {
				s := newSigner()
				status, reason := StatusVerified, ReasonVerified
				if c["authority"] == "<unavailable>" {
					status, reason = StatusUnverified, ReasonComponentUnavailable
				} else {
					s.host = c["authority"]
				}
				evidence := s.signRequest().evidence(prefix)
				evidence[prefix+".host"] = c["host"]
				delete(evidence, prefix+".protocol")
				if c["scheme"] != "<unknown>" {
					evidence[prefix+".protocol"] = c["scheme"]
				}
				wantOutcome(t, h.process(t, evidence), status, reason)
			})
		}
	}
}

func TestTheTargetURIHasTheSameScheme(t *testing.T) {
	h := schemeHarness(t, "", false)
	for _, c := range []struct{ scheme, signed, status, reason string }{
		{"https", "https://example.com/a?b=1", StatusVerified, ReasonVerified},
		{"https", "http://example.com/a?b=1", StatusInvalid, ReasonSignatureMismatch},
		{"http", "http://example.com/a?b=1", StatusVerified, ReasonVerified},
		{"", "https://example.com/a?b=1", StatusUnverified, ReasonComponentUnavailable},
	} {
		s := newSigner()
		s.coverAuthority = false
		s.extra = [][2]string{{`"@target-uri"`, c.signed}}
		wantOutcome(t, h.process(t, merged(s.signRequest().evidence("header"), map[string]any{
			"server.request-scheme": c.scheme, "server.request-method": "GET",
			"server.request-path": "/a", "server.request-query": "b=1"})), c.status, c.reason)
	}
}

// The long s folds to an s in Unicode and not in ASCII.
func TestASchemeIsReadInAnyASCIICase(t *testing.T) {
	h := schemeHarness(t, "", true)
	for _, key := range []string{"header.x-forwarded-proto", "server.request-scheme"} {
		wantScheme(t, h, "header", map[string]any{key: "HTTP\u017f"}, "<unknown>")
		wantScheme(t, h, "header", map[string]any{key: " HttpS\t"}, "https")
	}
}

func TestOnlyTheTwoSchemesCanBeFixed(t *testing.T) {
	for _, scheme := range []string{"", "HTTPS", "https ", "ftp", "http:"} {
		if _, err := NewBuilder().SetFixedScheme(scheme).Build(); err == nil {
			t.Errorf("the fixed scheme %q was taken", scheme)
		}
		if _, err := NewFromConfiguration(map[string]any{"FixedScheme": scheme}, nil); err == nil {
			t.Errorf("the fixed scheme %q was taken from a configuration", scheme)
		}
	}
}

func TestTheSchemeOfAForwardedHeader(t *testing.T) {
	http, https := given{"http", true}, given{"https", true}
	for header, want := range map[string]given{
		"proto=https":                        https,
		"proto=http, proto=https":            https,
		`Proto="HTTP"`:                       http,
		"proto=https, for=a":                 givesNothing,
		"proto=https, ,":                     https,
		"":                                   givesUnknown,
		" , ,":                               givesUnknown,
		";":                                  givesNothing,
		"proto=https;":                       https,
		";;proto=https;;for=a":               https,
		"\t proto=https \t":                  https,
		"for=a proto=https":                  givesUnknown,
		"for=a; proto=https":                 givesUnknown,
		"proto =https":                       givesUnknown,
		`for="a,b;c";proto=http`:             http,
		`for="a\"b";proto=http`:              http,
		`proto="ht\tp"`:                      http,
		`proto="https\"`:                     givesUnknown,
		`proto="https\`:                      givesUnknown,
		`proto="https`:                       givesUnknown,
		`proto="https "`:                     givesUnknown,
		`proto=""`:                           givesUnknown,
		"proto=":                             givesUnknown,
		"=https":                             givesUnknown,
		"proto=ftp":                          givesUnknown,
		"proto=https;PROTO=https":            givesUnknown,
		"for=a;for=b;proto=https":            givesUnknown,
		"for=a;for=b, proto=https":           givesUnknown,
		"bad element, proto=https":           givesUnknown,
		"proto=https\n":                      givesUnknown,
		"for=\"\xe9\";proto=https":           https,
		"for=\"\x7f\";proto=https":           givesUnknown,
		"for=\"\x00\";proto=https":           givesUnknown,
		"for=\"\t\";proto=https":             https,
		"proto=http\u017f":                   givesUnknown,
		"!#$%&'*+-.^_`|~09azAZ=v;proto=http": http,
		"a@b=v;proto=http":                   givesUnknown,
	} {
		if got := forwardedScheme(header); got != want {
			t.Errorf("%q gives %+v, want %+v", header, got, want)
		}
	}
}

// A signature that another server passed on is looked for by its text alone, and
// nothing is fetched for it.
func TestASignatureThatWasPassedOnSaysSo(t *testing.T) {
	signed := newSigner().signRequest()
	untagged := strings.Replace(signed.input, TagWebBotAuth, "another", 1)
	upper := strings.Replace(signed.input, TagWebBotAuth, "Web-Bot-Auth", 1)
	const none = "<none>"
	for _, c := range []struct {
		name, own, signature, input string
		notTrusted                  bool
	}{
		{"no input", none, signed.signature, none, false},
		{"no signature", none, none, signed.input, false},
		{"without the text", none, signed.signature, untagged, false},
		{"an empty signature", none, "", signed.input, false},
		{"a signature of spaces", none, " \t", signed.input, false},
		{"an input of spaces", none, signed.signature, "  ", false},
		{"both", none, signed.signature, signed.input, true},
		{"empty headers of its own", "", signed.signature, signed.input, true},
		{"an input that cannot be parsed", none, signed.signature, "((( " + TagWebBotAuth, true},
		{"the text in the second of two", none, signed.signature, "a=1, " + signed.input, true},
		{"the text in another case", none, signed.signature, upper, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := schemeHarness(t, "", false)
			evidence := map[string]any{"header.host": "example.com", "header.protocol": "https"}
			for key, value := range map[string]string{"header.signature": c.own, "header.signature-input": c.own,
				"QUERY.Signature": c.signature, "QUERY.Signature-Input": c.input} {
				if value != none {
					evidence[key] = value
				}
			}
			d := h.process(t, evidence)
			missing := noValueAbsent
			if c.notTrusted {
				wantOutcome(t, d, StatusUnverified, ReasonForwardedNotTrusted)
				missing = noValueForwarded
			} else {
				wantOutcome(t, d, StatusAbsent, ReasonNoSignature)
			}
			if got := d.AgentSignatureAgent().NoValueMessage(); got != missing {
				t.Errorf("the agent has no value because %q, want %q", got, missing)
			}
			if got := d.AgentSignatureCreated().NoValueMessage(); got != missing {
				t.Errorf("the created time has no value because %q, want %q", got, missing)
			}
			if got := len(h.transport.requests); got != 0 {
				t.Errorf("%d fetches were made, want none", got)
			}
		})
	}
}

// With a signature header of its own, a request is read from its headers.
func TestAPassedOnSignatureChangesNothingBesideTheHeaders(t *testing.T) {
	h := schemeHarness(t, "", false)
	s := newSigner().signRequest()
	passedOn := map[string]any{"query.signature": s.signature, "query.signature-input": s.input}
	wantOutcome(t, h.process(t, merged(s.evidence("header"), passedOn)), StatusVerified, ReasonVerified)
	for _, key := range []string{"header.signature", "header.signature-input"} {
		wantOutcome(t, h.process(t, merged(passedOn, map[string]any{key: s.evidence("header")[key]})),
			StatusInvalid, ReasonMalformed)
	}
}

// What the Element accepts depends on its two settings. What it lists does not.
func TestTheAcceptedEvidence(t *testing.T) {
	schemeKeys := []string{"server.request-scheme", "header.forwarded", "header.x-origin-proto", "header.x-forwarded-proto"}
	passedOn := []string{"query.signature", "query.signature-input"}
	listed := headerSource.keys()
	slices.Sort(listed)
	for _, fixed := range []string{"", "https"} {
		for _, trusted := range []bool{false, true} {
			filter := schemeHarness(t, fixed, trusted).element.EvidenceKeyFilter()
			accepted := append(headerSource.keys(), passedOn...)
			if trusted {
				accepted = append(accepted, querySource.keys()...)
			}
			var vary []string
			if fixed == "" {
				accepted = append(accepted, schemeKeys...)
				if trusted {
					vary = gatewayKeys
				}
			}
			for _, key := range slices.Concat(headerSource.keys(), querySource.keys(), schemeKeys,
				[]string{"query.request-scheme", "query.x", "header.accept", "server.http-request"}) {
				want := slices.Contains(accepted, key)
				if got := filter.Include(strings.ToUpper(key)); got != want {
					t.Errorf("fixed %q, trusted %v: %s is accepted %v, want %v", fixed, trusted, key, got, want)
				}
			}
			if got := filter.(core.KeyLister).Keys(); !slices.Equal(got, listed) {
				t.Errorf("fixed %q, trusted %v: the list is %v, want %v", fixed, trusted, got, listed)
			}
			if got := filter.(core.UnlistedVaryLister).UnlistedVaryKeys(); !slices.Equal(got, vary) {
				t.Errorf("fixed %q, trusted %v: the headers for Vary are %v, want %v", fixed, trusted, got, vary)
			}
		}
	}
}
