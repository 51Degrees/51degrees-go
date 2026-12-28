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

package requestengine

import (
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// usedCache counts every read and write.
type usedCache struct{ uses atomic.Int32 }

func (c *usedCache) Get(string) (any, bool) {
	c.uses.Add(1)
	return nil, false
}

func (c *usedCache) Set(string, any) { c.uses.Add(1) }

// A cache given to the Cloud Request Engine is ignored with one warning
// however often it is given, nil gives no warning, the cache is never read
// or written, and every request reaches the cloud service.
func TestACacheGivenToTheEngineIsIgnoredWithOneWarning(t *testing.T) {
	cs := &cloudServer{jsonBody: `{"device":{"ismobile":true}}`}
	srv := httptest.NewServer(cs.handler())
	defer srv.Close()
	log := &logRecorder{}
	engine, err := discoveryBuilder(srv, log).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	c := &usedCache{}
	engine.SetCache(nil)
	engine.SetCache(c)
	engine.SetCache(c)
	p, err := core.NewPipelineBuilder().AddFlowElement(engine).Build()
	if err != nil {
		t.Fatalf("a Pipeline holding the engine did not build: %v", err)
	}
	for i := 0; i < 2; i++ {
		fd := p.CreateFlowData()
		fd.AddEvidence("header.user-agent", "the same User-Agent")
		if err := fd.Process(); err != nil {
			t.Fatalf("request %d: %v", i+1, err)
		}
	}
	p.Close()

	warnings := 0
	for _, r := range log.all() {
		if r.Level == slog.LevelWarn && strings.Contains(r.Message, "cache") {
			warnings++
		}
	}
	if warnings != 1 {
		t.Errorf("gave %d cache warnings, want 1", warnings)
	}
	if got := c.uses.Load(); got != 0 {
		t.Errorf("the ignored cache was used %d times, want never", got)
	}
	if got := cs.jsonRequests.Load(); got != 2 {
		t.Errorf("the cloud service was asked %d times for 2 requests, "+
			"want 2", got)
	}
}
