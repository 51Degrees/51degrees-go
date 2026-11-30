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

// Ports FodIdTermsTests.cs: the Terms, being the byte after the Match Key
// that names the terms document a 51Did was created under. Every payload
// is built byte by byte with the Terms as the first byte after the Match
// Key, so the same code covers the 32 byte and the 16 byte Match Key and a
// reader that moved the byte would fail. The .NET TermsTable maps to the
// unexported termsNamed, termsAddressFor and termsAddresses.

import (
	"bytes"
	"strings"
	"testing"
)

// Ports FodIdTermsTests.TermsTable_IndexOne_IsTheModelTermsForMarketing2.
func TestTermsTable_IndexOne_IsTheModelTermsForMarketing2(t *testing.T) {
	if got := termsNamed(1); got != termsModelTermsForMarketing2 {
		t.Errorf("termsNamed(1) = %d", got)
	}
	if address, ok := termsAddressFor(1); !ok || address != modelTermsForMarketing2URL {
		t.Errorf("termsAddressFor(1) = %q, %v", address, ok)
	}
}

// Ports FodIdTermsTests.TermsTable_Zero_IsNotStatedAndNotUnknown.
func TestTermsTable_Zero_IsNotStatedAndNotUnknown(t *testing.T) {
	if termsNamed(0) != termsNotStated {
		t.Error("0 is not NotStated")
	}
	if termsNamed(0) == termsUnknown {
		t.Error("0 is Unknown")
	}
	if address, ok := termsAddressFor(0); ok || address != "" {
		t.Errorf("termsAddressFor(0) = %q, %v", address, ok)
	}
	if termsNotStatedIndex != 0 {
		t.Errorf("termsNotStatedIndex = %d", termsNotStatedIndex)
	}
}

// Ports FodIdTermsTests.TermsTable_IndexNotInTheTable_IsUnknownWithNoAddress.
func TestTermsTable_IndexNotInTheTable_IsUnknownWithNoAddress(t *testing.T) {
	for _, index := range []byte{2, 3, 127, 128, 200, 255} {
		if termsNamed(index) != termsUnknown {
			t.Errorf("%d is not Unknown", index)
		}
		if address, ok := termsAddressFor(index); ok || address != "" {
			t.Errorf("termsAddressFor(%d) = %q, %v", index, address, ok)
		}
	}
}

// Ports FodIdTermsTests.TermsTable_EveryNamedDocument_HasAnAddress. Go has
// no enumeration to walk, so the port walks the table and the two values
// that name no document.
func TestTermsTable_EveryNamedDocument_HasAnAddress(t *testing.T) {
	for _, none := range []terms{termsNotStated, termsUnknown} {
		if _, ok := termsAddresses[none]; ok {
			t.Errorf("%d names no document but has an address", none)
		}
	}
	for named, address := range termsAddresses {
		if named == termsNotStated || named == termsUnknown {
			continue
		}
		if termsNamed(byte(named)) != named {
			t.Errorf("%d does not read back from its own index", named)
		}
		if !strings.HasPrefix(address, "https://") {
			t.Errorf("%d has address %q", named, address)
		}
	}
}

// readTerms reads an identifier carrying the given payload.
func readTerms(t *testing.T, fac *testFactory, payload []byte) *FodID {
	t.Helper()
	return mustRead(t)(FromBase64(fac.signedBase64(t, payload)))
}

// Ports FodIdTermsTests.Terms_PayloadEndingAtMatchKey_HasNoAddress.
func TestTerms_PayloadEndingAtMatchKey_HasNoAddress(t *testing.T) {
	fac := newTestFactory(t)

	f := readTerms(t, fac, payloadEndingAtMatchKey())

	if got := termsText(t, f); got != "<none>" {
		t.Errorf("terms %s", got)
	}
	assertCanonical(t, f)
}

// Ports FodIdTermsTests.Terms_ExplicitZeroByte_ReadsAsAbsenceDoes.
func TestTerms_ExplicitZeroByte_ReadsAsAbsenceDoes(t *testing.T) {
	fac := newTestFactory(t)
	absent := readTerms(t, fac, payloadEndingAtMatchKey())
	zero := readTerms(t, fac, withTerms(payloadEndingAtMatchKey(), 0))

	if termsText(t, absent) != termsText(t, zero) {
		t.Error("absent and zero differ")
	}
	if termsText(t, zero) != "<none>" {
		t.Error("zero has an address")
	}
}

// Ports FodIdTermsTests.Terms_IndexOne_IsTheModelTermsAddress.
func TestTerms_IndexOne_IsTheModelTermsAddress(t *testing.T) {
	fac := newTestFactory(t)

	f := readTerms(t, fac, withTerms(payloadEndingAtMatchKey(), 1))

	if got := termsText(t, f); got != modelTermsForMarketing2URL {
		t.Errorf("terms %s", got)
	}
}

// Ports FodIdTermsTests.Terms_IndexNotKnown_HasNoAddress.
func TestTerms_IndexNotKnown_HasNoAddress(t *testing.T) {
	fac := newTestFactory(t)
	for _, index := range []byte{2, 127, 200, 255} {
		f := readTerms(t, fac, withTerms(payloadEndingAtMatchKey(), index))

		if got := termsText(t, f); got != "<none>" {
			t.Errorf("index %d: terms %s", index, got)
		}
	}
}

