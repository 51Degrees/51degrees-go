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

import (
	"encoding/base64"
	"encoding/binary"
	"strings"
	"time"
	"unicode"

	"github.com/51Degrees/51degrees-go/pipeline/v4/did/internal/owid"
)

// The payload layout. None of it is exported, because the only reason to
// want an offset is to read the payload by hand, and the only reason to do
// that is to read a field that already has a name. See
// https://github.com/51Degrees/specifications/blob/main/did-specification/package-surface.md#what-a-package-does-not-expose
const (
	flagsOffset     = 0
	licenseIDOffset = 1
	licenseIDLength = 4
	matchKeyOffset  = 5
	headerLength    = matchKeyOffset
	hashLength      = 32
	guidLength      = 16

	// minimumRandomPayloadLength is the least length of a Random payload.
	minimumRandomPayloadLength = headerLength + guidLength

	// minimumPayloadLength is the least length of a Probabilistic or
	// Hashed Email payload.
	minimumPayloadLength = headerLength + hashLength

	// supportedPayloadVersion is the layout version, in bits 4 and 5 of the
	// flags byte, that this package reads.
	supportedPayloadVersion = 0
)

// FodID is a 51Did read from a complete, signed OWID envelope.
//
// A 51Did is described at three levels. The 51Did is the identifier as a
// whole. The envelope is the OWID that carries it, holding the version,
// domain, date, payload and signature, and it is issued afresh on every
// call. The Match Key is the part of the payload that is stable and
// comparable. Two 51Dids for the same inputs share a Match Key even though
// their envelopes differ, so compare Match Keys, never envelopes.
//
// A FodID is made only by reading bytes that are already a complete
// envelope, through [FromBase64], [FromByteArray] or [FromOwid]. Reading is
// not verifying. A FodID is structurally a 51Did and nothing more, and
// whether its signature is genuine is a separate question that
// [FodID.Verify] and [FodID.SignatureStatus] answer.
//
// A FodID holds its own copy of the envelope, so nothing a caller does to
// the bytes or the OWID it was read from changes it, and every slice it
// returns is a copy.
type FodID struct {
	envelope   *owid.OWID
	bytes      []byte
	flags      byte
	licenseID  uint32
	matchKey   []byte
	termsIndex byte
}

// FromBase64 reads a 51Did from its base64 form.
//
// The standard alphabet with padding, as the remote server issues it, and
// the URL-safe alphabet with or without padding, as a page puts it in a
// link, are both accepted. White space before and after the text is
// ignored. A text holding any other character outside the alphabet, white
// space inside it, or characters from both alphabets is refused with
// [ParseStatusInvalidBase64].
//
// The error is a [*ParseError] whenever the value is not a 51Did.
func FromBase64(value string) (*FodID, error) {
	b, status := decodeBase64(value)
	if status != ParseStatusParsed {
		return nil, &ParseError{Status: status}
	}
	return FromByteArray(b)
}

// FromByteArray reads a 51Did from the bytes of one whole envelope and
// nothing else. The bytes are copied, so the caller may reuse them.
//
// The error is a [*ParseError] whenever the bytes are not a 51Did.
func FromByteArray(b []byte) (*FodID, error) {
	o, err := owid.FromByteArray(b)
	if err != nil {
		return nil, &ParseError{Status: statusOfOwid(err), Err: err}
	}
	return unpack(o)
}

// FromOwid reads a 51Did from an OWID already read. The new FodID holds a
// copy of the envelope, so it cannot drift from it if the OWID changes.
//
// The error is a [*ParseError] whenever the OWID is not a 51Did, including
// a nil OWID, which is refused with [ParseStatusMissingInput].
func FromOwid(o *Owid) (*FodID, error) {
	if o == nil {
		return nil, &ParseError{Status: ParseStatusMissingInput}
	}
	b, err := o.AsByteArray()
	if err != nil {
		return nil, &ParseError{
			Status: ParseStatusMalformedEnvelope,
			Err:    err,
		}
	}
	return FromByteArray(b)
}

