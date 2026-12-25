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
	"strings"
	"testing"
)

// Python test_the_factor_outcomes_are_the_words_the_cloud_writes, spec: What the verification outcomes are.
func TestFactorOutcome_NamesAndWords(t *testing.T) {
	for _, tc := range []struct {
		outcome FactorOutcome
		name    string
		word    string
	}{
		{FactorVerified, "Verified", "verified"},
		{FactorMismatch, "Mismatch", "mismatch"},
		{FactorMisconfigured, "Misconfigured", "misconfigured"},
		{FactorNotRecorded, "NotRecorded", "notrecorded"},
	} {
		if tc.outcome.String() != tc.name {
			t.Errorf("String() = %q, want %q", tc.outcome.String(), tc.name)
		}
		if factorOf(tc.word) != tc.outcome {
			t.Errorf("factorOf(%q) = %v", tc.word, factorOf(tc.word))
		}
		// A language that compares exactly lower-cases the word first.
		if factorOf(strings.ToUpper(tc.word)) != tc.outcome {
			t.Errorf("factorOf(%q) = %v", strings.ToUpper(tc.word), factorOf(strings.ToUpper(tc.word)))
		}
	}
	var zero FactorOutcome
	if zero != FactorMismatch {
		t.Error("the zero FactorOutcome is not Mismatch")
	}
}

// .NET RedeemResult_MapsEveryContextWord, spec: What the verification outcomes are.
func TestContextOutcome_MapsEveryWord(t *testing.T) {
	for _, outcome := range []ContextOutcome{
		ContextUnreadable, ContextVerified, ContextMismatch, ContextNoContext,
		ContextNotCheckable, ContextMisconfigured, ContextInvalidDate,
		ContextExpired, ContextReplayed, ContextUnconfirmed,
	} {
		word := strings.ToLower(outcome.String())
		if contextOf(word) != outcome {
			t.Errorf("contextOf(%q) = %v, want %v", word, contextOf(word), outcome)
		}
	}
	for _, word := range []string{"", "maybe", "success", "not checkable"} {
		if contextOf(word) != ContextUnreadable {
			t.Errorf("contextOf(%q) = %v", word, contextOf(word))
		}
	}
	var zero ContextOutcome
	if zero != ContextUnreadable {
		t.Error("the zero ContextOutcome is not Unreadable")
	}
}

// .NET RedeemResult_MapsEveryContextWord (signature), spec: A sealed creator context result, the Signature outcome.
func TestSignatureOutcome_MapsEveryWord(t *testing.T) {
	for word, want := range map[string]SignatureOutcome{
		"verified": SignatureVerified, "invalid": SignatureInvalid,
		"Verified": SignatureVerified, "INVALID": SignatureInvalid,
		"": SignatureUnknown, "maybe": SignatureUnknown, "unknown": SignatureUnknown,
	} {
		if signatureOf(word) != want {
			t.Errorf("signatureOf(%q) = %v", word, signatureOf(word))
		}
	}
	for outcome, name := range map[SignatureOutcome]string{
		SignatureUnknown: "Unknown", SignatureVerified: "Verified", SignatureInvalid: "Invalid",
	} {
		if outcome.String() != name {
			t.Errorf("String() = %q", outcome.String())
		}
	}
	var zero SignatureOutcome
	if zero != SignatureUnknown {
		t.Error("the zero SignatureOutcome is not Unknown")
	}
}

// Python test_the_statuses_are_the_words_the_cloud_writes, spec: The Redemption outcome.
func TestRedemptionOutcome_MapsEveryWord(t *testing.T) {
	for _, tc := range []struct {
		outcome RedemptionOutcome
		name    string
		word    string
	}{
		{RedemptionSuccess, "Success", "success"},
		{RedemptionExpired, "Expired", "expired"},
		{RedemptionReplayed, "Replayed", "replayed"},
		{RedemptionUnreadable, "Unreadable", "unreadable"},
		{RedemptionUnconfirmed, "Unconfirmed", "unconfirmed"},
	} {
		if tc.outcome.String() != tc.name || redemptionOf(tc.word) != tc.outcome {
			t.Errorf("%s: String() %q, redemptionOf %v", tc.word, tc.outcome.String(), redemptionOf(tc.word))
		}
	}
	for _, word := range []string{"", "somethingnew", "verified"} {
		if redemptionOf(word) != RedemptionUnreadable {
			t.Errorf("redemptionOf(%q) = %v", word, redemptionOf(word))
		}
	}
	var zero RedemptionOutcome
	if zero != RedemptionUnreadable {
		t.Error("the zero RedemptionOutcome is not Unreadable")
	}
}

// Python test_the_values_are_the_words_the_cloud_writes, spec: The Human Confidence Value.
func TestHumanConfidenceValue_HasExactlyTheFourValues(t *testing.T) {
	for _, tc := range []struct {
		value HumanConfidenceValue
		name  string
	}{
		{HumanConfidenceHigh, "High"},
		{HumanConfidenceMedium, "Medium"},
		{HumanConfidenceLow, "Low"},
		{HumanConfidenceAbsent, "Absent"},
	} {
		if tc.value.String() != tc.name || humanConfidenceOf(tc.name) != tc.value {
			t.Errorf("%s: String() %q, humanConfidenceOf %v", tc.name, tc.value.String(), humanConfidenceOf(tc.name))
		}
	}
	var zero HumanConfidenceValue
	if zero != HumanConfidenceAbsent {
		t.Error("the zero HumanConfidenceValue is not Absent")
	}
	if humanConfidenceOf("Highest") != HumanConfidenceAbsent {
		t.Error("an unknown word does not read as Absent")
	}
}

// spec: Where the Value is returned, humanConfidenceNullReason is passed through as the remote server wrote it.
func TestHumanConfidence_PassesTheNullReasonThrough(t *testing.T) {
	for _, answered := range []bool{true, false} {
		h := humanConfidenceFrom(map[string]interface{}{
			"humanConfidenceNullReason": clientNullReason}, answered)
		if reason, ok := h.NullReason(); !ok || reason != clientNullReason {
			t.Errorf("answered %v: NullReason %q %v", answered, reason, ok)
		}
		if _, ok := h.Value(); ok {
			t.Errorf("answered %v: a Value", answered)
		}
	}
}
