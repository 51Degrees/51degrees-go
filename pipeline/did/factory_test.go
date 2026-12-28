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

// Shared helpers for the 51Did tests, ported from FodIdTestFactory.cs. A
// factory holds a fresh ECDSA P-256 key pair and signs real OWID envelopes
// with it. The envelope bytes are written here by hand rather than through
// the OWID library, because the library's creator stamps the current time
// and its own domain, whereas these tests need to choose both. The layout
// written is the one the OWID reader reads: the version byte 3, the ASCII
// domain with a zero terminator, the date as four little endian bytes of
// minutes since 2020-01-01T00:00:00Z, the four byte little endian payload
// length, the payload and the 64 byte signature. The signature is ECDSA
// P-256 over SHA-256 of everything before it, r followed by s, each a fixed
// 32 bytes, which is what owid-go's VerifyByteArray reads.

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/did/internal/owid"
)

const (
	// testDomain is the domain stamped into every signed test envelope.
	testDomain = "51degrees.com"

	// canonicalFlags (0x85) is the personalized marketing usage in bits 0
	// to 2, the payload version 0 in bits 4 and 5 and the HashedEmail type
	// in bits 6 and 7, so the 32 byte Match Key applies.
	canonicalFlags byte = 0b1000_0101

	// marketingTermsIndex is the Terms index a marketing identifier
	// carries, being the Model Terms for Marketing version 2.
	marketingTermsIndex byte = 1

	// nonMarketingTermsIndex is the Terms index a non-marketing identifier
	// carries.
	nonMarketingTermsIndex byte = 0

	// canonicalLicenseID is the canonical License Id, written little
	// endian.
	canonicalLicenseID uint32 = 0x12345678

	// testSignatureLength is the length of an OWID signature.
	testSignatureLength = 64

	// modelTermsForMarketing2URL is the address index 1 stands for, written
	// out rather than taken from the reader, because a test comparing the
	// reader with itself would pass whatever the reader said.
	modelTermsForMarketing2URL = "https://m4ow.uk/mtm/2.txt"

	// envelopeVersion is the OWID version the remote server issues.
	envelopeVersion byte = 3
)

// dateBase is the moment an envelope date counts minutes from.
var dateBase = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

// canonicalHash returns the canonical 32 byte Match Key, bytes 0x20 to
// 0x3F.
func canonicalHash() []byte {
	h := make([]byte, hashLength)
	for i := range h {
		h[i] = byte(0x20 + i)
	}
	return h
}

// canonicalGUID returns the canonical 16 byte Random Match Key, bytes 0x40
// to 0x4F.
func canonicalGUID() []byte {
	g := make([]byte, guidLength)
	for i := range g {
		g[i] = byte(0x40 + i)
	}
	return g
}

func writeCanonicalLicenseID(payload []byte) {
	// Little endian, low byte first.
	payload[licenseIDOffset+0] = 0x78
	payload[licenseIDOffset+1] = 0x56
	payload[licenseIDOffset+2] = 0x34
	payload[licenseIDOffset+3] = 0x12
}

// payloadEndingAtMatchKey is the canonical payload cut off at the end of
// the Match Key, so it carries no Terms byte. A reader takes that as a
// Terms of zero.
func payloadEndingAtMatchKey() []byte {
	payload := make([]byte, minimumPayloadLength)
	payload[flagsOffset] = canonicalFlags
	writeCanonicalLicenseID(payload)
	copy(payload[matchKeyOffset:], canonicalHash())
	return payload
}

// withTerms returns the payload with the given bytes appended, which is
// where the Terms and anything after it sit, whatever the Match Key
// length.
func withTerms(payload []byte, tail ...byte) []byte {
	extended := make([]byte, 0, len(payload)+len(tail))
	extended = append(extended, payload...)
	return append(extended, tail...)
}

// canonicalPayload is the canonical 38 byte payload an issuer writes for a
// personalized marketing identifier, ending in the marketing Terms byte.
func canonicalPayload() []byte {
	return withTerms(payloadEndingAtMatchKey(), marketingTermsIndex)
}

