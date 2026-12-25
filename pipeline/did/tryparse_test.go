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

// Ports FodIdTryParseTests.cs. Go has one surface where .NET has two, being
// a function that returns a value or a *ParseError, so a .NET TryParse
// status is read with errors.As and the throwing surface's exception type
// becomes the status and the message. Every outcome is checked for the
// three facts a result carries: whether the read succeeded, whether a
// value came back, and the status.

import (
	"bytes"
	"encoding/base64"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/did/internal/owid"
)

// countOffset is where the four byte payload length sits in a test
// envelope: after the version byte, the domain, its terminator and the four
// date bytes.
const countOffset = 1 + len(testDomain) + 1 + 4

// dateOffset is where the four little endian date bytes sit in a test
// envelope: after the version byte, the domain and its terminator.
const dateOffset = 1 + len(testDomain) + 1

// ----------------------------------------------------------------
// Success, from text and from bytes and in both alphabets
// ----------------------------------------------------------------

// Ports FodIdTryParseTests.TryParse_String_ValidIdentifier_Parses.
func TestTryParse_String_ValidIdentifier_Parses(t *testing.T) {
	fac := newTestFactory(t)

	f := mustRead(t)(FromBase64(fac.signedBase64(t, canonicalPayload())))

	assertCanonical(t, f)
	if f.Domain() != testDomain {
		t.Errorf("domain %q", f.Domain())
	}
}

// Ports FodIdTryParseTests.TryParse_Bytes_ValidIdentifier_Parses.
func TestTryParse_Bytes_ValidIdentifier_Parses(t *testing.T) {
	fac := newTestFactory(t)

	f := mustRead(t)(FromByteArray(fac.signedBytes(t, canonicalPayload())))

	if !bytes.Equal(f.MatchKey(), canonicalHash()) {
		t.Fatal("match key differs")
	}
}

// Ports FodIdTryParseTests.TryParse_UrlSafeAlphabet_Parses.
func TestTryParse_URLSafeAlphabet_Parses(t *testing.T) {
	fac := newTestFactory(t)
	standard := fac.signedBase64(t, canonicalPayload())

	f := mustRead(t)(FromBase64(ToBase64URL(standard)))

	if f.AsBase64() != standard {
		t.Fatal("the URL-safe text did not read as the standard one")
	}
}

// Ports FodIdTryParseTests.TryParse_LongCreatorDomain_Parses.
func TestTryParse_LongCreatorDomain_Parses(t *testing.T) {
	const domain = "a-very-long-self-hosted-creator-domain.internal.example.com"
	fac := newTestFactory(t)

	f := mustRead(t)(FromByteArray(
		fac.signedBytesAt(t, canonicalPayload(), time.Now(), domain)))

	if f.Domain() != domain {
		t.Errorf("domain %q", f.Domain())
	}
	if !bytes.Equal(f.MatchKey(), canonicalHash()) {
		t.Error("match key differs")
	}
}

// Ports FodIdTryParseTests.TryParse_LongerContextSection_Parses.
func TestTryParse_LongerContextSection_Parses(t *testing.T) {
	// A creator context section follows the Match Key. Its length is the
	// remote server's business, so it is accepted at any length.
	fac := newTestFactory(t)
	payload := make([]byte, minimumPayloadLength+300)
	copy(payload, canonicalPayload())
	for i := minimumPayloadLength; i < len(payload); i++ {
		payload[i] = 0xCC
	}

	f := mustRead(t)(FromBase64(fac.signedBase64(t, payload)))

	assertCanonical(t, f)
	if len(f.Payload()) != len(payload) {
		t.Errorf("payload length %d, want %d", len(f.Payload()), len(payload))
	}
}

