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

// terms names the terms document a 51Did was created under. The byte in the
// payload is an index into the table in the specification, and is not a
// version number. It is not exported, because a caller holding the index is
// a caller who might compose an address from it, and the address is the
// answer. See
// https://github.com/51Degrees/specifications/blob/main/did-specification/identifier-layout.md#terms
type terms int

const (
	// termsNotStated is index 0, which says the identifier does not state
	// its terms.
	termsNotStated terms = 0

	// termsModelTermsForMarketing2 is index 1, the Model Terms for
	// Marketing, version 2.
	termsModelTermsForMarketing2 terms = 1

	// termsUnknown is any index this package does not know.
	termsUnknown terms = -1
)

// termsNotStatedIndex is the byte a payload that ends at the Match Key is
// read as.
const termsNotStatedIndex byte = 0

// termsAddresses holds the address of every document this package knows.
// An index must never be reused or repointed once published, so a row here
// is only ever added.
var termsAddresses = map[terms]string{
	termsModelTermsForMarketing2: "https://m4ow.uk/mtm/2.txt",
}

// termsNamed answers with the name of an index, and termsUnknown for one
// the table does not hold.
func termsNamed(index byte) terms {
	if index == termsNotStatedIndex {
		return termsNotStated
	}
	if _, known := termsAddresses[terms(index)]; known {
		return terms(index)
	}
	return termsUnknown
}

// termsAddressFor answers with the address of the document an index names,
// and false for index 0 and for an index the table does not hold. It never
// builds an address from the index.
func termsAddressFor(index byte) (string, bool) {
	address, known := termsAddresses[termsNamed(index)]
	return address, known
}
