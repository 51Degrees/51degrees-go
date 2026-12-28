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
	"fmt"
	"strings"
)

// The outcomes the remote server's verification endpoints answer with, as
// https://github.com/51Degrees/specifications/blob/main/did-specification/package-surface.md#what-the-verification-outcomes-are
// sets out. Each is a named value, and none is derived from another.

// SignatureOutcome says whether the identifier is one the issuer made and
// nothing has altered.
type SignatureOutcome int

const (
	// SignatureUnknown is an answer that holds no Signature outcome, or a
	// word this package does not know. It is the zero value, so a result
	// that was never read is never Verified.
	SignatureUnknown SignatureOutcome = iota

	// SignatureVerified is an identifier the issuer made, which nothing has
	// altered.
	SignatureVerified

	// SignatureInvalid is an identifier the issuer did not make, or one
	// something has altered.
	SignatureInvalid
)

// String returns the name of the outcome, such as Verified.
func (s SignatureOutcome) String() string {
	switch s {
	case SignatureUnknown:
		return "Unknown"
	case SignatureVerified:
		return "Verified"
	case SignatureInvalid:
		return "Invalid"
	default:
		return fmt.Sprintf("SignatureOutcome(%d)", int(s))
	}
}

// signatureOf reads the Signature outcome from the server's word, ignoring
// case. Anything else, no word included, is Unknown.
func signatureOf(word string) SignatureOutcome {
	switch strings.ToLower(word) {
	case "verified":
		return SignatureVerified
	case "invalid":
		return SignatureInvalid
	default:
		return SignatureUnknown
	}
}

// ContextOutcome says whether the identifier is being presented from the
// connection it was created on, or why that could not be checked.
type ContextOutcome int

const (
	// ContextUnreadable is a sealed result the remote server could not read
	// with the inputs given, and also any word this package does not know,
	// so that no unknown word reads as a pass. The word as sent is kept
	// beside it. It is the zero value.
	//
	// Deprecated: Use [RedemptionUnreadable], read from
	// [RedeemResult.Redemption], for what happened to a sealed result.
	ContextUnreadable ContextOutcome = iota

	// ContextVerified is every factor matching the connection the
	// identifier was presented on.
	ContextVerified

	// ContextMismatch is at least one factor that did not match. The Factor
	// block says which.
	ContextMismatch

	// ContextNoContext is an identifier that carries no creator context.
	ContextNoContext

	// ContextNotCheckable is no longer sent by the remote server, and is
	// kept so a caller of an older one can still read it.
	ContextNotCheckable

	// ContextMisconfigured is a check the verifying server could not
	// complete because of how it is set up, rather than because of the
	// identifier.
	ContextMisconfigured

	// ContextInvalidDate is a creation date the scheme could not have
	// produced, so the identifier is fabricated.
	ContextInvalidDate

	// ContextExpired is a sealed result that was not redeemed in time.
	//
	// Deprecated: Use [RedemptionExpired], read from
	// [RedeemResult.Redemption].
	ContextExpired

	// ContextReplayed is a sealed result that had already been redeemed.
	//
	// Deprecated: Use [RedemptionReplayed], read from
	// [RedeemResult.Redemption].
	ContextReplayed

	// ContextUnconfirmed is a redemption the remote server could not
	// complete.
	//
	// Deprecated: Use [RedemptionUnconfirmed], read from
	// [RedeemResult.Redemption].
	ContextUnconfirmed
)

// String returns the name of the outcome, such as NoContext.
func (c ContextOutcome) String() string {
	switch c {
	case ContextUnreadable:
		return "Unreadable"
	case ContextVerified:
		return "Verified"
	case ContextMismatch:
		return "Mismatch"
	case ContextNoContext:
		return "NoContext"
	case ContextNotCheckable:
		return "NotCheckable"
	case ContextMisconfigured:
		return "Misconfigured"
	case ContextInvalidDate:
		return "InvalidDate"
	case ContextExpired:
		return "Expired"
	case ContextReplayed:
		return "Replayed"
	case ContextUnconfirmed:
		return "Unconfirmed"
	default:
		return fmt.Sprintf("ContextOutcome(%d)", int(c))
	}
}

// contextOf reads the Context outcome from the server's word, ignoring
// case. A word this package does not know is Unreadable.
func contextOf(word string) ContextOutcome {
	switch strings.ToLower(word) {
	case "verified":
		return ContextVerified
	case "mismatch":
		return ContextMismatch
	case "nocontext":
		return ContextNoContext
	case "notcheckable":
		return ContextNotCheckable
	case "misconfigured":
		return ContextMisconfigured
	case "invaliddate":
		return ContextInvalidDate
	case "expired":
		return ContextExpired
	case "replayed":
		return ContextReplayed
	case "unconfirmed":
		return ContextUnconfirmed
	default:
		return ContextUnreadable
	}
}

// FactorOutcome is how one factor of the Context check came out. A caller
// weighs each factor itself, so a package never collapses the block into a
// verdict of its own.
type FactorOutcome int

const (
	// FactorMismatch is a factor that did not match the connection. It is
	// also any word this package does not know, a null included, so an
	// unexpected value never reads as a factor that matched or as one that
	// could not be compared. It is the zero value.
	FactorMismatch FactorOutcome = iota

	// FactorVerified is a factor that matched the connection the identifier
	// was presented on.
	FactorVerified

	// FactorMisconfigured is a factor the verifying server cannot determine
	// for any request, so it could not compare this one. It is a statement
	// about that server, and not a Mismatch.
	FactorMisconfigured

	// FactorNotRecorded is a factor the issuing server recorded no value
	// for, so the identifier says nothing about it either way. It is not a
	// Mismatch.
	FactorNotRecorded
)

