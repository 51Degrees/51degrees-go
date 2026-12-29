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
	"sync/atomic"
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

// The eight keys that are never passed on aren't parameters, though a Flow
// Element accepts every key.
func TestTheKeysNeverPassedOnAreNotParameters(t *testing.T) {
	p, err := core.NewPipelineBuilder().AddFlowElement(acceptsEveryKey()).
		AddFlowElement(sequence.New(nil)).
		AddFlowElement(jsonbuilder.New(nil, nil)).
		AddFlowElement(builderWithoutMinify()).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer p.Close()
	fd := p.CreateFlowData()
	fd.AddEvidence("header.host", "example.com")
	fd.AddEvidence("query.hostname", "kept")
	for _, name := range []string{"signature", "signature-input",
		"signature-agent", "host", "protocol", "request-method",
		"request-path", "request-query"} {
		fd.AddEvidence("Query."+name, "left-out")
	}
	if err := fd.Process(); err != nil {
		t.Fatalf("process: %v", err)
	}
	data, err := fd.Get(DataKey)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	line := grepLine(data.(*Data).JavaScript(), "var renderedParameters =")
	if want := `return {"hostname":"kept"};`; !strings.Contains(line, want) {
		t.Errorf("the parameters are %q, want %q", line, want)
	}
}

// parametersOf gives the line of the script that holds its parameters, for a
// request to p with query.field.
func parametersOf(t *testing.T, p core.Pipeline) string {
	t.Helper()
	fd := p.CreateFlowData()
	fd.AddEvidence("header.host", "example.com")
	fd.AddEvidence("query.field", "a-value")
	if err := fd.Process(); err != nil {
		t.Fatalf("process: %v", err)
	}
	data, err := fd.Get(DataKey)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	return grepLine(data.(*Data).JavaScript(), "var renderedParameters =")
}

// builderWithoutMinify is the element the tests read the parameters from.
func builderWithoutMinify() core.FlowElement {
	return NewBuilder().SetEndpoint(DefaultEndpoint).SetMinify(false).Build()
}

// A value is a parameter wherever the Flow Element that accepts it is in the
// Pipeline.
func TestAParameterIsAcceptedByAnElementAnywhereInThePipeline(t *testing.T) {
	accepts := func() core.FlowElement {
		return acceptingElement{core.NewBaseElement("accepting",
			core.NewWhitelistFilter("query.field"), nil)}
	}
	for name, test := range map[string]struct {
		add  func(*core.PipelineBuilder)
		want string
	}{
		"before the builder": {func(b *core.PipelineBuilder) {
			b.AddFlowElement(accepts()).AddFlowElement(builderWithoutMinify())
		}, `return {"field":"a-value"};`},
		"after the builder": {func(b *core.PipelineBuilder) {
			b.AddFlowElement(builderWithoutMinify()).AddFlowElement(accepts())
		}, `return {"field":"a-value"};`},
		"in a parallel group": {func(b *core.PipelineBuilder) {
			b.AddParallel(builderWithoutMinify(), accepts())
		}, `return {"field":"a-value"};`},
		"nowhere": {func(b *core.PipelineBuilder) {
			b.AddFlowElement(builderWithoutMinify())
		}, `return {};`},
	} {
		t.Run(name, func(t *testing.T) {
			b := core.NewPipelineBuilder().
				AddFlowElement(sequence.New(nil)).
				AddFlowElement(jsonbuilder.New(nil, nil))
			test.add(b)
			p, err := b.Build()
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			defer p.Close()
			if line := parametersOf(t, p); !strings.Contains(line, test.want) {
				t.Errorf("the parameters are %q, want %q", line, test.want)
			}
		})
	}
}

// An engine's keys can change when it refreshes, and each script follows the
// keys accepted at that time.
func TestTheParametersFollowTheKeysAnEngineAcceptsAfterARefresh(t *testing.T) {
	var accepted atomic.Value
	accepted.Store("query.other")
	p, err := core.NewPipelineBuilder().
		AddFlowElement(acceptingElement{core.NewBaseElement("accepting",
			core.NewFuncFilter(func(key string) bool {
				return strings.EqualFold(key, accepted.Load().(string))
			}), nil)}).
		AddFlowElement(sequence.New(nil)).
		AddFlowElement(jsonbuilder.New(nil, nil)).
		AddFlowElement(builderWithoutMinify()).
		Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer p.Close()
	for _, step := range []struct{ key, want string }{
		{"query.other", `return {};`},
		{"query.field", `return {"field":"a-value"};`},
		{"query.other", `return {};`},
	} {
		accepted.Store(step.key)
		if line := parametersOf(t, p); !strings.Contains(line, step.want) {
			t.Errorf("with %s accepted the parameters are %q, want %q",
				step.key, line, step.want)
		}
	}
}

// flowDataIn is Flow Data that gives the Pipeline it is told to.
type flowDataIn struct {
	core.FlowData
	pipeline core.Pipeline
}

func (fd flowDataIn) Pipeline() core.Pipeline { return fd.pipeline }

// noFilterPipeline is a Pipeline that gives no Evidence key filter.
type noFilterPipeline struct{ core.Pipeline }

func (noFilterPipeline) EvidenceKeyFilter() core.EvidenceKeyFilter { return nil }

// With no Pipeline, or no filter, nothing accepts a value.
func TestNoPipelineOrFilterAcceptsNoParameter(t *testing.T) {
	p, err := core.NewPipelineBuilder().AddFlowElement(acceptsEveryKey()).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer p.Close()
	fd := p.CreateFlowData()
	fd.AddEvidence("query.field", "a-value")
	e := New(nil)
	for name, test := range map[string]struct {
		pipeline core.Pipeline
		want     string
	}{
		"the Pipeline": {p, `{"field":"a-value"}`},
		"no Pipeline":  {nil, `{}`},
		"no filter":    {noFilterPipeline{p}, `{}`},
	} {
		if got := e.queryParameters(flowDataIn{fd, test.pipeline}); got != test.want {
			t.Errorf("%s: the parameters are %s, want %s", name, got, test.want)
		}
	}
}
