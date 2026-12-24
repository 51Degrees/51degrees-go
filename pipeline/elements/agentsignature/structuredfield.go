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

// RFC 8941 Structured Field Values, being the items, parameters, inner lists
// and dictionaries the three signature headers are written in, a parser that
// refuses anything the standard does not allow, and the strict serialization
// RFC 9421 builds the signature base from. Every character the standard
// allows is ASCII, so the parser works on bytes and refuses any other byte.
// See https://www.rfc-editor.org/rfc/rfc8941.html

import (
	"bytes"
	"encoding/base64"
	"strconv"
	"strings"
)

// sfToken is a token, kept apart from a string because the two serialize
// differently.
type sfToken string

// sfDecimal is a decimal held as a whole number of thousandths, because the
// standard allows at most three digits after the point, so it is held
// exactly.
type sfDecimal int64

// sfParameter is a parameter name and its value, which is an int64, an
// sfDecimal, a string, an sfToken, a []byte or a bool.
type sfParameter struct {
	name  string
	value any
}

// sfItem is a bare item with its parameters, in the order they were written.
type sfItem struct {
	value      any
	parameters []sfParameter
}

// sfMember is a dictionary member, being an item, or an inner list where
// isList is true.
type sfMember struct {
	isList     bool
	item       sfItem
	items      []sfItem
	parameters []sfParameter
}

// sfDictionary holds its members in the order they were written.
type sfDictionary struct {
	keys    []string
	members map[string]*sfMember
}

// get gives the member with the key, or nil.
func (d *sfDictionary) get(key string) *sfMember { return d.members[key] }

// add adds a member. A repeated key keeps its first position and takes the
// last value, as RFC 8941 section 4.2.2 step 5 says.
func (d *sfDictionary) add(key string, m *sfMember) {
	if _, ok := d.members[key]; !ok {
		d.keys = append(d.keys, key)
	}
	d.members[key] = m
}

// parameter gives the value of the named parameter, and whether it is there.
func parameter(parameters []sfParameter, name string) (any, bool) {
	for _, p := range parameters {
		if p.name == name {
			return p.value, true
		}
	}
	return nil, false
}

// stringParameter gives the named parameter where it is a String. RFC 9421
// section 2.3 makes keyid, alg, nonce and tag String values, and section
// 2.1.2 makes a component's key one, so a Token there is not read.
// See https://www.rfc-editor.org/rfc/rfc9421#section-2.3
// and https://www.rfc-editor.org/rfc/rfc9421#section-2.1.2
func stringParameter(parameters []sfParameter, name string) (string, bool) {
	v, _ := parameter(parameters, name)
	t, ok := v.(string)
	return t, ok
}

// stringOrTokenParameter gives the named parameter as text, where it is a
// String or a Token. The Signature-Agent member's type is read this way, as
// the Web Bot Auth examples write it as a Token.
func stringOrTokenParameter(parameters []sfParameter, name string) (string, bool) {
	v, _ := parameter(parameters, name)
	switch t := v.(type) {
	case string:
		return t, true
	case sfToken:
		return string(t), true
	}
	return "", false
}

// integerParameter gives the named parameter where it is an integer.
func integerParameter(parameters []sfParameter, name string) (int64, bool) {
	v, _ := parameter(parameters, name)
	i, ok := v.(int64)
	return i, ok
}

// asString gives the item's value where it is a string.
func (i sfItem) asString() (string, bool) {
	s, ok := i.value.(string)
	return s, ok
}

// parseDictionary parses a field value as a dictionary. An empty field value
// is an empty dictionary. It gives false for anything RFC 8941 does not
// allow.
func parseDictionary(input string) (*sfDictionary, bool) {
	p := sfParser{text: input}
	d := &sfDictionary{members: map[string]*sfMember{}}
	p.skipSpaces()
	for !p.atEnd() {
		key, ok := p.key()
		if !ok {
			return nil, false
		}
		var member *sfMember
		if p.peek() == '=' {
			p.pos++
			if member, ok = p.memberValue(); !ok {
				return nil, false
			}
		} else {
			// A member written without a value is the boolean true with
			// whatever parameters follow it.
			params, ok := p.parameters()
			if !ok {
				return nil, false
			}
			member = &sfMember{item: sfItem{value: true, parameters: params}}
		}
		d.add(key, member)
		p.skipOptionalWhitespace()
		if p.atEnd() {
			break
		}
		if p.peek() != ',' {
			return nil, false
		}
		p.pos++
		p.skipOptionalWhitespace()
		// RFC 8941 forbids a trailing comma.
		if p.atEnd() {
			return nil, false
		}
	}
	return d, true
}

