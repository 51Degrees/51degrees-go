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
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/browserderived"
	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
)

// Runs the browser tests through the package's own client script. The web
// integration sits over a Cloud Request Engine and the browserderived Cloud
// Engine. Each Property with the JavaScript type in the accessible
// Properties has to reach the Flow Data, be listed in the JSON and be run
// by the script. Its answer then has to reach the cloud with the next
// request. The two names are made up, and a package that depends on a known
// name fails.
//
// Node runs the script, with a minimal stand in for a browser
// (testdata/browser_tests_harness.js). GitHub hosted runners all have Node,
// and in CI the test fails if Node is missing. Anywhere else that part is
// skipped.

const (
	browserTestsAccessible = `{"Products":{"browserderived":{"Properties":[` +
		`{"Name":"Q7Hx2bJavaScript","Type":"JavaScript"},` +
		`{"Name":"K2Mz9P","Type":"JavaScript"}]}}}`
	// browserTestsAnswer carries both tests. Each test stores its answer
	// under a made-up 51D_ name.
	browserTestsAnswer = `{"browserderived":{` +
		`"q7hx2bjavascript":"document.cookie = \"51D_q7Hx2b=\" + \"first\";",` +
		`"k2mz9p":"document.cookie = \"51D_K2Mz9P=\" + \"second\";"}}`
)

// browserTestsCloud is a stand-in cloud service. It keeps the form of every
// data request. The first request gets the tests and later ones get none.
type browserTestsCloud struct {
	mu    sync.Mutex
	forms []url.Values
}

func (c *browserTestsCloud) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/accessibleproperties", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, browserTestsAccessible)
	})
	mux.HandleFunc("/evidencekeys", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `["header.user-agent","query.user-agent"]`)
	})
	mux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("the cloud could not read the form: %v", err)
		}
		c.mu.Lock()
		c.forms = append(c.forms, r.PostForm)
		first := len(c.forms) == 1
		c.mu.Unlock()
		if first {
			io.WriteString(w, browserTestsAnswer)
			return
		}
		io.WriteString(w, `{"browserderived":{}}`)
	})
	return mux
}

func (c *browserTestsCloud) sent() []url.Values {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]url.Values(nil), c.forms...)
}

func TestBothMadeUpBrowserTestsAreListedRunAndAnswered(t *testing.T) {
	cloud := &browserTestsCloud{}
	cloudSrv := httptest.NewServer(cloud.handler(t))
	t.Cleanup(cloudSrv.Close)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	cre, err := requestengine.NewBuilder().
		SetResourceKey("test-resource-key").
		SetEndpoint(cloudSrv.URL + "/").
		SetHTTPClient(cloudSrv.Client()).
		SetLogger(quiet).
		Build()
	if err != nil {
		t.Fatalf("build the Cloud Request Engine: %v", err)
	}
	p, err := AssemblePipeline(PipelineConfig{
		Logger:                    quiet,
		SuppressProcessExceptions: true,
	}, cre, browserderived.New(quiet))
	if err != nil {
		t.Fatalf("assemble: %v", err)
	}
	t.Cleanup(func() { p.Close() })
	srv := httptest.NewServer(NewMiddleware(p).Handler(http.NotFoundHandler()))
	t.Cleanup(srv.Close)

	// The page's script. The JSON inside it lists both tests.
	req, _ := http.NewRequest(http.MethodGet, srv.URL+DefaultJavaScriptURL, nil)
	script := send(t, srv, req)
	for _, path := range []string{"browserderived.q7hx2bjavascript", "browserderived.k2mz9p"} {
		if !strings.Contains(script, `"`+path+`"`) {
			t.Errorf("the script's javascriptProperties do not list %s", path)
		}
	}

	if _, err := exec.LookPath("node"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("Node is not on the path in CI, so the client script cannot run")
		}
		t.Skip("Node is not on the path, so the client script is not run")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "rendered.js")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("node", filepath.Join("testdata", "browser_tests_harness.js"), file).Output()
	if err != nil {
		t.Fatalf("node: %v", err)
	}
	var run struct {
		Error     *string `json:"error"`
		Completed bool    `json:"completed"`
		Requests  []struct {
			Body *string `json:"body"`
		} `json:"requests"`
	}
	if err := json.Unmarshal(out, &run); err != nil {
		t.Fatalf("the harness printed %s: %v", out, err)
	}
	if run.Error != nil || !run.Completed || len(run.Requests) != 1 || run.Requests[0].Body == nil {
		t.Fatalf("the script did not post one request with both answers: %s", out)
	}
	posted, err := url.ParseQuery(*run.Requests[0].Body)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, posted, "51D_q7Hx2b", "first")
	expect(t, posted, "51D_K2Mz9P", "second")

	// The server's JSON endpoint takes that request, and the answers go on to
	// the cloud.
	req, _ = http.NewRequest(http.MethodPost, srv.URL+DefaultJSONURL,
		strings.NewReader(posted.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	send(t, srv, req)
	sent := cloud.sent()
	if len(sent) != 2 {
		t.Fatalf("the cloud was sent %d requests, want 2", len(sent))
	}
	expect(t, sent[1], "51D_q7Hx2b", "first")
	expect(t, sent[1], "51D_K2Mz9P", "second")
	expect(t, sent[0], "51D_q7Hx2b", "")
}
