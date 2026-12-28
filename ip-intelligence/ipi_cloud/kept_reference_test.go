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

package ipi_cloud

import (
	"errors"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// IP Intelligence Cloud data kept after its Flow Data is closed refuses
// reads once the next request has the pooled values, and that request reads
// its own.
func TestKeptDataRefusesReadsAfterClose(t *testing.T) {
	srv := mockCloud()
	t.Cleanup(srv.Close)
	cre, err := requestengine.NewBuilder().
		SetResourceKey("test-resource-key").
		SetEndpoint(srv.URL + "/").
		SetHTTPClient(srv.Client()).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	p, err := core.NewPipelineBuilder().AddFlowElement(cre).
		AddFlowElement(New(nil)).Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	request := func() (core.FlowData, *Data) {
		fd := p.CreateFlowData()
		fd.AddEvidence("query.client-ip", "192.0.2.1")
		if err := fd.Process(); err != nil {
			t.Fatal(err)
		}
		data, err := core.Get[*Data](fd)
		if err != nil {
			t.Fatal(err)
		}
		return fd, data
	}
	fd, kept := request()
	fd.Close()
	_, next := request()
	if v, err := kept.Get("accuracyradiusmin"); !errors.Is(err, core.ErrElementDataClosed) {
		t.Errorf("kept data gave accuracyradiusmin %v with error %v, want %v",
			v, err, core.ErrElementDataClosed)
	}
	if _, err := next.Get("accuracyradiusmin"); err != nil {
		t.Errorf("the next request could not read accuracyradiusmin: %v", err)
	}
}