// randomPayloadEndingAtMatchKey is the canonical Random payload cut off at
// the end of its GUID, so it carries no Terms byte.
func randomPayloadEndingAtMatchKey() []byte {
	payload := make([]byte, minimumRandomPayloadLength)
	payload[flagsOffset] = byte(IDTypeRandom)<<6 | 0b001
	writeCanonicalLicenseID(payload)
	copy(payload[matchKeyOffset:], canonicalGUID())
	return payload
}

// canonicalRandomPayload is the canonical 22 byte Random payload an issuer
// writes for a non-marketing identifier.
func canonicalRandomPayload() []byte {
	return withTerms(randomPayloadEndingAtMatchKey(), nonMarketingTermsIndex)
}

// payloadOfType is a zeroed payload of the given length whose flags byte, if
// there is one, carries the type and the personalized usage bits.
func payloadOfType(t IDType, length int) []byte {
	payload := make([]byte, length)
	if length > 0 {
		payload[flagsOffset] = byte(t)<<6 | 0b101
	}
	return payload
}

// unsignedBytes returns the bytes of a version 3 envelope up to but not
// including the signature, which is the data the signature covers.
func unsignedBytes(payload []byte, date time.Time, domain string) []byte {
	var b bytes.Buffer
	b.WriteByte(envelopeVersion)
	b.WriteString(domain)
	b.WriteByte(0)
	var minutes uint32
	if d := date.UTC().Sub(dateBase); d > 0 {
		minutes = uint32(d / time.Minute)
	}
	var four [4]byte
	binary.LittleEndian.PutUint32(four[:], minutes)
	b.Write(four[:])
	binary.LittleEndian.PutUint32(four[:], uint32(len(payload)))
	b.Write(four[:])
	b.Write(payload)
	return b.Bytes()
}

// testFactory signs envelopes with its own key pair.
type testFactory struct {
	key       *ecdsa.PrivateKey
	publicPEM string
}

// newTestFactory generates a fresh ECDSA P-256 key pair.
func newTestFactory(t testing.TB) *testFactory {
	t.Helper()
	f, err := newFactory()
	if err != nil {
		t.Fatalf("creating the test key pair: %v", err)
	}
	return f
}

func newFactory() (*testFactory, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	pemText, err := publicKeyPEM(&key.PublicKey)
	if err != nil {
		return nil, err
	}
	return &testFactory{key: key, publicPEM: pemText}, nil
}

// publicKeyPEM marshals a public key as SubjectPublicKeyInfo PEM, which is
// what owid-go's NewCryptoVerifyOnly reads.
func publicKeyPEM(public *ecdsa.PublicKey) (string, error) {
	spki, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(
		&pem.Block{Type: "PUBLIC KEY", Bytes: spki})), nil
}

// sign returns the 64 byte r followed by s signature over SHA-256 of data.
// The ASN.1 signature is opened and each integer written right aligned into
// its fixed 32 byte half.
func (f *testFactory) sign(data []byte) ([]byte, error) {
	h := sha256.Sum256(data)
	der, err := ecdsa.SignASN1(rand.Reader, f.key, h[:])
	if err != nil {
		return nil, err
	}
	var rs struct{ R, S *big.Int }
	rest, err := asn1.Unmarshal(der, &rs)
	if err != nil {
		return nil, err
	}
	if len(rest) != 0 {
		return nil, errors.New("trailing bytes after the ASN.1 signature")
	}
	signature := make([]byte, testSignatureLength)
	rs.R.FillBytes(signature[:testSignatureLength/2])
	rs.S.FillBytes(signature[testSignatureLength/2:])
	return signature, nil
}

// envelope returns the bytes of a signed envelope, without a testing.TB, for
// the examples.
func (f *testFactory) envelope(
	payload []byte, date time.Time, domain string) ([]byte, error) {
	unsigned := unsignedBytes(payload, date, domain)
	signature, err := f.sign(unsigned)
	if err != nil {
		return nil, err
	}
	return append(unsigned, signature...), nil
}

// signedBytesAt returns the raw bytes of a signed envelope with the date and
// domain given, for tests that need to damage the envelope after signing.
func (f *testFactory) signedBytesAt(
	t testing.TB, payload []byte, date time.Time, domain string) []byte {
	t.Helper()
	b, err := f.envelope(payload, date, domain)
	if err != nil {
		t.Fatalf("signing the test envelope: %v", err)
	}
	return b
}