// Ports FodIdTryParseTests.TryParse_LongerPayload_IsNotRejectedForItsLength.
func TestTryParse_LongerPayload_IsNotRejectedForItsLength(t *testing.T) {
	fac := newTestFactory(t)
	for _, tc := range []struct {
		idType IDType
		length int
	}{
		{IDTypeRandom, minimumRandomPayloadLength + 1},
		{IDTypeRandom, minimumPayloadLength},
		{IDTypeProbabilistic, minimumPayloadLength + 1},
		{IDTypeHashedEmail, minimumPayloadLength + 4000},
		{IDTypeReserved, headerLength + 9000},
	} {
		f := mustRead(t)(FromBase64(
			fac.signedBase64(t, payloadOfType(tc.idType, tc.length))))

		if f.Type() != tc.idType || len(f.Payload()) != tc.length {
			t.Errorf("%s %d: type %s payload length %d",
				tc.idType, tc.length, f.Type(), len(f.Payload()))
		}
	}
}

// ----------------------------------------------------------------
// The 51Did payload rules
// ----------------------------------------------------------------

// Ports FodIdTryParseTests.TryParse_RandomOneByteShort_InvalidTypePayloadLength.
func TestTryParse_RandomOneByteShort_InvalidTypePayloadLength(t *testing.T) {
	fac := newTestFactory(t)
	payload := canonicalRandomPayload()[:minimumRandomPayloadLength-1]

	f, err := FromBase64(fac.signedBase64(t, payload))

	assertRefused(t, f, err, ParseStatusInvalidTypePayloadLength)
}

// Ports FodIdTryParseTests.TryParse_HashTypeOneByteShort_InvalidTypePayloadLength.
func TestTryParse_HashTypeOneByteShort_InvalidTypePayloadLength(t *testing.T) {
	fac := newTestFactory(t)
	for _, idType := range []IDType{IDTypeProbabilistic, IDTypeHashedEmail} {
		payload := payloadOfType(idType, minimumPayloadLength-1)

		f, err := FromBase64(fac.signedBase64(t, payload))

		assertRefused(t, f, err, ParseStatusInvalidTypePayloadLength)
	}
}

// Ports FodIdTryParseTests.TryParse_HeaderOnly_InvalidTypePayloadLength.
func TestTryParse_HeaderOnly_InvalidTypePayloadLength(t *testing.T) {
	fac := newTestFactory(t)
	for _, idType := range []IDType{
		IDTypeProbabilistic, IDTypeHashedEmail, IDTypeRandom,
	} {
		payload := payloadOfType(idType, headerLength)

		f, err := FromByteArray(fac.signedBytes(t, payload))

		assertRefused(t, f, err, ParseStatusInvalidTypePayloadLength)
	}
}

// Ports FodIdTryParseTests.TryParse_ShorterThanHeader_PayloadTooShort.
func TestTryParse_ShorterThanHeader_PayloadTooShort(t *testing.T) {
	fac := newTestFactory(t)
	for _, length := range []int{0, 1, headerLength - 1} {
		payload := payloadOfType(IDTypeProbabilistic, length)

		f, err := FromBase64(fac.signedBase64(t, payload))

		assertRefused(t, f, err, ParseStatusPayloadTooShort)
	}
}

// Ports FodIdTryParseTests.TryParse_ReservedHeaderOnly_Parses.
func TestTryParse_ReservedHeaderOnly_Parses(t *testing.T) {
	// Reserved takes whatever follows the header, which may be nothing.
	fac := newTestFactory(t)
	payload := payloadOfType(IDTypeReserved, headerLength)

	f := mustRead(t)(FromBase64(fac.signedBase64(t, payload)))

	if len(f.MatchKey()) != 0 {
		t.Fatalf("match key length %d", len(f.MatchKey()))
	}
}

// ----------------------------------------------------------------
// OWID failures carried through unchanged
// ----------------------------------------------------------------

// Ports FodIdTryParseTests.TryParse_InvalidBase64_ReportsTheOwidStatus.
func TestTryParse_InvalidBase64_ReportsTheOwidStatus(t *testing.T) {
	for _, value := range []string{"This is not valid Base64!@#$", "A", "===="} {
		f, err := FromBase64(value)

		assertRefused(t, f, err, ParseStatusInvalidBase64)
	}
}

