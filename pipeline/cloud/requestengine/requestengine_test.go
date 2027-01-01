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

package requestengine

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines/missingproperty"
)

// cloudServer is a fake 51Degrees cloud service for tests. It keeps what the
// last request to /json sent, under mu, as several requests can arrive at
// once.
type cloudServer struct {
	jsonStatus int
	jsonBody   string
	// products, if not empty, replaces the default answer to the accessible
	// Properties.
	products string
	// evidenceKeys, if not empty, replaces the default accepted Evidence.
	evidenceKeys string
	mu           sync.Mutex
	lastForm     url.Values
	lastOrigin   string
	jsonRequests atomic.Int64
}

func (c *cloudServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/accessibleproperties", func(w http.ResponseWriter, r *http.Request) {
		if c.products != "" {
			w.Write([]byte(c.products))
			return
		}
		w.Write([]byte(`{"Products":{"device":{"DataTier":"CloudV4","Properties":[{"Name":"ismobile","Type":"Bool","Category":"Device"}]}}}`))
	})
	mux.HandleFunc("/evidencekeys", func(w http.ResponseWriter, r *http.Request) {
		if c.evidenceKeys != "" {
			w.Write([]byte(c.evidenceKeys))
			return
		}
		w.Write([]byte(`["header.user-agent","query.user-agent"]`))
	})
	mux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
		c.jsonRequests.Add(1)
		_ = r.ParseForm()
		c.mu.Lock()
		c.lastOrigin = r.Header.Get("Origin")
		c.lastForm = r.PostForm
		c.mu.Unlock()
		status := c.jsonStatus
		if status == 0 {
			status = http.StatusOK
		}
		w.WriteHeader(status)
		io.WriteString(w, c.jsonBody)
	})
	return mux
}

func buildEngine(t *testing.T, srv *httptest.Server) *CloudRequestEngine {
	t.Helper()
	e, err := NewBuilder().
		SetResourceKey("test-key").
		SetEndpoint(srv.URL + "/").
		SetCloudRequestOrigin("example.com").
		SetHTTPClient(srv.Client()).
		Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	return e
}

func TestCloudRequestSuccess(t *testing.T) {
	cs := &cloudServer{jsonBody: `{"device":{"ismobile":true}}`}
	srv := httptest.NewServer(cs.handler())
	defer srv.Close()

	e := buildEngine(t, srv)
	p, _ := core.NewPipelineBuilder().AddFlowElement(e).Build()
	defer p.Close()

	fd := p.CreateFlowData()
	fd.AddEvidence("query.user-agent", "ua-query")
	fd.AddEvidence("header.user-agent", "ua-header")
	fd.AddEvidence("header.extra", "extra-value") // not in evidencekeys
	if err := fd.Process(); err != nil {
		t.Fatalf("process: %v", err)
	}

	data, err := fd.Get(DataKey)
	if err != nil {
		t.Fatalf("get response: %v", err)
	}
	crd := data.(*CloudRequestData)
	if !strings.Contains(crd.JSONResponse(), "ismobile") {
		t.Fatalf("unexpected response: %s", crd.JSONResponse())
	}

	// Origin header set.
	if cs.lastOrigin != "example.com" {
		t.Fatalf("origin not set, got %q", cs.lastOrigin)
	}
	// Prefix removed and precedence applied: query outranks header.
	if got := cs.lastForm.Get("user-agent"); got != "ua-query" {
		t.Fatalf("expected query value to win precedence, got %q", got)
	}
	if cs.lastForm.Get("resource") != "test-key" {
		t.Fatalf("resource key not sent, got %q", cs.lastForm.Get("resource"))
	}
	// Evidence the cloud service does not list is sent too.
	if got := cs.lastForm.Get("extra"); got != "extra-value" {
		t.Fatalf("evidence not in evidencekeys was sent as %q, want extra-value", got)
	}
}

