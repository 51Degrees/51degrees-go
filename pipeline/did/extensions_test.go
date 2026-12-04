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

// Ports FodIdExtensionsTests.cs. The .NET As51Did extension on a string is
// FromBase64 in Go.

import "testing"

// Ports FodIdExtensionsTests.StringAs51Did_ParsesAValidIdentifier.
func TestStringAs51Did_ParsesAValidIdentifier(t *testing.T) {
	fac := newTestFactory(t)

	f := mustRead(t)(FromBase64(fac.signedBase64(t, canonicalPayload())))

	// The canonical payload carries the HashedEmail type in its flags.
	if f.Type() != IDTypeHashedEmail {
		t.Errorf("type %s", f.Type())
	}
	if f.LicenseID() != canonicalLicenseID {
		t.Errorf("license id %#x", f.LicenseID())
	}
	if f.Domain() != testDomain {
		t.Errorf("domain %q", f.Domain())
	}
	if len(f.MatchKey()) != hashLength {
		t.Errorf("match key length %d", len(f.MatchKey()))
	}
}

// Ports FodIdExtensionsTests.StringAs51Did_InvalidValueThrowsFormatException.
func TestStringAs51Did_InvalidValueIsInvalidBase64(t *testing.T) {
	f, err := FromBase64("this is not a valid base64 51Did")

	assertRefused(t, f, err, ParseStatusInvalidBase64)
}
