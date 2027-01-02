/* *********************************************************************
 * This Original Work is copyright of 51 Degrees Mobile Experts Limited.
 * Copyright 2027 51 Degrees Mobile Experts Limited, Davidson House,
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
	"encoding/json"
	"net/http"
	"time"
)

// RedeemResult is the answer to redeeming a sealed creator context result.
// Read Redemption first. Only RedemptionSuccess carries the unsealed result,
// being the Signature outcome, the Context outcome and, where the remote
// server sent one, the Factor block.
type RedeemResult struct {
	statusCode      int
	body            string
	redemption      RedemptionOutcome
	redemptionWord  string
	context         ContextOutcome
	contextWord     string
	signature       SignatureOutcome
	factors         map[string]FactorOutcome
	humanConfidence HumanConfidence
	verifiedAt      time.Time
	hasVerifiedAt   bool
	seconds         int
	hasSeconds      bool
}

// StatusCode returns the HTTP status the remote server answered with, being
// 200 or 503.
func (r *RedeemResult) StatusCode() int { return r.statusCode }

// Body returns the answer's body as received, except that the License Key is
// hidden in it, and what the call sent is hidden in each null reason.
func (r *RedeemResult) Body() string { return r.body }

// Redemption returns what happened to the sealed result.
func (r *RedeemResult) Redemption() RedemptionOutcome { return r.redemption }

// RedemptionWord returns the status word exactly as the remote server sent
// it, so that a word this package reads as Unreadable is still visible. It
// is empty where the answer held a context but no status, unreadable where
// it held neither, and unconfirmed for a 503.
func (r *RedeemResult) RedemptionWord() string { return r.redemptionWord }

// Context returns the Context outcome. Where the sealed result was not
// redeemed it carries the same reason as Redemption, as it did before the
// Redemption outcome was added.
func (r *RedeemResult) Context() ContextOutcome { return r.context }

// ContextWord returns the context word exactly as the remote server sent
// it, so that a word this package reads as Unreadable is still visible.
func (r *RedeemResult) ContextWord() string { return r.contextWord }

// Signature returns the Signature outcome, which is Unknown wherever the
// answer holds none, as on every outcome but Success.
func (r *RedeemResult) Signature() SignatureOutcome { return r.signature }

// Factors returns a copy of the Factor block, from factor name to outcome,
// and false where the remote server sent none.
func (r *RedeemResult) Factors() (map[string]FactorOutcome, bool) {
	if r.factors == nil {
		return nil, false
	}
	c := make(map[string]FactorOutcome, len(r.factors))
	for name, outcome := range r.factors {
		c[name] = outcome
	}
	return c, true
}

// HumanConfidence returns the Human Confidence Value the 51Did carries, or
// the reason the answer held none.
func (r *RedeemResult) HumanConfidence() HumanConfidence {
	return r.humanConfidence
}

// VerifiedAt returns when the remote server checked the context and sealed
// the result, and false where the answer did not say.
func (r *RedeemResult) VerifiedAt() (time.Time, bool) {
	return r.verifiedAt, r.hasVerifiedAt
}

// SecondsSinceVerified returns the whole seconds between the sealing and
// this redemption by the remote server's clock, and false where the answer
// did not say.
func (r *RedeemResult) SecondsSinceVerified() (int, bool) {
	return r.seconds, r.hasSeconds
}

// redeemResultFrom reads an answer whose status code is 200 or 503, as
// https://github.com/51Degrees/specifications/blob/main/did-specification/package-surface.md#a-sealed-creator-context-result
// sets out.
func redeemResultFrom(statusCode int, body string) *RedeemResult {
	r := &RedeemResult{statusCode: statusCode, body: body}
	if statusCode == http.StatusServiceUnavailable {
		// Unconfirmed whatever the body holds, and nothing else is read
		// from it, so a body shaped like a redeemed result gives no verdict.
		r.redemption = RedemptionUnconfirmed
		r.redemptionWord = "unconfirmed"
		r.context = ContextUnconfirmed
		r.contextWord = "unconfirmed"
		return r
	}
	var parsed map[string]interface{}
	statusWord, hasStatus := "", false
	contextWord, hasContext := "", false
	if json.Unmarshal([]byte(body), &parsed) == nil && parsed != nil {
		statusWord, hasStatus = parsed["status"].(string)
		contextWord, hasContext = parsed["context"].(string)
	}
	if !hasStatus && !hasContext {
		// Nothing says what happened, so no member of the body is trusted,
		// a signature included, and nothing reads as a pass.
		r.redemption = RedemptionUnreadable
		r.redemptionWord = "unreadable"
		r.context = ContextUnreadable
		r.contextWord = "unreadable"
		return r
	}
	r.redemptionWord = statusWord
	r.contextWord = contextWord
	if hasStatus {
		r.redemption = redemptionOf(statusWord)
	} else {
		r.redemption = redemptionFromContext(contextWord)
	}
	r.context = contextOf(contextWord)
	word, _ := parsed["signature"].(string)
	r.signature = signatureOf(word)
	if factors, ok := parsed["factors"].(map[string]interface{}); ok {
		r.factors = make(map[string]FactorOutcome, len(factors))
		for name, value := range factors {
			r.factors[name] = factorOf(value)
		}
	}
	r.humanConfidence = humanConfidenceFrom(
		parsed, r.redemption == RedemptionSuccess)
	if text, ok := parsed["verifiedAt"].(string); ok {
		if t, err := time.Parse(time.RFC3339Nano, text); err == nil {
			r.verifiedAt = t.UTC()
			r.hasVerifiedAt = true
		}
	}
	if seconds, ok := parsed["secondsSinceVerified"].(float64); ok {
		r.seconds = int(seconds)
		r.hasSeconds = true
	}
	return r
}
