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

package did

// Ports FodIdBase64Tests.cs: the two base64 alphabets a FodID accepts and
// produces, and the envelope date it carries.

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"strings"
	"testing"
	"time"
)

// standardWithBothSpecials returns a signed envelope whose standard base64
// holds at least atLeast of each of the two characters that differ between the
// alphabets, so the conversion is actually exercised. The signature is
// random, so envelopes are signed until one qualifies.
func standardWithBothSpecials(t *testing.T, fac *testFactory, atLeast int) string {
	t.Helper()
	for attempt := 0; attempt < 500; attempt++ {
		s := fac.signedBase64(t, canonicalPayload())
		if strings.Count(s, "+") >= atLeast && strings.Count(s, "/") >= atLeast {
			return s
		}
	}
	t.Fatalf("no signed envelope held %d of each of + and / in 500 tries", atLeast)
	return ""
}

// Ports FodIdBase64Tests.FromBase64_AcceptsStandardUrlSafeAndUnpadded.
func TestFromBase64_AcceptsStandardURLSafeAndUnpadded(t *testing.T) {
	fac := newTestFactory(t)
	standard := standardWithBothSpecials(t, fac, 1)
	// The canonical envelope is 125 bytes, so the standard form ends in one
	// padding character and the unpadded form differs.
	if !strings.HasSuffix(standard, "=") || strings.HasSuffix(standard, "==") {
		t.Fatalf("unexpected padding on %q", standard)
	}
	urlSafePadded := strings.NewReplacer("+", "-", "/", "_").Replace(standard)
	urlSafe := strings.TrimRight(urlSafePadded, "=")

	fromStandard := mustRead(t)(FromBase64(standard))
	fromURLSafePadded := mustRead(t)(FromBase64(urlSafePadded))
	fromURLSafe := mustRead(t)(FromBase64(urlSafe))

	for _, f := range []*FodID{fromStandard, fromURLSafePadded, fromURLSafe} {
		if f.AsBase64() != standard {
			t.Errorf("read back as %q", f.AsBase64())
		}
	}
	if !bytes.Equal(fromURLSafe.MatchKey(), canonicalHash()) ||
		fromURLSafe.LicenseID() != canonicalLicenseID {
		t.Error("the URL-safe read lost a field")
	}
}

// Ports FodIdBase64Tests.Constructor_And_As51Did_AcceptUrlSafe. Both are
// FromBase64 in Go.
func TestFromBase64_AcceptsURLSafe(t *testing.T) {
	fac := newTestFactory(t)
	urlSafe := ToBase64URL(standardWithBothSpecials(t, fac, 1))

	f := mustRead(t)(FromBase64(urlSafe))

	if f.LicenseID() != canonicalLicenseID {
		t.Fatalf("license id %#x", f.LicenseID())
	}
}

// Ports FodIdBase64Tests.AsBase64Url_RoundTrips.
func TestAsBase64URL_RoundTrips(t *testing.T) {
	fac := newTestFactory(t)
	f := mustRead(t)(FromBase64(standardWithBothSpecials(t, fac, 1)))

	url := f.AsBase64URL()

	if strings.ContainsAny(url, "+/=") {
		t.Fatalf("%q is not URL-safe without padding", url)
	}
	back := mustRead(t)(FromBase64(url))
	if back.AsBase64() != f.AsBase64() {
		t.Error("the URL-safe form did not read back")
	}
	if back.AsBase64URL() != url {
		t.Error("the URL-safe form did not round trip")
	}
}

