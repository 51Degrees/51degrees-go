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
	"strings"
	"testing"
)

// The parser reads what RFC 8941 allows and refuses the rest, and the
// serializer writes the strict form RFC 9421 builds a signature base from.
// See https://www.rfc-editor.org/rfc/rfc8941.html#section-4

func TestASignatureInputIsWrittenBackStrictly(t *testing.T) {
	d, ok := parseDictionary(`sig1=("@authority" "signature-agent";key="agent1");` +
		`created=1700000000; keyid="abc";tag="web-bot-auth"`)
	if !ok {
		t.Fatal("the header was not read")
	}
	// The space after the semicolon is legal and the strict form drops it.
	want := `("@authority" "signature-agent";key="agent1");created=1700000000;` +
		`keyid="abc";tag="web-bot-auth"`
	if got := serializeMember(d.get("sig1")); got != want {
		t.Errorf("the member is written %s, want %s", got, want)
	}
}

func TestAMemberWithNoValueIsTrue(t *testing.T) {
	d, _ := parseDictionary("a, b=?0, c;x=1")
	for key, want := range map[string]string{"a": "?1", "b": "?0", "c": "?1;x=1"} {
		if got := serializeMember(d.get(key)); got != want {
			t.Errorf("%s is written %s, want %s", key, got, want)
		}
	}
}

func TestARepeatedKeyKeepsItsPlaceAndTakesTheLastValue(t *testing.T) {
	d, _ := parseDictionary("a=1, b=2, a=3")
	if len(d.keys) != 2 || d.keys[0] != "a" || serializeMember(d.get("a")) != "3" {
		t.Errorf("the keys are %v and a is %s", d.keys, serializeMember(d.get("a")))
	}
}

func TestDecimalsAreWrittenWithoutTrailingZeros(t *testing.T) {
	for in, want := range map[string]string{"1.50": "1.5", "-0.125": "-0.125", "7.0": "7.0"} {
		item, ok := parseItem(in)
		if got := serializeItem(item); !ok || got != want {
			t.Errorf("%s is written %s, want %s", in, got, want)
		}
	}
}

func TestNumbersOverTheLimitsAreRefused(t *testing.T) {
	for in, want := range map[string]bool{"1234567890123456": false, "123456789012345": true,
		"1234567890123.5": false, "1.2345": false, "1.": false, "-": false} {
		if _, ok := parseItem(in); ok != want {
			t.Errorf("%s read is %v, want %v", in, ok, want)
		}
	}
}

func TestByteSequencesWithoutPaddingAreRead(t *testing.T) {
	item, ok := parseItem(":YQ:")
	if b, _ := item.value.([]byte); !ok || !bytes.Equal(b, []byte("a")) || serializeItem(item) != ":YQ==:" {
		t.Errorf(":YQ: is read as %v", item.value)
	}
	if _, ok := parseItem(":Y Q:"); ok {
		t.Error("a byte sequence with a space was read")
	}
}

func TestStringsRefuseWhatTheStandardDoesNotAllow(t *testing.T) {
	for _, in := range []string{`"a\nb"`, "\"café\"", `"open`} {
		if _, ok := parseItem(in); ok {
			t.Errorf("%s was read", in)
		}
	}
	if item, ok := parseItem(`"a\"b"`); !ok || serializeItem(item) != `"a\"b"` {
		t.Error("an escaped quote is not written back")
	}
}

func TestMalformedDictionariesAreRefused(t *testing.T) {
	for _, in := range []string{
		"a=1,", "a=(1 2", "A=1", "a=1 b=2",
		// An empty line first, in the middle, and last, once joined.
		", a=1", "a=1, , b=2", "a=1, ",
	} {
		if _, ok := parseDictionary(in); ok {
			t.Errorf("%s was read", in)
		}
	}
	if d, ok := parseDictionary(""); !ok || len(d.keys) != 0 {
		t.Error("an empty field is not an empty dictionary")
	}
}

// A component that is not a string, or that is listed twice, gives no
// signature base.
func TestAComponentListedTwiceGivesNoBase(t *testing.T) {
	values := valuesResolver{}
	builds := func(list string) bool {
		d, _ := parseDictionary("sig=" + list)
		m := d.get("sig")
		for _, c := range m.items {
			values[serializeItem(c)] = "value"
		}
		_, built := buildSignatureBase(m.items, "params", values)
		return built == baseBuilt
	}
	for list, want := range map[string]bool{
		`("@method" "@authority")`:                          true,
		`("@method" 1)`:                                     false,
		`("@method" method)`:                                false,
		`("@method" "@method")`:                             false,
		`("@query-param";name="a" "@query-param";name="a")`: false,
		`("@query-param";name="a" "@query-param";name="b")`: true,
	} {
		if got := builds(list); got != want {
			t.Errorf("%s builds is %v, want %v", list, got, want)
		}
	}
}

