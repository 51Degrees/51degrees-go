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

package dataupdate

// The form of a license key in a message.
// See https://github.com/51Degrees/specifications/blob/ab2583952/pipeline-specification/features/logging.md?plain=1#L18-L37

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// licenseKeyInText matches a license key parameter.
var licenseKeyInText = regexp.MustCompile(`(?i)license(?:keys?)?(?:=|%3D)([^&\s"'#<>\\]*)`)

// licenseKeysInText returns the license keys in text.
func licenseKeysInText(text string) []string {
	var keys []string
	for _, match := range licenseKeyInText.FindAllStringSubmatch(text, -1) {
		written := match[1]
		for _, value := range []string{written, unescape(written)} {
			for _, key := range strings.Split(value, "|") {
				if key != "" {
					keys = append(keys, key)
				}
			}
		}
	}
	return keys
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
	text = core.MaskLicenseKeysIn(text, keys)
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
	found := append(licenseKeysInText(text), core.LicenseKeysInURL(text)...)
	text = maskKeyParameters(text)
	var long []string
	for _, key := range found {
		if !isShortLicenseKey(key) {
			long = append(long, key)
		}
	}
	text = core.MaskLicenseKeysIn(text, long)
	for _, key := range core.LicenseKeysInURL(text) {
		if isShortLicenseKey(key) {
			text = core.MaskLicenseKeysIn(text, []string{key})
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
	keys = append(keys[:len(keys):len(keys)], core.LicenseKeysInURL(address)...)
	return core.MaskLicenseKeysIn(address, keys), keys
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
		found = append(found, core.LicenseKeysInURL(urlErr.URL)...)
		urlErr.URL = maskKeyParameters(urlErr.URL)
		for _, key := range core.LicenseKeysInURL(urlErr.URL) {
			if isShortLicenseKey(key) {
				urlErr.URL = core.MaskLicenseKeysIn(urlErr.URL, []string{key})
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
	return core.MaskLicenseKeysInError(err, all)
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
				key = core.MaskLicenseKey(decoded)
			}
			masked.WriteString(key)
			masked.WriteString(separators[i])
		}
		return masked.String()
	})
}

// unescape decodes a query component.
func unescape(s string) string {
	if decoded, err := url.QueryUnescape(s); err == nil {
		return decoded
	}
	return s
}
