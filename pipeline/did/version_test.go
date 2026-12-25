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

// Ports FodIdVersionTests.cs: the payload version, being bits 4 and 5 of
// the flags byte. This package reads version 0 and refuses every other
// version rather than reading its fields, because a later version exists
// precisely because a field moved.

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// withVersion returns the payload with its version bits set to the given
// version, leaving every other bit of the flags byte alone.
func withVersion(payload []byte, version byte) []byte {
	changed := append([]byte{}, payload...)
	changed[flagsOffset] = payload[flagsOffset]&0b1100_1111 | version<<4
	return changed
}

// Ports FodIdVersionTests.Version_Zero_ReadsEveryField.
func TestVersion_Zero_ReadsEveryField(t *testing.T) {
	fac := newTestFactory(t)

	f := mustRead(t)(FromBase64(fac.signedBase64(t, canonicalPayload())))

	if f.Type() != IDTypeHashedEmail || f.Usage() != UsagePersonalized {
		t.Errorf("type %s usage %s", f.Type(), f.Usage())
	}
	if f.LicenseID() != canonicalLicenseID ||
		!bytes.Equal(f.MatchKey(), canonicalHash()) {
		t.Error("license id or match key differs")
	}
	if got := termsText(t, f); got != modelTermsForMarketing2URL {
		t.Errorf("terms %s", got)
	}
}

// Ports FodIdVersionTests.Version_NotZero_IsRefused.
func TestVersion_NotZero_IsRefused(t *testing.T) {
	fac := newTestFactory(t)
	for _, version := range []byte{1, 2, 3} {
		f, err := FromBase64(fac.signedBase64(
			t, withVersion(canonicalPayload(), version)))

		pe := assertRefused(t, f, err, ParseStatusUnsupportedPayloadVersion)
		if pe.PayloadVersion != int(version) {
			t.Errorf("version %d: the error names %d", version, pe.PayloadVersion)
		}
	}
}

// Ports FodIdVersionTests.Version_NotZero_MessageNamesTheVersion.
func TestVersion_NotZero_MessageNamesTheVersion(t *testing.T) {
	fac := newTestFactory(t)
	for _, version := range []byte{1, 2, 3} {
		_, err := FromBase64(fac.signedBase64(
			t, withVersion(canonicalPayload(), version)))

		if err == nil {
			t.Fatalf("version %d was read", version)
		}
		for _, want := range []string{
			fmt.Sprintf("version %d", version), "UnsupportedPayloadVersion",
		} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("message %q lacks %q", err.Error(), want)
			}
		}
	}
}

// Ports FodIdVersionTests.Version_NotZero_ExposesNoFields.
func TestVersion_NotZero_ExposesNoFields(t *testing.T) {
	fac := newTestFactory(t)

	f, err := FromBase64(fac.signedBase64(t, withVersion(canonicalPayload(), 1)))

	if err == nil || f != nil {
		t.Fatalf("a value came back: %v, %v", f, err)
	}
}

// Ports FodIdVersionTests.Version_Zero_ReadsWithAnyUsageAndType.
func TestVersion_Zero_ReadsWithAnyUsageAndType(t *testing.T) {
	fac := newTestFactory(t)
	for _, tc := range []struct {
		flags  byte
		idType IDType
		usage  Usage
	}{
		{0b0000_0001, IDTypeProbabilistic, UsageNonMarketing},
		{0b0000_1011, IDTypeProbabilistic, UsageStandard},
		{0b0100_0111, IDTypeRandom, UsagePersonalized},
		{0b1000_0101, IDTypeHashedEmail, UsagePersonalized},
		{0b1100_0011, IDTypeReserved, UsageStandard},
	} {
		payload := payloadEndingAtMatchKey()
		if tc.idType == IDTypeRandom {
			payload = randomPayloadEndingAtMatchKey()
		}
		payload[flagsOffset] = tc.flags

		f := mustRead(t)(FromBase64(fac.signedBase64(t, payload)))

		if f.Type() != tc.idType || f.Usage() != tc.usage {
			t.Errorf("flags %08b: %s %s, want %s %s",
				tc.flags, f.Type(), f.Usage(), tc.idType, tc.usage)
		}
	}
}

// Ports FodIdVersionTests.Version_NotZero_IsRefusedWhateverTheOtherBits.
func TestVersion_NotZero_IsRefusedWhateverTheOtherBits(t *testing.T) {
	fac := newTestFactory(t)
	for _, flags := range []byte{
		0b0001_0000, 0b0010_0111, 0b0111_0001, 0b1011_0101, 0b1101_0011,
	} {
		payload := payloadEndingAtMatchKey()
		payload[flagsOffset] = flags

		f, err := FromBase64(fac.signedBase64(t, payload))

		assertRefused(t, f, err, ParseStatusUnsupportedPayloadVersion)
	}
}
