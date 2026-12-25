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

// Ports FodIdTests.cs.

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/did/internal/owid"
)

// assertCanonical checks the three fields the canonical payload carries.
func assertCanonical(t *testing.T, f *FodID) {
	t.Helper()
	if f.flags != canonicalFlags {
		t.Errorf("flags %#x, want %#x", f.flags, canonicalFlags)
	}
	if f.LicenseID() != canonicalLicenseID {
		t.Errorf("license id %#x, want %#x", f.LicenseID(), canonicalLicenseID)
	}
	if !bytes.Equal(f.MatchKey(), canonicalHash()) {
		t.Errorf("match key %x, want %x", f.MatchKey(), canonicalHash())
	}
}

// Ports FodIdTests.Constants_AreInternallyConsistent.
func TestConstants_AreInternallyConsistent(t *testing.T) {
	if matchKeyOffset+hashLength != minimumPayloadLength {
		t.Error("match key offset plus hash length is not the minimum payload")
	}
	if licenseIDOffset+licenseIDLength != matchKeyOffset {
		t.Error("the License Id does not end where the Match Key starts")
	}
}

// Ports FodIdTests.Constants_RandomLength_IsInternallyConsistent.
func TestConstants_RandomLength_IsInternallyConsistent(t *testing.T) {
	if matchKeyOffset+guidLength != minimumRandomPayloadLength {
		t.Error("match key offset plus GUID length is not the Random minimum")
	}
}

// Ports FodIdTests.FodId_IsAnOwid. A Go FodID wraps an OWID rather than
// being one, so the port checks that Owid hands back that envelope.
func TestFodID_OwidIsTheEnvelope(t *testing.T) {
	fac := newTestFactory(t)
	raw := fac.signedBytes(t, canonicalPayload())
	f := mustRead(t)(FromByteArray(raw))

	o := f.Owid()
	if o == nil {
		t.Fatal("Owid returned nil")
	}
	b, err := o.AsByteArray()
	if err != nil || !bytes.Equal(b, raw) {
		t.Fatalf("the OWID is not the envelope read: %v", err)
	}
}

// Ports FodIdTests.Constructor_FromBase64_UnpacksAllThreeFields.
func TestFromBase64_UnpacksAllThreeFields(t *testing.T) {
	fac := newTestFactory(t)
	f := mustRead(t)(FromBase64(fac.signedBase64(t, canonicalPayload())))

	assertCanonical(t, f)
	if f.Domain() != testDomain {
		t.Errorf("domain %q", f.Domain())
	}
}

// Ports FodIdTests.Constructor_FromBytes_UnpacksAllThreeFields.
func TestFromByteArray_UnpacksAllThreeFields(t *testing.T) {
	fac := newTestFactory(t)
	b, err := base64.StdEncoding.DecodeString(
		fac.signedBase64(t, canonicalPayload()))
	if err != nil {
		t.Fatal(err)
	}
	f := mustRead(t)(FromByteArray(b))

	assertCanonical(t, f)
	if f.Domain() != testDomain {
		t.Errorf("domain %q", f.Domain())
	}
}

// Ports FodIdTests.Constructor_FromOwid_UnpacksAllThreeFields.
func TestFromOwid_UnpacksAllThreeFields(t *testing.T) {
	fac := newTestFactory(t)
	o := fac.signedOwid(t, canonicalPayload())

	f := mustRead(t)(FromOwid(o))

	assertCanonical(t, f)
	if f.Domain() != o.Domain() {
		t.Errorf("domain %q, want %q", f.Domain(), o.Domain())
	}
	if !f.Date().Equal(o.Date()) {
		t.Errorf("date %v, want %v", f.Date(), o.Date())
	}
	if f.Version() != o.Version() {
		t.Errorf("version %d, want %d", f.Version(), o.Version())
	}
	// The OWID hands out copies of its slices, so the two are compared by
	// content.
	if !bytes.Equal(f.Payload(), o.Payload()) {
		t.Error("payload differs")
	}
	if !bytes.Equal(f.Signature(), o.Signature()) {
		t.Error("signature differs")
	}
}