// Ports FodIdTryParseTests.TryParse_TrailingByte_ByteCountMismatchUnchanged.
func TestTryParse_TrailingByte_ByteCountMismatchUnchanged(t *testing.T) {
	// The declared count no longer agrees with the bytes present, which the
	// OWID reader names before any signature is looked at.
	fac := newTestFactory(t)
	damaged := append(fac.signedBytes(t, canonicalPayload()), 0x00)

	a, first := FromByteArray(damaged)
	b, second := FromBase64(base64.StdEncoding.EncodeToString(damaged))

	assertRefused(t, a, first, ParseStatusByteCountMismatch)
	assertRefused(t, b, second, ParseStatusByteCountMismatch)
}

// Ports FodIdTryParseTests.TryParse_DeclaredCountTooLarge_ByteCountMismatchUnchanged.
func TestTryParse_DeclaredCountTooLarge_ByteCountMismatchUnchanged(t *testing.T) {
	fac := newTestFactory(t)
	raw := fac.signedBytes(t, canonicalPayload())
	raw[countOffset+3] = 0x7F

	f, err := FromByteArray(raw)

	assertRefused(t, f, err, ParseStatusByteCountMismatch)
}

// Ports FodIdTryParseTests.TryParse_UnknownVersion_UnsupportedVersionUnchanged.
func TestTryParse_UnknownVersion_UnsupportedVersionUnchanged(t *testing.T) {
	fac := newTestFactory(t)
	raw := fac.signedBytes(t, canonicalPayload())
	raw[0] = 9

	f, err := FromByteArray(raw)

	assertRefused(t, f, err, ParseStatusUnsupportedVersion)
}

// Ports FodIdTryParseTests.TryParse_Truncated_UnexpectedEndUnchanged.
func TestTryParse_Truncated_UnexpectedEndUnchanged(t *testing.T) {
	// Cut inside the domain, before its terminator.
	fac := newTestFactory(t)
	truncated := fac.signedBytes(t, canonicalPayload())[:3]

	f, err := FromByteArray(truncated)

	assertRefused(t, f, err, ParseStatusUnexpectedEnd)
}

// Ports FodIdTryParseTests.TryParse_VersionZero_AbsentNodeUnchanged.
func TestTryParse_VersionZero_AbsentNodeUnchanged(t *testing.T) {
	f, err := FromByteArray([]byte{0})

	assertRefused(t, f, err, ParseStatusAbsentNode)
}

// Ports FodIdTryParseTests.TryParse_NullString_MissingInput. Go has no null
// string, so the empty string stands for it.
func TestTryParse_NullString_MissingInput(t *testing.T) {
	var value string

	f, err := FromBase64(value)

	assertRefused(t, f, err, ParseStatusMissingInput)
}

// Ports FodIdTryParseTests.TryParse_EmptyString_MissingInput.
func TestTryParse_EmptyString_MissingInput(t *testing.T) {
	for _, value := range []string{"", "   ", "\r\n"} {
		f, err := FromBase64(value)

		assertRefused(t, f, err, ParseStatusMissingInput)
	}
}

// Ports FodIdTryParseTests.TryParse_NullBytes_MissingInput.
func TestTryParse_NilBytes_MissingInput(t *testing.T) {
	f, err := FromByteArray(nil)

	assertRefused(t, f, err, ParseStatusMissingInput)
}

// Ports FodIdTryParseTests.TryParse_EmptyBytes_MissingInput.
func TestTryParse_EmptyBytes_MissingInput(t *testing.T) {
	f, err := FromByteArray([]byte{})

	assertRefused(t, f, err, ParseStatusMissingInput)
}

