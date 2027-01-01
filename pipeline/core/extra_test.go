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

package core

import (
	"errors"
	"log/slog"
	"reflect"
	"testing"
)

func TestProcessErrorUnwrap(t *testing.T) {
	e1 := errors.New("one")
	e2 := errors.New("two")
	pe := &ProcessError{Errors: []FlowError{{Err: e1}, {Err: e2}}}
	if !errors.Is(pe, e1) || !errors.Is(pe, e2) {
		t.Fatal("ProcessError should unwrap to each contained error")
	}
	if pe.Error() == "" {
		t.Fatal("empty error string")
	}
}

func TestConfigurationErrorUnwrap(t *testing.T) {
	cause := errors.New("root")
	ce := NewConfigurationError("bad", cause)
	if !errors.Is(ce, cause) {
		t.Fatal("ConfigurationError should unwrap to its cause")
	}
}

func TestNoValueError(t *testing.T) {
	nve := NewNoValueError("no value here", nil)
	if nve.Error() != "no value here" {
		t.Fatalf("unexpected message: %s", nve.Error())
	}
}

func TestAggregateFilterKeys(t *testing.T) {
	f := NewAggregateFilter(
		NewWhitelistFilter("header.user-agent", "query.x"),
		NewWhitelistFilter("header.user-agent", "cookie.y"),
		NewFuncFilter(func(string) bool { return true }), // not enumerable
	)
	keys := f.Keys()
	// De-duplicated union of the enumerable filters; the func filter contributes none.
	want := map[string]bool{"header.user-agent": true, "query.x": true, "cookie.y": true}
	if len(keys) != len(want) {
		t.Fatalf("got %v", keys)
	}
	for _, k := range keys {
		if !want[k] {
			t.Fatalf("unexpected key %q", k)
		}
	}
}

func TestGetEvidenceOrProperty(t *testing.T) {
	// Build a pipeline whose element exposes a property named "platform".
	el := &propElement{BaseElement: NewBaseElement("device", NewWhitelistFilter(), nil)}
	p, _ := NewPipelineBuilder().AddFlowElement(el).Build()
	defer p.Close()
	fd := p.CreateFlowData()
	fd.AddEvidence("query.platform", "from-evidence")
	_ = fd.Process()

	// Element data has "platform" -> should be returned in preference to evidence.
	v, ok, err := GetEvidenceOrProperty(fd, "query.platform")
	if err != nil || !ok {
		t.Fatalf("err=%v ok=%v", err, ok)
	}
	if v != "from-property" {
		t.Fatalf("expected element-data value, got %v", v)
	}

	// A key not produced by any element falls back to evidence.
	wantNoPanic(t, "AddEvidence", func() {
		fd.AddEvidence("query.other", "ev")
	})
	v2, ok2, _ := GetEvidenceOrProperty(fd, "query.missing")
	if ok2 || v2 != nil {
		t.Fatalf("expected miss, got %v %v", v2, ok2)
	}
}

type propElement struct{ *BaseElement }

func (e *propElement) Process(fd FlowData) error {
	d := fd.GetOrAdd("device", func(FlowData) ElementData { return NewBaseElementData() })
	d.Set("platform", "from-property")
	return nil
}

func TestBuildFromConfigurationUnknownBuilder(t *testing.T) {
	r := NewBuilderRegistry()
	_, err := r.BuildFromConfiguration(PipelineOptions{
		Elements: []ElementOptions{{BuilderName: "DoesNotExist"}},
	}, nil)
	var ce *ConfigurationError
	if !errors.As(err, &ce) {
		t.Fatalf("expected ConfigurationError, got %v", err)
	}
}