// signedBytes returns the raw bytes of a signed envelope dated now.
func (f *testFactory) signedBytes(t testing.TB, payload []byte) []byte {
	t.Helper()
	return f.signedBytesAt(t, payload, time.Now(), testDomain)
}

// signedOwidAt returns a signed envelope read back through the OWID
// library's own parse, so that what the test holds is exactly what a
// caller would hold.
func (f *testFactory) signedOwidAt(
	t testing.TB, payload []byte, date time.Time, domain string) *owid.OWID {
	t.Helper()
	o, err := owid.FromByteArray(f.signedBytesAt(t, payload, date, domain))
	if err != nil {
		t.Fatalf("the factory wrote an envelope the OWID reader refused: %v",
			err)
	}
	return o
}

// signedOwid returns a signed envelope dated now as an OWID.
func (f *testFactory) signedOwid(t testing.TB, payload []byte) *owid.OWID {
	t.Helper()
	return f.signedOwidAt(t, payload, time.Now(), testDomain)
}

// signedBase64 returns a signed envelope dated now in the standard base64
// alphabet with padding, as the remote server issues it.
func (f *testFactory) signedBase64(t testing.TB, payload []byte) string {
	t.Helper()
	return base64.StdEncoding.EncodeToString(f.signedBytes(t, payload))
}

// mustRead returns a function that fails the test unless the read it is
// given succeeded, so that a read can be written as
// mustRead(t)(FromBase64(value)).
func mustRead(t testing.TB) func(*FodID, error) *FodID {
	return func(f *FodID, err error) *FodID {
		t.Helper()
		if err != nil {
			t.Fatalf("the read should have succeeded: %v", err)
		}
		if f == nil {
			t.Fatal("a successful read hands back a value")
		}
		return f
	}
}

// assertRefused fails the test unless the read was refused with a
// *ParseError carrying the expected status and handed back no value. It
// returns the error for further checks.
func assertRefused(
	t testing.TB, f *FodID, err error, expected ParseStatus) *ParseError {
	t.Helper()
	if f != nil {
		t.Errorf("a failed read never hands back a value")
	}
	if err == nil {
		t.Fatalf("the read should have failed with %s", expected)
	}
	var pe *ParseError
	if !errors.As(err, &pe) {
		t.Fatalf("the error is %T, not *ParseError: %v", err, err)
	}
	if pe.Status != expected {
		t.Fatalf("status %s, want %s (%v)", pe.Status, expected, err)
	}
	return pe
}

// statusOf returns the status of a *ParseError, or ParseStatusParsed for a
// nil error.
func statusOf(t testing.TB, err error) ParseStatus {
	t.Helper()
	if err == nil {
		return ParseStatusParsed
	}
	var pe *ParseError
	if !errors.As(err, &pe) {
		t.Fatalf("the error is %T, not *ParseError: %v", err, err)
	}
	return pe.Status
}

// termsText returns the Terms address, or "<none>" where there is none,
// failing the test if the two halves of the answer disagree.
func termsText(t testing.TB, f *FodID) string {
	t.Helper()
	address, ok := f.Terms()
	if !ok {
		if address != "" {
			t.Errorf("no address but the text is %q", address)
		}
		return "<none>"
	}
	return address
}

// TestFactory_WritesAnEnvelopeTheOwidReaderAccepts checks the factory
// itself, as FodIdTestFactory.SignedOwid asserts on every call.
func TestFactory_WritesAnEnvelopeTheOwidReaderAccepts(t *testing.T) {
	// FodIdTestFactory.SignedOwid (its built-in assertion)
	f := newTestFactory(t)
	o := f.signedOwid(t, canonicalPayload())
	if o.Version() != envelopeVersion || o.Domain() != testDomain {
		t.Fatalf("version %d domain %q", o.Version(), o.Domain())
	}
	ok, err := o.VerifyWithPublicKey(f.publicPEM)
	if err != nil || !ok {
		t.Fatalf("the factory's own signature does not verify: %v %v", ok, err)
	}
}
