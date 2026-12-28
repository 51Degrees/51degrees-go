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

package dd_cloud

import (
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// cloudRequest processes the iPhone User-Agent and gives the Flow Data, its
// Device Detection Cloud data and its Cloud Request data.
func cloudRequest(t *testing.T, p core.Pipeline) (core.FlowData, *Data,
	*requestengine.CloudRequestData) {
	t.Helper()
	fd := p.CreateFlowData()
	fd.AddEvidence("header.user-agent", iPhone)
	if err := fd.Process(); err != nil {
		t.Fatal(err)
	}
	data, err := core.Get[*Data](fd)
	if err != nil {
		t.Fatal(err)
	}
	cloud, err := core.Get[*requestengine.CloudRequestData](fd)
	if err != nil {
		t.Fatal(err)
	}
	return fd, data, cloud
}

func cloudPipeline(t *testing.T) core.Pipeline {
	t.Helper()
	srv := mockCloud()
	t.Cleanup(srv.Close)
	p, err := core.NewPipelineBuilder().
		AddFlowElement(requestEngine(t, srv)).
		AddFlowElement(New(nil)).
		Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

// Device Detection Cloud data and Cloud Request data kept after their Flow
// Data is closed refuse reads once the next request has the pooled values,
// and that request reads its own.
func TestKeptCloudDataRefusesReadsAfterClose(t *testing.T) {
	p := cloudPipeline(t)
	fd, data, cloud := cloudRequest(t, p)
	fd.Close()
	_, next, nextCloud := cloudRequest(t, p)

	if v, err := data.Get("platformname"); !errors.Is(err, core.ErrElementDataClosed) {
		t.Errorf("kept data gave platformname %v with error %v, want %v",
			v, err, core.ErrElementDataClosed)
	}
	if v, err := cloud.Get(requestengine.JSONResponseProperty); !errors.Is(err, core.ErrElementDataClosed) {
		t.Errorf("kept cloud data gave %v with error %v, want %v",
			v, err, core.ErrElementDataClosed)
	}
	if _, err := cloud.Response(); !errors.Is(err, core.ErrElementDataClosed) {
		t.Errorf("Response of kept cloud data gave error %v, want %v",
			err, core.ErrElementDataClosed)
	}
	if s := cloud.JSONResponse(); s != "" {
		t.Errorf("JSONResponse of kept cloud data gave %q, want nothing", s)
	}
	if got := text(t, next, "platformname"); got != "iOS" {
		t.Errorf("the next request read platformname %q, want iOS", got)
	}
	if s := nextCloud.JSONResponse(); s == "" {
		t.Error("the next request read no JSON response")
	}
}

// Reads of kept cloud data that race the close of its Flow Data and later
// requests give the kept request's own values or ErrElementDataClosed.
func TestKeptCloudDataReadRacingTheCloseNeverGivesAnotherRequest(t *testing.T) {
	p := cloudPipeline(t)
	for i := 0; i < 20; i++ {
		fd, data, cloud := cloudRequest(t, p)
		own, _ := data.Get("platformname")
		ownJSON := cloud.JSONResponse()
		var wrong atomic.Int64
		var stop atomic.Bool
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				v, err := data.Get("platformname")
				if err == nil && !reflect.DeepEqual(v, own) ||
					err != nil && !errors.Is(err, core.ErrElementDataClosed) {
					wrong.Add(1)
				}
			}
		}()
		go func() {
			defer wg.Done()
			for !stop.Load() {
				s, err := cloud.Response()
				if err == nil && s != ownJSON ||
					err != nil && !errors.Is(err, core.ErrElementDataClosed) {
					wrong.Add(1)
				}
			}
		}()
		fd.Close()
		next, _, _ := cloudRequest(t, p)
		next.Close()
		stop.Store(true)
		wg.Wait()
		if n := wrong.Load(); n > 0 {
			t.Fatalf("round %d: %d reads gave another request's values", i, n)
		}
	}
}