// String returns the name of the outcome, such as NotRecorded.
func (f FactorOutcome) String() string {
	switch f {
	case FactorMismatch:
		return "Mismatch"
	case FactorVerified:
		return "Verified"
	case FactorMisconfigured:
		return "Misconfigured"
	case FactorNotRecorded:
		return "NotRecorded"
	default:
		return fmt.Sprintf("FactorOutcome(%d)", int(f))
	}
}

// factorOf reads a factor outcome. Each of Verified, Misconfigured and Not
// recorded is read only from its own word, ignoring case, and anything else
// is a Mismatch.
func factorOf(value interface{}) FactorOutcome {
	word, _ := value.(string)
	switch strings.ToLower(word) {
	case "verified":
		return FactorVerified
	case "misconfigured":
		return FactorMisconfigured
	case "notrecorded":
		return FactorNotRecorded
	default:
		return FactorMismatch
	}
}

// The factor names the remote server sends in the Factor block. A name not
// listed here is kept under its own key rather than read as one of these.
const (
	FactorTransport       = "transport"
	FactorDevice          = "device"
	FactorBrowserIP       = "browserip"
	FactorConnectionIP    = "connectionip"
	FactorASN             = "asn"
	FactorPlatformName    = "platformname"
	FactorPlatformVersion = "platformversion"
	FactorBrowserName     = "browsername"
	FactorBrowserVersion  = "browserversion"
)

// HumanConfidenceValue is the Human Confidence Value a 51Did carries, being
// what the 51Degrees browser tests worked out on the call that made it. The
// remote server returns it only to a call that presents a License Key valid
// for Human Confidence. See
// https://github.com/51Degrees/specifications/blob/main/did-specification/package-surface.md#the-human-confidence-value
type HumanConfidenceValue int

const (
	// HumanConfidenceAbsent is no Value worked out for the 51Did. A
	// receiver can infer nothing from it about who was using the browser. A
	// word this package does not know reads as Absent, so it never reads as
	// High.
	HumanConfidenceAbsent HumanConfidenceValue = iota

	// HumanConfidenceHigh is the browser tests working out High.
	HumanConfidenceHigh

	// HumanConfidenceMedium is the browser tests working out Medium.
	HumanConfidenceMedium

	// HumanConfidenceLow is the browser tests working out Low.
	HumanConfidenceLow
)

// String returns the name of the Value, being High, Medium, Low or Absent.
func (h HumanConfidenceValue) String() string {
	switch h {
	case HumanConfidenceAbsent:
		return "Absent"
	case HumanConfidenceHigh:
		return "High"
	case HumanConfidenceMedium:
		return "Medium"
	case HumanConfidenceLow:
		return "Low"
	default:
		return fmt.Sprintf("HumanConfidenceValue(%d)", int(h))
	}
}

// humanConfidenceOf reads the Value from the server's word, ignoring case.
// Any word this package does not know is Absent.
func humanConfidenceOf(word string) HumanConfidenceValue {
	switch strings.ToLower(word) {
	case "high":
		return HumanConfidenceHigh
	case "medium":
		return HumanConfidenceMedium
	case "low":
		return HumanConfidenceLow
	default:
		return HumanConfidenceAbsent
	}
}

// NoHumanConfidenceReason is the reason given for no Human Confidence Value
// where an answer that verified or redeemed a 51Did held neither
// humanConfidence nor humanConfidenceNullReason, as an answer from a remote
// server that predates the Value does.
const NoHumanConfidenceReason = "No value: the remote server returned no " +
	"Human Confidence Value. Check that the cloud endpoint supports Human " +
	"Confidence."

// HumanConfidence is the Human Confidence part of an answer that verified
// or redeemed a 51Did. Where the answer holds a Value, Value reports it and
// NullReason reports false. Where it holds none, Value reports false and
// NullReason gives the reason.
type HumanConfidence struct {
	value      HumanConfidenceValue
	has        bool
	word       string
	nullReason string
	hasReason  bool
}

// Value returns the Human Confidence Value, and false where the answer held
// none.
func (h HumanConfidence) Value() (HumanConfidenceValue, bool) {
	return h.value, h.has
}

// Word returns the humanConfidence word exactly as the remote server sent
// it, so that a word this package reads as Absent is still visible. It is
// empty where the server sent none.
func (h HumanConfidence) Word() string { return h.word }

// NullReason returns why the answer held no Value, and false where it held
// one or where the answer was not one that verified or redeemed a 51Did. What
// the call sent is replaced in it by "(hidden)".
func (h HumanConfidence) NullReason() (string, bool) {
	return h.nullReason, h.hasReason
}

// humanConfidenceFrom reads the Human Confidence members of an answer.
// answered is true where the answer verified or redeemed the 51Did, which
// is when an answer holding neither member is given the reason that the
// remote server returned no Value.
func humanConfidenceFrom(parsed map[string]interface{}, answered bool) HumanConfidence {
	var h HumanConfidence
	raw, present := parsed["humanConfidence"]
	if present && raw != nil {
		h.has = true
		if word, ok := raw.(string); ok {
			h.word = word
			h.value = humanConfidenceOf(word)
		} else {
			h.value = HumanConfidenceAbsent
		}
	}
	if reason, ok := parsed["humanConfidenceNullReason"].(string); ok && !h.has {
		h.nullReason = reason
		h.hasReason = true
	} else if answered && !h.has {
		h.nullReason = NoHumanConfidenceReason
		h.hasReason = true
	}
	return h
}