// Ports FodIdTests.Constructor_NullOwid_Throws.
func TestFromOwid_NilIsMissingInput(t *testing.T) {
	f, err := FromOwid(nil)
	assertRefused(t, f, err, ParseStatusMissingInput)
}

// readWithLicenseID reads the canonical payload with the License Id bytes
// replaced.
func readWithLicenseID(t *testing.T, id [4]byte) *FodID {
	t.Helper()
	fac := newTestFactory(t)
	payload := canonicalPayload()
	copy(payload[licenseIDOffset:licenseIDOffset+licenseIDLength], id[:])
	return mustRead(t)(FromBase64(fac.signedBase64(t, payload)))
}

// Ports FodIdTests.LicenseId_IsLittleEndian.
func TestLicenseID_IsLittleEndian(t *testing.T) {
	// 01 00 00 00 little endian is 1.
	if got := readWithLicenseID(t, [4]byte{0x01, 0, 0, 0}).LicenseID(); got != 1 {
		t.Fatalf("license id %d, want 1", got)
	}
}

// Ports FodIdTests.LicenseId_MaxValue_IsLittleEndian.
func TestLicenseID_MaxValue_IsLittleEndian(t *testing.T) {
	got := readWithLicenseID(t, [4]byte{0xFF, 0xFF, 0xFF, 0xFF}).LicenseID()
	if got != 0xFFFF_FFFF {
		t.Fatalf("license id %#x, want max uint32", got)
	}
}

// Ports FodIdTests.LicenseId_HighBitSet_StaysUnsigned.
func TestLicenseID_HighBitSet_StaysUnsigned(t *testing.T) {
	// 0x80000000 little endian is 00 00 00 80.
	got := readWithLicenseID(t, [4]byte{0, 0, 0, 0x80}).LicenseID()
	if got != 0x8000_0000 {
		t.Fatalf("license id %#x, want 0x80000000", got)
	}
}

// Ports FodIdTests.Flags_LowestReadableValue_Exposed.
func TestFlags_LowestReadableValue_Exposed(t *testing.T) {
	// Zero names no usage and is refused, so the lowest flags byte that
	// reads is the non-marketing bit alone.
	fac := newTestFactory(t)
	payload := canonicalPayload()
	payload[flagsOffset] = 0x01

	f := mustRead(t)(FromBase64(fac.signedBase64(t, payload)))

	if f.flags != 0x01 {
		t.Fatalf("flags %#x, want 0x01", f.flags)
	}
}

// Ports FodIdTests.Flags_EveryBitOutsideTheVersionSet_Exposed.
func TestFlags_EveryBitOutsideTheVersionSet_Exposed(t *testing.T) {
	// Bits 4 and 5 are the payload version and only version 0 is read, so
	// every other bit is set and those two are left clear.
	fac := newTestFactory(t)
	payload := canonicalPayload()
	payload[flagsOffset] = 0b1100_1111

	f := mustRead(t)(FromBase64(fac.signedBase64(t, payload)))

	if f.flags != 0b1100_1111 {
		t.Fatalf("flags %#x, want 0xCF", f.flags)
	}
}

// Ports FodIdTests.MatchKey_IsDefensiveCopy.
func TestMatchKey_IsDefensiveCopy(t *testing.T) {
	fac := newTestFactory(t)
	f := mustRead(t)(FromBase64(fac.signedBase64(t, canonicalPayload())))

	f.MatchKey()[0] = 0x00
	f.MatchKey()[hashLength-1] = 0x00

	// The payload bytes must not have been changed.
	h := canonicalHash()
	p := f.Payload()
	if p[matchKeyOffset] != h[0] || p[matchKeyOffset+hashLength-1] != h[hashLength-1] {
		t.Fatal("changing a returned Match Key changed the payload")
	}
	if !bytes.Equal(f.MatchKey(), h) {
		t.Fatal("changing a returned Match Key changed the Match Key")
	}
}

