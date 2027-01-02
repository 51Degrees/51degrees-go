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

package dd

import (
	"bufio"
	"html"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// settings holds each environment variable the examples read.
var settings = []string{"_51DEGREES_DD_PATH", "_51DEGREES_EVIDENCE_YAML",
	portsVariable}

// portsVariable names the port a web example listens on.
const portsVariable = "_51DEGREES_EXAMPLE_HTTP_PORTS"

// withoutSettings returns the environment without each variable the examples
// read, as in a fresh clone.
func withoutSettings(environment []string) []string {
	read := map[string]bool{}
	for _, name := range settings {
		read[name] = true
	}
	kept := make([]string, 0, len(environment))
	for _, variable := range environment {
		name := strings.SplitN(variable, "=", 2)[0]
		if !read[strings.ToUpper(name)] {
			kept = append(kept, variable)
		}
	}
	return kept
}

// TestWithoutSettingsDropsEveryNameTheExamplesRead checks each variable the
// examples read is left out, and others are kept.
func TestWithoutSettingsDropsEveryNameTheExamplesRead(t *testing.T) {
	environment := []string{"PATH=kept"}
	for _, name := range settings {
		environment = append(environment, name+"=x")
	}
	got := withoutSettings(environment)
	if len(got) != 1 || got[0] != "PATH=kept" {
		t.Errorf("withoutSettings kept %q, want only PATH", got)
	}
}

// Each example runs with no arguments or settings, as from a fresh clone, so
// it uses the free data file and shows the link to ask for the Enterprise one.
// The other tests run the examples with the data file CI names.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/device-detection-specification/required-examples.md?plain=1#L20-L22
func TestEachExampleRunsWithNoSettings(t *testing.T) {
	environment := withoutSettings(os.Environ())
	for _, name := range examples {
		command := exec.Command("go", "run", "./"+name)
		command.Env = environment
		output, err := command.CombinedOutput()
		if err != nil {
			t.Errorf("%s did not run with no settings: %v\n%s", name, err,
				output)
			continue
		}
		// The file is named first, so a failure below says which file the
		// example loaded.
		if !strings.Contains(string(output), DataFileLine) {
			t.Errorf("%s ran with no settings and did not say which data "+
				"file it used:\n%s", name, output)
		}
		if !strings.Contains(html.UnescapeString(string(output)),
			contactUsLink) {
			t.Errorf("%s ran with no settings and gave no link to ask for "+
				"the Enterprise data file, so it did not use the free "+
				"one:\n%s", name, output)
		}
		if err := CheckFindOutMore(string(output)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// webExamples are the web applications, each the path of its folder from the
// one above this.
var webExamples = []string{"web", "uach", pipelineWebExample}

// pipelineWebExample is the web application that uses the Pipeline's web
// middleware.
const pipelineWebExample = "onpremise/getting_started_web"

// Each web example starts with no arguments or settings but a free port, so
// it uses the free data file, and serves its page to a request made as a
// browser makes it.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/device-detection-specification/required-examples.md?plain=1#L20-L22
func TestEachWebExampleServesWithNoSettings(t *testing.T) {
	for _, name := range webExamples {
		t.Run(name, func(t *testing.T) {
			page := pageOf(t, name)
			if err := CheckEnterprise(page); err != nil {
				t.Error(err)
			}
			if !strings.Contains(html.UnescapeString(page), contactUsLink) {
				t.Error("the page gives no link to ask for the Enterprise " +
					"data file, so the example did not use the free one")
			}
			if err := CheckFindOutMore(page); err != nil {
				t.Error(err)
			}
			if !strings.Contains(page, "Mobile Safari") {
				t.Errorf("the page does not name the browser:\n%s", page)
			}
		})
	}
}

// The web example that uses the middleware asks the browser for User-Agent
// Client Hints in its response, shows the evidence it used, and serves the
// script and the JSON its page updates from.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/device-detection-specification/required-examples.md
func TestPipelineWebExampleServesItsScriptAndHeaders(t *testing.T) {
	address := startWeb(t, pipelineWebExample)
	const chrome = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	header, page := get(t, address, chrome)
	if got := header.Get("Accept-CH"); !strings.Contains(got, "Sec-CH-UA") {
		t.Errorf("Accept-CH is %q, want one with Sec-CH-UA", got)
	}
	if got := header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control is %q, want no-store", got)
	}
	for _, want := range []string{"header.user-agent", "Chrome/120.0.0.0",
		`src="/51Degrees.core.js"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q:\n%s", want, page)
		}
	}
	_, script := get(t, address+"/51Degrees.core.js", chrome)
	for _, want := range []string{"getHighEntropyValues", "/51dpipeline/json"} {
		if !strings.Contains(script, want) {
			t.Errorf("the script lacks %q", want)
		}
	}
	if _, values := get(t, address+"/51dpipeline/json", chrome); !strings.Contains(values, `"ismobile"`) {
		t.Errorf("the JSON lacks ismobile:\n%.500s", values)
	}
}

// pageOf starts the web example in the folder name and gives its page, as an
// iPhone gets it.
func pageOf(t *testing.T, name string) string {
	t.Helper()
	_, page := get(t, startWeb(t, name), mobileUserAgent)
	return page
}

// startWeb builds the web example in the folder name and starts it from the
// module's folder, gives its address once it says it is listening, and
// stops it when the test ends. It starts the program itself and not go run,
// because stopping go run leaves the program it started running.
func startWeb(t *testing.T, name string) string {
	t.Helper()
	program := filepath.Join(t.TempDir(), filepath.Base(name))
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	build := exec.Command("go", "build", "-o", program, "../"+name)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%s cannot be built: %v\n%s", name, err, output)
	}
	listener, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	listener.Close()

	command := exec.Command(program)
	command.Dir = ".."
	command.Env = append(withoutSettings(os.Environ()), portsVariable+"="+port)
	command.Stderr = os.Stderr
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		command.Process.Kill()
		command.Wait()
	})

	// The lines end when the program does, so this never waits for one that
	// failed to start.
	const listening = "Server listening on port: "
	lines := bufio.NewScanner(stdout)
	for lines.Scan() && !strings.HasPrefix(lines.Text(), listening) {
	}
	if got := strings.TrimPrefix(lines.Text(), listening); got != port {
		t.Fatalf("%s listens on port %q, want %s", name, got, port)
	}
	return "http://localhost:" + port
}

// get asks for url with the User-Agent given, and gives the response's
// headers and body.
func get(t *testing.T, url, userAgent string) (http.Header, string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("User-Agent", userAgent)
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
		t.Errorf("%s answered %d", url, response.StatusCode)
	}
	return response.Header, string(body)
}