// unpack applies the 51Did payload rules to an envelope the OWID reader has
// accepted. Every route into a FodID passes through here, so there is one
// walk and not three.
func unpack(o *owid.OWID) (*FodID, error) {
	payload := o.Payload()
	if len(payload) < headerLength {
		return nil, &ParseError{Status: ParseStatusPayloadTooShort}
	}
	flags := payload[flagsOffset]

	// The version is read before any field, because a later version exists
	// precisely because a field moved, and reading it under this layout
	// would answer with values that are wrong rather than absent.
	if v := payloadVersionOf(flags); v != supportedPayloadVersion {
		return nil, &ParseError{
			Status:         ParseStatusUnsupportedPayloadVersion,
			PayloadVersion: v,
		}
	}

	// A payload that names no usage is damaged or forged, and there is no
	// Usage to answer with. The version is checked first, because a later
	// layout may put the usage somewhere else.
	if flags&0b111 == 0 {
		return nil, &ParseError{Status: ParseStatusNoUsage}
	}

	// Only a lower bound is applied. Bytes beyond the Terms are a creator
	// context section whose lengths belong to the remote server, and the
	// Reserved type takes every byte after the header.
	var keyLength int
	switch typeOf(flags) {
	case IDTypeRandom:
		keyLength = guidLength
	case IDTypeReserved:
		keyLength = len(payload) - headerLength
	default:
		keyLength = hashLength
	}
	if len(payload) < headerLength+keyLength {
		return nil, &ParseError{Status: ParseStatusInvalidTypePayloadLength}
	}

	matchKey := make([]byte, keyLength)
	copy(matchKey, payload[matchKeyOffset:matchKeyOffset+keyLength])

	// The Terms is the byte after the Match Key, so its offset comes from
	// the length just read and never from a constant. A payload that ends
	// at the Match Key reads as not stated, as a zero byte does.
	termsOffset := headerLength + keyLength
	termsIndex := termsNotStatedIndex
	if len(payload) > termsOffset {
		termsIndex = payload[termsOffset]
	}

	b, err := o.AsByteArray()
	if err != nil {
		return nil, &ParseError{
			Status: ParseStatusMalformedEnvelope,
			Err:    err,
		}
	}
	// The envelope is read again from its own bytes, so the FodID owns an
	// OWID no caller holds.
	own, err := owid.FromByteArray(b)
	if err != nil {
		return nil, &ParseError{Status: statusOfOwid(err), Err: err}
	}

	return &FodID{
		envelope: own,
		bytes:    b,
		flags:    flags,
		licenseID: binary.LittleEndian.Uint32(
			payload[licenseIDOffset : licenseIDOffset+licenseIDLength]),
		matchKey:   matchKey,
		termsIndex: termsIndex,
	}, nil
}

// payloadVersionOf returns bits 4 and 5 of the flags byte, being the
// version of the payload layout. The envelope has a version of its own at
// its first byte, which versions the envelope instead.
func payloadVersionOf(flags byte) int {
	return int((flags >> 4) & 0b11)
}

// Usage returns the use the identifier was created for, as the highest
// usage granted.
func (f *FodID) Usage() Usage { return usageOf(f.flags) }

// UsageIsIndirect reports whether the issuer worked the Usage out from a
// signal the caller sent other than the usage itself, such as a consent
// string, rather than the caller stating it. Both are legitimate, and this
// says nothing about which Usage it is.
func (f *FodID) UsageIsIndirect() bool { return f.flags&0b1000 != 0 }

// Type returns the identifier type.
func (f *FodID) Type() IDType { return typeOf(f.flags) }

// LicenseID returns the raw value of the License Id field. On an identifier
// carrying a creator context it is an encrypted value only the issuer can
// read, so it identifies nothing outside 51Degrees and must not be used to
// group or look up identifiers.
func (f *FodID) LicenseID() uint32 { return f.licenseID }

// MatchKey returns a copy of the Match Key, being a 32-byte SHA-256 for the
// Probabilistic and Hashed Email types, 16 GUID bytes for Random, and every
// byte after the header for Reserved. It is the stable part of the
// identifier, and the value to compare or to use as a cache key.
func (f *FodID) MatchKey() []byte {
	c := make([]byte, len(f.matchKey))
	copy(c, f.matchKey)
	return c
}