// The engine lists json-response, so the Pipeline's Property metadata holds it.
// See https://github.com/51Degrees/specifications/blob/ab2583952/pipeline-specification/features/properties.md#property-metadata
func TestTheEngineListsItsJSONResponse(t *testing.T) {
	srv := httptest.NewServer((&cloudServer{jsonBody: `{}`}).handler())
	defer srv.Close()
	e := buildEngine(t, srv)
	p, err := core.NewPipelineBuilder().AddFlowElement(e).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer p.Close()
	props := p.Properties()
	if len(props) != 1 {
		t.Fatalf("the Pipeline lists %+v, want json-response alone", props)
	}
	got := props[0]
	if got.Name != JSONResponseProperty || got.Element != core.FlowElement(e) ||
		got.Type != reflect.TypeOf("") || !got.Available ||
		got.Description == "" ||
		!reflect.DeepEqual(got.DataTiersWherePresent, []string{e.DataSourceTier()}) {
		t.Errorf("the Pipeline lists %+v, want json-response of the engine, "+
			"a string that is available", got)
	}
}

// With no request made, a read of json-response gives the reason Unknown, as
// the Property is in the engine's own data tier.
func TestAReadWithNoRequestNamesNoDataFile(t *testing.T) {
	srv := httptest.NewServer((&cloudServer{jsonBody: `{}`}).handler())
	defer srv.Close()
	e := buildEngine(t, srv)
	e.recoveryUntil = time.Now().Add(time.Hour)
	p, err := core.NewPipelineBuilder().AddFlowElement(e).Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	defer p.Close()
	fd := p.CreateFlowData()
	if err := fd.Process(); err == nil {
		t.Fatal("the engine made a request in its recovery period")
	}
	data, err := fd.Get(DataKey)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	_, err = data.Get(JSONResponseProperty)
	var missing *core.PropertyMissingError
	if !errors.As(err, &missing) || missing.Reason != missingproperty.ReasonUnknown {
		t.Errorf("the read gives %v, want the reason %s", err,
			missingproperty.ReasonUnknown)
	}
}

func TestCloudRequestErrorsArray(t *testing.T) {
	cs := &cloudServer{jsonStatus: http.StatusBadRequest, jsonBody: `{"errors":["bad resource key"]}`}
	srv := httptest.NewServer(cs.handler())
	defer srv.Close()
	e := buildEngine(t, srv)
	p, _ := core.NewPipelineBuilder().AddFlowElement(e).Build()
	defer p.Close()
	fd := p.CreateFlowData()
	err := processAndRead(fd)
	if err == nil {
		t.Fatal("expected error")
	}
	var cre *CloudRequestError
	if !errors.As(err, &cre) {
		t.Fatalf("expected CloudRequestError, got %v", err)
	}
	if !strings.Contains(cre.Error(), "bad resource key") {
		t.Fatalf("error message should carry server error: %v", cre)
	}
}

func TestCloudRequestEmptyBody(t *testing.T) {
	cs := &cloudServer{jsonStatus: http.StatusOK, jsonBody: ""}
	srv := httptest.NewServer(cs.handler())
	defer srv.Close()
	e := buildEngine(t, srv)
	p, _ := core.NewPipelineBuilder().AddFlowElement(e).Build()
	defer p.Close()
	err := processAndRead(p.CreateFlowData())
	if err == nil || !strings.Contains(err.Error(), "No data in response") {
		t.Fatalf("expected empty-body error, got %v", err)
	}
}

func TestCloudRequestNon200(t *testing.T) {
	cs := &cloudServer{jsonStatus: http.StatusInternalServerError, jsonBody: `{"foo":1}`}
	srv := httptest.NewServer(cs.handler())
	defer srv.Close()
	e := buildEngine(t, srv)
	p, _ := core.NewPipelineBuilder().AddFlowElement(e).Build()
	defer p.Close()
	err := processAndRead(p.CreateFlowData())
	if err == nil || !strings.Contains(err.Error(), "status code '500'") {
		t.Fatalf("expected status code error, got %v", err)
	}
}