// parseItem parses a field value as a single item, with nothing before or
// after it but spaces.
func parseItem(input string) (sfItem, bool) {
	p := sfParser{text: input}
	p.skipSpaces()
	item, ok := p.item()
	if !ok {
		return sfItem{}, false
	}
	p.skipSpaces()
	if !p.atEnd() {
		return sfItem{}, false
	}
	return item, true
}

// serializeMember gives the strict serialization of a dictionary member, as
// RFC 8941 section 4.1 writes it.
func serializeMember(m *sfMember) string {
	var b strings.Builder
	if m.isList {
		appendInnerList(&b, m.items, m.parameters)
	} else {
		appendItem(&b, m.item)
	}
	return b.String()
}

// serializeItem gives the strict serialization of an item.
func serializeItem(i sfItem) string {
	var b strings.Builder
	appendItem(&b, i)
	return b.String()
}

func appendItem(b *strings.Builder, i sfItem) {
	appendBareItem(b, i.value)
	appendParameters(b, i.parameters)
}

func appendInnerList(b *strings.Builder, items []sfItem, params []sfParameter) {
	b.WriteByte('(')
	for n, item := range items {
		if n > 0 {
			b.WriteByte(' ')
		}
		appendItem(b, item)
	}
	b.WriteByte(')')
	appendParameters(b, params)
}

func appendParameters(b *strings.Builder, params []sfParameter) {
	for _, p := range params {
		b.WriteByte(';')
		b.WriteString(p.name)
		if v, ok := p.value.(bool); ok && v {
			continue
		}
		b.WriteByte('=')
		appendBareItem(b, p.value)
	}
}

func appendBareItem(b *strings.Builder, value any) {
	switch v := value.(type) {
	case int64:
		b.WriteString(strconv.FormatInt(v, 10))
	case sfDecimal:
		appendDecimal(b, int64(v))
	case string:
		b.WriteByte('"')
		for i := 0; i < len(v); i++ {
			if v[i] == '"' || v[i] == '\\' {
				b.WriteByte('\\')
			}
			b.WriteByte(v[i])
		}
		b.WriteByte('"')
	case sfToken:
		// The parser builds a token only from characters the token grammar
		// allows, so it goes out as it came in.
		b.WriteString(string(v))
	case []byte:
		b.WriteByte(':')
		b.WriteString(base64.StdEncoding.EncodeToString(v))
		b.WriteByte(':')
	case bool:
		if v {
			b.WriteString("?1")
		} else {
			b.WriteString("?0")
		}
	}
}

// appendDecimal writes a decimal with at least one digit after the point and
// no trailing zeros, as RFC 8941 section 4.1.5 writes it.
func appendDecimal(b *strings.Builder, thousandths int64) {
	magnitude := thousandths
	if thousandths < 0 {
		b.WriteByte('-')
		magnitude = -thousandths
	}
	b.WriteString(strconv.FormatInt(magnitude/1000, 10))
	b.WriteByte('.')
	fraction := strings.TrimRight(strconv.FormatInt(1000+magnitude%1000, 10)[1:], "0")
	if fraction == "" {
		fraction = "0"
	}
	b.WriteString(fraction)
}

// The limits RFC 8941 section 4.2.4 sets on a number.
const (
	maximumIntegerDigits         = 15
	maximumDecimalCharacters     = 16
	maximumDecimalIntegerDigits  = 12
	maximumDecimalFractionDigits = 3
)

// sfParser is a cursor over the bytes of a field value.
type sfParser struct {
	text string
	pos  int
}

func (p *sfParser) atEnd() bool { return p.pos >= len(p.text) }

// peek gives the byte at the cursor, or 0 at the end, which no rule accepts.
func (p *sfParser) peek() byte {
	if p.atEnd() {
		return 0
	}
	return p.text[p.pos]
}

func (p *sfParser) skipSpaces() {
	for p.peek() == ' ' {
		p.pos++
	}
}

func (p *sfParser) skipOptionalWhitespace() {
	for c := p.peek(); c == ' ' || c == '\t'; c = p.peek() {
		p.pos++
	}
}