func TestLoadPipelineOptionsErrors(t *testing.T) {
	if _, err := LoadPipelineOptions("/no/such/file.json"); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestParallelCollectsChildErrors(t *testing.T) {
	good := &propElement{BaseElement: NewBaseElement("device", NewWhitelistFilter(), nil)}
	bad := newFailingElement(errors.New("child boom"))
	p, _ := NewPipelineBuilder().SetConcurrent(true).AddParallel(good, bad).Build()
	defer p.Close()
	fd := p.CreateFlowData()
	err := fd.Process()
	if err == nil {
		t.Fatal("expected error from failing child")
	}
	if d, e := fd.Get("device"); e != nil {
		t.Fatalf("good child should still have produced data: %v", e)
	} else if v, _ := d.Get("platform"); v != "from-property" {
		t.Fatalf("got %v", v)
	}
}

func TestAddParallelImpliesConcurrent(t *testing.T) {
	// AddParallel must make the Pipeline concurrent automatically (deriving it
	// from the element), even without an explicit SetConcurrent(true), so that
	// parallel writes use thread-safe Flow Data.
	a := &propElement{BaseElement: NewBaseElement("a", NewWhitelistFilter(), nil)}
	b := &secondElement{NewBaseElement("second", NewWhitelistFilter(), nil)}
	p, err := NewPipelineBuilder().AddParallel(a, b).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer p.Close()
	if !p.IsConcurrent() {
		t.Fatal("a Pipeline with AddParallel must be concurrent")
	}
}

func TestMultiPipelineMembership(t *testing.T) {
	el := &propElement{BaseElement: NewBaseElement("device", NewWhitelistFilter(), nil)}
	p1, _ := NewPipelineBuilder().AddFlowElement(el).Build()
	p2, _ := NewPipelineBuilder().AddFlowElement(el).Build()
	defer p1.Close()
	defer p2.Close()
	if len(el.Pipelines()) != 2 {
		t.Fatalf("element should track both pipelines, got %d", len(el.Pipelines()))
	}
}

func TestPipelinePropertiesAreCopied(t *testing.T) {
	el := &propElement{BaseElement: NewBaseElement("device", NewWhitelistFilter(), nil)}
	el.SetProperties([]PropertyMetadata{{Name: "platform", Element: el, Type: reflect.TypeOf("")}})
	p, _ := NewPipelineBuilder().AddFlowElement(el).Build()
	defer p.Close()
	props := p.Properties()
	props[0].Name = "mutated"
	if p.Properties()[0].Name != "platform" {
		t.Fatal("Properties() must return a copy")
	}
}

// A weighted value serializes with the lower case keys the specification's
// example shows.
// See https://github.com/51Degrees/specifications/blob/e89679e/pipeline-specification/features/weighted-values.md#serializing
func TestWeightedValueMarshalJSON(t *testing.T) {
	w := NewWeightedValue("london", 32768)
	b, err := w.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	if got != `{"rawweighting":32768,"value":"london"}` {
		t.Fatalf("unexpected JSON: %s", got)
	}
}

func TestDiscardLoggerBuild(t *testing.T) {
	// Building with an explicit logger should not panic and should be used.
	logger := slog.New(slog.NewTextHandler(discard{}, nil))
	p, err := NewPipelineBuilder().SetLogger(logger).Build()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
}

// addRejectingElement fails OnPipelineAdded, forcing a build rollback.
type addRejectingElement struct{ *BaseElement }

func (e *addRejectingElement) OnPipelineAdded(Pipeline) error {
	return errors.New("element rejects the pipeline")
}

func (e *addRejectingElement) Process(FlowData) error { return nil }

func TestBuildRollbackRecursesParallelChildren(t *testing.T) {
	// A parallel group registers itself AND its children on the pipeline. When a
	// later element rejects the build, the rollback must clear membership from
	// the children too, not just the group.
	c1 := NewBaseElement("child-one", nil, nil)
	c2 := NewBaseElement("child-two", nil, nil)
	group := NewParallelElements(nil, &passthroughElement{c1}, &passthroughElement{c2})
	reject := &addRejectingElement{NewBaseElement("reject", nil, nil)}

	if _, err := NewPipelineBuilder().
		AddFlowElement(group).
		AddFlowElement(reject).
		Build(); err == nil {
		t.Fatal("expected the build to fail")
	}

	for name, el := range map[string]*BaseElement{
		"group": group.BaseElement, "child-one": c1, "child-two": c2,
		"rejecting": reject.BaseElement,
	} {
		if n := len(el.Pipelines()); n != 0 {
			t.Fatalf("%s retains %d pipeline(s) after rollback", name, n)
		}
	}
}

// passthroughElement is a minimal FlowElement wrapper for rollback tests.
type passthroughElement struct{ *BaseElement }

func (e *passthroughElement) Process(FlowData) error { return nil }

// closeCountingElement records how many times it has been closed.
type closeCountingElement struct {
	*BaseElement
	closes int
}

func (e *closeCountingElement) Process(FlowData) error { return nil }

func (e *closeCountingElement) Close() error {
	e.closes++
	return nil
}

func TestCloseClosesElementsByDefault(t *testing.T) {
	el := &closeCountingElement{BaseElement: NewBaseElement("device", nil, nil)}
	p, err := NewPipelineBuilder().AddFlowElement(el).Build()
	if err != nil {
		t.Fatal(err)
	}
	p.Close()
	if el.closes != 1 {
		t.Fatalf("closing the pipeline closed the element %d times", el.closes)
	}
}

func TestSharedElementOutlivesPipelinesThatLeaveItOpen(t *testing.T) {
	el := &closeCountingElement{BaseElement: NewBaseElement("device", nil, nil)}
	p1, err := NewPipelineBuilder().
		SetAutoCloseElements(false).AddFlowElement(el).Build()
	if err != nil {
		t.Fatal(err)
	}
	p2, err := NewPipelineBuilder().
		SetAutoCloseElements(false).AddFlowElement(el).Build()
	if err != nil {
		t.Fatal(err)
	}
	p1.Close()
	fd := p2.CreateFlowData()
	if err := fd.Process(); err != nil {
		t.Fatalf("the second pipeline failed after the first closed: %v", err)
	}
	p2.Close()
	if el.closes != 0 {
		t.Fatalf("the pipelines closed the shared element %d times", el.closes)
	}
	el.Close()
}

func TestBuildFromConfigurationClosesBuiltElementsOnFailure(t *testing.T) {
	first := &closeCountingElement{BaseElement: NewBaseElement("first", nil, nil)}
	cause := errors.New("the second element cannot be built")
	r := NewBuilderRegistry()
	r.Register("FirstBuilder", func(map[string]any, *slog.Logger) (FlowElement, error) {
		return first, nil
	})
	r.Register("FailingBuilder", func(map[string]any, *slog.Logger) (FlowElement, error) {
		return nil, cause
	})
	_, err := r.BuildFromConfiguration(PipelineOptions{
		Elements: []ElementOptions{
			{BuilderName: "FirstBuilder"},
			{BuilderName: "FailingBuilder"},
		},
	}, nil)
	if !errors.Is(err, cause) {
		t.Fatalf("expected the second element's error, got %v", err)
	}
	if first.closes != 1 {
		t.Fatalf("the first element was closed %d times", first.closes)
	}
}

// varyFilter gives the headers it is made of as unlisted ones.
type varyFilter []string

func (varyFilter) Include(string) bool          { return true }
func (f varyFilter) UnlistedVaryKeys() []string { return f }

// The unlisted headers of every filter are given together, also those of a
// filter within a filter, and none of them is among the keys.
func TestAnAggregateFilterGivesTheUnlistedVaryKeysOfItsFilters(t *testing.T) {
	f := NewAggregateFilter(NewWhitelistFilter("header.listed"),
		NewAggregateFilter(varyFilter{"header.b", "header.a"}), varyFilter{"header.a"})
	if got, want := f.UnlistedVaryKeys(), []string{"header.a", "header.b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the unlisted keys are %v, want %v", got, want)
	}
	if got, want := f.Keys(), []string{"header.listed"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the keys are %v, want %v", got, want)
	}
}