func TestADefaultOrEmptyPortIsRemovedFromTheAuthority(t *testing.T) {
	for _, c := range [][3]string{
		{"Example.COM:443", "https", "example.com"},
		{"example.com:80", "http", "example.com"},
		{"example.com:8443", "https", "example.com:8443"},
		{"example.com:80", "https", "example.com:80"},
		{"[2001:db8::1]:443", "https", "[2001:db8::1]"},
		{"[2001:db8::1]:8443", "", "[2001:db8::1]:8443"},
		{"[2001:db8::1]", "", "[2001:db8::1]"},
		{"example.com:", "https", "example.com"},
		{"example.com:", "http", "example.com"},
		{"[::1]:", "https", "[::1]"},
		{"[::1]:", "http", "[::1]"},
		{"h:80:", "http", "h:80:"},
		{"h::", "https", "h::"},
		{"2001:db8::", "https", "2001:db8::"},
	} {
		if got, _ := buildAuthority(c[0], c[1]); got != c[2] {
			t.Errorf("%s over %s is %s, want %s", c[0], c[1], got, c[2])
		}
	}
	for host, why := range map[string]string{"": "an empty host",
		"example.com:80":    "port 80 with no scheme known",
		"[2001:db8::1]:443": "port 443 with no scheme known"} {
		if _, ok := buildAuthority(host, ""); ok {
			t.Errorf("%s gives an authority", why)
		}
	}
}

// countingResolver gives every component a value, and counts the values it
// was asked for.
type countingResolver struct{ calls *int }

func (c countingResolver) resolve(string, sfItem) (string, bool) {
	*c.calls++
	return "value", true
}

// "Within a single list of covered components, each component identifier
// MUST occur only once." A list that repeats an identifier gives no base,
// wherever the repeat comes in the list, and only the values before the
// repeat are read.
// See https://www.rfc-editor.org/rfc/rfc9421#section-2.1
func TestARepeatedIdentifierGivesNoBaseWhereItIsFound(t *testing.T) {
	for list, want := range map[string]int{
		`("@authority" "@authority" "@method" "@path")`:                                1,
		`("@authority" "@method" "@path" "@authority")`:                                3,
		`("@authority" "signature-agent";key="a" "@method" "signature-agent";key="a")`: 3,
	} {
		d, _ := parseDictionary("sig=" + list)
		calls := 0
		if _, built := buildSignatureBase(d.get("sig").items, "params",
			countingResolver{&calls}); built != baseUnavailable {
			t.Errorf("%s gave %v, want baseUnavailable", list, built)
		}
		if calls != want {
			t.Errorf("%s read %d values before the repeat was found, want %d", list, calls, want)
		}
	}
}

// longResolver gives "host" a value as long as the whole base may be, and
// every other component a short one.
type longResolver struct{}

func (longResolver) resolve(name string, _ sfItem) (string, bool) {
	if name == "host" {
		return strings.Repeat("a", maximumSignatureBaseBytes), true
	}
	return "value", true
}

// The components are checked in the order they are listed, so where the
// component "host" passes the limit and another is listed twice or is not a
// string, the one that comes first decides.
func TestTheFirstComponentThatFailsDecidesTheOutcome(t *testing.T) {
	for _, c := range []struct {
		name, list string
		want       baseStatus
	}{
		{"over the limit, then one listed twice", `("@method" "host" "@method")`, baseTooLarge},
		{"over the limit, then itself again", `("host" "host")`, baseTooLarge},
		{"one listed twice, then over the limit", `("@method" "@method" "host")`, baseUnavailable},
		{"over the limit, then an integer", `("host" 1)`, baseTooLarge},
		{"over the limit, then a word", `("host" method)`, baseTooLarge},
		{"an integer, then over the limit", `(1 "host")`, baseUnavailable},
		{"a word, then over the limit", `(method "host")`, baseUnavailable},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, ok := parseDictionary("sig=" + c.list)
			if !ok {
				t.Fatalf("%s was not read", c.list)
			}
			base, got := buildSignatureBase(d.get("sig").items, "params", longResolver{})
			if got != c.want || base != "" {
				t.Errorf("%s gave %v and %d bytes, want %v and none", c.list, got, len(base), c.want)
			}
		})
	}
}
