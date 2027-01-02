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

package examples

import (
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/aspectengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/sequence"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// processor gives the Flow Elements below their Process.
type processor struct{}

func (processor) Process(core.FlowData) error { return nil }

type onBaseElement struct {
	*core.BaseElement
	processor
}

type onAspectEngine struct {
	*engines.BaseAspectEngine
	processor
}

type onOnPremiseEngine struct {
	*engines.BaseOnPremiseAspectEngine
	processor
}

type onCloudEngine struct {
	*aspectengine.BaseCloudAspectEngine
	processor
}

type onSequence struct{ *sequence.Element }

type onSequenceValue struct{ sequence.Element }

type onOnSequence struct{ onSequence }

type packagedElement interface {
	core.FlowElement
	core.PackageInfo
}

type onInterface struct{ packagedElement }

type onFlowElement struct{ core.FlowElement }

// named has a package of its own, and embeds a 51Degrees Flow Element.
type named struct{ *sequence.Element }

func (named) PackageName() string    { return "example.com/elements" }
func (named) PackageVersion() string { return "v1.2.3" }

// A Flow Element from outside a 51Degrees package runs in a Pipeline without
// a package name, and has none where it embeds a 51Degrees type. One with its
// own PackageName and PackageVersion gives those.
func TestElementPackageOfACustomersFlowElement(t *testing.T) {
	base := core.NewBaseElement("custom", nil, nil)
	for _, test := range []struct {
		element       core.FlowElement
		name, version string
	}{
		{&onBaseElement{BaseElement: base}, "", ""},
		{&onAspectEngine{}, "", ""},
		{&onOnPremiseEngine{}, "", ""},
		{&onCloudEngine{}, "", ""},
		{&onSequence{sequence.New(nil)}, "", ""},
		{onSequence{sequence.New(nil)}, "", ""},
		{&onSequence{}, "", ""},
		{&onSequenceValue{}, "", ""},
		{&onOnSequence{onSequence{sequence.New(nil)}}, "", ""},
		{&onInterface{sequence.New(nil)}, "", ""},
		{&onFlowElement{sequence.New(nil)}, "", ""},
		{&named{sequence.New(nil)}, "example.com/elements", "v1.2.3"},
	} {
		name, version := core.ElementPackage(test.element)
		if name != test.name || version != test.version {
			t.Errorf("%T: got %q %q, want %q %q", test.element,
				name, version, test.name, test.version)
		}
	}

	pipeline, err := core.NewPipelineBuilder().
		AddFlowElement(&onBaseElement{BaseElement: base}).Build()
	if err != nil {
		t.Fatal(err)
	}
	defer pipeline.Close()
	data := pipeline.CreateFlowData()
	defer data.Close()
	if err := data.Process(); err != nil {
		t.Error(err)
	}
}