// Ports FodIdTests.Constructor_PayloadOneByteShort_Throws. A zeroed flags
// byte names no usage, and the usage is checked before the length, so the
// refusal is NoUsage, which .NET also throws as ArgumentException.
func TestFromBase64_PayloadOneByteShort_IsRefused(t *testing.T) {
	fac := newTestFactory(t)
	b64 := fac.signedBase64(t, make([]byte, minimumPayloadLength-1))

	f, err := FromBase64(b64)

	assertRefused(t, f, err, ParseStatusNoUsage)
}

// Ports FodIdTests.Constructor_PayloadEmpty_Throws.
func TestFromBase64_PayloadEmpty_IsRefused(t *testing.T) {
	fac := newTestFactory(t)

	f, err := FromBase64(fac.signedBase64(t, []byte{}))

	assertRefused(t, f, err, ParseStatusPayloadTooShort)
}

// Ports FodIdTests.Constructor_NullBase64_Throws.
func TestFromBase64_Empty_IsMissingInput(t *testing.T) {
	f, err := FromBase64("")
	assertRefused(t, f, err, ParseStatusMissingInput)
}

// Ports FodIdTests.Constructor_NullBuffer_Throws.
func TestFromByteArray_Nil_IsMissingInput(t *testing.T) {
	f, err := FromByteArray(nil)
	assertRefused(t, f, err, ParseStatusMissingInput)
}

// Ports FodIdTests.Constructor_InvalidBase64_Throws.
func TestFromBase64_InvalidBase64_IsRefused(t *testing.T) {
	f, err := FromBase64("This is not valid Base64!@#$")
	assertRefused(t, f, err, ParseStatusInvalidBase64)
}

// Ports FodIdTests.Constructor_SurroundingWhitespace_ParsesAsCleanValue.
func TestFromBase64_SurroundingWhitespace_ParsesAsCleanValue(t *testing.T) {
	fac := newTestFactory(t)
	clean := fac.signedBase64(t, canonicalPayload())
	expected := mustRead(t)(FromBase64(clean))
	cleanURL := ToBase64URL(clean)

	for _, ws := range []string{"\n", "\r\n", " ", "\t"} {
		for _, value := range []string{clean, cleanURL} {
			for _, dirty := range []string{
				ws + value, value + ws, ws + value + ws,
			} {
				f := mustRead(t)(FromBase64(dirty))
				if f.AsBase64() != expected.AsBase64() ||
					f.flags != expected.flags ||
					f.LicenseID() != expected.LicenseID() ||
					!bytes.Equal(f.MatchKey(), expected.MatchKey()) {
					t.Errorf("%q does not read as the clean value", dirty)
				}
			}
		}
	}
}

// Ports FodIdTests.Constructor_PayloadLargerThanSpec_UsesFirst37Bytes.
func TestFromBase64_PayloadLargerThanSpec_UsesFirst37Bytes(t *testing.T) {
	// A 64 byte payload whose first 37 bytes match the canonical one, the
	// rest being 0xCC, which must be ignored.
	fac := newTestFactory(t)
	payload := make([]byte, 64)
	copy(payload, canonicalPayload()[:minimumPayloadLength])
	for i := minimumPayloadLength; i < len(payload); i++ {
		payload[i] = 0xCC
	}

	f := mustRead(t)(FromBase64(fac.signedBase64(t, payload)))

	assertCanonical(t, f)
	if len(f.MatchKey()) != hashLength {
		t.Fatalf("match key length %d", len(f.MatchKey()))
	}
}

// Ports FodIdTests.Constructor_LongCreatorDomain_Parses.
func TestFromBase64_LongCreatorDomain_Parses(t *testing.T) {
	// The creator domain is a deployment parameter, so a self-hosted
	// container may sign with a far longer domain.
	const domain = "a-very-long-self-hosted-creator-domain.example.com"
	fac := newTestFactory(t)
	o := fac.signedOwidAt(t, canonicalPayload(), time.Now(), domain)
	b64, err := o.AsBase64()
	if err != nil {
		t.Fatal(err)
	}

	f := mustRead(t)(FromBase64(b64))

	if f.Domain() != domain {
		t.Errorf("domain %q", f.Domain())
	}
	if !bytes.Equal(f.MatchKey(), canonicalHash()) {
		t.Error("match key differs")
	}
}

