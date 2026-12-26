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

package agentsignature

import "testing"

// A type that is not one of the three names, whatever kind of value it is
// written as, makes the Signature-Agent header unreadable. A member with no
// type is a directory.
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L444-L449
func TestATypeThatIsNotANameIsMalformed(t *testing.T) {
	for params, want := range map[string]string{
		"":                  ReasonVerified,
		";type=directory":   ReasonVerified,
		`;type="directory"`: ReasonVerified,
		";type":             ReasonMalformed,
		";type=?0":          ReasonMalformed,
		";type=1":           ReasonMalformed,
		";type=1.5":         ReasonMalformed,
		";type=:YWJj:":      ReasonMalformed,
		`;type=""`:          ReasonMalformed,
	} {
		t.Run("type"+params, func(t *testing.T) {
			s := newSigner()
			s.agentParams = params
			status := StatusVerified
			if want == ReasonMalformed {
				status = StatusInvalid
			}
			wantOutcome(t, withTestKey(t).process(t, s.signRequest().evidence("header")), status, want)
		})
	}
}
