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
	"errors"
	"fmt"

	"github.com/51Degrees/51degrees-go/pipeline/v4/did/internal/owid"
)

// ParseStatus says why a value is not a 51Did. The values up to
// [ParseStatusMalformedEnvelope] are the ones the OWID reader reports for
// the envelope, and the ones after it are the 51Did payload rules.
type ParseStatus int

const (
	// ParseStatusParsed is never carried by an error. It is the zero value,
	// named so that a status can be compared with it.
	ParseStatusParsed ParseStatus = iota

	// ParseStatusMissingInput is nothing supplied, being an empty string,
	// white space alone or no bytes.
	ParseStatusMissingInput

	// ParseStatusInvalidBase64 is text that is not base64 in one alphabet.
	ParseStatusInvalidBase64

	// ParseStatusUnsupportedVersion is an envelope whose version the OWID
	// reader does not know.
	ParseStatusUnsupportedVersion

	// ParseStatusUnexpectedEnd is bytes that stop part way through a field
	// of the envelope.
	ParseStatusUnexpectedEnd

	// ParseStatusInvalidDomainEncoding is a creator domain that is too long
	// or not terminated.
	ParseStatusInvalidDomainEncoding

	// ParseStatusByteCountMismatch is a declared payload length that does
	// not leave exactly the signature.
	ParseStatusByteCountMismatch

	// ParseStatusImplementationCapacityExceeded is a declared payload
	// length this runtime cannot hold as one slice.
	ParseStatusImplementationCapacityExceeded

	// ParseStatusAbsentNode is the one byte that stands for an absent node,
	// which is not an envelope.
	ParseStatusAbsentNode

	// ParseStatusMalformedEnvelope is an envelope the OWID reader could not
	// read for any other reason.
	ParseStatusMalformedEnvelope

	// ParseStatusPayloadTooShort is a payload shorter than the five bytes
	// every 51Did header has.
	ParseStatusPayloadTooShort

	// ParseStatusInvalidTypePayloadLength is a payload shorter than the
	// Match Key its type needs.
	ParseStatusInvalidTypePayloadLength

	// ParseStatusUnsupportedPayloadVersion is a payload whose layout
	// version, bits 4 and 5 of the flags byte, this package does not know.
	// The error carries the version found.
	ParseStatusUnsupportedPayloadVersion

	// ParseStatusNoUsage is a payload whose usage bits are all clear, which
	// names no usage. The remote server never writes one.
	ParseStatusNoUsage
)

// String returns the name of the status, such as NoUsage.
func (s ParseStatus) String() string {
	switch s {
	case ParseStatusParsed:
		return "Parsed"
	case ParseStatusMissingInput:
		return "MissingInput"
	case ParseStatusInvalidBase64:
		return "InvalidBase64"
	case ParseStatusUnsupportedVersion:
		return "UnsupportedVersion"
	case ParseStatusUnexpectedEnd:
		return "UnexpectedEnd"
	case ParseStatusInvalidDomainEncoding:
		return "InvalidDomainEncoding"
	case ParseStatusByteCountMismatch:
		return "ByteCountMismatch"
	case ParseStatusImplementationCapacityExceeded:
		return "ImplementationCapacityExceeded"
	case ParseStatusAbsentNode:
		return "AbsentNode"
	case ParseStatusMalformedEnvelope:
		return "MalformedEnvelope"
	case ParseStatusPayloadTooShort:
		return "PayloadTooShort"
	case ParseStatusInvalidTypePayloadLength:
		return "InvalidTypePayloadLength"
	case ParseStatusUnsupportedPayloadVersion:
		return "UnsupportedPayloadVersion"
	case ParseStatusNoUsage:
		return "NoUsage"
	default:
		return fmt.Sprintf("ParseStatus(%d)", int(s))
	}
}

// ParseError is the error every route into a [FodID] returns for a value
// that is not a 51Did. Read the reason with errors.As and Status.
type ParseError struct {
	// Status says why the value is not a 51Did.
	Status ParseStatus

	// PayloadVersion is the layout version found, where Status is
	// ParseStatusUnsupportedPayloadVersion, and 0 otherwise. The version
	// belongs to the refusal and is not a member of a FodID.
	PayloadVersion int

	// Err is the OWID reader's error, where the envelope was refused.
	Err error
}

// Error says why the value is not a 51Did and names the status.
func (e *ParseError) Error() string {
	switch e.Status {
	case ParseStatusMissingInput:
		return fmt.Sprintf("a 51Did is required (%s)", e.Status)
	case ParseStatusPayloadTooShort:
		return fmt.Sprintf(
			"51Did payload must be at least %d bytes (%s)",
			headerLength, e.Status)
	case ParseStatusInvalidTypePayloadLength:
		return fmt.Sprintf(
			"51Did payload is shorter than the minimum for its identifier "+
				"type (%s)", e.Status)
	case ParseStatusUnsupportedPayloadVersion:
		return fmt.Sprintf(
			"51Did payload version %d is not one this package can read (%s)",
			e.PayloadVersion, e.Status)
	case ParseStatusNoUsage:
		return fmt.Sprintf(
			"51Did payload has usage bits 000, which name no usage (%s)",
			e.Status)
	default:
		if e.Err != nil {
			return fmt.Sprintf(
				"the value is not a 51Did envelope (%s): %v", e.Status, e.Err)
		}
		return fmt.Sprintf("the value is not a 51Did envelope (%s)", e.Status)
	}
}

// Unwrap returns the OWID reader's error, if there was one.
func (e *ParseError) Unwrap() error { return e.Err }

// statusOfOwid carries the OWID reader's status across unchanged, so that a
// caller reads one set of names whichever layer refused the value.
func statusOfOwid(err error) ParseStatus {
	var pe *owid.ParseError
	if !errors.As(err, &pe) {
		return ParseStatusMalformedEnvelope
	}
	switch pe.Status {
	case owid.MissingInput:
		return ParseStatusMissingInput
	case owid.InvalidBase64:
		return ParseStatusInvalidBase64
	case owid.UnsupportedVersion:
		return ParseStatusUnsupportedVersion
	case owid.UnexpectedEnd:
		return ParseStatusUnexpectedEnd
	case owid.InvalidDomainEncoding:
		return ParseStatusInvalidDomainEncoding
	case owid.ByteCountMismatch:
		return ParseStatusByteCountMismatch
	case owid.ImplementationCapacityExceeded:
		return ParseStatusImplementationCapacityExceeded
	case owid.AbsentNode:
		return ParseStatusAbsentNode
	default:
		return ParseStatusMalformedEnvelope
	}
}
