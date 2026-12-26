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
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"math/big"
	"strings"
)

// maximumRSAModulusBits is the largest RSA key the Element verifies with.
// The time a check takes grows with the key, so a larger key counts as one
// that cannot be read.
const maximumRSAModulusBits = 8192

// minimumRSAModulusBits is the smallest RSA key the Element verifies with. A
// smaller key counts as one that cannot be read.
const minimumRSAModulusBits = 2048

// verifyPSS checks an RSA-PSS signature. The tests replace it to see whether
// a key reached the check at all.
var verifyPSS = rsa.VerifyPSS

// keyCoordinateBytes is the length of an Ed25519 public key, and of each
// P-256 coordinate and each half of a P-256 signature.
const keyCoordinateBytes = 32

// algorithmResolution is the algorithm a signature is checked with, and
// whether the Element checks it.
type algorithmResolution struct {
	name      string
	supported bool
}

// resolveAlgorithm settles the algorithm from the key and the signature's
// alg parameter. Where both name one and they differ there is nothing safe
// to check with, so the algorithm is unsupported and the name reported is
// the one the signature asked for. Where neither names one, the name
// reported is whatever the key said about itself.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L722-L757
func resolveAlgorithm(k *jsonWebKey, signatureAlgorithm string) algorithmResolution {
	fromKey, keyNames := algorithmFromKey(k)
	fromSignature := strings.ToLower(signatureAlgorithm)
	if keyNames && fromSignature != "" && fromKey != fromSignature {
		return algorithmResolution{name: fromSignature}
	}
	chosen := fromSignature
	if chosen == "" && keyNames {
		chosen = fromKey
	}
	if chosen == "" && !keyNames {
		name := k.keyType
		if k.hasAlgorithm {
			name = k.algorithm
		}
		return algorithmResolution{name: name}
	}
	return algorithmResolution{name: chosen, supported: isSupported(chosen)}
}

// isSupported reports whether the Element verifies the algorithm.
func isSupported(algorithm string) bool {
	switch algorithm {
	case AlgorithmEd25519, AlgorithmRSAPSSSHA512, AlgorithmECDSAP256SHA256:
		return true
	}
	return false
}

// algorithmFromKey gives the RFC 9421 name of the algorithm the key is for,
// and false where the key names none. A key names its own algorithm in the
// JOSE names RFC 7518 and RFC 8037 register, which are not the RFC 9421
// names a signature uses. An RSA key on its own does not say which RSA
// algorithm it is for, so the signature has to.
func algorithmFromKey(k *jsonWebKey) (string, bool) {
	if k.algorithm != "" {
		switch strings.ToUpper(k.algorithm) {
		case "EDDSA":
			return AlgorithmEd25519, true
		case "PS512":
			return AlgorithmRSAPSSSHA512, true
		case "ES256":
			return AlgorithmECDSAP256SHA256, true
		case "HS256":
			return AlgorithmHMACSHA256, true
		}
		// A JOSE algorithm with no RFC 9421 name the Element verifies is
		// reported as it was written.
		return strings.ToLower(k.algorithm), true
	}
	switch k.keyType {
	case "OKP":
		if k.curve == "Ed25519" {
			return AlgorithmEd25519, true
		}
		return strings.ToLower(k.curve), k.hasCurve
	case "EC":
		// The name in another case still says which algorithm the key is
		// for, and verifyECDSA does not read a key written that way.
		if strings.EqualFold(k.curve, "P-256") {
			return AlgorithmECDSAP256SHA256, true
		}
		return strings.ToLower(k.curve), k.hasCurve
	case "oct":
		// A shared secret, which the Web Bot Auth protocol forbids for
		// signing requests.
		return AlgorithmHMACSHA256, true
	}
	return "", false
}

// verify checks signature over message with the key. A key that cannot be
// read counts as a signature that did not check out, because a signature
// that cannot be checked has not been checked.
func verify(algorithm string, k *jsonWebKey, message, signature []byte) bool {
	switch algorithm {
	case AlgorithmEd25519:
		return verifyEd25519(k, message, signature)
	case AlgorithmRSAPSSSHA512:
		return verifyRSAPSS(k, message, signature)
	case AlgorithmECDSAP256SHA256:
		return verifyECDSA(k, message, signature)
	}
	return false
}

// verifyEd25519 checks Ed25519 with an OKP key on the Ed25519 curve. RFC 8037
// section 2 has the key name both, and RFC 7517 section 4 makes the names
// case sensitive, so each check here takes only the names as written.
// See https://www.rfc-editor.org/rfc/rfc8037.html#section-2
// and https://www.rfc-editor.org/rfc/rfc7517.html#section-4
func verifyEd25519(k *jsonWebKey, message, signature []byte) bool {
	if k.keyType != "OKP" || k.curve != "Ed25519" {
		return false
	}
	public, ok := decodeURLSafe(k.x)
	if !ok || len(public) != ed25519.PublicKeySize {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(public), message, signature)
}

// verifyRSAPSS checks RSA-PSS with SHA-512 and a salt as long as the hash,
// as RFC 9421 section 3.3.1 specifies. RFC 7518 section 6.3.1.1 has the
// modulus use the minimum number of octets, so one that starts with a zero
// octet cannot be read.
// See https://www.rfc-editor.org/rfc/rfc7518.html#section-6.3.1.1
func verifyRSAPSS(k *jsonWebKey, message, signature []byte) bool {
	if k.keyType != "RSA" {
		return false
	}
	n, ok := decodeURLSafe(k.modulus)
	if !ok || len(n) == 0 || n[0] == 0 {
		return false
	}
	e, ok := decodeURLSafe(k.exponent)
	if !ok || len(e) == 0 || len(e) > 4 {
		return false
	}
	exponent := new(big.Int).SetBytes(e)
	if !exponent.IsInt64() || exponent.Int64() < 2 {
		return false
	}
	modulus := new(big.Int).SetBytes(n)
	if modulus.BitLen() < minimumRSAModulusBits || modulus.BitLen() > maximumRSAModulusBits {
		return false
	}
	public := &rsa.PublicKey{N: modulus, E: int(exponent.Int64())}
	digest := sha512.Sum512(message)
	return verifyPSS(public, crypto.SHA512, digest[:], signature,
		&rsa.PSSOptions{SaltLength: sha512.Size, Hash: crypto.SHA512}) == nil
}

// verifyECDSA checks ECDSA over P-256 with SHA-256, where the signature is r
// and s side by side as RFC 9421 section 3.3.4 specifies rather than DER.
func verifyECDSA(k *jsonWebKey, message, signature []byte) bool {
	if k.keyType != "EC" || k.curve != "P-256" {
		return false
	}
	x, okX := decodeURLSafe(k.x)
	y, okY := decodeURLSafe(k.y)
	if !okX || !okY || len(x) != keyCoordinateBytes || len(y) != keyCoordinateBytes ||
		len(signature) != 2*keyCoordinateBytes {
		return false
	}
	curve := elliptic.P256()
	public := &ecdsa.PublicKey{Curve: curve,
		X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
	if !curve.IsOnCurve(public.X, public.Y) {
		return false
	}
	digest := sha256.Sum256(message)
	r := new(big.Int).SetBytes(signature[:keyCoordinateBytes])
	s := new(big.Int).SetBytes(signature[keyCoordinateBytes:])
	return ecdsa.Verify(public, digest[:], r, s)
}
