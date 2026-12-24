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
	"errors"
	"testing"

	"github.com/51Degrees/51degrees-go/device-detection/v4/dd"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// visitorDevice adds a DeviceData from the engine for the User-Agent, and
// stores the User-Agent in it as visitor, a name that is not a Property of
// the engine and so is held in the Element Data's own values.
type visitorDevice struct {
	*core.BaseElement
	engine *Engine
}

func (e *visitorDevice) Process(fd core.FlowData) error {
	ua, _ := fd.Evidence().Get("header.user-agent")
	var err error
	fd.GetOrAdd(e.DataKey(), func(core.FlowData) core.ElementData {
		var d *DeviceData
		d, err = e.engine.ProcessData([]Evidence{
			{Prefix: dd.HttpHeaderString, Key: "User-Agent", Value: ua.(string)},
		})
		if err != nil {
			return core.NewBaseElementData()
		}
		d.Set("visitor", ua)
		return d
	})
	return err
}

// A DeviceData kept after its Flow Data is closed gives ErrDataFreed for a
// Property of the engine it read before, one it did not read, and a name
// held in its own values, while the next request reads its own.
func TestKeptDeviceDataRefusesReadsAfterClose(t *testing.T) {
	engine, err := New(WithDataFile(liteDataFile(t)), WithAutoUpdate(false))
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Stop()
	element := &visitorDevice{core.NewBaseElement("visitor-device",
		core.NewWhitelistFilter("header.user-agent"), nil), engine}
	p, err := core.NewPipelineBuilder().AddFlowElement(element).Build()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	request := func(ua string) (core.FlowData, *DeviceData) {
		fd := p.CreateFlowData()
		fd.AddEvidence("header.user-agent", ua)
		if err := fd.Process(); err != nil {
			t.Fatal(err)
		}
		d, err := core.Get[*DeviceData](fd)
		if err != nil {
			t.Fatal(err)
		}
		return fd, d
	}
	fd, kept := request(aspectIPhone)
	if _, err := kept.Get("PlatformName"); err != nil {
		t.Fatal(err)
	}
	fd.Close()
	next, d := request("bob")
	defer next.Close()
	for _, name := range []string{"PlatformName", "IsMobile", "visitor", "Difference"} {
		if v, err := kept.Get(name); !errors.Is(err, ErrDataFreed) {
			t.Errorf("a kept DeviceData gave %s %v with error %v, want %v",
				name, v, err, ErrDataFreed)
		}
	}
	if v, err := d.Get("visitor"); err != nil || v != "bob" {
		t.Errorf("the next request read visitor %v with error %v, want bob", v, err)
	}
}
