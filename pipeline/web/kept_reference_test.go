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

package web

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/javascriptbuilder"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/jsonbuilder"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/sequence"
	"github.com/51Degrees/51degrees-go/pipeline/v4/elements/setheaders"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// visitorEngine gives Aspect Data holding the user agent of the request as
// the visitor Property.
type visitorEngine struct{ *core.BaseElement }

func (e *visitorEngine) Process(fd core.FlowData) error {
	ua, _ := fd.Evidence().Get("header.user-agent")
	fd.GetOrAdd("device", func(core.FlowData) core.ElementData {
		return engines.NewBaseAspectData()
	}).Set("visitor", ua)
	return nil
}

// keptRead is a reference to pooled Element Data and the Property read
// through it.
type keptRead struct {
	key, property string
}

// keptReads names every pooled Element Data the web Pipeline holds.
var keptReads = []keptRead{
	{"device", "visitor"},
	{sequence.DataKey, sequence.SessionIDProperty},
	{jsonbuilder.DataKey, jsonbuilder.JSONProperty},
	{javascriptbuilder.DataKey, javascriptbuilder.JavaScriptProperty},
	{setheaders.DataKey, setheaders.ResponseHeaderDictionaryProperty},
}

// keptRequest is what the page's handler keeps of one request: its Flow
// Data, its Element Data and the values the handler read from each.
type keptRequest struct {
	fd     core.FlowData
	data   map[string]core.ElementData
	values map[string]any
}

// keptReferenceServer serves a page that keeps the Flow Data and Element
// Data of each request on kept, as code that stores them for later does.
func keptReferenceServer(t *testing.T, kept chan<- keptRequest) *httptest.Server {
	t.Helper()
	engine := &visitorEngine{core.NewBaseElement("device",
		core.NewWhitelistFilter("header.user-agent"), nil)}
	engine.SetProperties([]core.PropertyMetadata{
		{Name: "visitor", Element: engine, Available: true},
	})
	p, err := AssemblePipeline(PipelineConfig{}, engine)
	if err != nil {
		t.Fatalf("assemble: %v", err)
	}
	t.Cleanup(func() { p.Close() })
	page := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fd, _ := FromContext(r.Context())
		k := keptRequest{fd: fd, data: map[string]core.ElementData{},
			values: map[string]any{}}
		for _, read := range keptReads {
			d, err := fd.Get(read.key)
			if err != nil {
				t.Errorf("the page could not get %s: %v", read.key, err)
				continue
			}
			v, err := d.Get(read.property)
			if err != nil {
				t.Errorf("the page could not read %s: %v", read.key, err)
			}
			k.data[read.key] = d
			k.values[read.key] = v
		}
		kept <- k
	})
	srv := httptest.NewServer(NewMiddleware(p).Handler(page))
	t.Cleanup(srv.Close)
	return srv
}

// visit requests the page with the user agent given.
func visit(t *testing.T, srv *httptest.Server, ua string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/page", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("User-Agent", ua)
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
}

// panicked runs f and gives what it panicked with, or nil.
func panicked(f func()) (r any) {
	defer func() { r = recover() }()
	f()
	return nil
}

// Every pooled Element Data a page keeps past the end of its request refuses
// reads once the middleware has closed the Flow Data, and the next request
// reads its own values. Before, a kept reference read the next visitor's
// values with no error.
func TestAKeptReferenceRefusesReadsAfterTheMiddlewareCloses(t *testing.T) {
	kept := make(chan keptRequest, 2)
	srv := keptReferenceServer(t, kept)
	visit(t, srv, "alice")
	first := <-kept
	visit(t, srv, "bob")
	second := <-kept

	if v := second.values["device"]; v != "bob" {
		t.Errorf("the second request read visitor %v, want bob", v)
	}
	if js, _ := second.values[jsonbuilder.DataKey].(string); !strings.Contains(js, "bob") {
		t.Errorf("the second request's JSON %q does not hold bob", js)
	}
	for _, read := range keptReads {
		d := first.data[read.key]
		v, err := d.Get(read.property)
		if !errors.Is(err, core.ErrElementDataClosed) {
			t.Errorf("a kept %s gave %v with error %v, want %v",
				read.key, v, err, core.ErrElementDataClosed)
		}
		r := panicked(func() { d.AsMap() })
		if err, ok := r.(error); !ok || !errors.Is(err, core.ErrElementDataClosed) {
			t.Errorf("AsMap of a kept %s panicked with %v, want %v",
				read.key, r, core.ErrElementDataClosed)
		}
		if _, err := first.fd.Get(read.key); !errors.Is(err, core.ErrElementDataClosed) {
			t.Errorf("the kept Flow Data gave %s with error %v, want %v",
				read.key, err, core.ErrElementDataClosed)
		}
		if second.values[read.key] == nil {
			t.Errorf("the second request read no %s", read.key)
		}
	}
	for name, got := range map[string]string{
		"JSON":       first.data[jsonbuilder.DataKey].(*jsonbuilder.Data).JSON(),
		"JavaScript": first.data[javascriptbuilder.DataKey].(*javascriptbuilder.Data).JavaScript(),
	} {
		if got != "" {
			t.Errorf("a kept %s Data gave %d bytes after close, want none",
				name, len(got))
		}
	}
	if h := first.data[setheaders.DataKey].(*setheaders.Data).ResponseHeaders(); h != nil {
		t.Errorf("a kept Set Headers Data gave %v after close, want nil", h)
	}
}

// A page that goes on reading its Element Data from other goroutines after
// it returns, while the middleware closes the Flow Data and later requests
// take the pooled values, reads its own values or ErrElementDataClosed, and
// never the values of another request.
func TestAKeptReferenceReadRacingTheCloseNeverGivesAnotherRequest(t *testing.T) {
	kept := make(chan keptRequest, 1)
	srv := keptReferenceServer(t, kept)
	const rounds = 50
	for i := 0; i < rounds; i++ {
		visit(t, srv, "alice")
		first := <-kept
		var stop atomic.Bool
		var wrong atomic.Int64
		var wg sync.WaitGroup
		for _, read := range keptReads {
			wg.Add(1)
			go func(read keptRead) {
				defer wg.Done()
				d, want := first.data[read.key], first.values[read.key]
				for !stop.Load() {
					v, err := d.Get(read.property)
					if err == nil && !reflect.DeepEqual(v, want) ||
						err != nil && !errors.Is(err, core.ErrElementDataClosed) {
						wrong.Add(1)
					}
				}
			}(read)
		}
		visit(t, srv, "bob")
		<-kept
		stop.Store(true)
		wg.Wait()
		if n := wrong.Load(); n > 0 {
			t.Fatalf("round %d: %d reads of kept Element Data gave another "+
				"request's values or an error other than %v", i, n,
				core.ErrElementDataClosed)
		}
	}
}
