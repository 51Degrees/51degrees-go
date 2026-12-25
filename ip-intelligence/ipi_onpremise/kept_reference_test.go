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

package ipi_onpremise

import (
	"errors"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// visitorAddress adds a Data from the engine for the address, and stores
// the address in it as visitor, a name that is not a Property of the engine
// and so is held in the Element Data's own values.
type visitorAddress struct {
	*core.BaseElement
	engine *Engine
}

func (e *visitorAddress) Process(fd core.FlowData) error {
	ip, _ := fd.Evidence().Get("query.client-ip")
	var err error
	fd.GetOrAdd(e.DataKey(), func(core.FlowData) core.ElementData {
		var d *Data
		d, err = e.engine.ProcessData(ip.(string))
		if err != nil {
			return core.NewBaseElementData()
		}
		d.Set("visitor", ip)
		return d
	})
	return err
}

// A Data kept after its Flow Data is closed gives ErrDataFreed for a
// Property of the engine it read before, and for a name held in its own
// values, while the next request reads its own.
func TestKeptDataRefusesReadsAfterClose(t *testing.T) {
	engine, err := New(WithDataFile(compatibleDataFile(t)), WithAutoUpdate(false))
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Stop()
	element := &visitorAddress{core.NewBaseElement("visitor-address",
		core.NewWhitelistFilter("query.client-ip"), nil), engine}
	p, err := core.NewPipelineBuilder().AddFlowElement(element).Build()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	request := func(ip string) (core.FlowData, *Data) {
		fd := p.CreateFlowData()
		fd.AddEvidence("query.client-ip", ip)
		if err := fd.Process(); err != nil {
			t.Fatal(err)
		}
		d, err := core.Get[*Data](fd)
		if err != nil {
			t.Fatal(err)
		}
		return fd, d
	}
	fd, kept := request(compatibleAddress)
	if _, err := kept.Get("asnname"); err != nil {
		t.Fatal(err)
	}
	fd.Close()
	next, d := request("192.0.2.1")
	defer next.Close()
	for _, name := range []string{"asnname", "visitor"} {
		if v, err := kept.Get(name); !errors.Is(err, ErrDataFreed) {
			t.Errorf("a kept Data gave %s %v with error %v, want %v",
				name, v, err, ErrDataFreed)
		}
	}
	if v, err := d.Get("visitor"); err != nil || v != "192.0.2.1" {
		t.Errorf("the next request read visitor %v with error %v, want "+
			"192.0.2.1", v, err)
	}
}