// Ports FodIdTests.Constructor_ReservedTypeWithLongSection_TakesWholeSection.
func TestFromBase64_ReservedTypeWithLongSection_TakesWholeSection(t *testing.T) {
	// A section of a version this reader does not implement is accepted at
	// any length, so an older reader keeps working.
	fac := newTestFactory(t)
	payload := make([]byte, matchKeyOffset+500)
	payload[flagsOffset] = 0b1100_0001

	f := mustRead(t)(FromBase64(fac.signedBase64(t, payload)))

	if f.Type() != IDTypeReserved {
		t.Errorf("type %s", f.Type())
	}
	if len(f.MatchKey()) != 500 {
		t.Errorf("match key length %d, want 500", len(f.MatchKey()))
	}
}

// Ports FodIdTests.FodId_IsCryptographicallyVerifiable.
func TestFodID_IsCryptographicallyVerifiable(t *testing.T) {
	fac := newTestFactory(t)
	f := mustRead(t)(FromBase64(fac.signedBase64(t, canonicalPayload())))

	ok, err := f.Verify(fac.publicPEM)

	if err != nil || !ok {
		t.Fatalf("Verify = %v, %v; want true", ok, err)
	}
}

// Ports FodIdTests.Base64Roundtrip_PreservesAllFields.
func TestBase64Roundtrip_PreservesAllFields(t *testing.T) {
	fac := newTestFactory(t)
	f1 := mustRead(t)(FromBase64(fac.signedBase64(t, canonicalPayload())))
	f2 := mustRead(t)(FromBase64(f1.AsBase64()))

	if f1.flags != f2.flags || f1.LicenseID() != f2.LicenseID() ||
		!bytes.Equal(f1.MatchKey(), f2.MatchKey()) ||
		f1.Domain() != f2.Domain() {
		t.Fatal("a field changed in the round trip")
	}
}

// Ports FodIdTests.Type_DecodedFromTopTwoFlagBits.
func TestType_DecodedFromTopTwoFlagBits(t *testing.T) {
	fac := newTestFactory(t)
	for _, tc := range []struct {
		flags    byte
		expected IDType
	}{
		{0b0000_0101, IDTypeProbabilistic},
		{0b1000_0101, IDTypeHashedEmail},
		{0b1100_0101, IDTypeReserved},
	} {
		payload := canonicalPayload()
		payload[flagsOffset] = tc.flags

		f := mustRead(t)(FromBase64(fac.signedBase64(t, payload)))

		if f.Type() != tc.expected {
			t.Errorf("flags %08b: type %s, want %s", tc.flags, f.Type(), tc.expected)
		}
	}
}

// Ports FodIdTests.Usage_IsTheHighestGranted. The bits are cumulative, so a
// mask for the non-marketing bit alone would say yes for every marketing
// identifier.
func TestUsage_IsTheHighestGranted(t *testing.T) {
	fac := newTestFactory(t)
	for _, tc := range []struct {
		flags    byte
		expected Usage
	}{
		{0b0100_0001, UsageNonMarketing},
		{0b0100_0011, UsageStandard},
		{0b0100_0111, UsagePersonalized},
	} {
		payload := canonicalRandomPayload()
		payload[flagsOffset] = tc.flags

		f := mustRead(t)(FromBase64(fac.signedBase64(t, payload)))

		if f.Usage() != tc.expected {
			t.Errorf("flags %08b: usage %s, want %s", tc.flags, f.Usage(), tc.expected)
		}
		if f.Type() != IDTypeRandom {
			t.Errorf("flags %08b: the type bits changed", tc.flags)
		}
		if f.UsageIsIndirect() {
			t.Errorf("flags %08b: indirect", tc.flags)
		}
	}
}

