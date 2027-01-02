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

package onpremise

import (
	"reflect"
	"slices"
	"testing"
)

// The engine lists the match metric Properties after the data file's, each in
// the Metrics component, which comes after the data file's components. The
// component has no profiles, so its default profile holds no values.
// See https://github.com/51Degrees/specifications/blob/ab2583952447b325b29af1ebd6a87645e31e2e37/device-detection-specification/pipeline-elements/device-detection-on-premise.md?plain=1#L467-L484
func TestEngineGivesTheMatchMetricsMetadata(t *testing.T) {
	engine, err := New(WithDataFile(liteDataFile(t)), WithAutoUpdate(false))
	if err != nil {
		t.Fatalf("Error creating engine: %v", err)
	}
	defer engine.Stop()
	components, err := engine.Components()
	if err != nil {
		t.Fatalf("Components failed: %v", err)
	}
	metrics := components[len(components)-1]
	if metrics.Name != "Metrics" ||
		!slices.Equal(metrics.Properties, matchMetrics) {
		t.Fatalf("the last component is %s with the Properties %v, want "+
			"Metrics with %v", metrics.Name, metrics.Properties, matchMetrics)
	}
	for _, c := range components[:len(components)-1] {
		if c.Id == metrics.Id {
			t.Errorf("%s and Metrics both have the id %d", c.Name, c.Id)
		}
	}
	for _, c := range components {
		if _, err := engine.ProfileValues(c.DefaultProfileId); err != nil {
			t.Errorf("the default profile of %s gave %v", c.Name, err)
		}
	}
	all, err := engine.Properties()
	if err != nil {
		t.Fatalf("Properties failed: %v", err)
	}
	var names []string
	for _, m := range all[len(all)-len(matchMetrics):] {
		names = append(names, m.Name)
		want := reflect.TypeOf("")
		if m.IsList {
			want = reflect.TypeOf([]string(nil))
		}
		if m.IsList != (m.Name == "UserAgents") || m.Type != want ||
			m.ComponentId != metrics.Id || m.Category != "Device Metrics" ||
			m.Description == "" || !m.Available ||
			!slices.Equal(m.DataTiers,
				[]string{"Lite", "Premium", "Enterprise", "TAC"}) {
			t.Errorf("%s has the metadata %+v", m.Name, m)
		}
	}
	if !slices.Equal(names, matchMetrics) {
		t.Errorf("the last Properties are %v, want %v", names, matchMetrics)
	}
}

// The engine gives the metadata of every Property of its data file, with
// those it was made with, and the match metrics, available.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/device-detection-specification/usage-examples.md?plain=1#L148-L151
func TestEngineGivesPropertyMetadata(t *testing.T) {
	engine, err := New(
		WithDataFile(liteDataFile(t)),
		WithAutoUpdate(false),
		WithProperties([]string{"IsMobile"}),
	)
	if err != nil {
		t.Fatalf("Error creating engine: %v", err)
	}
	defer engine.Stop()
	all, err := engine.Properties()
	if err != nil {
		t.Fatalf("Properties failed: %v", err)
	}
	available := 0
	for _, m := range all {
		if m.Available && !slices.Contains(matchMetrics, m.Name) {
			available++
			if m.Name != "IsMobile" {
				t.Errorf("%s is available, want only IsMobile", m.Name)
			}
		}
	}
	if available != 1 || len(all) < 2 {
		t.Errorf("the engine gave %d Properties, %d available, want every "+
			"Property of the data file with IsMobile alone available",
			len(all), available)
	}
}