// The message of a 429 gives the value of its Retry-After header, whatever the
// answer's content is, and any other answer's message is without it.
// See https://github.com/51Degrees/specifications/blob/ab2583952/pipeline-specification/features/exception-handling.md#cloud-request-exception
func TestTheMessageOfA429GivesItsRetryAfter(t *testing.T) {
	const given = " (Retry-After: 60)"
	for _, tc := range []struct {
		name, body, retryAfter string
		status                 int
		want                   string
	}{
		{"content", "slow down", "60", 429,
			"returned status code '429' with content slow down" + given},
		{"no content", "", "60", 429, "No data in response" + given},
		{"one error", `{"errors":["slow down"]}`, "60", 429,
			"cloud request error: slow down" + given},
		{"two errors", `{"errors":["slow down","later"]}`, "60", 429,
			"cloud request error: slow down; later" + given},
		{"a date", "slow down", "Fri, 01 Jan 2027 00:00:00 GMT", 429,
			"slow down (Retry-After: Fri, 01 Jan 2027 00:00:00 GMT)"},
		{"no header", "slow down", "", 429, "with content slow down"},
		{"a 503", "slow down", "60", 503, "with content slow down"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					if tc.retryAfter != "" {
						w.Header().Set("Retry-After", tc.retryAfter)
					}
					w.WriteHeader(tc.status)
					io.WriteString(w, tc.body)
				}))
			defer srv.Close()
			e, err := NewBuilder().SetResourceKey("test-key").
				SetEndpoint(srv.URL + "/").SetHTTPClient(srv.Client()).
				SetLogger(slog.New(slog.NewTextHandler(io.Discard, nil))).Build()
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			_, postErr := e.makeDataRequest(url.Values{})
			_, getErr := e.fetchEvidenceKeys()
			for name, err := range map[string]error{"a data request": postErr,
				"a discovery request": getErr} {
				var cre *CloudRequestError
				if !errors.As(err, &cre) || cre.StatusCode != tc.status {
					t.Fatalf("%s gives %v, want a cloud request error", name, err)
				}
				got := strings.ReplaceAll(err.Error(),
					" from cloud service at '"+srv.URL+"/json'", "")
				got = strings.ReplaceAll(got,
					" from cloud service at '"+srv.URL+"/evidencekeys'", "")
				if !strings.HasSuffix(got, tc.want) {
					t.Errorf("%s gives %q, want it to end %q", name, got, tc.want)
				}
			}
		})
	}
}

func TestRecoveryMode(t *testing.T) {
	cs := &cloudServer{jsonStatus: http.StatusInternalServerError, jsonBody: `{}`}
	srv := httptest.NewServer(cs.handler())
	defer srv.Close()

	e, err := NewBuilder().
		SetResourceKey("k").
		SetEndpoint(srv.URL + "/").
		SetHTTPClient(srv.Client()).
		SetFailuresToEnterRecovery(2).
		Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	p, _ := core.NewPipelineBuilder().AddFlowElement(e).Build()
	defer p.Close()

	// Two failures trip recovery.
	_ = processAndRead(p.CreateFlowData())
	_ = processAndRead(p.CreateFlowData())
	jsonReqs := cs.jsonRequests.Load()

	// Third request should be bypassed with a TemporarilyUnavailableError.
	err = processAndRead(p.CreateFlowData())
	var tue *TemporarilyUnavailableError
	if !errors.As(err, &tue) {
		t.Fatalf("expected TemporarilyUnavailableError, got %v", err)
	}
	if cs.jsonRequests.Load() != jsonReqs {
		t.Fatal("request should have been bypassed during recovery")
	}
}

func TestRecoveryResetsAfterPeriod(t *testing.T) {
	cs := &cloudServer{jsonStatus: http.StatusInternalServerError, jsonBody: `{}`}
	srv := httptest.NewServer(cs.handler())
	defer srv.Close()

	now := time.Unix(1000, 0)
	clock := func() time.Time { return now }
	e, err := NewBuilder().
		SetResourceKey("k").
		SetEndpoint(srv.URL + "/").
		SetHTTPClient(srv.Client()).
		SetFailuresToEnterRecovery(1).
		SetRecoveryDuration(60 * time.Second).
		setClock(clock).
		Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	p, _ := core.NewPipelineBuilder().AddFlowElement(e).Build()
	defer p.Close()

	// One failure trips recovery (threshold 1).
	_ = processAndRead(p.CreateFlowData())
	// Still within recovery: bypassed.
	if err := processAndRead(p.CreateFlowData()); err == nil {
		t.Fatal("expected error during recovery")
	} else {
		var tue *TemporarilyUnavailableError
		if !errors.As(err, &tue) {
			t.Fatalf("expected TemporarilyUnavailableError, got %v", err)
		}
	}
	// Advance past the recovery period and let the server succeed.
	now = now.Add(61 * time.Second)
	cs.jsonStatus = http.StatusOK
	cs.jsonBody = `{"device":{"ismobile":true}}`
	if err := processAndRead(p.CreateFlowData()); err != nil {
		t.Fatalf("request should be allowed after recovery, got %v", err)
	}
}