// Ports FodIdTests.UsageIsIndirect_IsBitThree.
func TestUsageIsIndirect_IsBitThree(t *testing.T) {
	fac := newTestFactory(t)
	for _, tc := range []struct {
		flags    byte
		indirect bool
		usage    Usage
	}{
		{0b0100_1011, true, UsageStandard},
		{0b0100_0011, false, UsageStandard},
		{0b0100_1111, true, UsagePersonalized},
		{0b0100_0111, false, UsagePersonalized},
		{0b0100_1001, true, UsageNonMarketing},
		{0b0100_0001, false, UsageNonMarketing},
	} {
		payload := canonicalRandomPayload()
		payload[flagsOffset] = tc.flags

		f := mustRead(t)(FromBase64(fac.signedBase64(t, payload)))

		if f.UsageIsIndirect() != tc.indirect || f.Usage() != tc.usage {
			t.Errorf("flags %08b: indirect %v usage %s, want %v %s",
				tc.flags, f.UsageIsIndirect(), f.Usage(), tc.indirect, tc.usage)
		}
	}
}

// Ports FodIdTests.Usage_BitsAllClear_IsRefused.
func TestUsage_BitsAllClear_IsRefused(t *testing.T) {
	fac := newTestFactory(t)
	for _, flags := range []byte{
		0b0000_0000, 0b0000_1000, 0b0100_0000, 0b1000_1000, 0b1100_0000,
	} {
		payload := canonicalPayload()
		if flags>>6 == 1 {
			payload = canonicalRandomPayload()
		}
		payload[flagsOffset] = flags

		f, err := FromBase64(fac.signedBase64(t, payload))

		assertRefused(t, f, err, ParseStatusNoUsage)
	}
}

// Ports FodIdTests.Usage_BitsAllClear_MessageNamesIt.
func TestUsage_BitsAllClear_MessageNamesIt(t *testing.T) {
	fac := newTestFactory(t)
	payload := canonicalPayload()
	payload[flagsOffset] = 0b1000_0000

	_, err := FromBase64(fac.signedBase64(t, payload))

	if err == nil {
		t.Fatal("refusal expected")
	}
	for _, want := range []string{"usage bits 000", "NoUsage"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message %q lacks %q", err.Error(), want)
		}
	}
}

// Ports FodIdTests.Type_RandomWhenBits01.
func TestType_RandomWhenBits01(t *testing.T) {
	fac := newTestFactory(t)
	f := mustRead(t)(FromBase64(fac.signedBase64(t, canonicalRandomPayload())))

	if f.Type() != IDTypeRandom {
		t.Fatalf("type %s", f.Type())
	}
}

// Ports FodIdTests.Constructor_RandomPayload21Bytes_Parses.
func TestFromBase64_RandomPayload21Bytes_Parses(t *testing.T) {
	fac := newTestFactory(t)
	f := mustRead(t)(FromBase64(fac.signedBase64(t, canonicalRandomPayload())))

	if f.LicenseID() != canonicalLicenseID {
		t.Errorf("license id %#x", f.LicenseID())
	}
	if !bytes.Equal(f.MatchKey(), canonicalGUID()) {
		t.Errorf("match key %x", f.MatchKey())
	}
}

// Ports FodIdTests.Constructor_RandomPayloadOneByteShort_Throws.
func TestFromBase64_RandomPayloadOneByteShort_IsRefused(t *testing.T) {
	fac := newTestFactory(t)
	payload := canonicalRandomPayload()[:minimumRandomPayloadLength-1]

	f, err := FromBase64(fac.signedBase64(t, payload))

	assertRefused(t, f, err, ParseStatusInvalidTypePayloadLength)
}

