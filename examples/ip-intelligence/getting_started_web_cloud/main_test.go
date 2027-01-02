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

package main

import (
	"bufio"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
)

// standInCloud answers as the cloud service does for a Resource Key that
// includes the Properties named. Each has the value "x", but Country is
// weighted, and RegisteredName is the address the service was asked about.
func standInCloud(t *testing.T, included ...string) *httptest.Server {
	t.Helper()
	var metadata []string
	for _, name := range included {
		kind := "String"
		if name == "Country" {
			kind = "IReadOnlyList<IWeightedValue<String>>"
		}
		metadata = append(metadata, `{"Name":"`+name+`","Type":"`+kind+`","Category":"Location"}`)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/accessibleproperties", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"Products":{"ip":{"DataTier":"CloudV5","Properties":[`+
			strings.Join(metadata, ",")+`]}}}`)
	})
	mux.HandleFunc("/evidencekeys", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `["query.client-ip","server.client-ip"]`)
	})
	mux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
		var values []string
		for _, name := range included {
			value := `"x"`
			switch name {
			case "Country":
				value = `[{"value":"United Kingdom","rawweighting":65535}]`
			case "RegisteredName":
				value = `"asked about ` + r.FormValue("client-ip") + `"`
			}
			values = append(values, `"`+strings.ToLower(name)+`":`+value)
		}
		io.WriteString(w, `{"ip":{`+strings.Join(values, ",")+`}}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// start runs the example with the stand-in for the cloud service, on a port
// the system chooses, and gives the example's address once it says which port
// it is listening on.
func start(t *testing.T, cloud *httptest.Server) string {
	t.Helper()
	t.Setenv("_51DEGREES_EXAMPLE_HTTP_PORTS", "0,1")
	t.Setenv(requestengine.EnvCloudEndpoint, cloud.URL+"/")

	out, in := io.Pipe()
	go func() {
		// The example serves until the test program ends. An error before
		// then reaches the reader below.
		in.CloseWithError(run("test-resource-key", in))
	}()
	lines := bufio.NewScanner(out)
	for lines.Scan() {
		if port := strings.TrimPrefix(lines.Text(),
			"Server listening on port: "); port != lines.Text() {
			if port == "0" || port == "5151" {
				t.Fatalf("the example gives port %s, want the one the "+
					"system chose", port)
			}
			return "http://localhost:" + port
		}
	}
	t.Fatalf("the example did not start: %v", lines.Err())
	return ""
}

// pageAt gives the page at url, as its text with no escapes. forwarded is the
// X-Forwarded-For header a proxy sends, or "" for none.
func pageAt(t *testing.T, url, forwarded string) string {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if forwarded != "" {
		request.Header.Set("X-Forwarded-For", forwarded)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("%s answered %d:\n%s", url, response.StatusCode, body)
	}
	if got := response.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control is %q, want no-store", got)
	}
	return html.UnescapeString(string(body))
}

// wantAll fails the test for each of wants that text lacks.
func wantAll(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("the output lacks %q:\n%s", want, text)
		}
	}
}

// The web example builds its Pipeline from its options file, and its page
// shows each value, a weighted one with its weighting, and the evidence used.
// The address comes from the query, or else from the proxy in front of the
// server.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/ip-intelligence-specification/required-examples.md
func TestCloudWebExampleServesItsPage(t *testing.T) {
	address := start(t, standInCloud(t, properties...))
	page := pageAt(t, address+"/?client-ip=185.28.167.77", "203.0.113.9")
	wantAll(t, page,
		"asked about 185.28.167.77",
		"Country:</th> <td>United Kingdom (1.00)<",
		"query.client-ip",
		"Find out more",
		"https://github.com/51Degrees/51degrees-go")
	if strings.Contains(page, contactUs) {
		t.Error("the page links to contact us when no Property is missing")
	}
	wantAll(t, pageAt(t, address, "203.0.113.9"),
		"asked about 203.0.113.9", "server.client-ip")
}

// With a Resource Key that lacks the Properties that need a paid one, the
// page says so and links to where to create one and to contact us.
func TestCloudWebExampleLinksToContactUsForPaidProperties(t *testing.T) {
	address := start(t, standInCloud(t, "Country"))
	wantAll(t, pageAt(t, address, ""), "United Kingdom (1.00)",
		"only in the Pro and Bespoke Resource Keys", configureURL, contactUs)
}

// With no Resource Key, the example names the variable to set, links to where
// a Resource Key is created, and ends without an error.
// See https://github.com/51Degrees/specifications/blob/20173fa1186b2c3c51fb1e4588cbc4c2658edfd4/device-detection-specification/required-examples.md?plain=1#L140-L150
func TestCloudWebExampleWithNoResourceKey(t *testing.T) {
	var out strings.Builder
	if err := run("", &out); err != nil {
		t.Fatalf("the example gave %v", err)
	}
	wantAll(t, out.String(), resourceKeyVariable, configureURL, "Find out more",
		"https://github.com/51Degrees/51degrees-go")
}
