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

package javascriptbuilder

import (
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/jsonbuilder"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/sequence"
)

// acceptingElement accepts the Evidence its filter includes and does nothing.
type acceptingElement struct{ *core.BaseElement }

func (acceptingElement) Process(core.FlowData) error { return nil }

func acceptsEveryKey() core.FlowElement {
	return acceptingElement{core.NewBaseElement("accepting",
		core.NewFuncFilter(func(string) bool { return true }), nil)}
}

// The script's parameters are the query values that a Flow Element in the
// Pipeline accepts, the JavaScript Builder's own two included, without the
// session id and the sequence.
// See https://github.com/51Degrees/specifications/blob/3e83bc71b118402bc37299dd5de10366f23b1d05/pipeline-specification/pipeline-elements/javascript-builder.md#process
func TestParametersAreTheQueryValuesThePipelineAccepts(t *testing.T) {
	p, err := core.NewPipelineBuilder().
		AddFlowElement(acceptingElement{core.NewBaseElement("accepting",
			core.NewWhitelistFilter("query.accepted", "header.x-field"), nil)}).
		AddFlowElement(sequence.New(nil)).
		AddFlowElement(jsonbuilder.New(nil, nil)).
		AddFlowElement(NewBuilder().SetEndpoint(DefaultEndpoint).
			SetMinify(false).Build()).
		Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer p.Close()
	fd := p.CreateFlowData()
	for key, value := range map[string]string{
		"header.host":              "example.com",
		"header.x-field":           "a-header",
		"Query.Accepted":           "kept",
		"query.field":              "left-out",
		"query.51D_field":          "left-out",
		"query.fod-js-object-name": "named",
		"query.session-id":         "12345678-1234-4234-8234-1234567890ab",
		"query.sequence":           "1",
	} {
		fd.AddEvidence(key, value)
	}
	if err := fd.Process(); err != nil {
		t.Fatalf("process: %v", err)
	}
	data, err := fd.Get(DataKey)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	js := data.(*Data).JavaScript()
	want := `return {"accepted":"kept","fod-js-object-name":"named"};`
	if line := grepLine(js, "var renderedParameters ="); !strings.Contains(line, want) {
		t.Errorf("the parameters are %q, want %q", line, want)
	}
	if strings.Contains(js, "left-out") {
		t.Error("the script holds a value no Flow Element accepts")
	}
}
