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

// Package hiding finds a License Key, or another value it is given, in a text,
// however the text writes it.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/human-confidence.md
package hiding

import (
	"encoding/json"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Values are the values to hide. Each is found in any letter case of ASCII,
// as written, percent-encoded as in a URL or a form, and escaped as in a JSON
// string, whichever of its characters are encoded.
type Values struct {
	// keys are the License Keys, and others the other values, in lower case.
	keys, others []string
	// spaced is set where a value has a space, which a form writes as '+'.
	spaced bool
}

// New returns the License Keys to hide, leaving out any that is blank.
func New(keys ...string) Values {
	var out Values
	out.keys, out.spaced = added(nil, false, keys)
	return out
}

// With returns the values with others added that are not a License Key, such as
// a sealed result. v is not changed.
func (v Values) With(others ...string) Values {
	v.others, v.spaced = added(slices.Clip(v.others), v.spaced, others)
	return v
}

// And returns the values with the License Keys of o added. v is not changed.
func (v Values) And(o Values) Values {
	v.keys = append(slices.Clip(v.keys), o.keys...)
	v.spaced = v.spaced || o.spaced
	return v
}

// added returns texts with each value that is not blank, and is not there
// already, added in lower case, and whether any value has a space.
func added(texts []string, spaced bool, values []string) ([]string, bool) {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			if value = lower(value); !slices.Contains(texts, value) {
				texts = append(texts, value)
			}
			spaced = spaced || strings.Contains(value, " ")
		}
	}
	return texts, spaced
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
// came. Text with none of the values is returned as it is.
//
// The License Keys' places are found first, and a match of another value that
// overlaps one is left out.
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
// Replace does, in every string in it, member names included. A number that
// is a value, such as a License Key of digits only, is replaced by a string.
// Everything else keeps every byte. A document with none of the values is
// returned as it is, without being parsed, and Replace is used for a text that
// is not JSON.
func (v Values) ReplaceInJSON(text string, mask func(found string) string) string {
	if len(v.find(text)) == 0 {
		return text
	}
	if !json.Valid([]byte(text)) {
		return v.Replace(text, mask)
	}
	return eachString(text, func(b *strings.Builder, between, literal string) {
		v.writeNumbers(b, between, mask)
		if literal != "" {
			b.WriteString(v.replaceInLiteral(literal, mask))
		}
	})
}

// ReplaceInReasons does what ReplaceInJSON does, but only to the string of a
// member whose name ends with nullreason, in any letter case. Everything else
// keeps every byte, and so does a text that is not JSON.
func (v Values) ReplaceInReasons(text string, mask func(found string) string) string {
	if len(v.find(text)) == 0 || !json.Valid([]byte(text)) {
		return text
	}
	last := ""
	return eachString(text, func(b *strings.Builder, between, literal string) {
		b.WriteString(between)
		if strings.TrimSpace(between) == ":" && isReason(last) {
			b.WriteString(v.replaceInLiteral(literal, mask))
		} else {
			b.WriteString(literal)
		}
		last = literal
	})
}

// isReason reports whether the JSON literal is the name of a member that says
// why there is no value.
func isReason(literal string) bool {
	var name string
	return json.Unmarshal([]byte(literal), &name) == nil &&
		strings.HasSuffix(lower(name), "nullreason")
}

// eachString returns what write makes of a JSON document. It is called for each
// string in the document, with the text between the last one and it, and at the
// end with the text left and no string.
func eachString(text string, write func(b *strings.Builder, between, literal string)) string {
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
		write(&b, text[from:start], text[start:end])
		from = end
	}
	write(&b, text[from:], "")
	return b.String()
}

