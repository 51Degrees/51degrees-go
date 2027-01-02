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
	"context"
	"html"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

// webExample is the web application on the on-premise engine.
const webExample = "getting_started_web"

// weightedCell matches a value with its weighting, as the page shows it.
var weightedCell = regexp.MustCompile(
	`RegisteredCountry:</th> <td>[A-Z]{2} \([01]\.[0-9]{2}\)`)

// registeredNameRow matches the row of the RegisteredName.
var registeredNameRow = regexp.MustCompile(`RegisteredName:</th> <td>[^<]*`)

// The web example starts on the free data file with no setting but a free
// port. Its page shows the values for the address in the query, or else for
// the address the proxy in front of the server gives, and what only the
// Enterprise file has.
// See https://github.com/51Degrees/specifications/blob/706de1f0cb3edd560eb7fd7ef3bb19b93a4883dc/ip-intelligence-specification/required-examples.md
func TestGettingStartedWebFreeDataFile(t *testing.T) {
	address := startWeb(t, webExample)
	names := map[string]string{}
	for _, c := range []struct {
		name, url, want, key string
	}{
		{"query", address + "/?client-ip=185.28.167.77", "185.28.167.77", "query.client-ip"},
		{"proxy", address, "82.12.34.23", "server.client-ip"},
	} {
		t.Run(c.name, func(t *testing.T) {
			page := pageAt(t, c.url, "82.12.34.23")
			name := registeredNameRow.FindString(page)
			if other, ok := names[name]; ok {
				t.Errorf("%s and %s both give %q", c.name, other, name)
			}
			names[name] = c.name
			if !weightedCell.MatchString(page) {
				t.Errorf("the page shows no RegisteredCountry with its weighting:\n%s", page)
			}
			for _, want := range []string{c.key + "</th> <td>" + c.want + "<",
				"Town:</th> <td>needs the Enterprise data file"} {
				if !strings.Contains(page, want) {
					t.Errorf("the page lacks %q:\n%s", want, page)
				}
			}
			if count := strings.Count(page, contactUsLink); count != 1 {
				t.Errorf("the page gives the contact link %d times, not once", count)
			}
			checkFindOutMore(t, webExample, page)
		})
	}
}

// startWeb builds the web example in the folder name and starts it without
// the settings that name files, gives its address once it says it is
// listening, and stops it when the test ends. It starts the program itself
// and not go run, because stopping go run leaves the program it started
// running.
func startWeb(t *testing.T, name string) string {
	t.Helper()
	program := buildWeb(t, name)
	listener, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	listener.Close()

	command := exec.Command(program)
	// The last value of a name given twice is the one used.
	command.Env = append(withoutSettings(os.Environ()),
		"_51DEGREES_EXAMPLE_HTTP_PORTS="+port)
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
	lines := bufio.NewScanner(stdout)
	for lines.Scan() {
		if lines.Text() == "Server listening on port: "+port {
			return "http://localhost:" + port
		}
	}
	t.Fatalf("%s did not say it listens on port %s", name, port)
	return ""
}

// buildWeb builds the web example in the folder name and gives the path of its
// program.
func buildWeb(t *testing.T, name string) string {
	t.Helper()
	program := filepath.Join(t.TempDir(), name)
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	build := exec.Command("go", "build", "-o", program, "./"+name)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%s cannot be built: %v\n%s", name, err, output)
	}
	return program
}

// The last line of the web example gives the error when its port is in use.
func TestGettingStartedWebWithItsPortInUse(t *testing.T) {
	listener, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, port, _ := net.SplitHostPort(listener.Addr().String())

	program := buildWeb(t, webExample)
	// The program ends by itself. The limit only ends one that does not.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, program)
	command.Env = append(withoutSettings(os.Environ()),
		"_51DEGREES_EXAMPLE_HTTP_PORTS="+port)
	command.WaitDelay = 10 * time.Second
	output, err := command.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("the example did not end:\n%s", output)
	}
	if err == nil {
		t.Fatalf("the example ended without an error:\n%s", output)
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if !strings.Contains(lines[len(lines)-1], "listen tcp") ||
		!strings.Contains(lines[len(lines)-1], port) {
		t.Errorf("the example's last line is not the error:\n%s", output)
	}
}

// pageAt gives the page at url with no escapes, asked for with forwarded as
// the X-Forwarded-For header a proxy sends.
func pageAt(t *testing.T, url, forwarded string) string {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("X-Forwarded-For", forwarded)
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
