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

package common_go

// A license key never appears in full in a log entry or an error message.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/logging.md#license-keys

import (
	"errors"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// licenseKeyVisible is how many of a license key's last characters a message
// may show.
const licenseKeyVisible = 4

// licenseKeyMask replaces each hidden character of a license key.
const licenseKeyMask = "*"

// licenseKeyParameters are the query parameters, compared without regard to
// case, whose values are license keys.
var licenseKeyParameters = map[string]bool{
	"licensekeys": true,
	"licensekey":  true,
	"license":     true,
}

// licenseKeySeparator separates several license keys in one parameter.
const licenseKeySeparator = "|"

// plainSeparators decodes a licenseKeySeparator.
var plainSeparators = strings.NewReplacer("%7C", licenseKeySeparator, "%7c", licenseKeySeparator)

// MaskLicenseKey returns key with every character before its last 4 replaced
// by '*', so two keys can be told apart but neither can be used. A key of 4
// characters or fewer is replaced in full.
func MaskLicenseKey(key string) string {
	r := []rune(key)
	hidden := len(r)
	if hidden > licenseKeyVisible {
		hidden -= licenseKeyVisible
	}
	return strings.Repeat(licenseKeyMask, hidden) + string(r[hidden:])
}

// LicenseKeysInURL returns the license keys in rawURL's query, being the
// values of its LicenseKeys, LicenseKey and License parameters, split where
// one holds several separated by '|'. The query is read by splitting it, so
// the keys of a URL that cannot be parsed are found too.
// A key is returned decoded, and also as it is written where the two differ.
func LicenseKeysInURL(rawURL string) []string {
	start := strings.IndexByte(rawURL, '?')
	if start < 0 {
		return nil
	}
	query := rawURL[start+1:]
	if end := strings.IndexByte(query, '#'); end >= 0 {
		query = query[:end]
	}
	var keys []string
	for _, pair := range strings.Split(query, "&") {
		name, value, found := strings.Cut(pair, "=")
		if !found || !licenseKeyParameters[strings.ToLower(unescape(name))] {
			continue
		}
		for _, written := range strings.Split(plainSeparators.Replace(value), licenseKeySeparator) {
			key := unescape(written)
			if key != "" {
				keys = append(keys, key)
			}
			if written != key {
				keys = append(keys, written)
			}
		}
	}
	return keys
}

// licenseKeyInText matches a LicenseKeys, LicenseKey or License parameter,
// in any case and with its '=' written as it is or encoded, and its value up
// to the end of a query value or of a quoted address.
var licenseKeyInText = regexp.MustCompile(`(?i)license(?:keys?)?(?:=|%3D)([^&\s"'#<>\\]*)`)

// licenseKeysInText returns the license keys named by a LicenseKeys,
// LicenseKey or License parameter anywhere in text, such as an error message
// that quotes an address which cannot be parsed. Each value is returned both
// as it is written and decoded, and split where it holds several keys
// separated by '|', so a key is found however it is escaped.
func licenseKeysInText(text string) []string {
	var keys []string
	for _, match := range licenseKeyInText.FindAllStringSubmatch(text, -1) {
		written := match[1]
		for _, value := range []string{written, unescape(written)} {
			for _, key := range strings.Split(value, licenseKeySeparator) {
				if key != "" {
					keys = append(keys, key)
				}
			}
		}
	}
	return keys
}

// MaskLicenseKeysIn returns text, such as a URL or an error message, with
// every occurrence of each key masked by MaskLicenseKey, both as the key is
// written and as it is encoded in a URL. Longer keys are masked first, so a
// key that holds another is masked whole.
func MaskLicenseKeysIn(text string, keys []string) string {
	for _, key := range longestFirst(keys) {
		text = strings.ReplaceAll(text, key, maskWritten(key))
		if encoded := url.QueryEscape(key); encoded != key {
			text = strings.ReplaceAll(text, encoded, maskWritten(encoded))
		}
	}
	return text
}

// maskWritten returns key with its characters masked.
func maskWritten(key string) string {
	if utf8.RuneCountInString(unescape(key)) <= licenseKeyVisible {
		return strings.Repeat(licenseKeyMask, utf8.RuneCountInString(key))
	}
	return MaskLicenseKey(key)
}

// MaskLicenseKeysInError returns err with no key in its message. Each URL it
// names through a *url.Error, which is how net/http reports a request it
// could not make or a URL it could not parse, is masked in place, so the
// error keeps its type. An error whose message still holds a key is returned
// as a new error carrying only the masked message.
func MaskLicenseKeysInError(err error, keys []string) error {
	if err == nil || len(keys) == 0 {
		return err
	}
	var urlErr *url.Error
	for next := err; errors.As(next, &urlErr); next = urlErr.Err {
		urlErr.URL = MaskLicenseKeysIn(urlErr.URL, keys)
	}
	text := err.Error()
	if masked := MaskLicenseKeysIn(text, keys); masked != text {
		return errors.New(masked)
	}
	return err
}

// shortLicenseKeyCharacters is the longest short license key.
const shortLicenseKeyCharacters = 4

// isShortLicenseKey reports whether key is a short license key.
func isShortLicenseKey(key string) bool {
	return utf8.RuneCountInString(key) <= shortLicenseKeyCharacters
}

// maxErrorText is the length in bytes of the longest address that a message
// gives whole.
const maxErrorText = 8 << 10

// startOf returns a text of up to maxErrorText bytes as it is. It gives the
// start of a longer text, with license keys masked, and "..." after it. The
// start goes up to the last "&", "?", or key separator in the first
// maxErrorText bytes, or has all of them where there is none.
func startOf(text string, keys []string) string {
	if len(text) <= maxErrorText {
		return text
	}
	window := 4 * maxErrorText
	for _, key := range keys {
		if 4*maxErrorText+len(key) > window {
			window = 4*maxErrorText + len(key)
		}
	}
	if len(text) > window {
		text = text[:window]
	}
	text = MaskLicenseKeysIn(text, keys)
	if len(text) > maxErrorText {
		text = text[:maxErrorText]
	}
	last := -1
	for _, separator := range []string{"&", "?", "|", "%7C", "%7c"} {
		if at := strings.LastIndex(text, separator); at > last {
			last = at
		}
	}
	if last >= 0 {
		text = text[:last]
	}
	return maskOwnKeys(strings.ToValidUTF8(text, "")) + "..."
}

// maskOwnKeys returns text with the license keys it names masked.
func maskOwnKeys(text string) string {
	found := append(licenseKeysInText(text), LicenseKeysInURL(text)...)
	text = maskKeyParameters(text)
	var long []string
	for _, key := range found {
		if !isShortLicenseKey(key) {
			long = append(long, key)
		}
	}
	text = MaskLicenseKeysIn(text, long)
	for _, key := range LicenseKeysInURL(text) {
		if isShortLicenseKey(key) {
			text = MaskLicenseKeysIn(text, []string{key})
		}
	}
	return text
}

// shownAddress returns address as a message gives it, with license keys
// masked, and keys with those of address added. An address longer than
// maxErrorText is given by startOf, and adds no keys.
func shownAddress(address string, keys []string) (string, []string) {
	if len(address) > maxErrorText {
		return startOf(address, keys), keys
	}
	keys = append(keys[:len(keys):len(keys)], LicenseKeysInURL(address)...)
	return MaskLicenseKeysIn(address, keys), keys
}

// requestError returns err with license keys masked. Each address it names is
// given by startOf, and so is a message of more than twice maxErrorText.
func requestError(err error, keys []string) error {
	var urlErr *url.Error
	for next := err; errors.As(next, &urlErr); next = urlErr.Err {
		urlErr.URL = startOf(urlErr.URL, keys)
	}
	if text := err.Error(); len(text) > 2*maxErrorText {
		err = errors.New(startOf(text, keys))
	}
	found := licenseKeysInText(err.Error())
	for next := err; errors.As(next, &urlErr); next = urlErr.Err {
		found = append(found, LicenseKeysInURL(urlErr.URL)...)
		urlErr.URL = maskKeyParameters(urlErr.URL)
		for _, key := range LicenseKeysInURL(urlErr.URL) {
			if isShortLicenseKey(key) {
				urlErr.URL = MaskLicenseKeysIn(urlErr.URL, []string{key})
			}
		}
	}
	text := err.Error()
	if masked := maskKeyParameters(text); masked != text {
		err = errors.New(masked)
	}
	all := append([]string(nil), keys...)
	for _, key := range found {
		if !isShortLicenseKey(key) {
			all = append(all, key)
		}
	}
	return MaskLicenseKeysInError(err, all)
}

// separatorInText matches a licenseKeySeparator.
var separatorInText = regexp.MustCompile(`(?i)\||%7C`)

// maskKeyParameters returns text with license keys masked.
func maskKeyParameters(text string) string {
	return licenseKeyInText.ReplaceAllStringFunc(text, func(parameter string) string {
		value := licenseKeyInText.FindStringSubmatch(parameter)[1]
		separators := append(separatorInText.FindAllString(value, -1), "")
		var masked strings.Builder
		masked.WriteString(strings.TrimSuffix(parameter, value))
		for i, key := range separatorInText.Split(value, -1) {
			if decoded := unescape(key); isShortLicenseKey(decoded) {
				key = MaskLicenseKey(decoded)
			}
			masked.WriteString(key)
			masked.WriteString(separators[i])
		}
		return masked.String()
	})
}

// unescape decodes a query component, or returns it as it is when it is not
// valid encoding.
func unescape(s string) string {
	if decoded, err := url.QueryUnescape(s); err == nil {
		return decoded
	}
	return s
}

// longestFirst returns the keys that are not empty, longest first.
func longestFirst(keys []string) []string {
	sorted := make([]string, 0, len(keys))
	for _, key := range keys {
		if key != "" {
			sorted = append(sorted, key)
		}
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		return len(sorted[i]) > len(sorted[j])
	})
	return sorted
}
