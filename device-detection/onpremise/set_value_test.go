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

package onpremise

import (
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// setDesktop is the User-Agent of desktop Chrome, which the Lite data file
// finds is not a mobile.
const setDesktop = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) " +
	"AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36"

// valueWriter writes value under name into the Device Detection Element
// Data, which it shares, as the Agent Signature Element writes IsCrawler.
type valueWriter struct {
	*core.BaseElement
	name  string
	value any
}

func (w *valueWriter) SharedDataKeys() []string { return []string{DataKey} }

func (w *valueWriter) Process(fd core.FlowData) error {
	data, err := fd.Get(DataKey)
	if err != nil {
		return err
	}
	data.Set(w.name, w.value)
	return nil
}

// "Where the request carries a Web Bot Auth signature, the Element sets
// IsCrawler to true, with a value, in the device Element Data, whatever
// Device Detection set it to." A value written into the DeviceData after the
// engine is the one every later read gives, for a Property the data file
// holds, whether the native value was read before the write or not.
// See https://github.com/51Degrees/specifications/blob/b44a483/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L284-L295
func TestAValueSetReplacesTheDataFileValue(t *testing.T) {
	for _, readFirst := range []bool{false, true} {
		name := "not read before"
		if readFirst {
			name = "read before"
		}
		t.Run(name, func(t *testing.T) {
			engine, err := NewPipelineEngine(WithDataFile(liteDataFile(t)),
				WithAutoUpdate(false))
			if err != nil {
				t.Fatal(err)
			}
			builder := core.NewPipelineBuilder().AddFlowElement(engine)
			if readFirst {
				builder.AddFlowElement(&valueReader{
					BaseElement: core.NewBaseElement("reader", nil, nil),
					name:        "IsMobile",
				})
			}
			pipeline, err := builder.AddFlowElement(&valueWriter{
				BaseElement: core.NewBaseElement("writer", nil, nil),
				name:        "IsMobile",
				value:       engines.NewAspectPropertyValue("true"),
			}).Build()
			if err != nil {
				engine.Close()
				t.Fatal(err)
			}
			defer pipeline.Close()
			fd := pipeline.CreateFlowData()
			defer fd.Close()
			fd.AddEvidence("header.user-agent", setDesktop)
			if err := fd.Process(); err != nil {
				t.Fatal(err)
			}
			data, err := core.Get[*DeviceData](fd)
			if err != nil {
				t.Fatal(err)
			}
			if got := aspectText(t, data, "ismobile"); got != "true" {
				t.Errorf("IsMobile is %q, want the value set, true", got)
			}
			if got := data.AsMap()["ismobile"]; got != engines.NewAspectPropertyValue("true") {
				t.Errorf("AsMap gives IsMobile as %v, want the value set", got)
			}
			if got := aspectText(t, data, "platformname"); got != "Windows" {
				t.Errorf("PlatformName is %q, want Windows from the data file", got)
			}
		})
	}
}

// valueReader reads one Property of the DeviceData, so that the native value
// is held before a later write.
type valueReader struct {
	*core.BaseElement
	name string
}

func (r *valueReader) Process(fd core.FlowData) error {
	data, err := fd.Get(DataKey)
	if err != nil {
		return err
	}
	_, err = data.Get(r.name)
	return err
}
