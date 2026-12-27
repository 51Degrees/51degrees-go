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

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"math/big"
	"strings"
	"testing"
)

// A key directory nested 64 levels deep, counting its outermost object, is
// read, and one nested 65 levels deep is not. A bracket inside a string is
// not a level.
func TestADirectoryIsReadTo64Levels(t *testing.T) {
	nested := func(levels int) string {
		// The object itself is the first level.
		return strings.TrimSuffix(testDirectory(""), "}") + `,"extra":` +
			strings.Repeat("[", levels-1) + strings.Repeat("]", levels-1) + "}"
	}
	for _, c := range []struct {
		name, body, status, reason string
	}{
		{"64 levels", nested(64), StatusVerified, ReasonVerified},
		{"65 levels", nested(65), StatusUnverified, ReasonDirectoryUnavailable},
		{"brackets in a string", testDirectory(`a\"` + strings.Repeat("[{", 70)),
			StatusVerified, ReasonVerified},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, newFakeTransport().with(testDirectoryURL,
				directoryResponse(c.body)), nil)
			wantOutcome(t, h.process(t, newSigner().signRequest().evidence("header")),
				c.status, c.reason)
		})
	}
}

// A key's kty and crv are matched as RFC 7518 and RFC 8037 write them, so a
// key with either missing or in another case is not the key type the
// signature needs, and the signature does not check out.
func TestAKeyTypeAndCurveAreMatchedAsWritten(t *testing.T) {
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	encoded := func(n *big.Int) string {
		return base64.RawURLEncoding.EncodeToString(n.FillBytes(make([]byte, keyCoordinateBytes)))
	}
	signECDSA := func(b []byte) []byte {
		digest := sha256.Sum256(b)
		r, s, err := ecdsa.Sign(rand.Reader, private, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		return append(r.FillBytes(make([]byte, keyCoordinateBytes)),
			s.FillBytes(make([]byte, keyCoordinateBytes))...)
	}
	okp := fmt.Sprintf(`,"x":%q`, testX)
	ec := fmt.Sprintf(`,"x":%q,"y":%q`, encoded(private.X), encoded(private.Y))
	for _, c := range []struct {
		name, key, algorithm string
		sign                 func([]byte) []byte
		verified             bool
	}{
		{"OKP on Ed25519", `"kty":"OKP","crv":"Ed25519"` + okp, AlgorithmEd25519, nil, true},
		{"OKP with no crv", `"kty":"OKP"` + okp, AlgorithmEd25519, nil, false},
		{"OKP on ed25519", `"kty":"OKP","crv":"ed25519"` + okp, AlgorithmEd25519, nil, false},
		{"okp on Ed25519", `"kty":"okp","crv":"Ed25519"` + okp, AlgorithmEd25519, nil, false},
		{"EC on P-256", `"kty":"EC","crv":"P-256"` + ec, AlgorithmECDSAP256SHA256, signECDSA, true},
		{"EC with no crv", `"kty":"EC"` + ec, AlgorithmECDSAP256SHA256, signECDSA, false},
		{"EC on p-256", `"kty":"EC","crv":"p-256"` + ec, AlgorithmECDSAP256SHA256, signECDSA, false},
		{"ec on P-256", `"kty":"ec","crv":"P-256"` + ec, AlgorithmECDSAP256SHA256, signECDSA, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, newFakeTransport().with(testDirectoryURL,
				directoryResponse(`{"keys":[{"kid":"named",`+c.key+`}]}`)), nil)
			s := newSigner()
			s.keyID, s.algorithm, s.sign = ptr("named"), ptr(c.algorithm), c.sign
			d := h.process(t, s.signRequest().evidence("header"))
			if c.verified {
				wantOutcome(t, d, StatusVerified, ReasonVerified)
			} else {
				wantOutcome(t, d, StatusInvalid, ReasonSignatureMismatch)
			}
		})
	}
}

// A key on another curve is for another algorithm than the one the signature
// names, so the algorithm is unsupported.
func TestAnECKeyOnAnotherCurveIsUnsupported(t *testing.T) {
	h := newHarness(t, newFakeTransport().with(testDirectoryURL, directoryResponse(
		`{"keys":[{"kid":"named","kty":"EC","crv":"P-384","x":"AA","y":"AA"}]}`)), nil)
	s := newSigner()
	s.keyID, s.algorithm = ptr("named"), ptr(AlgorithmECDSAP256SHA256)
	wantOutcome(t, h.process(t, s.signRequest().evidence("header")),
		StatusUnverified, ReasonUnsupportedAlgorithm)
}

// RFC 7518 section 6.3.1.1 has an RSA modulus use the minimum number of
// octets, so one written with a zero octet in front is not read as a key, and
// neither is a key whose kty is not RSA as written.
// See https://www.rfc-editor.org/rfc/rfc7518.html#section-6.3.1.1
func TestAnRSAKeyIsReadOnlyAsItsStandardWritesIt(t *testing.T) {
	private, err := rsa.GenerateKey(rand.Reader, minimumRSAModulusBits)
	if err != nil {
		t.Fatal(err)
	}
	modulus := private.N.Bytes()
	for _, c := range []struct {
		name, keyType  string
		modulus        []byte
		status, reason string
	}{
		{"as written", "RSA", modulus, StatusVerified, ReasonVerified},
		{"a zero octet in front", "RSA", append([]byte{0}, modulus...), StatusInvalid, ReasonSignatureMismatch},
		{"another case", "rsa", modulus, StatusInvalid, ReasonSignatureMismatch},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, newFakeTransport().with(testDirectoryURL, directoryResponse(fmt.Sprintf(
				`{"keys":[{"kid":"named","kty":%q,"e":"AQAB","n":%q}]}`, c.keyType,
				base64.RawURLEncoding.EncodeToString(c.modulus)))), nil)
			s := newSigner()
			s.keyID, s.algorithm = ptr("named"), ptr(AlgorithmRSAPSSSHA512)
			s.sign = func(b []byte) []byte {
				digest := sha512.Sum512(b)
				out, err := rsa.SignPSS(rand.Reader, private, crypto.SHA512, digest[:],
					&rsa.PSSOptions{SaltLength: sha512.Size})
				if err != nil {
					t.Fatal(err)
				}
				return out
			}
			wantOutcome(t, h.process(t, s.signRequest().evidence("header")), c.status, c.reason)
		})
	}
}
