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
)

// The Properties each stand-in's Resource Key includes, and their values.
const (
	freeKeyProperties = `{"Name":"IsMobile","Type":"Boolean","Category":"Device"},` +
		`{"Name":"DeviceType","Type":"String","Category":"Device"},` +
		`{"Name":"SetHeaderBrowserAccept-CH","Type":"String","Category":"Browser"}`
	freeKeyValues = `"ismobile":true,"devicetype":"SmartPhone",` +
		`"setheaderbrowseraccept-ch":"Sec-CH-UA"`

	paidKeyProperties = freeKeyProperties +
		`,{"Name":"HardwareVendor","Type":"String","Category":"Device"}` +
		`,{"Name":"HardwareName","Type":"Array","Category":"Device"}` +
		`,{"Name":"PlatformName","Type":"String","Category":"Software"}` +
		`,{"Name":"PlatformVersion","Type":"String","Category":"Software"}` +
		`,{"Name":"BrowserName","Type":"String","Category":"Browser"}` +
		`,{"Name":"BrowserVersion","Type":"String","Category":"Browser"}`
	paidKeyValues = freeKeyValues + `,"hardwarevendor":"Apple",` +
		`"hardwarename":["iPhone 5S","iPhone SE"],"platformname":"iOS",` +
		`"platformversion":"7.1","browsername":"Mobile Safari","browserversion":"7.0"`
)

// standInCloud answers as the cloud service does for a Resource Key that
// includes the properties given, with the values given.
func standInCloud(t *testing.T, properties, values string) *httptest.Server {
	t.Helper()
	answer := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, body)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/accessibleproperties", answer(
		`{"Products":{"device":{"DataTier":"CloudV5","Properties":[`+properties+`]}}}`))
	mux.HandleFunc("/evidencekeys", answer(`["header.user-agent"]`))
	mux.HandleFunc("/json", answer(`{"device":{`+values+`}}`))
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
	t.Setenv("_51DEGREES_CLOUD_ENDPOINT", cloud.URL+"/")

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

// get asks for url as an iPhone does, and gives the response's headers and
// body.
func get(t *testing.T, url string) (http.Header, string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 7_1 like Mac OS X)")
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
	return response.Header, string(body)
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
// shows the values, the evidence used, and the response headers set. It also
// serves the script and the JSON the page uses to update the values.
// See https://github.com/51Degrees/specifications/blob/dbaf099c712e2bd3a2a80bfb4eaf284b079f05eb/device-detection-specification/required-examples.md
func TestCloudWebExampleServesItsPage(t *testing.T) {
	address := start(t, standInCloud(t, paidKeyProperties, paidKeyValues))
	header, page := get(t, address)
	wantAll(t, page,
		"IsMobile:</th> <td data-property=\"ismobile\">true<",
		"HardwareVendor:</th> <td data-property=\"hardwarevendor\">Apple<",
		"iPhone 5S, iPhone SE",
		"Mobile Safari",
		"header.user-agent",
		"CPU iPhone OS 7_1",
		"Accept-Ch",
		`src="/51Degrees.core.js"`,
		"Find out more",
		"https://github.com/51Degrees/51degrees-go")
	if got := header.Get("Accept-CH"); got != "Sec-CH-UA" {
		t.Errorf("Accept-CH is %q, want Sec-CH-UA", got)
	}
	if got := header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control is %q, want no-store", got)
	}
	if strings.Contains(html.UnescapeString(page), contactUs) {
		t.Error("the page links to contact us when no Property is missing")
	}

	_, script := get(t, address+"/51Degrees.core.js")
	wantAll(t, script, "/51dpipeline/json")
	_, values := get(t, address+"/51dpipeline/json")
	wantAll(t, values, `"ismobile"`)
}

// With a Resource Key that lacks the Properties that need a paid one, the
// page says so and links to where to create one and to contact us.
func TestCloudWebExampleLinksToContactUsForPaidProperties(t *testing.T) {
	address := start(t, standInCloud(t, freeKeyProperties, freeKeyValues))
	_, page := get(t, address)
	wantAll(t, html.UnescapeString(page),
		"SmartPhone", "need a paid Resource Key", configureURL, contactUs)
}

// With no Resource Key, the example names the variable to set, links to where
// a Resource Key is created, and ends without an error.
// See https://github.com/51Degrees/specifications/blob/dbaf099c712e2bd3a2a80bfb4eaf284b079f05eb/device-detection-specification/required-examples.md?plain=1#L140-L150
func TestCloudWebExampleWithNoResourceKey(t *testing.T) {
	var out strings.Builder
	if err := run("", &out); err != nil {
		t.Fatalf("the example gave %v", err)
	}
	wantAll(t, out.String(), resourceKeyVariable, configureURL, "Find out more",
		"https://github.com/51Degrees/51degrees-go")
}