func (p *sfParser) memberValue() (*sfMember, bool) {
	if p.peek() == '(' {
		items, ok := p.innerList()
		if !ok {
			return nil, false
		}
		params, ok := p.parameters()
		if !ok {
			return nil, false
		}
		return &sfMember{isList: true, items: items, parameters: params}, true
	}
	item, ok := p.item()
	if !ok {
		return nil, false
	}
	return &sfMember{item: item}, true
}

func (p *sfParser) innerList() ([]sfItem, bool) {
	if p.peek() != '(' {
		return nil, false
	}
	p.pos++
	items := []sfItem{}
	for {
		p.skipSpaces()
		if p.atEnd() {
			// The closing bracket is missing.
			return nil, false
		}
		if p.peek() == ')' {
			p.pos++
			return items, true
		}
		item, ok := p.item()
		if !ok {
			return nil, false
		}
		items = append(items, item)
		if c := p.peek(); !p.atEnd() && c != ' ' && c != ')' {
			return nil, false
		}
	}
}

func (p *sfParser) item() (sfItem, bool) {
	value, ok := p.bareItem()
	if !ok {
		return sfItem{}, false
	}
	params, ok := p.parameters()
	if !ok {
		return sfItem{}, false
	}
	return sfItem{value: value, parameters: params}, true
}

func (p *sfParser) parameters() ([]sfParameter, bool) {
	var params []sfParameter
	// index finds a repeated name in one lookup, so reading the parameters
	// takes time in proportion to their number.
	var index map[string]int
	for p.peek() == ';' {
		p.pos++
		p.skipSpaces()
		name, ok := p.key()
		if !ok {
			return nil, false
		}
		var value any = true
		if p.peek() == '=' {
			p.pos++
			if value, ok = p.bareItem(); !ok {
				return nil, false
			}
		}
		// RFC 8941 section 4.2.3.2 step 7 overwrites a repeated parameter
		// in its original position, so the last one written wins.
		if index == nil {
			index = make(map[string]int)
		}
		if i, ok := index[name]; ok {
			params[i].value = value
			continue
		}
		index[name] = len(params)
		params = append(params, sfParameter{name: name, value: value})
	}
	return params, true
}

func isLower(c byte) bool { return c >= 'a' && c <= 'z' }
func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isAlpha(c byte) bool { return isLower(c) || (c >= 'A' && c <= 'Z') }

func (p *sfParser) key() (string, bool) {
	if p.atEnd() {
		return "", false
	}
	if c := p.peek(); !isLower(c) && c != '*' {
		return "", false
	}
	start := p.pos
	p.pos++
	for !p.atEnd() {
		c := p.peek()
		if isLower(c) || isDigit(c) || c == '_' || c == '-' || c == '.' || c == '*' {
			p.pos++
		} else {
			break
		}
	}
	return p.text[start:p.pos], true
}

func (p *sfParser) bareItem() (any, bool) {
	if p.atEnd() {
		return nil, false
	}
	switch c := p.peek(); {
	case c == '"':
		return p.str()
	case c == ':':
		return p.byteSequence()
	case c == '?':
		return p.boolean()
	case c == '-' || isDigit(c):
		return p.number()
	case isAlpha(c) || c == '*':
		return p.token(), true
	}
	return nil, false
}

func (p *sfParser) str() (any, bool) {
	// Skip the opening quote.
	p.pos++
	var b strings.Builder
	for !p.atEnd() {
		c := p.peek()
		p.pos++
		switch {
		case c == '\\':
			if p.atEnd() {
				return nil, false
			}
			escaped := p.peek()
			p.pos++
			if escaped != '"' && escaped != '\\' {
				return nil, false
			}
			b.WriteByte(escaped)
		case c == '"':
			return b.String(), true
		case c >= 0x20 && c <= 0x7e:
			b.WriteByte(c)
		default:
			return nil, false
		}
	}
	// The closing quote is missing.
	return nil, false
}

func (p *sfParser) byteSequence() (any, bool) {
	// Skip the opening colon.
	p.pos++
	start := p.pos
	for {
		if p.atEnd() {
			return nil, false
		}
		c := p.peek()
		if c == ':' {
			break
		}
		// RFC 8941 section 4.2.7 allows only the base64 alphabet between
		// the colons.
		if isAlpha(c) || isDigit(c) || c == '+' || c == '/' || c == '=' {
			p.pos++
			continue
		}
		return nil, false
	}
	encoded := p.text[start:p.pos]
	// Skip the closing colon.
	p.pos++
	// RFC 8941 section 4.2.7 says a parser should not fail when the padding
	// is absent, so it is put back before decoding.
	decoded, ok := decodeStandardPaddingOptional(encoded)
	if !ok {
		return nil, false
	}
	return decoded, true
}

