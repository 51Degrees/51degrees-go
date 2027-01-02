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

package engines

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines/cache"
)

// computedFor processes three requests with the Engine, and gives how many
// times it computed a result, and its log. prepare sets up the Engine first.
func computedFor(t *testing.T, prepare func(b *BaseAspectEngine)) (computed int, log string) {
	t.Helper()
	var written bytes.Buffer
	e := &computingEngine{BaseAspectEngine: NewBaseAspectEngine("counter",
		core.NewWhitelistFilter("query.user-agent"), slog.New(slog.NewTextHandler(&written, nil))),
		compute: func() (AspectData, error) {
			computed++
			return newCountingData(), nil
		}}
	prepare(e.BaseAspectEngine)
	p, err := core.NewPipelineBuilder().AddFlowElement(e).Build()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, ua := range []string{"agentA", "agentA", "agentB"} {
		process(t, p, ua)
	}
	return computed, written.String()
}

// computingEngine runs compute for each request its cache does not answer.
type computingEngine struct {
	*BaseAspectEngine
	compute func() (AspectData, error)
}

func (e *computingEngine) Process(fd core.FlowData) error { return e.Execute(fd, e.compute) }

// An Engine has no cache once RefuseCache is called, and SetCache then logs an
// error.
func TestRefuseCache(t *testing.T) {
	for _, c := range []struct {
		name    string
		prepare func(b *BaseAspectEngine)
		errors  int
	}{
		{"a cache after", func(b *BaseAspectEngine) {
			b.RefuseCache()
			b.SetCache(cache.NewLRUCache(100, 4))
		}, 1},
		{"a cache before", func(b *BaseAspectEngine) {
			b.SetCache(cache.NewLRUCache(100, 4))
			b.RefuseCache()
		}, 0},
		{"no cache", func(b *BaseAspectEngine) {
			b.RefuseCache()
			b.SetCache(nil)
		}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			computed, log := computedFor(t, c.prepare)
			if computed != 3 {
				t.Errorf("the engine computed %d times for 3 requests, want 3", computed)
			}
			if got := strings.Count(log, "takes no cache"); got != c.errors || strings.Count(log, "level=ERROR") != c.errors {
				t.Errorf("the log has %d errors about the cache, want %d:\n%s", got, c.errors, log)
			}
		})
	}
}