// Ports FodIdTermsTests.Terms_NotStatedAndNotKnown_BothAnswerWithNoAddress.
func TestTerms_NotStatedAndNotKnown_BothAnswerWithNoAddress(t *testing.T) {
	fac := newTestFactory(t)
	notStated := readTerms(t, fac, withTerms(payloadEndingAtMatchKey(), 0))
	notKnown := readTerms(t, fac, withTerms(payloadEndingAtMatchKey(), 200))

	if termsText(t, notStated) != "<none>" || termsText(t, notKnown) != "<none>" {
		t.Error("an address came back")
	}
}

// Ports FodIdTermsTests.Terms_FollowedByCreatorContext_IsStillReadCorrectly.
// Reading one byte late would give 0x99, an index this package does not
// know, so a wrong offset cannot pass.
func TestTerms_FollowedByCreatorContext_IsStillReadCorrectly(t *testing.T) {
	fac := newTestFactory(t)
	tail := make([]byte, 41)
	tail[0] = 1
	for i := 1; i < len(tail); i++ {
		tail[i] = 0x99
	}

	f := readTerms(t, fac, withTerms(payloadEndingAtMatchKey(), tail...))

	if got := termsText(t, f); got != modelTermsForMarketing2URL {
		t.Errorf("terms %s", got)
	}
	if len(f.MatchKey()) != hashLength {
		t.Errorf("match key length %d", len(f.MatchKey()))
	}
	assertCanonical(t, f)
}

// Ports FodIdTermsTests.Terms_AfterAThirtyTwoByteMatchKey.
func TestTerms_AfterAThirtyTwoByteMatchKey(t *testing.T) {
	fac := newTestFactory(t)
	for _, tc := range []struct {
		index    byte
		expected string
	}{
		{0, "<none>"},
		{1, modelTermsForMarketing2URL},
		{200, "<none>"},
	} {
		f := readTerms(t, fac, withTerms(payloadEndingAtMatchKey(), tc.index))

		if f.Type() != IDTypeHashedEmail {
			t.Errorf("index %d: type %s", tc.index, f.Type())
		}
		if !bytes.Equal(f.MatchKey(), canonicalHash()) {
			t.Errorf("index %d: match key %x", tc.index, f.MatchKey())
		}
		if got := termsText(t, f); got != tc.expected {
			t.Errorf("index %d: terms %s, want %s", tc.index, got, tc.expected)
		}
	}
}

// Ports FodIdTermsTests.Terms_AfterASixteenByteMatchKey. A reader with one
// fixed offset would fail here.
func TestTerms_AfterASixteenByteMatchKey(t *testing.T) {
	fac := newTestFactory(t)
	for _, tc := range []struct {
		index    byte
		expected string
	}{
		{0, "<none>"},
		{1, modelTermsForMarketing2URL},
		{200, "<none>"},
	} {
		f := readTerms(t, fac,
			withTerms(randomPayloadEndingAtMatchKey(), tc.index))

		if f.Type() != IDTypeRandom {
			t.Errorf("index %d: type %s", tc.index, f.Type())
		}
		if len(f.MatchKey()) != guidLength {
			t.Errorf("index %d: match key length %d", tc.index, len(f.MatchKey()))
		}
		if got := termsText(t, f); got != tc.expected {
			t.Errorf("index %d: terms %s, want %s", tc.index, got, tc.expected)
		}
	}
}

// Ports FodIdTermsTests.Terms_AfterASixteenByteMatchKey_LeavesTheGuidIntact.
func TestTerms_AfterASixteenByteMatchKey_LeavesTheGUIDIntact(t *testing.T) {
	fac := newTestFactory(t)

	f := readTerms(t, fac, withTerms(randomPayloadEndingAtMatchKey(), 1))

	if !bytes.Equal(f.MatchKey(), canonicalGUID()) {
		t.Errorf("match key %x", f.MatchKey())
	}
	if got := termsText(t, f); got != modelTermsForMarketing2URL {
		t.Errorf("terms %s", got)
	}
}

// Ports FodIdTermsTests.Terms_ReservedType_HasNoAddress.
func TestTerms_ReservedType_HasNoAddress(t *testing.T) {
	fac := newTestFactory(t)
	payload := make([]byte, matchKeyOffset+50)
	payload[flagsOffset] = 0b1100_0001
	payload[len(payload)-1] = 1

	f := readTerms(t, fac, payload)

	if f.Type() != IDTypeReserved || len(f.MatchKey()) != 50 {
		t.Errorf("type %s match key length %d", f.Type(), len(f.MatchKey()))
	}
	if got := termsText(t, f); got != "<none>" {
		t.Errorf("terms %s", got)
	}
}

// Ports FodIdTermsTests.Terms_SurvivesABase64RoundTrip.
func TestTerms_SurvivesABase64RoundTrip(t *testing.T) {
	fac := newTestFactory(t)
	first := readTerms(t, fac, withTerms(payloadEndingAtMatchKey(), 1))

	second := mustRead(t)(FromBase64(first.AsBase64URL()))

	if termsText(t, first) != termsText(t, second) ||
		termsText(t, second) != modelTermsForMarketing2URL {
		t.Errorf("terms %s then %s", termsText(t, first), termsText(t, second))
	}
}
