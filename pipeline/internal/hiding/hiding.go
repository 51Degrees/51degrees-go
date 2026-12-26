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

// Package hiding finds a License Key, or another value no message may hold,
// in text a package gives out, however the text writes it.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/human-confidence.md#what-a-package-never-exposes
package hiding

import (
	"encoding/json"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Values are the values to hide. Each is found in any letter case of ASCII,
// as written, percent-encoded as in a URL or a form, and escaped as in a JSON
// string, whichever of its characters are encoded.
type Values struct {
	// texts are the values in lower case.
	texts []string
	// spaced is set where a value has a space, which a form writes as '+'.
	spaced bool
}

// New returns the values to hide, leaving out any that is blank.
func New(values ...string) Values {
	return Values{}.With(values...)
}

// With returns the values with more added. v is not changed.
func (v Values) With(more ...string) Values {
	out := Values{texts: slices.Clip(v.texts), spaced: v.spaced}
	for _, value := range more {
		if strings.TrimSpace(value) != "" {
			out.texts = append(out.texts, lower(value))
			out.spaced = out.spaced || strings.Contains(value, " ")
		}
	}
	return out
}

// LicenseKeys returns a License Key setting and, where it holds several keys
// separated by ',' or '|', each of them, or none where it is blank.
func LicenseKeys(setting string) []string {
	var keys []string
	add := func(key string) {
		key = strings.TrimSpace(key)
		if key != "" && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	add(setting)
	for _, key := range strings.FieldsFunc(setting, func(c rune) bool {
		return c == ',' || c == '|'
	}) {
		add(key)
	}
	return keys
}

// Replace returns text with each value replaced by what mask gives for the
// part of the text that holds it. Every value is looked for in the text as it
// came, and values that overlap or touch are replaced as one, so replacing one
// never leaves part of another. Text with none of the values is returned as it
// is.
func (v Values) Replace(text string, mask func(found string) string) string {
	spans := v.find(text)
	if len(spans) == 0 {
		return text
	}
	var b strings.Builder
	from := 0
	for _, s := range spans {
		b.WriteString(text[from:s.start])
		b.WriteString(mask(text[s.start:s.end]))
		from = s.end
	}
	b.WriteString(text[from:])
	return b.String()
}

// ReplaceInJSON returns the JSON document text with each value replaced, as
// Replace does, in every string in it, member names included. Only the
// strings that hold a value are written again, so everything else, such as a
// number, keeps every byte. A document with none of the values is returned
// as it is, without being parsed.
func (v Values) ReplaceInJSON(text string, mask func(found string) string) string {
	if len(v.find(text)) == 0 {
		return text
	}
	var b strings.Builder
	from := 0
	for {
		start := strings.IndexByte(text[from:], '"')
		if start < 0 {
			break
		}
		start += from
		end := start + 1
		for end < len(text) && text[end] != '"' {
			if text[end] == '\\' {
				end++
			}
			end++
		}
		if end >= len(text) {
			break
		}
		end++
		b.WriteString(text[from:start])
		b.WriteString(v.replaceInLiteral(text[start:end], mask))
		from = end
	}
	b.WriteString(text[from:])
	return b.String()
}

// replaceInLiteral does what Replace does to the string a JSON literal holds.
func (v Values) replaceInLiteral(literal string, mask func(string) string) string {
	var value string
	if json.Unmarshal([]byte(literal), &value) != nil {
		return literal
	}
	hidden := v.Replace(value, mask)
	if hidden == value {
		return literal
	}
	written, err := json.Marshal(hidden)
	if err != nil {
		return literal
	}
	return string(written)
}

// span is a part of a text, from start up to end.
type span struct{ start, end int }

// find returns the parts of text that hold a value, in order, with those
// that overlap or touch joined.
func (v Values) find(text string) []span {
	if len(v.texts) == 0 {
		return nil
	}
	var found []span
	written := reading{text: lower(text)}
	readings := []reading{written}
	if written.has(`\`) {
		readings = append(readings, written.decode(`\`, jsonEscape))
	}
	for _, r := range readings {
		found = v.findIn(r, found)
		if r.has("%") {
			found = v.findIn(r.decode("%", percentEscape), found)
		}
		if v.spaced && r.has("+") {
			found = v.findIn(r.decode("%+", percentEscape), found)
		}
	}
	slices.SortFunc(found, func(a, b span) int { return a.start - b.start })
	joined := found[:0]
	for _, s := range found {
		if last := len(joined) - 1; last >= 0 && s.start <= joined[last].end {
			joined[last].end = max(joined[last].end, s.end)
		} else {
			joined = append(joined, s)
		}
	}
	return joined
}

// findIn adds to found the parts that hold a value in one reading of a text,
// the matches that overlap included. A value can come from the browser and be
// any length, so no expression is made from one.
func (v Values) findIn(r reading, found []span) []span {
	for _, value := range v.texts {
		if !strings.Contains(r.text, value) {
			continue
		}
		// A match can start again one repeat later, so the end moves on by
		// one repeat for as long as the text does.
		repeat := strings.Index((value + value)[1:], value) + 1
		last := value[len(value)-repeat:]
		for from := 0; ; {
			i := strings.Index(r.text[from:], value)
			if i < 0 {
				break
			}
			start := from + i
			end := start + len(value)
			for strings.HasPrefix(r.text[end:], last) {
				end += repeat
			}
			from = end - len(value) + 1
			found = append(found, span{r.place(start), r.place(end)})
		}
	}
	return found
}

// reading is a text in lower case, as written or with its escapes decoded.
type reading struct {
	text string
	// escapes are the escapes decoded, in order.
	escapes []escape
}

// escape is where a decoded escape ends, in the reading and in the text as
// written.
type escape struct{ decoded, written int }

func (r reading) has(s string) bool { return strings.Contains(r.text, s) }

// place gives where in the text as written the place i of the reading is.
func (r reading) place(i int) int {
	n := sort.Search(len(r.escapes), func(n int) bool {
		return r.escapes[n].decoded > i
	})
	if n == 0 {
		return i
	}
	last := r.escapes[n-1]
	return last.written + i - last.decoded
}

// decode returns the reading with its escapes decoded. An escape starts with
// one of the characters in marks, and read gives what the one at the start of
// a text stands for and its length, or a length of 0 where it is not one.
func (r reading) decode(marks string, read func(string) (string, int)) reading {
	var b strings.Builder
	b.Grow(len(r.text))
	var out reading
	for from := 0; from < len(r.text); {
		i := strings.IndexAny(r.text[from:], marks)
		if i < 0 {
			b.WriteString(r.text[from:])
			break
		}
		b.WriteString(r.text[from : from+i])
		from += i
		value, length := read(r.text[from:])
		if length == 0 {
			b.WriteByte(r.text[from])
			from++
			continue
		}
		b.WriteString(lower(value))
		from += length
		out.escapes = append(out.escapes, escape{b.Len(), r.place(from)})
	}
	out.text = b.String()
	return out
}

// jsonEscape reads the JSON escape at the start of s, in lower case.
func jsonEscape(s string) (string, int) {
	if len(s) < 2 {
		return "", 0
	}
	switch s[1] {
	case '"', '\\', '/':
		return s[1:2], 2
	case 'b':
		return "\b", 2
	case 'f':
		return "\f", 2
	case 'n':
		return "\n", 2
	case 'r':
		return "\r", 2
	case 't':
		return "\t", 2
	}
	first, ok := unicodeEscape(s)
	if !ok {
		return "", 0
	}
	if utf16.IsSurrogate(first) {
		if second, ok := unicodeEscape(s[6:]); ok {
			return string(utf16.DecodeRune(first, second)), 12
		}
	}
	return string(first), 6
}

// unicodeEscape reads the \u escape at the start of s.
func unicodeEscape(s string) (rune, bool) {
	if len(s) < 6 || s[:2] != `\u` {
		return 0, false
	}
	n, err := strconv.ParseUint(s[2:6], 16, 16)
	return rune(n), err == nil
}

// percentEscape reads the percent-encoded byte at the start of s, or the '+'
// a form writes for a space.
func percentEscape(s string) (string, int) {
	if s[0] == '+' {
		return " ", 1
	}
	if len(s) < 3 {
		return "", 0
	}
	n, err := strconv.ParseUint(s[1:3], 16, 8)
	if err != nil {
		return "", 0
	}
	return string([]byte{byte(n)}), 3
}

// lower returns s with its ASCII letters in lower case, so that every
// character keeps its place.
func lower(s string) string {
	for i := 0; i < len(s); i++ {
		if 'A' <= s[i] && s[i] <= 'Z' {
			b := []byte(s)
			for ; i < len(b); i++ {
				if 'A' <= b[i] && b[i] <= 'Z' {
					b[i] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}
