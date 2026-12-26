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

package hiding

import (
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func mask(string) string { return "#" }

// A value is found in any letter case and in every form a text can write it
// in, and only the value is replaced.
func TestReplaceFindsEveryForm(t *testing.T) {
	v := New("SECRET+KEY123")
	for _, form := range []string{
		"SECRET+KEY123",
		"secret+key123",
		"SECRET%2BKEY123",
		"secret%2bKey123",
		`SECRET\u002BKEY123`,
		`SECRET\u002bKEY123`,
		`SECRET%2\u0042KEY123`,
		`\u0053ECRET+KEY12\u0033`,
		"%53ECRET+KEY123",
	} {
		if got := v.Replace("É a"+form+"z %2B\\n", mask); got != "É a#z %2B\\n" {
			t.Errorf("%s gives %q", form, got)
		}
	}
}

// A space is found as it is, as '+' and as %20, and symbols JSON or a URL
// escapes are found beside it.
func TestReplaceFindsSymbols(t *testing.T) {
	const secret = `a b+c/"d\é😀`
	v := New(secret)
	for _, form := range []string{
		secret,
		url.QueryEscape(secret),
		strings.ToLower(url.QueryEscape(secret)),
		url.PathEscape(secret),
		`a b+c\/\"d\\\u00e9\ud83d\ude00`,
		`a b\u002bc\u002f\u0022d\u005C\u00E9\uD83D\uDE00`,
	} {
		if got := v.Replace("<"+form+">", mask); got != "<#>" {
			t.Errorf("%s gives %q", form, got)
		}
	}
}

// Text without a value, or with only part of one or a broken escape, is
// returned as it is.
func TestReplaceKeepsOtherText(t *testing.T) {
	v := New("SECRET+KEY123")
	for _, text := range []string{"", "SECRET", "SECRET KEY123",
		`%`, `%2`, `%zz`, `\`, `\u00`, `\ud83d`, `\ud83d\u`, `\q`, "SECRET%2"} {
		if got := v.Replace(text, mask); got != text {
			t.Errorf("%q gives %q", text, got)
		}
	}
	if got := New("", " ").Replace("a b", mask); got != "a b" {
		t.Errorf("a blank value gives %q", got)
	}
}

// Values that overlap are replaced as one, whichever is longer or first.
func TestReplaceJoinsOverlaps(t *testing.T) {
	for _, values := range [][]string{
		{"CDEF", "ABCDEFGH"}, {"ABCDEFGH", "CDEF"}, {"ABCDE", "DEFGH"}} {
		if got := New(values...).Replace("xABCDEFGHy", mask); got != "x#y" {
			t.Errorf("%v gives %q", values, got)
		}
	}
}

// Values that touch are replaced as one, and so is one that overlaps itself.
func TestReplaceJoinsTouchingAndRepeatedValues(t *testing.T) {
	for _, c := range []struct {
		values []string
		text   string
	}{
		{[]string{"ABCD", "EFGH"}, "xABCDEFGHy"},
		{[]string{"abcabc"}, "xabcabcabcy"},
		{[]string{"aabaa"}, "xaabaabaay"},
		{[]string{"aabaa"}, "xaabaaabaay"},
	} {
		if got := New(c.values...).Replace(c.text, mask); got != "x#y" {
			t.Errorf("%v in %s gives %q", c.values, c.text, got)
		}
	}
}

// A sealed result comes from the browser, so it can be anything. A million
// characters are hidden with the key, in good time. The limit leaves room for
// a busy machine and the race detector.
func TestReplaceTakesNoLongerForAnyValue(t *testing.T) {
	const half = 500000
	almost := strings.Repeat("a", 2*half)
	for name, value := range map[string]string{
		"letters":                    strings.Repeat("Ab1.", half/2),
		"escaped characters":         strings.Repeat("+", 2*half),
		"one letter":                 strings.Repeat("c", 2*half),
		"nearly matching everywhere": strings.Repeat("a", half) + "b" + strings.Repeat("a", half-1),
	} {
		started := time.Now()
		got := New("SECRET+KEY123", value).Replace(
			"Refused secret+key123 and "+value+" "+almost, mask)
		if took := time.Since(started); took > 10*time.Second {
			t.Errorf("%s took %v", name, took)
		}
		if got != "Refused # and # "+almost {
			t.Errorf("%s was not hidden", name)
		}
	}
}

// With adds values without changing those it was called on.
func TestWithLeavesTheOriginal(t *testing.T) {
	v := New("one")
	v.With("two")
	if got := v.With("three").Replace("one two three", mask); got != "# two #" {
		t.Errorf("got %q", got)
	}
	if got := v.Replace("one two three", mask); got != "# two three" {
		t.Errorf("got %q", got)
	}
}

// A setting gives itself and each key in it, trimmed, with no blank ones.
func TestLicenseKeys(t *testing.T) {
	for setting, want := range map[string][]string{
		"":           nil,
		" , |":       {", |"},
		" K1 ":       {"K1"},
		"K1|K2":      {"K1|K2", "K1", "K2"},
		"K1, K2,,K1": {"K1, K2,,K1", "K1", "K2"},
	} {
		if got := LicenseKeys(setting); !reflect.DeepEqual(got, want) {
			t.Errorf("%q gives %q, want %q", setting, got, want)
		}
	}
}

// Every string of a document that holds a value is changed, names included,
// and everything else keeps every byte.
func TestReplaceInJSON(t *testing.T) {
	v := New("SECRET+KEY123")
	got := v.ReplaceInJSON(`{ "n": 9007199254740993, "d": 51.50, "SECRET+KEY123": 1e2,
		"a": ["\"secret\u002bkey123\\", "SECRET%2BKEY123", "\u003cp>"], "n": -0.0 }`, mask)
	want := `{ "n": 9007199254740993, "d": 51.50, "#": 1e2,
		"a": ["\"#\\", "#", "\u003cp>"], "n": -0.0 }`
	if got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	for _, text := range []string{`{ "a" : "SECRET", "p": 51.50 }`,
		`{"a":"SECRET+KEY123`, `"SECRET+KEY123\`} {
		if got := v.ReplaceInJSON(text, mask); got != text {
			t.Errorf("%s gives %s", text, got)
		}
	}
}