// Terms returns the address of the terms document the identifier was
// created under, and false where it names none this package knows.
//
// False covers both an identifier that does not state its terms and one
// that names a document added after this package was released. Both mean
// the identifier does not say, and the answer has to come from elsewhere.
// No address does not mean the identifier is unrestricted, as the Usage
// still applies. The address is never fetched.
func (f *FodID) Terms() (string, bool) { return termsAddressFor(f.termsIndex) }

// Owid returns a copy of the envelope as an OWID.
func (f *FodID) Owid() *Owid {
	o, _ := owid.FromByteArray(f.bytes)
	return o
}

// Version returns the version of the envelope, which is not the payload
// layout version.
func (f *FodID) Version() byte { return f.envelope.Version() }

// Domain returns the creator domain of the envelope.
func (f *FodID) Domain() string { return f.envelope.Domain() }

// Date returns the minute the issuer made the envelope, in UTC.
func (f *FodID) Date() time.Time { return f.envelope.Date() }

// Payload returns a copy of the payload bytes.
func (f *FodID) Payload() []byte { return f.envelope.Payload() }

// Signature returns a copy of the signature bytes.
func (f *FodID) Signature() []byte { return f.envelope.Signature() }

// AsByteArray returns a copy of the bytes of the envelope.
func (f *FodID) AsByteArray() []byte {
	c := make([]byte, len(f.bytes))
	copy(c, f.bytes)
	return c
}

// AsBase64 returns the envelope in the standard base64 alphabet with
// padding, as the remote server issues it.
func (f *FodID) AsBase64() string {
	return base64.StdEncoding.EncodeToString(f.bytes)
}

// AsBase64URL returns the envelope in the URL-safe base64 alphabet without
// padding, so it can go in a link as it is. FromBase64 reads it back.
func (f *FodID) AsBase64URL() string {
	return base64.RawURLEncoding.EncodeToString(f.bytes)
}

// Verify reports whether the signature verifies with the public key given
// as PEM. It answers nothing about the payload, which was read when the
// FodID was made.
func (f *FodID) Verify(publicKeyPEM string) (bool, error) {
	return f.envelope.VerifyWithPublicKey(publicKeyPEM)
}

// SignatureStatus returns the OWID library's answer for the signature
// against the public key given as PEM.
func (f *FodID) SignatureStatus(publicKeyPEM string) OwidSignatureStatus {
	return f.envelope.SignatureStatusWithPublicKey(publicKeyPEM)
}

// ToBase64URL converts standard base64 to the URL-safe alphabet without
// padding.
func ToBase64URL(standard string) string {
	s := strings.NewReplacer("+", "-", "/", "_").Replace(standard)
	return strings.TrimRight(s, "=")
}

// decodeBase64 applies the rules in
// https://github.com/51Degrees/specifications/blob/main/did-specification/identifier-layout.md#envelope
// and decodes the text.
func decodeBase64(value string) ([]byte, ParseStatus) {
	text := strings.TrimFunc(value, unicode.IsSpace)
	if text == "" {
		return nil, ParseStatusMissingInput
	}
	standard, url := false, false
	for _, r := range text {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z',
			r >= '0' && r <= '9', r == '=':
		case r == '+' || r == '/':
			standard = true
		case r == '-' || r == '_':
			url = true
		default:
			// White space inside the text is refused here as well, which
			// the decoder below would otherwise skip.
			return nil, ParseStatusInvalidBase64
		}
	}
	// Mixed alphabets are checked before the URL-safe characters are
	// mapped, because the mapping hides the mix.
	if standard && url {
		return nil, ParseStatusInvalidBase64
	}
	text = strings.NewReplacer("-", "+", "_", "/").Replace(text)
	switch len(text) % 4 {
	case 2:
		text += "=="
	case 3:
		text += "="
	}
	b, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, ParseStatusInvalidBase64
	}
	return b, ParseStatusParsed
}
