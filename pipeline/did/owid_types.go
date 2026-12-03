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

import "github.com/51Degrees/51degrees-go/pipeline/v4/did/internal/owid"

// Owid is the OWID envelope a 51Did is carried in, as FromOwid takes and
// FodID.Owid gives. The parser is held in this module, so reading a 51Did
// needs no other module.
type Owid = owid.OWID

// OwidSignatureStatus is the answer of FodID.SignatureStatus.
type OwidSignatureStatus = owid.SignatureStatus

// The values of OwidSignatureStatus.
const (
	// OwidSignatureValid means the signature is genuine for this data and key.
	OwidSignatureValid = owid.SignatureValid
	// OwidSignatureInvalid means the signature is well formed and does not
	// match. The only status that means the identifier should be distrusted.
	OwidSignatureInvalid = owid.SignatureInvalid
	// OwidKeyUnavailable means no key could be obtained, or none covers the
	// identifier's date.
	OwidKeyUnavailable = owid.KeyUnavailable
	// OwidInvalidKey means key material that can't be decoded or used.
	OwidInvalidKey = owid.InvalidKey
	// OwidVerificationError means the check couldn't be completed for a reason
	// that isn't the identifier's fault.
	OwidVerificationError = owid.VerificationError
)
