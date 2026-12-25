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

import "fmt"

// IDType is the type of a 51Did, read from bits 6 and 7 of its flags byte.
// The type fixes the length and the meaning of the Match Key.
type IDType int

const (
	// IDTypeProbabilistic is derived from the device fingerprint and IP
	// address. Its Match Key is a 32-byte SHA-256.
	IDTypeProbabilistic IDType = 0

	// IDTypeRandom is generated at random by the server. Its Match Key is a
	// 16-byte GUID.
	IDTypeRandom IDType = 1

	// IDTypeHashedEmail is derived from the caller's email and salt. Its
	// Match Key is a 32-byte SHA-256.
	IDTypeHashedEmail IDType = 2

	// IDTypeReserved is not yet assigned. An identifier of this type still
	// reads, with every byte after the header as its Match Key.
	IDTypeReserved IDType = 3
)

func typeOf(flags byte) IDType {
	return IDType((flags >> 6) & 0b11)
}

// String returns the name of the type, such as HashedEmail.
func (t IDType) String() string {
	switch t {
	case IDTypeProbabilistic:
		return "Probabilistic"
	case IDTypeRandom:
		return "Random"
	case IDTypeHashedEmail:
		return "HashedEmail"
	case IDTypeReserved:
		return "Reserved"
	default:
		return fmt.Sprintf("IDType(%d)", int(t))
	}
}
