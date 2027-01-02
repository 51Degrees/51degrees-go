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

package translation

import (
	"log/slog"
	"reflect"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// Both engines are built from a configuration, and give what the engines
// built in code give.
// See https://github.com/51Degrees/specifications/blob/ab2583952447b325b29af1ebd6a87645e31e2e37/pipeline-specification/features/pipeline-configuration.md?plain=1#L8-L10
func TestBothEnginesBuiltFromAConfiguration(t *testing.T) {
	geo, pop := weightify("FR", "DE"), weightify("DE")
	registry := core.NewBuilderRegistry()
	registry.Register("IP", func(map[string]any, *slog.Logger) (
		core.FlowElement, error) {
		return newFakeIPElement(geo, pop), nil
	})
	registry.Register(CountryCodeBuilderName, CountryCodeFactory)
	registry.Register(CountriesBuilderName, CountriesFactory)
	evidence := map[string]any{"header.accept-language": "fr-FR"}
	fromCode := processWith(t, fullPipeline(t, geo, pop), evidence)
	for _, suffix := range []string{"", "Builder"} {
		pipeline, err := registry.BuildFromConfiguration(core.PipelineOptions{
			Elements: []core.ElementOptions{
				{BuilderName: "IP"},
				{BuilderName: "CountryCodeTranslationEngine" + suffix},
				{BuilderName: "CountriesTranslationEngine" + suffix},
			}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer pipeline.Close()
		built := processWith(t, pipeline, evidence)
		for _, key := range []string{"translation", CountryNamesTranslatedKey} {
			want, err := fromCode.Get(key)
			if err != nil {
				t.Fatal(err)
			}
			got, err := built.Get(key)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.AsMap(), want.AsMap()) {
				t.Errorf("%s is %v, want %v", key, got.AsMap(), want.AsMap())
			}
		}
	}
}
