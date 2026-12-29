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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// The engine never follows a redirect, with its own client or one it is
// given, so the License Key and the sealed result never reach another
// address. The redirect is a failure, whose error names the endpoint and the
// status code and holds no credential.
// See https://github.com/51Degrees/specifications/blob/989cd787712b130bfa2a221011087586676dd9d8/pipeline-specification/pipeline-elements/cloud-request-engine.md?plain=1#L495-L501
func TestARedirectIsNotFollowed(t *testing.T) {
	const license = "test-license-key-0123456789"
	const sealed = "sealed-High-redirected"
	for _, status := range []int{301, 302, 303, 307, 308} {
		for _, given := range []bool{false, true} {
			var reached atomic.Int64
			elsewhere := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					reached.Add(1)
					io.WriteString(w, `{"derived":{"humanconfidence":"High"}}`)
				}))
			cs := &cloudServer{
				evidenceKeys: `["query.humanconfidence"]`}
			mux := http.NewServeMux()
			mux.Handle("/", cs.handler())
			mux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, elsewhere.URL+"/json", status)
			})
			srv := httptest.NewServer(mux)
			b := NewBuilder().
				SetResourceKey("test-key").
				SetLicenseKey(license).
				SetEndpoint(srv.URL + "/")
			if given {
				b.SetHTTPClient(&http.Client{})
			}
			e, err := b.Build()
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			p, _ := core.NewPipelineBuilder().AddFlowElement(e).Build()
			fd := p.CreateFlowData()
			fd.AddEvidence(HumanConfidenceEvidence, sealed)
			if err := fd.Process(); err != nil {
				t.Fatalf("process: %v", err)
			}
			data, err := fd.Get(DataKey)
			if err != nil {
				t.Fatalf("get: %v", err)
			}
			// Reading the response waits for the request.
			_, err = data.(*CloudRequestData).Response()
			if reached.Load() != 0 {
				t.Errorf("%d, given client %v: the redirect was followed",
					status, given)
			}
			if err == nil || !strings.Contains(err.Error(), "status code") {
				t.Errorf("%d, given client %v: the error is %v, want a failed "+
					"request", status, given, err)
			} else if strings.Contains(err.Error(), license) ||
				strings.Contains(err.Error(), sealed) {
				t.Errorf("%d, given client %v: the error %q holds a secret",
					status, given, err)
			}
			p.Close()
			srv.Close()
			elsewhere.Close()
		}
	}
}
