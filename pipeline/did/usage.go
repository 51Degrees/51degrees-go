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

// Usage is the use a 51Did was created for, read from bits 0 to 2 of its
// flags byte as the highest usage granted.
//
// The three usages are cumulative in the byte, so every marketing
// identifier also carries the non-marketing bit. Testing that bit alone
// would read every marketing identifier as non-marketing, which is the
// wrong way round for a data protection decision, so the flags byte is not
// exposed and the Usage is the answer. There is no value for a byte with no
// usage bit set, because such a payload is refused with
// [ParseStatusNoUsage].
type Usage int

const (
	// UsageNonMarketing is use that is not marketing. An identifier with
	// this usage must not be passed to a demand source.
	UsageNonMarketing Usage = 1

	// UsageStandard is standard marketing, being targeting unrelated to the
	// person's browsing or interactions.
	UsageStandard Usage = 2

	// UsagePersonalized is personalized marketing, being targeting related
	// to the person's browsing or interactions.
	UsagePersonalized Usage = 3
)

// usageOf answers with the highest usage granted, testing bit 2 first, then
// bit 1, then bit 0. A flags byte with no usage bit never reaches here,
// because the payload rules refuse it, so the last branch is the most
// restrictive answer.
func usageOf(flags byte) Usage {
	switch {
	case flags&0b100 != 0:
		return UsagePersonalized
	case flags&0b010 != 0:
		return UsageStandard
	default:
		return UsageNonMarketing
	}
}

// String returns the name of the usage, such as NonMarketing.
func (u Usage) String() string {
	switch u {
	case UsageNonMarketing:
		return "NonMarketing"
	case UsageStandard:
		return "Standard"
	case UsagePersonalized:
		return "Personalized"
	default:
		return fmt.Sprintf("Usage(%d)", int(u))
	}
}

// IDUsage returns the id.usage value the remote server uses for this usage,
// being non-marketing, standard or personalized, so that an application can
// send back the usage it read without spelling the values out itself. It
// returns an empty string for a value that is not one of the three.
func (u Usage) IDUsage() string {
	switch u {
	case UsageNonMarketing:
		return "non-marketing"
	case UsageStandard:
		return "standard"
	case UsagePersonalized:
		return "personalized"
	default:
		return ""
	}
}