// Ports FodIdTryParseTests.ParseStatus_CarriesEveryOwidStatusByNameAndValue.
func TestParseStatus_CarriesEveryOwidStatusByNameAndValue(t *testing.T) {
	// The 51Did vocabulary is the OWID one plus four. A rename or a
	// renumbering on either side would let a status be reported as a
	// different one.
	last := owid.MalformedEnvelope
	if !strings.HasPrefix(owid.ParseStatus(last+1).String(), "ParseStatus(") {
		t.Fatalf("owid has a status after MalformedEnvelope: %s", last+1)
	}
	for s := owid.Parsed; s <= last; s++ {
		if got := ParseStatus(int(s)).String(); got != s.String() {
			t.Errorf("status %d is %s here and %s in owid", int(s), got, s)
		}
	}
	// Every OWID status read from the reader maps to the one of the same
	// name.
	for s := owid.MissingInput; s <= last; s++ {
		got := statusOfOwid(&owid.ParseError{Status: s})
		if got.String() != s.String() {
			t.Errorf("owid %s maps to %s", s, got)
		}
	}

	var extra []string
	for s := ParseStatus(int(last) + 1); !strings.HasPrefix(
		s.String(), "ParseStatus("); s++ {
		extra = append(extra, s.String())
	}
	sort.Strings(extra)
	want := []string{
		"InvalidTypePayloadLength",
		"NoUsage",
		"PayloadTooShort",
		"UnsupportedPayloadVersion",
	}
	if strings.Join(extra, ",") != strings.Join(want, ",") {
		t.Fatalf("extra statuses %v, want %v", extra, want)
	}
}

// ----------------------------------------------------------------
// A date past the year 9999
// ----------------------------------------------------------------

// datedPastTheYear9999 is a signed envelope whose four byte minute count is
// 0xFFFFFFFF, which lands on 15 February 10186. The bytes are changed after
// signing.
func datedPastTheYear9999(t *testing.T) []byte {
	t.Helper()
	fac := newTestFactory(t)
	raw := fac.signedBytes(t, canonicalPayload())
	for i := 0; i < 4; i++ {
		raw[dateOffset+i] = 0xFF
	}
	return raw
}

// Ports FodIdTryParseTests.TryParse_DatePastTheYear9999_ImplementationCapacityExceeded
// and Throwing_DatePastTheYear9999_Format. A .NET DateTime stops at the
// year 9999, so .NET refuses this date with ImplementationCapacityExceeded.
// A Go time.Time holds it, so the OWID reader reads it, and the 51Did
// reader carries that answer through unchanged on both surfaces. The
// status is the runtime's limit and not a fault in the data, so reading it
// is the correct Go answer.
func TestTryParse_DatePastTheYear9999_ReadsWhereTheRuntimeHoldsIt(t *testing.T) {
	raw := datedPastTheYear9999(t)
	o, err := owid.FromByteArray(raw)
	if err != nil {
		t.Fatalf("the OWID reader refused the date: %v", err)
	}

	fromBytes := mustRead(t)(FromByteArray(raw))
	fromString := mustRead(t)(FromBase64(base64.StdEncoding.EncodeToString(raw)))

	for _, f := range []*FodID{fromBytes, fromString} {
		d := f.Date()
		if !d.Equal(o.Date()) {
			t.Errorf("date %v, want the OWID's %v", d, o.Date())
		}
		if d.Year() != 10186 || d.Month() != time.February || d.Day() != 15 {
			t.Errorf("date %v, want 15 February 10186", d)
		}
	}
}

// ----------------------------------------------------------------
// Reading is not verifying
// ----------------------------------------------------------------

// Ports FodIdTryParseTests.TryParse_AlteredSignature_ParsesThenSignatureInvalid.
func TestTryParse_AlteredSignature_ParsesThenSignatureInvalid(t *testing.T) {
	fac := newTestFactory(t)
	raw := fac.signedBytes(t, canonicalPayload())
	raw[len(raw)-10] ^= 0x01

	f := mustRead(t)(FromByteArray(raw))

	if s := f.SignatureStatus(fac.publicPEM); s != owid.SignatureInvalid {
		t.Fatalf("signature status %s", s)
	}
}

