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

package aspectengine

import (
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines/cache"
)

// cacheWarnings counts the warnings that say a cache is ignored.
func cacheWarnings(records []slog.Record) int {
	n := 0
	for _, r := range records {
		if r.Level == slog.LevelWarn && strings.Contains(r.Message, "cache") {
			n++
		}
	}
	return n
}

// countingCache counts every read and write.
type countingCache struct{ uses atomic.Int32 }

func (c *countingCache) Get(string) (any, bool) {
	c.uses.Add(1)
	return nil, false
}

func (c *countingCache) Set(string, any) { c.uses.Add(1) }

// A cache given to a Cloud Aspect Engine is ignored with one warning however
// often it is given, nil gives no warning, and a Pipeline holding the engine
// still builds and gives each request the values of its own answer.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/pipeline-specification/pipeline-elements/cloud-aspect-engine.md#configuration-options
func TestACacheGivenToACloudEngineIsIgnoredWithOneWarning(t *testing.T) {
	log := &recordingHandler{}
	p, engine := buildWithLogger(t, fakeCloud(), "device", false,
		slog.New(log))
	engine.SetCache(nil)
	if got := cacheWarnings(log.all()); got != 0 {
		t.Fatalf("a nil cache gave %d warnings, want none", got)
	}
	c := &countingCache{}
	engine.SetCache(c)
	engine.SetCache(c)
	if got := cacheWarnings(log.all()); got != 1 {
		t.Errorf("two caches gave %d warnings, want 1", got)
	}
	for i := 0; i < 2; i++ {
		fd := p.CreateFlowData()
		fd.AddEvidence("header.user-agent", "request "+string(rune('A'+i)))
		if err := fd.Process(); err != nil {
			t.Fatalf("request %d: %v", i+1, err)
		}
		if _, err := fd.Get("device"); err != nil {
			t.Errorf("request %d gave no device data: %v", i+1, err)
		}
	}
	if got := c.uses.Load(); got != 0 {
		t.Errorf("the ignored cache was used %d times, want never", got)
	}
}

// An engine given a cache before it is added to a Pipeline still builds into
// one, as the cache is not kept.
func TestACloudEngineGivenACacheStillBuildsIntoAPipeline(t *testing.T) {
	log := &recordingHandler{}
	engine := &sectionEngine{NewBaseCloudAspectEngine("device", slog.New(log))}
	engine.SetCache(cache.NewLRUCache(cache.DefaultSize, 0))
	p, err := core.NewPipelineBuilder().
		SetLogger(slog.New(log)).
		AddFlowElement(engine).
		Build()
	if err != nil {
		t.Fatalf("the Pipeline did not build: %v", err)
	}
	p.Close()
	if got := cacheWarnings(log.all()); got != 1 {
		t.Errorf("gave %d cache warnings, want 1", got)
	}
}
