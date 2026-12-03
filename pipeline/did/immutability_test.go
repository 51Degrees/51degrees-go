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

// A FodID holds its own copy of the envelope, so nothing a caller does to
// the bytes or the OWID it was read from, or to a slice it hands out,
// changes it.

import (
	"bytes"
	"testing"
)

// snapshot is everything a FodID answers with, for comparison after a
// caller has changed something.
type snapshot struct {
	base64    string
	matchKey  []byte
	payload   []byte
	signature []byte
	licenseID uint32
	terms     string
	usage     Usage
	idType    IDType
}

func snapshotOf(t *testing.T, f *FodID) snapshot {
	t.Helper()
	return snapshot{
		base64:    f.AsBase64(),
		matchKey:  f.MatchKey(),
		payload:   f.Payload(),
		signature: f.Signature(),
		licenseID: f.LicenseID(),
		terms:     termsText(t, f),
		usage:     f.Usage(),
		idType:    f.Type(),
	}
}

func assertUnchanged(t *testing.T, f *FodID, before snapshot, fac *testFactory) {
	t.Helper()
	after := snapshotOf(t, f)
	if after.base64 != before.base64 ||
		!bytes.Equal(after.matchKey, before.matchKey) ||
		!bytes.Equal(after.payload, before.payload) ||
		!bytes.Equal(after.signature, before.signature) ||
		after.licenseID != before.licenseID || after.terms != before.terms ||
		after.usage != before.usage || after.idType != before.idType {
		t.Fatal("the FodID changed")
	}
	if ok, err := f.Verify(fac.publicPEM); !ok || err != nil {
		t.Fatalf("the FodID no longer verifies: %v %v", ok, err)
	}
}

// spec: identifier-layout.md, Envelope (the FodID is the envelope that was
// read): changing the input slice after the read changes nothing.
func TestFromByteArray_ChangingTheInputChangesNothing(t *testing.T) {
	fac := newTestFactory(t)
	raw := fac.signedBytes(t, canonicalPayload())
	f := mustRead(t)(FromByteArray(raw))
	before := snapshotOf(t, f)

	for i := range raw {
		raw[i] ^= 0xFF
	}

	assertUnchanged(t, f, before, fac)
}

// spec: identifier-layout.md, Envelope: changing what the OWID passed to
// FromOwid hands out changes nothing. An owid.OWID has no setters and hands
// out copies, so its returned slices are the only handle a caller has.
func TestFromOwid_ChangingTheOwidChangesNothing(t *testing.T) {
	fac := newTestFactory(t)
	o := fac.signedOwid(t, canonicalPayload())
	f := mustRead(t)(FromOwid(o))
	before := snapshotOf(t, f)

	for _, b := range [][]byte{o.Payload(), o.Signature()} {
		for i := range b {
			b[i] ^= 0xFF
		}
	}
	if raw, err := o.AsByteArray(); err == nil {
		for i := range raw {
			raw[i] ^= 0xFF
		}
	}

	assertUnchanged(t, f, before, fac)
}

// spec: identifier-layout.md, Envelope: the OWID a FodID hands out is a
// copy, so changing it changes nothing.
func TestOwid_IsACopy(t *testing.T) {
	fac := newTestFactory(t)
	o := fac.signedOwid(t, canonicalPayload())
	f := mustRead(t)(FromOwid(o))
	before := snapshotOf(t, f)

	out := f.Owid()
	if out == o || out == f.Owid() || out == f.envelope {
		t.Fatal("Owid hands out an OWID it shares")
	}
	for _, b := range [][]byte{out.Payload(), out.Signature()} {
		for i := range b {
			b[i] ^= 0xFF
		}
	}

	assertUnchanged(t, f, before, fac)
}

// spec: identifier-layout.md, Match Key (the stable part of the
// identifier): every slice a FodID returns is a copy.
func TestReturnedSlices_AreCopies(t *testing.T) {
	fac := newTestFactory(t)
	f := mustRead(t)(FromBase64(fac.signedBase64(t, canonicalPayload())))
	before := snapshotOf(t, f)

	for _, b := range [][]byte{
		f.MatchKey(), f.Payload(), f.Signature(), f.AsByteArray(),
	} {
		for i := range b {
			b[i] ^= 0xFF
		}
	}

	assertUnchanged(t, f, before, fac)
}
