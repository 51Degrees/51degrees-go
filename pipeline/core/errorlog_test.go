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
	"fmt"
	"github.com/51Degrees/51degrees-go/pipeline/v4/internal/errortext"
	"strings"
	"testing"
)

// privateElement leaves PRIVATE out of a text, and fails as it's told to.
type privateElement struct {
	*BaseElement
	err    error
	panics bool
}

func (p privateElement) Process(FlowData) error {
	if p.panics {
		panic(p.err)
	}
	return p.err
}

func (p privateElement) ErrorLogText(text string, _ FlowData) string {
	return strings.ReplaceAll(text, "PRIVATE", "*")
}

// The messages of the errors the package makes are as the Pipeline's Flow
// Elements let them be shown, in a group inside a group too, and the error a
// Flow Element gave is as it was.
func TestTheMessagesOfAProcessErrorAreAsTheElementsLetThemBe(t *testing.T) {
	own := errors.New("holds PRIVATE")
	for _, panics := range []bool{false, true} {
		inner := NewParallelElements(nil, privateElement{NewBaseElement("a", nil, nil), own, panics})
		p, err := NewPipelineBuilder().AddFlowElement(NewParallelElements(nil, inner)).Build()
		if err != nil {
			t.Fatal(err)
		}
		err = p.CreateFlowData().Process()
		var all *ProcessError
		if !errors.As(err, &all) || len(all.Errors) != 1 {
			t.Fatalf("the error is %v, want a ProcessError of one", err)
		}
		for what, text := range map[string]string{
			"ProcessError": fmt.Sprintf("%v %+v", all, all),
			"FlowError":    fmt.Sprintf("%v %+v", all.Errors[0], all.Errors[0]),
		} {
			if !strings.Contains(text, "holds *") || strings.Contains(text, "PRIVATE") {
				t.Errorf("panics %v: the %s is %q", panics, what, text)
			}
		}
		if !panics && (all.Errors[0].Err != own || !errors.Is(err, own)) {
			t.Errorf("the element's own error is %v", all.Errors[0].Err)
		}
	}
}

// The panic for an error added to a closed Flow Data names its type alone.
func TestAnErrorAddedToAClosedFlowDataIsNamedByItsType(t *testing.T) {
	p, err := NewPipelineBuilder().AddFlowElement(privateElement{NewBaseElement("a", nil, nil), nil, false}).Build()
	if err != nil {
		t.Fatal(err)
	}
	fd := p.CreateFlowData()
	if err := fd.Process(); err != nil {
		t.Fatal(err)
	}
	fd.Close()
	defer func() {
		text := fmt.Sprint(recover())
		if !strings.Contains(text, "*errors.errorString") || strings.Contains(text, "PRIVATE") {
			t.Errorf("the panic says %q", text)
		}
	}()
	fd.AddError(errors.New("holds PRIVATE"), nil)
}

// readingTexter hides the text its own Element Data holds.
type readingTexter struct {
	*BaseElement
	// keep is what KeepErrorLogText does.
	keep func(data FlowData) func(string) string
}

func (e *readingTexter) Process(data FlowData) error {
	data.GetOrAdd(e.DataKey(), func(FlowData) ElementData {
		d := NewBaseElementData()
		d.Set("secret", "hidden")
		return d
	})
	return nil
}

func (e *readingTexter) ErrorLogText(text string, data FlowData) string {
	d, err := data.Get(e.DataKey())
	if err != nil {
		return text
	}
	secret, _ := d.Get("secret")
	return strings.ReplaceAll(text, secret.(string), "*")
}

// keepingTexter is a readingTexter that works out what it leaves out at once.
type keepingTexter struct{ readingTexter }

func (e *keepingTexter) KeepErrorLogText(_ errortext.Kept, data any) func(string) string {
	return e.keep(data.(FlowData))
}

// A text that is written later is as each element would have it. What a
// KeptTexter leaves out doesn't change when the Flow Data is closed. Where it
// panics, its ErrorLogText is used.
func TestATextWrittenLaterIsAsTheElementsLetItBe(t *testing.T) {
	reading := readingTexter{BaseElement: NewBaseElement("reading", nil, nil)}
	kept := func(FlowData) func(string) string {
		return func(text string) string { return strings.ReplaceAll(text, "kept", "#") }
	}
	for name, c := range map[string]struct {
		element FlowElement
		want    string
	}{
		"an ErrorLogTexter": {&reading, "a * and kept"},
		"a KeptTexter":      {&keepingTexter{readingTexter{reading.BaseElement, kept}}, "a hidden and #"},
		"a KeptTexter in a group": {NewParallelElements(nil, NewParallelElements(nil,
			&keepingTexter{readingTexter{reading.BaseElement, kept}})), "a hidden and #"},
		"a KeptTexter that panics": {&keepingTexter{readingTexter{reading.BaseElement,
			func(FlowData) func(string) string { panic("no") }}}, "a * and kept"},
		"a KeptTexter whose step panics": {&keepingTexter{readingTexter{reading.BaseElement,
			func(FlowData) func(string) string { return func(string) string { panic("no") } }}}, "a hidden and kept"},
	} {
		t.Run(name, func(t *testing.T) {
			p, err := NewPipelineBuilder().AddFlowElement(c.element).Build()
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			fd := p.CreateFlowData()
			if err := fd.Process(); err != nil {
				t.Fatal(err)
			}
			later := errortext.Keeper(fd)
			if got := later("a hidden and kept"); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
			fd.Close()
			if got := later("kept"); strings.Contains(c.want, "#") && got != "#" {
				t.Errorf("got %q once the Flow Data is closed", got)
			}
		})
	}
}