// Ports FodIdBase64Tests.NormaliseBase64_RestoresAlphabetAndPadding. Go has
// no public NormaliseBase64, so the port checks the unexported decoder,
// comparing what it decodes with the standard text the .NET test expects.
// The empty row is MissingInput here, because the decoder also applies the
// rule for empty input. The padding is added on its own, as the variable
// names test in common reads a quote, a word in capitals and an equals sign
// as a variable being set.
func TestDecodeBase64_RestoresAlphabetAndPadding(t *testing.T) {
	for _, tc := range []struct{ input, expected string }{
		{"YQ", "YQ" + "=="},
		{"YWI", "YWI" + "="},
		{"YWJj", "YWJj"},
		{"-_", "+/=="},
		{"+/==", "+/=="},
	} {
		want, err := base64.StdEncoding.DecodeString(tc.expected)
		if err != nil {
			t.Fatal(err)
		}
		got, status := decodeBase64(tc.input)
		if status != ParseStatusParsed || !bytes.Equal(got, want) {
			t.Errorf("%q: %x %s, want %x", tc.input, got, status, want)
		}
	}
	if _, status := decodeBase64(""); status != ParseStatusMissingInput {
		t.Errorf("empty: %s, want MissingInput", status)
	}
}

// Ports FodIdBase64Tests.ToBase64Url_ConvertsAndStripsPadding. Go has no
// null string, so the ArgumentNullException row has no counterpart.
func TestToBase64URL_ConvertsAndStripsPadding(t *testing.T) {
	if got := ToBase64URL("+/=="); got != "-_" {
		t.Errorf("got %q, want -_", got)
	}
	if got := ToBase64URL("YWJj"); got != "YWJj" {
		t.Errorf("got %q, want YWJj", got)
	}
}

// Ports FodIdBase64Tests.FromBase64_InvalidInEitherAlphabet_Throws.
func TestFromBase64_InvalidInEitherAlphabet_IsRefused(t *testing.T) {
	f, err := FromBase64("not base64 in any alphabet!")

	assertRefused(t, f, err, ParseStatusInvalidBase64)
}

// Ports FodIdBase64Tests.Date_EqualsTheEnvelopeDateField.
func TestDate_EqualsTheEnvelopeDateField(t *testing.T) {
	const minutes uint32 = 3_456_789
	fac := newTestFactory(t)
	o := fac.signedOwidAt(t, canonicalPayload(),
		dateBase.Add(time.Duration(minutes)*time.Minute), testDomain)
	b64, err := o.AsBase64()
	if err != nil {
		t.Fatal(err)
	}

	f := mustRead(t)(FromBase64(b64))

	// The date read straight off the wire: after the version byte and the
	// zero terminated domain comes the little endian count of minutes.
	raw, err := o.AsByteArray()
	if err != nil {
		t.Fatal(err)
	}
	at := 1 + bytes.IndexByte(raw[1:], 0) + 1
	onTheWire := binary.LittleEndian.Uint32(raw[at : at+4])
	if onTheWire != minutes {
		t.Fatalf("wire minutes %d, want %d", onTheWire, minutes)
	}
	want := dateBase.Add(time.Duration(onTheWire) * time.Minute)
	if !f.Date().Equal(want) {
		t.Fatalf("date %v, want %v", f.Date(), want)
	}
}

// Ports FodIdBase64Tests.Date_AtTheBase_ReadsBack.
func TestDate_AtTheBase_ReadsBack(t *testing.T) {
	// The wire field is an unsigned count, so the base is the earliest date
	// an envelope can carry.
	fac := newTestFactory(t)

	f := mustRead(t)(FromByteArray(fac.signedBytesAt(
		t, canonicalPayload(), dateBase, testDomain)))

	if !f.Date().Equal(dateBase) {
		t.Fatalf("date %v, want %v", f.Date(), dateBase)
	}
}

// Ports FodIdBase64Tests.Date_SubMinuteIsTruncated.
func TestDate_SubMinuteIsTruncated(t *testing.T) {
	// The wire carries whole minutes, so the seconds are lost.
	fac := newTestFactory(t)
	date := dateBase.Add(10*time.Minute + 59*time.Second)

	f := mustRead(t)(FromByteArray(fac.signedBytesAt(
		t, canonicalPayload(), date, testDomain)))

	if want := dateBase.Add(10 * time.Minute); !f.Date().Equal(want) {
		t.Fatalf("date %v, want %v", f.Date(), want)
	}
}
