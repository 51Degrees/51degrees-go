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

// RedemptionOutcome says what happened when a sealed result was redeemed.
// The 51Did client and the Human Confidence class library both read it from
// the status member of the remote server's answer, so the two share this
// one type. See
// https://github.com/51Degrees/specifications/blob/main/did-specification/package-surface.md#the-redemption-outcome
type RedemptionOutcome int

const (
	// RedemptionUnreadable is a sealed result the remote server could not
	// read with the inputs given. It is also any status word this package
	// does not know, and an answer that says nothing about what happened,
	// so no unknown answer reads as a pass. It is the zero value.
	RedemptionUnreadable RedemptionOutcome = iota

	// RedemptionSuccess is a sealed result that redeemed. Only this outcome
	// carries the unsealed result.
	RedemptionSuccess

	// RedemptionExpired is a sealed result that was not redeemed in time.
	RedemptionExpired

	// RedemptionReplayed is a sealed result that had already been redeemed.
	RedemptionReplayed

	// RedemptionUnconfirmed is a redemption the remote server could not
	// complete. A 503 answer is always Unconfirmed, and the caller may try
	// again.
	RedemptionUnconfirmed
)

// String returns the name of the outcome, such as Replayed.
func (r RedemptionOutcome) String() string {
	switch r {
	case RedemptionUnreadable:
		return "Unreadable"
	case RedemptionSuccess:
		return "Success"
	case RedemptionExpired:
		return "Expired"
	case RedemptionReplayed:
		return "Replayed"
	case RedemptionUnconfirmed:
		return "Unconfirmed"
	default:
		return fmt.Sprintf("RedemptionOutcome(%d)", int(r))
	}
}

// redemptionOf reads the Redemption outcome from the status word, ignoring
// case, and Unreadable for any other word.
func redemptionOf(word string) RedemptionOutcome {
	switch strings.ToLower(word) {
	case "success":
		return RedemptionSuccess
	case "expired":
		return RedemptionExpired
	case "replayed":
		return RedemptionReplayed
	case "unconfirmed":
		return RedemptionUnconfirmed
	default:
		return RedemptionUnreadable
	}
}

// redemptionFromContext reads the Redemption outcome from the context word
// of an answer that holds no status, as from a remote server that predates
// it. A verdict the check reached is Success, one of the four reasons is
// that reason, and any other word, or none, is Unreadable.
func redemptionFromContext(word string) RedemptionOutcome {
	switch strings.ToLower(word) {
	case "verified", "mismatch", "nocontext", "misconfigured", "invaliddate":
		return RedemptionSuccess
	case "expired":
		return RedemptionExpired
	case "replayed":
		return RedemptionReplayed
	case "unconfirmed":
		return RedemptionUnconfirmed
	default:
		return RedemptionUnreadable
	}
}
