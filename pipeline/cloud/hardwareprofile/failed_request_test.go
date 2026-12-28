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

package hardwareprofile

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// failingCloud stands in for a cloud service that fails. Where discovery
// fails, every request answers 503, so the Cloud Request Engine fails before
// it starts the data request. Otherwise only the data request fails, with a
// 500.
func failingCloud(t *testing.T, discoveryFails bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			switch {
			case discoveryFails:
				w.WriteHeader(http.StatusServiceUnavailable)
			case r.URL.Path == "/accessibleproperties":
				w.Write([]byte(`{"Products":{"hardware":{` +
					`"DataTier":"CloudV5Bespoke","Properties":[` +
					`{"Name":"Profiles","Type":"Array","Category":"Device",` +
					`"ItemProperties":[{"Name":"HardwareModel",` +
					`"Type":"String","Category":"Device"}]}]}}}`))
			case r.URL.Path == "/evidencekeys":
				w.Write([]byte(`["query.tac","query.nativemodel"]`))
			default:
				w.WriteHeader(http.StatusInternalServerError)
			}
		}))
	t.Cleanup(srv.Close)
	return srv
}

// panickingTransport sends each request on through next until panics is set,
// and panics from then on, as an HTTP transport the caller supplies might.
type panickingTransport struct {
	next   http.RoundTripper
	panics atomic.Bool
}

func (p *panickingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if p.panics.Load() {
		panic("transport panic")
	}
	return p.next.RoundTrip(r)
}

// A failed cloud request that the Hardware Profile Lookup Cloud Engine meets
// while the Flow Data is processed is recorded once, as the Cloud Request
// Engine's error, and not again as the Hardware Profile Lookup Cloud
// Engine's. That holds when the data request fails, when discovery fails
// before it, when the Cloud Request Engine is in its recovery period and
// sends no request,
// when the Cloud Request Engine has been closed, and when the HTTP transport
// panics while the Cloud Request Engine retries discovery.
// See https://github.com/51Degrees/specifications/blob/d79bbe3b2aef86273570742f6b660f29bfe72816/pipeline-specification/automated-testing.md?plain=1#L159-L162
// and https://github.com/51Degrees/specifications/blob/584cafebffdeadd5dc3cb2576df663719c61ff20/pipeline-specification/pipeline-elements/cloud-aspect-engine.md?plain=1#L79-L88
func TestAFailedCloudRequestIsRecordedOnce(t *testing.T) {
	for _, tc := range []struct {
		name           string
		discoveryFails bool
		// transportPanics makes the HTTP transport panic once the Pipeline
		// is built.
		transportPanics bool
		// failures is how many failures put the Cloud Request Engine in its
		// recovery period, or zero for the default.
		failures int
		// before runs once the Pipeline is built, before the Flow Data the
		// test checks is processed.
		before func(t *testing.T, re *requestengine.CloudRequestEngine,
			p core.Pipeline)
		// want is the error the Cloud Request Engine records, when the test
		// checks it.
		want func(err error) bool
	}{
		{name: "the data request fails"},
		{name: "discovery fails before the request", discoveryFails: true},
		{name: "the engine is in its recovery period", failures: 1,
			before: func(t *testing.T, _ *requestengine.CloudRequestEngine,
				p core.Pipeline) {
				fd := p.CreateFlowData()
				fd.AddEvidence("query.tac", "35925406")
				_ = fd.Process()
			},
			want: func(err error) bool {
				var unavailable *requestengine.TemporarilyUnavailableError
				return errors.As(err, &unavailable)
			}},
		{name: "the request engine is closed",
			before: func(t *testing.T, re *requestengine.CloudRequestEngine,
				_ core.Pipeline) {
				if err := re.Close(); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "the transport panics while discovery is retried",
			discoveryFails: true, transportPanics: true,
			want: func(err error) bool {
				return strings.Contains(err.Error(), "transport panic")
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := failingCloud(t, tc.discoveryFails)
			transport := &panickingTransport{next: srv.Client().Transport}
			quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
			b := requestengine.NewBuilder().
				SetResourceKey("test-resource-key").
				SetEndpoint(srv.URL + "/").
				SetHTTPClient(&http.Client{Transport: transport}).
				SetLogger(quiet)
			if tc.failures > 0 {
				b.SetFailuresToEnterRecovery(tc.failures)
			}
			re, err := b.Build()
			if err != nil {
				t.Fatal(err)
			}
			p, err := core.NewPipelineBuilder().
				SetLogger(quiet).
				SetSuppressProcessExceptions(true).
				AddFlowElement(re).
				AddFlowElement(New(quiet)).
				Build()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { p.Close() })
			transport.panics.Store(tc.transportPanics)
			if tc.before != nil {
				tc.before(t, re, p)
			}
			fd := p.CreateFlowData()
			fd.AddEvidence("query.tac", "35925406")
			_ = fd.Process()
			errs := fd.Errors()
			if len(errs) != 1 || errs[0].Element != core.FlowElement(re) {
				t.Fatalf("the errors are %v, want one, the Cloud Request "+
					"Engine's", errs)
			}
			if tc.want != nil && !tc.want(errs[0].Err) {
				t.Errorf("the Cloud Request Engine's error is %v", errs[0].Err)
			}
		})
	}
}