// writeNumbers writes the part of a JSON document between two strings, with
// each number that is a value replaced by a string.
func (v Values) writeNumbers(b *strings.Builder, text string, mask func(string) string) {
	const number = "+-.0123456789Ee"
	for text != "" {
		start := strings.IndexAny(text, "-0123456789")
		if start < 0 {
			break
		}
		end := start
		for end < len(text) && strings.IndexByte(number, text[end]) >= 0 {
			end++
		}
		b.WriteString(text[:start])
		if found := text[start:end]; slices.Contains(v.keys, lower(found)) ||
			slices.Contains(v.others, lower(found)) {
			hidden, _ := json.Marshal(mask(found))
			b.Write(hidden)
		} else {
			b.WriteString(found)
		}
		text = text[end:]
	}
	b.WriteString(text)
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

// overlapsAny reports whether the span overlaps one of others, which are in
// order and apart.
func (s span) overlapsAny(others []span) bool {
	i := sort.Search(len(others), func(i int) bool {
		return others[i].end > s.start
	})
	return i < len(others) && others[i].start < s.end
}

// find returns the parts of text that hold a value, in order. License Keys
// that overlap or touch are joined, and so are other values, but never the one
// with the other.
func (v Values) find(text string) []span {
	if len(v.keys) == 0 && len(v.others) == 0 {
		return nil
	}
	readings := v.readings(text)
	keys := findIn(readings, v.keys, nil)
	found := append(findIn(readings, v.others, keys), keys...)
	slices.SortFunc(found, func(a, b span) int { return a.start - b.start })
	return found
}

// readings returns the text as written, and with its escapes decoded in each
// way that it can be read. One in which nothing was decoded is the same as the
// one it came from, and is left out.
func (v Values) readings(text string) []reading {
	written := reading{text: lower(text)}
	readings := []reading{written}
	// The second time is for JSON quoted in a JSON string.
	for range 2 {
		if last := readings[len(readings)-1]; last.has(`\`) {
			if r := last.decode(`\`, jsonEscape); len(r.escapes) > 0 {
				readings = append(readings, r)
			}
		}
	}
	for _, r := range readings {
		if r.has("%") {
			if d := r.decode("%", percentEscape); len(d.escapes) > 0 {
				readings = append(readings, d)
			}
		}
		if v.spaced && r.has("+") {
			readings = append(readings, r.decode("%+", percentEscape))
		}
	}
	return readings
}

// join sorts the spans and joins those that overlap or touch.
func join(found []span) []span {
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

// findIn returns the parts that hold one of values in the readings of a text,
// in order and apart, but none that overlaps one of keys. Matches that overlap
// or touch are joined.
func findIn(readings []reading, values []string, keys []span) []span {
	var found []span
	longest := 0
	for _, r := range readings {
		longest = max(longest, len(r.text))
	}
	for _, value := range values {
		if len(value) > longest {
			continue
		}
		m := newMatcher(value)
		for _, r := range readings {
			before := len(found)
			for i, matched := 0, 0; i < len(r.text); i++ {
				if matched = m.next(matched, r.text[i]); matched < len(value) {
					continue
				}
				match := span{r.place(i + 1 - matched), r.place(i + 1)}
				if !match.overlapsAny(keys) {
					// The matches of one value in one reading are in order.
					if last := len(found) - 1; last >= before && match.start <= found[last].end {
						found[last].end = match.end
					} else {
						found = append(found, match)
					}
				}
				matched = m.shorter[matched-1]
			}
			if before > 0 && len(found) > before {
				found = join(found)
			}
		}
	}
	return found
}

// matcher finds one value in a text.
type matcher struct {
	value string
	// shorter is, for each part match, the longest shorter one that ends at the
	// same place.
	shorter []int
}

func newMatcher(value string) *matcher {
	m := &matcher{value: value, shorter: make([]int, len(value))}
	for i, matched := 1, 0; i < len(value); i++ {
		matched = m.next(matched, value[i])
		m.shorter[i] = matched
	}
	return m
}

// next gives how much of the value matches once c is read, where matched of it
// did before.
func (m *matcher) next(matched int, c byte) int {
	for matched > 0 && m.value[matched] != c {
		matched = m.shorter[matched-1]
	}
	if m.value[matched] == c {
		matched++
	}
	return matched
}

// reading is a text in lower case, as written or with its escapes decoded.
type reading struct {
	text string
	// from is the reading this one was decoded from, or nil for the text as
	// written.
	from *reading
	// escapes are the escapes decoded, in order.
	escapes []escape
}

// escape is where a decoded escape ends, in the reading and in the one it was
// decoded from.
type escape struct{ decoded, written int }

func (r reading) has(s string) bool { return strings.Contains(r.text, s) }

// place gives where in the text as written the place i of the reading is.
func (r reading) place(i int) int {
	if r.from == nil {
		return i
	}
	n := sort.Search(len(r.escapes), func(n int) bool {
		return r.escapes[n].decoded > i
	})
	if n > 0 {
		last := r.escapes[n-1]
		i += last.written - last.decoded
	}
	return r.from.place(i)
}

// decode returns the reading with its escapes decoded. An escape starts with
// one of the characters in marks, and read gives what the one at the start of
// a text stands for and its length, or a length of 0 where it is not one.
func (r reading) decode(marks string, read func(string) (string, int)) reading {
	var b strings.Builder
	b.Grow(len(r.text))
	out := reading{from: &r}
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
		out.escapes = append(out.escapes, escape{b.Len(), from})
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
			if pair := utf16.DecodeRune(first, second); pair != utf8.RuneError {
				return string(pair), 12
			}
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