// Ports FodIdTryParseTests.TryParse_AlteredPayload_ParsesThenSignatureInvalid.
func TestTryParse_AlteredPayload_ParsesThenSignatureInvalid(t *testing.T) {
	// The canonical payload ends in a Terms byte, so this offset, kept from
	// the .NET test, lands on the second Match Key byte rather than the
	// first. Either byte is inside the signed data, which is what matters.
	fac := newTestFactory(t)
	raw := fac.signedBytes(t, canonicalPayload())
	at := len(raw) - testSignatureLength - hashLength
	raw[at] ^= 0xFF

	f := mustRead(t)(FromByteArray(raw))

	if s := f.SignatureStatus(fac.publicPEM); s != owid.SignatureInvalid {
		t.Fatalf("signature status %s", s)
	}
}

// Ports FodIdTryParseTests.TryParse_WrongKey_ParsesThenSignatureInvalid.
func TestTryParse_WrongKey_ParsesThenSignatureInvalid(t *testing.T) {
	fac := newTestFactory(t)
	other := newTestFactory(t)

	f := mustRead(t)(FromBase64(fac.signedBase64(t, canonicalPayload())))

	if s := f.SignatureStatus(other.publicPEM); s != owid.SignatureInvalid {
		t.Errorf("other key: %s", s)
	}
	if s := f.SignatureStatus(fac.publicPEM); s != owid.SignatureValid {
		t.Errorf("own key: %s", s)
	}
}

// Ports FodIdTryParseTests.SignatureStatus_KeyUnavailable_IsNotSignatureInvalid.
// Go takes the key only as PEM text, so the null ECDsa row has no
// counterpart.
func TestSignatureStatus_KeyUnavailable_IsNotSignatureInvalid(t *testing.T) {
	fac := newTestFactory(t)
	f := mustRead(t)(FromBase64(fac.signedBase64(t, canonicalPayload())))

	if s := f.SignatureStatus(""); s != owid.KeyUnavailable {
		t.Errorf("empty key: %s", s)
	}
	if s := f.SignatureStatus("not a pem"); s != owid.InvalidKey {
		t.Errorf("not a pem: %s", s)
	}
}

// ----------------------------------------------------------------
// What .NET calls the throwing surface: the status and the message
// ----------------------------------------------------------------

// Ports FodIdTryParseTests.Throwing_NullString_ArgumentNull, covering the
// constructor, FromBase64 and As51Did, which are all FromBase64 in Go.
func TestThrowing_NullString_MissingInput(t *testing.T) {
	f, err := FromBase64("")

	assertRefused(t, f, err, ParseStatusMissingInput)
}

// Ports FodIdTryParseTests.Throwing_NullBytes_ArgumentNull.
func TestThrowing_NilBytes_MissingInput(t *testing.T) {
	f, err := FromByteArray(nil)

	assertRefused(t, f, err, ParseStatusMissingInput)
}

// Ports FodIdTryParseTests.Throwing_NullOwid_ArgumentNull.
func TestThrowing_NilOwid_MissingInput(t *testing.T) {
	f, err := FromOwid(nil)

	assertRefused(t, f, err, ParseStatusMissingInput)
}

// Ports FodIdTryParseTests.Throwing_EmptyString_Argument. Go errors carry no
// parameter name, so the status and its name in the message stand for it.
func TestThrowing_EmptyString_MissingInput(t *testing.T) {
	for _, value := range []string{"", "  "} {
		f, err := FromBase64(value)

		assertRefused(t, f, err, ParseStatusMissingInput)
		if !strings.Contains(err.Error(), "MissingInput") {
			t.Errorf("message %q", err.Error())
		}
	}
}

// Ports FodIdTryParseTests.Throwing_EmptyBytes_Argument.
func TestThrowing_EmptyBytes_MissingInput(t *testing.T) {
	f, err := FromByteArray([]byte{})

	assertRefused(t, f, err, ParseStatusMissingInput)
	if !strings.Contains(err.Error(), "MissingInput") {
		t.Errorf("message %q", err.Error())
	}
}

