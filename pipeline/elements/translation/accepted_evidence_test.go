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

package translation

import (
	"slices"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// The Translation Engine accepts the keys it selects a language from, and with
// a fixed language it accepts none, as no Evidence can change its results.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/features/advertize-accepted-evidence.md?plain=1#L25-L28
// See https://github.com/51Degrees/specifications/blob/d79bbe3b2aef86273570742f6b660f29bfe72816/pipeline-specification/pipeline-elements/translation-engine.md?plain=1#L84-L95
func TestAcceptsTheEvidenceTheSpecificationGives(t *testing.T) {
	keys := []string{"query.translation", "query.accept-language",
		"header.accept-language"}
	for fixed, want := range map[string][]string{"": keys, "fr_FR": nil} {
		filter := newEngine(t, Original, fixed, nil).EvidenceKeyFilter()
		lister, ok := filter.(core.KeyLister)
		if !ok {
			t.Fatalf("the filter %T cannot list its keys", filter)
		}
		got := slices.Clone(lister.Keys())
		slices.Sort(got)
		want = slices.Clone(want)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("with the fixed language %q it accepts %v, want %v",
				fixed, got, want)
		}
		for _, key := range keys {
			if filter.Include(key) != slices.Contains(want, key) {
				t.Errorf("with the fixed language %q, Include(%q) is %v",
					fixed, key, filter.Include(key))
			}
		}
		for _, key := range []string{"header.user-agent", "query.sequence",
			"cookie.translation"} {
			if filter.Include(key) {
				t.Errorf("with the fixed language %q it accepts %s", fixed, key)
			}
		}
	}
}

// The fixed language of a configuration file counts as one set in code.
func TestAFixedLanguageFromConfigurationAcceptsNoEvidence(t *testing.T) {
	for _, params := range []map[string]any{
		{"SourceElementDataKey": "ip"},
		{"SourceElementDataKey": "ip", "FixedLanguage": "fr_FR"}} {
		element, err := Factory(params, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, fixed := params["FixedLanguage"]
		for _, key := range languageEvidence {
			if element.EvidenceKeyFilter().Include(key) == fixed {
				t.Errorf("with the parameters %v, Include(%q) is %v", params,
					key, fixed)
			}
		}
	}
}