func (p *sfParser) boolean() (any, bool) {
	// Skip the question mark.
	p.pos++
	switch p.peek() {
	case '0':
		p.pos++
		return false, true
	case '1':
		p.pos++
		return true, true
	}
	return nil, false
}

func (p *sfParser) number() (any, bool) {
	start := p.pos
	negative := p.peek() == '-'
	if negative {
		p.pos++
	}
	// A number needs at least one digit, so a lone minus sign is not one.
	if p.atEnd() || !isDigit(p.peek()) {
		return nil, false
	}
	integerDigits, fractionDigits, length, point := 0, 0, 0, -1
	for !p.atEnd() {
		c := p.peek()
		if isDigit(c) {
			if point >= 0 {
				fractionDigits++
			} else {
				integerDigits++
			}
		} else if c == '.' && point < 0 {
			if integerDigits > maximumDecimalIntegerDigits {
				return nil, false
			}
			point = p.pos
		} else {
			break
		}
		length++
		p.pos++
		limit := maximumIntegerDigits
		if point >= 0 {
			limit = maximumDecimalCharacters
		}
		if length > limit {
			return nil, false
		}
	}
	digitsStart := start
	if negative {
		digitsStart++
	}
	sign := int64(1)
	if negative {
		sign = -1
	}
	if point < 0 {
		magnitude, err := strconv.ParseInt(p.text[digitsStart:p.pos], 10, 64)
		if err != nil {
			return nil, false
		}
		return sign * magnitude, true
	}
	// A decimal has between one and three digits after the point.
	if fractionDigits < 1 || fractionDigits > maximumDecimalFractionDigits {
		return nil, false
	}
	whole, err := strconv.ParseInt(p.text[digitsStart:point], 10, 64)
	if err != nil {
		return nil, false
	}
	fraction, err := strconv.ParseInt(p.text[point+1:p.pos], 10, 64)
	if err != nil {
		return nil, false
	}
	scale := int64(1)
	for i := fractionDigits; i < maximumDecimalFractionDigits; i++ {
		scale *= 10
	}
	return sfDecimal(sign * (whole*1000 + fraction*scale)), true
}

func (p *sfParser) token() any {
	start := p.pos
	p.pos++
	for !p.atEnd() {
		c := p.peek()
		if isAlpha(c) || isDigit(c) || strings.IndexByte("!#$%&'*+-.^_`|~:/", c) >= 0 {
			p.pos++
		} else {
			break
		}
	}
	return sfToken(p.text[start:p.pos])
}

// decodeStandardPaddingOptional decodes standard base64 whose padding may be
// left off. A length that leaves one character over cannot be base64.
func decodeStandardPaddingOptional(text string) ([]byte, bool) {
	switch len(text) % 4 {
	case 1:
		return nil, false
	case 2:
		text += "=="
	case 3:
		text += "="
	}
	return decodeStandard(text)
}

// decodeStandard decodes standard base64 that carries its padding, and
// accepts unused bits in the last character, as the .NET decoder does, so
// both read the same values.
func decodeStandard(text string) ([]byte, bool) {
	if len(text)%4 != 0 {
		return nil, false
	}
	// Padding is only allowed at the end.
	trimmed := strings.TrimRight(text, "=")
	if len(text)-len(trimmed) > 2 || strings.Contains(trimmed, "=") {
		return nil, false
	}
	out, err := base64.StdEncoding.WithPadding(base64.NoPadding).DecodeString(trimmed)
	if err != nil {
		return nil, false
	}
	return out, true
}

// decodeURLSafe decodes URL safe base64, padded or not, as the members of a
// JSON Web Key are written.
func decodeURLSafe(text string) ([]byte, bool) {
	standard := strings.NewReplacer("-", "+", "_", "/").Replace(text)
	return decodeStandardPaddingOptional(standard)
}

// encodeURLSafe encodes as URL safe base64 with no padding, the form a JSON
// Web Key thumbprint takes.
func encodeURLSafe(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// asciiBytes gives the bytes a signature is checked over. RFC 9421 builds the
// base as ASCII, so a character outside ASCII becomes '?', as it does in the
// .NET package.
func asciiBytes(text string) []byte {
	var b bytes.Buffer
	for _, r := range text {
		if r < 0x80 {
			b.WriteByte(byte(r))
		} else {
			b.WriteByte('?')
		}
	}
	return b.Bytes()
}