// Ports FodIdTryParseTests.Throwing_InvalidBase64_Format.
func TestThrowing_InvalidBase64_MessageNamesIt(t *testing.T) {
	f, err := FromBase64("not base64 in any alphabet!")

	assertRefused(t, f, err, ParseStatusInvalidBase64)
	if !strings.Contains(err.Error(), "InvalidBase64") {
		t.Errorf("message %q", err.Error())
	}
}

// Ports FodIdTryParseTests.Throwing_NotAnEnvelope_Format.
func TestThrowing_NotAnEnvelope_MessageNamesIt(t *testing.T) {
	fac := newTestFactory(t)
	damaged := append(fac.signedBytes(t, canonicalPayload()), 0x00)

	_, fromBytes := FromByteArray(damaged)
	_, fromString := FromBase64(base64.StdEncoding.EncodeToString(damaged))

	for _, err := range []error{fromBytes, fromString} {
		if err == nil || !strings.Contains(err.Error(), "ByteCountMismatch") {
			t.Errorf("message %v", err)
		}
	}
}

// Ports FodIdTryParseTests.Throwing_ShorterThanHeader_Argument.
func TestThrowing_ShorterThanHeader_MessageNamesIt(t *testing.T) {
	fac := newTestFactory(t)

	f, err := FromBase64(fac.signedBase64(t, make([]byte, 2)))

	assertRefused(t, f, err, ParseStatusPayloadTooShort)
	if !strings.Contains(err.Error(), "PayloadTooShort") {
		t.Errorf("message %q", err.Error())
	}
}

// Ports FodIdTryParseTests.Throwing_ShortForType_Argument, over every route.
func TestThrowing_ShortForType_EveryRoute(t *testing.T) {
	fac := newTestFactory(t)
	payload := canonicalRandomPayload()[:minimumRandomPayloadLength-1]
	o := fac.signedOwid(t, payload)
	b64, err := o.AsBase64()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := o.AsByteArray()
	if err != nil {
		t.Fatal(err)
	}

	f1, fromString := FromBase64(b64)
	f2, fromBytes := FromByteArray(raw)
	f3, fromOwid := FromOwid(o)

	assertRefused(t, f1, fromString, ParseStatusInvalidTypePayloadLength)
	assertRefused(t, f2, fromBytes, ParseStatusInvalidTypePayloadLength)
	assertRefused(t, f3, fromOwid, ParseStatusInvalidTypePayloadLength)
	if !strings.Contains(fromOwid.Error(), "InvalidTypePayloadLength") {
		t.Errorf("message %q", fromOwid.Error())
	}
}

// Ports FodIdTryParseTests.Throwing_AndTryParse_AgreeOnEveryInput. Go has
// one surface, so the port checks that the text and byte routes agree on
// every input, and that a refusal names its status in the message.
func TestThrowing_AndTryParse_AgreeOnEveryInput(t *testing.T) {
	fac := newTestFactory(t)
	good := fac.signedBytes(t, canonicalPayload())
	trailing := append(append([]byte{}, good...), 1)
	shortRandom := fac.signedBytes(
		t, canonicalRandomPayload()[:minimumRandomPayloadLength-1])

	for i, raw := range [][]byte{good, trailing, shortRandom, {}} {
		a, errBytes := FromByteArray(raw)
		b, errText := FromBase64(base64.StdEncoding.EncodeToString(raw))

		sa, sb := statusOf(t, errBytes), statusOf(t, errText)
		if sa != sb {
			t.Errorf("input %d: bytes %s, text %s", i, sa, sb)
			continue
		}
		if errBytes == nil {
			if a.AsBase64() != b.AsBase64() {
				t.Errorf("input %d: the two reads differ", i)
			}
			continue
		}
		if !strings.Contains(errBytes.Error(), sa.String()) {
			t.Errorf("input %d: message %q lacks %s", i, errBytes.Error(), sa)
		}
	}
}