// Ports FodIdTests.Constructor_RandomPayloadLargerThanSpec_UsesFirst16ValueBytes.
func TestFromBase64_RandomPayloadLargerThanSpec_UsesFirst16ValueBytes(t *testing.T) {
	fac := newTestFactory(t)
	payload := make([]byte, minimumPayloadLength)
	copy(payload, canonicalRandomPayload()[:minimumRandomPayloadLength])
	for i := minimumRandomPayloadLength; i < len(payload); i++ {
		payload[i] = 0xCC
	}

	f := mustRead(t)(FromBase64(fac.signedBase64(t, payload)))

	if f.Type() != IDTypeRandom || len(f.MatchKey()) != guidLength {
		t.Fatalf("type %s match key length %d", f.Type(), len(f.MatchKey()))
	}
}

// Ports FodIdTests.Constructor_HemPayloadOneByteShort_Throws.
func TestFromBase64_HashedEmailPayloadOneByteShort_IsRefused(t *testing.T) {
	// The canonical flags carry the HashedEmail type, so the 37 byte
	// minimum applies.
	fac := newTestFactory(t)
	payload := canonicalPayload()[:minimumPayloadLength-1]

	f, err := FromBase64(fac.signedBase64(t, payload))

	assertRefused(t, f, err, ParseStatusInvalidTypePayloadLength)
}

// Ports FodIdTests.Constructor_ReservedHeaderOnly_Parses.
func TestFromBase64_ReservedHeaderOnly_Parses(t *testing.T) {
	fac := newTestFactory(t)
	payload := make([]byte, matchKeyOffset)
	payload[flagsOffset] = 0b1100_0001

	f := mustRead(t)(FromBase64(fac.signedBase64(t, payload)))

	if f.Type() != IDTypeReserved || len(f.MatchKey()) != 0 {
		t.Fatalf("type %s match key length %d", f.Type(), len(f.MatchKey()))
	}
}

// Ports FodIdTests.SamePayload_SameMatchKey_DifferentEnvelope.
func TestSamePayload_SameMatchKey_DifferentEnvelope(t *testing.T) {
	fac := newTestFactory(t)
	a := mustRead(t)(FromBase64(fac.signedBase64(t, canonicalPayload())))
	b := mustRead(t)(FromBase64(fac.signedBase64(t, canonicalPayload())))

	// The Match Key is stable across reissues.
	if !bytes.Equal(a.MatchKey(), b.MatchKey()) {
		t.Error("match keys differ")
	}
	// The envelope is not, as the signature is made afresh.
	if bytes.Equal(a.Signature(), b.Signature()) {
		t.Error("signatures are equal")
	}
	if a.AsBase64() == b.AsBase64() {
		t.Error("envelopes are equal")
	}
	if a.Domain() != b.Domain() {
		t.Error("domains differ")
	}
}

// Ports FodIdTests.Construction_DoesNotVerifySignature.
func TestConstruction_DoesNotVerifySignature(t *testing.T) {
	fac := newTestFactory(t)
	raw := fac.signedBytes(t, canonicalPayload())
	raw[len(raw)-1] ^= 0xFF

	f := mustRead(t)(FromByteArray(raw))

	assertCanonical(t, f)
	if s := f.SignatureStatus(fac.publicPEM); s != owid.SignatureInvalid {
		t.Fatalf("signature status %s, want SignatureInvalid", s)
	}
}

// Ports FodIdTests.Verify_WithWrongKey_ReturnsFalse.
func TestVerify_WithWrongKey_ReturnsFalse(t *testing.T) {
	fac := newTestFactory(t)
	f := mustRead(t)(FromBase64(fac.signedBase64(t, canonicalPayload())))
	wrong := newTestFactory(t)

	ok, err := f.Verify(wrong.publicPEM)

	if err != nil || ok {
		t.Fatalf("Verify = %v, %v; want false, nil", ok, err)
	}
}

// Ports FodIdTests.BytesConstructor_RoundTripsThroughBase64.
func TestFromByteArray_RoundTripsThroughBase64(t *testing.T) {
	fac := newTestFactory(t)
	raw := fac.signedBytes(t, canonicalPayload())

	fromBytes := mustRead(t)(FromByteArray(raw))
	roundTripped := mustRead(t)(FromBase64(fromBytes.AsBase64()))

	assertCanonical(t, roundTripped)
}
