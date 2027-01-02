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

package hiding

import (
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func mask(string) string { return "#" }

// keepsNoPart fails the test where four characters in a row of a value, in any
// letter case, are in text.
func keepsNoPart(t *testing.T, text string, values ...string) {
	t.Helper()
	for _, value := range values {
		for i := 0; i+4 <= len(value); i++ {
			if part := value[i : i+4]; strings.Contains(lower(text), lower(part)) {
				t.Errorf("%q, part of a value, is in %q", part, text)
			}
		}
	}
}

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
		`SECRET%2BK\u0045Y12\u0033`,
		`SECR\u0045T\u00252BKEY123`,
		`\\u0053ECRET\\u002BKEY123`,
		"%53ECRET+KEY123",
	} {
		if got := v.Replace(`É \"100%25\" a`+form+"z %2B\\n", mask); got != `É \"100%25\" a#z %2B\n` {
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

// A value is found where an escape or the letter Z ends the text.
func TestReplaceFindsTheEndOfTheText(t *testing.T) {
	for _, c := range []struct{ value, text string }{
		{"TESTKEY1", "TESTKEY%31"},
		{"TESTKEY1", `TESTKEY\u0031`},
		{"TESTKEY/", `TEST\u004bEY\/`},
		{"TESTKEYZ", "testkeyz"},
	} {
		if got := New(c.value).Replace(c.text, mask); got != "#" {
			t.Errorf("%s gives %q", c.text, got)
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
	// Half of a pair does not take the next character with it.
	if got := v.Replace(`\ud83d\u0053ECRET+KEY123`, mask); got != `\ud83d#` {
		t.Errorf("after half of a pair the text is %q", got)
	}
	if got := New("", " ").Replace("a b", mask); got != "a b" {
		t.Errorf("a blank value gives %q", got)
	}
}

// The License Key is hidden, and the text is the same for every other value
// that overlaps it.
func TestReplaceHidesTheKeyAndLeavesOutWhatOverlapsIt(t *testing.T) {
	const key = "aaTESTKEY+NOTREAL/123aa"
	const before, after = "aaa The license key aa", "aa was refused aaa"
	v := New(key)
	for _, written := range []string{key, strings.ToLower(key), url.QueryEscape(key),
		`\u0061aTESTKEY\u002bNOTREAL\/123a\u0061`} {
		text := before + written + after
		want := v.Replace(text, mask)
		if want != before+"#"+after {
			t.Fatalf("without another value the text is %q", want)
		}
		for n := 1; n <= len(key); n++ {
			start, end := key[:n], key[len(key)-n:]
			for _, value := range []string{
				before[4:] + start, before[4:] + start[:n-1] + "x",
				end + after[:14], "x" + end[1:] + after[:14],
				"key " + "aa" + url.QueryEscape(start), start[n-1:] + "x", start[1:] + "~",
			} {
				if strings.TrimSpace(value) == "" || strings.Contains(before+"|"+after, value) {
					continue
				}
				got := v.With(value).Replace(text, mask)
				keepsNoPart(t, got, key)
				if got != want {
					t.Fatalf("%q in %q gives %q", value, text, got)
				}
			}
		}
	}
	// A value that touches the key and does not overlap it is hidden too.
	if got := New("TESTKEY").With("+9").Replace("aTESTKEY+9 a", mask); got != "a## a" {
		t.Errorf("a value beside the key gives %q", got)
	}
	// A value found clear of the key as well, or that overlaps itself up to
	// the key, is hidden there alone, whatever the key starts with.
	for _, key := range []string{"aTESTKEY", "bTESTKEY"} {
		got := New(key).With("aa").Replace("aaa"+key+" aa", mask)
		keepsNoPart(t, got, key)
		if got != "## #" {
			t.Errorf("%s gives %q", key, got)
		}
	}
}

// Values that overlap are replaced as one, whichever is longer or first.
func TestReplaceJoinsOverlaps(t *testing.T) {
	for _, values := range [][]string{
		{"CDEF", "ABCDEFGH"}, {"ABCDEFGH", "CDEF"}, {"ABCDE", "DEFGH"}} {
		for _, v := range []Values{New(values...), New().With(values...)} {
			got := v.Replace("xABCDEFGHy", mask)
			keepsNoPart(t, got, values...)
			if got != "x#y" {
				t.Errorf("%v gives %q", values, got)
			}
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
		for _, v := range []Values{New(c.values...), New().With(c.values...)} {
			got := v.Replace(c.text, mask)
			keepsNoPart(t, got, c.values...)
			if got != "x#y" {
				t.Errorf("%v in %s gives %q", c.values, c.text, got)
			}
		}
	}
}

// A value is hidden with the License Key, whatever its letters are.
func TestReplaceHidesAValueOfAnyLetters(t *testing.T) {
	const size = 400
	run := strings.Repeat("a", 2*size)
	for _, c := range []struct{ name, value, beside, want string }{
		{"letters", strings.Repeat("Ab1.", size/4), run, run},
		{"escaped characters", strings.Repeat("+", size), run, run},
		{"one letter", strings.Repeat("c", size), run, run},
		{"one letter and an ending", strings.Repeat("a", size/2) + "abe3g7uf", run, run},
		{"one other letter in the middle", strings.Repeat("a", size/2) +
			"b" + strings.Repeat("a", size/2), run, run},
		{"one other letter second", "ab" + strings.Repeat("a", size), run, run},
		{"one other letter last", strings.Repeat("a", size) + "b", run, run},
		// The last match ends one character before the text does.
		{"two letters repeated, and the first", strings.Repeat("ab", size/2) + "a",
			strings.Repeat("ab", size), "#b"},
	} {
		t.Run(c.name, func(t *testing.T) {
			text := "Refused secret+key123 and " + c.value + " " + c.beside
			got := New("SECRET+KEY123").With(c.value).Replace(text, mask)
			if got != "Refused # and # "+c.want {
				t.Error("the text is not as it should be")
			}
		})
	}
}

// The text between two values is kept as it came.
func TestReplaceKeepsTheTextBetweenValues(t *testing.T) {
	const size = 1000
	value := strings.Repeat("a", size/2) + "b"
	between := strings.Repeat(`\u0061+%61`, size/10)
	got := New("SECRET+KEY123").With(value, "q").Replace(
		value+between+strings.Repeat("q.", size/2)+value, mask)
	if want := "#" + between + strings.Repeat("#.", size/2) + "#"; got != want {
		t.Error("the text is not as it should be")
	}
}

// With adds values without changing those it was called on.
func TestWithLeavesTheOriginal(t *testing.T) {
	v := New("one").With("four", "five", "six")
	two, three := v.With("two"), v.With("three")
	if got := two.Replace("one two three", mask); got != "# # three" {
		t.Errorf("got %q", got)
	}
	if got := three.Replace("one two three", mask); got != "# two #" {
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
	const other = `{ "a" : "SECRET", "p": 51.50 }`
	if got := v.ReplaceInJSON(other, mask); got != other {
		t.Errorf("%s gives %s", other, got)
	}
	// A text that is not JSON is searched as text, and so is one with a key
	// that has a quote mark.
	quoted := New(`SE"CRET\KEY`)
	for text, want := range map[string]string{
		`{"a":"SE"CRET\KEY`: `{"a":"#`, `"SE"CRET\KEY"`: `"#"`,
		`{"a":"SE\"CRET\\KEY`: `{"a":"#`, `{"a":"SE\"CRET\\KEY"}`: `{"a":"#"}`} {
		if got := quoted.ReplaceInJSON(text, mask); got != want {
			t.Errorf("%s gives %s, want %s", text, got, want)
		}
	}
	for text, want := range map[string]string{
		`{"a":"SECRET+KEY123`: `{"a":"#`, `"SECRET+KEY123\`: `"#\`} {
		if got := v.ReplaceInJSON(text, mask); got != want {
			t.Errorf("%s gives %s, want %s", text, got, want)
		}
	}
}

// A number that is a value becomes a string, and no other number changes.
func TestReplaceInJSONHidesANumber(t *testing.T) {
	const document = `{"a":%s,"b":[1123456789,1234567890,123456789.0,-123456789,%s],"c":%s}`
	v := New("123456789")
	got := v.ReplaceInJSON(fmt.Sprintf(document, "123456789", "123456789", " 123456789 "), mask)
	if want := fmt.Sprintf(document, `"#"`, `"#"`, ` "#" `); got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	// The whole document can be the number.
	if got := v.ReplaceInJSON("123456789", mask); got != `"#"` {
		t.Errorf("a number alone gives %s", got)
	}
}

// Only the string of a member that says why there is no value is changed, and
// everything else keeps every byte.
func TestReplaceInReasons(t *testing.T) {
	v := New("SECRET+KEY123").With("sealed/result")
	for _, c := range []struct{ name, text, want string }{
		{"a reason", `{ "device": {"a":null, "aNullReason" : "Not \u0073ealed\/result." , "b":"sealed/result"}}`,
			`{ "device": {"a":null, "aNullReason" : "Not #." , "b":"sealed/result"}}`},
		{"a value that is the word", `{"a":"nullreason","b":"sealed/result"}`,
			`{"a":"nullreason","b":"sealed/result"}`},
		{"a list", `{"anullreason":["sealed/result"]}`, `{"anullreason":["sealed/result"]}`},
		{"no value in it", `{"anullreason": "None"}`, `{"anullreason": "None"}`},
		{"not JSON", `anullreason: sealed/result`, `anullreason: sealed/result`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := v.ReplaceInReasons(c.text, mask); got != c.want {
				t.Errorf("got %s, want %s", got, c.want)
			}
		})
	}
}

// A License Key with a space is hidden with '+' in place of the space, whichever
// of the two sets of keys it comes from.
func TestAndHidesAKeyWithASpace(t *testing.T) {
	one, spaced := New("another"), New("b c")
	for _, v := range []Values{one.And(spaced), spaced.And(one)} {
		if got := v.Replace("another b+c b c", mask); got != "# # #" {
			t.Errorf("got %q, want %q", got, "# # #")
		}
	}
}

// A value given more than once is hidden, and what is beside it is kept.
func TestReplaceHidesAValueGivenMoreThanOnce(t *testing.T) {
	v := New()
	for range 3 {
		v = v.With("a", "A", "b c")
	}
	text := strings.Repeat("a", 100) + `\%+`
	if got, want := v.Replace(text, mask), `#\%+`; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