func TestRecoveryDisabled(t *testing.T) {
	cs := &cloudServer{jsonStatus: http.StatusInternalServerError, jsonBody: `{}`}
	srv := httptest.NewServer(cs.handler())
	defer srv.Close()
	e, _ := NewBuilder().
		SetResourceKey("k").
		SetEndpoint(srv.URL + "/").
		SetHTTPClient(srv.Client()).
		SetRecoveryDuration(0). // disabled
		Build()
	p, _ := core.NewPipelineBuilder().AddFlowElement(e).Build()
	defer p.Close()
	// Many failures, but recovery never engages, so each still attempts a request.
	for i := 0; i < 5; i++ {
		_ = processAndRead(p.CreateFlowData())
	}
	if cs.jsonRequests.Load() != 5 {
		t.Fatalf("expected 5 attempts with recovery disabled, got %d", cs.jsonRequests.Load())
	}
}

func TestRecoveryExponentialBackoff(t *testing.T) {
	cs := &cloudServer{jsonStatus: http.StatusInternalServerError, jsonBody: `{}`}
	srv := httptest.NewServer(cs.handler())
	defer srv.Close()

	now := time.Unix(1000, 0)
	clock := func() time.Time { return now }
	e, err := NewBuilder().
		SetResourceKey("k").
		SetEndpoint(srv.URL + "/").
		SetHTTPClient(srv.Client()).
		SetFailuresToEnterRecovery(1).
		SetRecoveryDuration(10 * time.Second).
		SetRecoveryMultiplier(2).
		setClock(clock).
		Build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	p, _ := core.NewPipelineBuilder().AddFlowElement(e).Build()
	defer p.Close()

	// First failure trips a 10s recovery window.
	_ = processAndRead(p.CreateFlowData())
	if _, in := e.inRecovery(); !in {
		t.Fatal("expected to be recovering after the first failure")
	}
	now = now.Add(11 * time.Second) // window elapsed
	if _, in := e.inRecovery(); in {
		t.Fatal("recovery should have elapsed after 11s")
	}

	// Second failure should back off to 20s (10s * 2^1), so still recovering at 15s.
	_ = processAndRead(p.CreateFlowData())
	now = now.Add(15 * time.Second)
	if _, in := e.inRecovery(); !in {
		t.Fatal("expected the second recovery window to be 20s (still recovering at 15s)")
	}

	// Advance past 20s and let the server succeed, which resets the backoff.
	now = now.Add(6 * time.Second) // 21s since the second trip
	cs.jsonStatus = http.StatusOK
	cs.jsonBody = `{"device":{"ismobile":true}}`
	if err := processAndRead(p.CreateFlowData()); err != nil {
		t.Fatalf("request should be allowed after recovery, got %v", err)
	}

	// A fresh failure after a success starts again at the base 10s, not 40s.
	cs.jsonStatus = http.StatusInternalServerError
	_ = processAndRead(p.CreateFlowData())
	now = now.Add(11 * time.Second)
	if _, in := e.inRecovery(); in {
		t.Fatal("backoff should have reset to 10s after the intervening success")
	}
}

func TestSuppressedMetadataFailure(t *testing.T) {
	// Server that fails the metadata endpoints; with suppression enabled the
	// pipeline should not return an error but should collect one.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	e := buildEngine(t, srv)
	p, _ := core.NewPipelineBuilder().AddFlowElement(e).SetSuppressProcessExceptions(true).Build()
	defer p.Close()
	fd := p.CreateFlowData()
	if err := fd.Process(); err != nil {
		t.Fatalf("expected suppressed error to be nil, got %v", err)
	}
	if !fd.HasErrors() {
		t.Fatal("expected error to be collected")
	}
}
