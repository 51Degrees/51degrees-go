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

// Package did reads a 51Did, the 51Degrees identifier, so that no
// application has to.
//
// [FromBase64], [FromByteArray] and [FromOwid] read an identifier from a
// complete, signed OWID envelope, built on github.com/SWAN-community/owid-go,
// and [FodID] answers for each field with a named accessor: Usage,
// UsageIsIndirect, Type, LicenseID, MatchKey and Terms. A value that is not
// a 51Did gives a [*ParseError] naming the [ParseStatus]. Reading an
// identifier is not verifying it, and [FodID.Verify] answers that separately.
// Compare identifiers by their Match Key, never by their envelopes, which
// are issued afresh on every call.
//
// [Client] asks the remote server about an identifier. Build one with
// [NewClientBuilder] and a Resource Key. [Client.Verify] and
// [Client.VerifyDetailed] check a 51Did, the second with the License Key
// for the Human Confidence Value. [Client.Redeem] unseals a creator context
// result into a [RedeemResult], whose [RedemptionOutcome] says what
// happened to it. [Client.VerifySignature] checks the signature here, with
// the public keys the remote server publishes. No call follows a redirect, and
// the License Key never goes in an address.
//
// [HumanConfidenceClient] redeems a sealed Human Confidence result outside a
// Pipeline. Build one with [NewHumanConfidenceClientBuilder] and a License
// Key. [HumanConfidenceClient.Redeem] gives a [HumanConfidenceRedeemResult],
// with the same [RedemptionOutcome], and HumanConfidence Medium for every
// outcome but success.
//
// The surface is the same in every language, as
// https://github.com/51Degrees/specifications/blob/main/did-specification/package-surface.md
// sets out, and the bytes it reads are in
// https://github.com/51Degrees/specifications/blob/main/did-specification/identifier-layout.md
package did
