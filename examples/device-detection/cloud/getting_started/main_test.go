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
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
)

// standInCloud answers as the cloud service does for a free Resource Key,
// which includes IsMobile and DeviceType but not the rest the example shows.
func standInCloud() *httptest.Server {
	return standInCloudWith("CloudV5Basic",
		`{"Name":"IsMobile","Type":"Boolean","Category":"Device"},`+
			`{"Name":"DeviceType","Type":"String","Category":"Device"}`,
		`"ismobile":true,"devicetype":"SmartPhone"`)
}

// paidStandInCloud answers as the cloud service does for a paid Resource Key
// that includes every Property the example shows.
func paidStandInCloud() *httptest.Server {
	return standInCloudWith("CloudV5Pro",
		`{"Name":"IsMobile","Type":"Boolean","Category":"Device"},`+
			`{"Name":"PlatformName","Type":"String","Category":"Software"},`+
			`{"Name":"PlatformVersion","Type":"String","Category":"Software"},`+
			`{"Name":"BrowserName","Type":"String","Category":"Browser"},`+
			`{"Name":"BrowserVersion","Type":"String","Category":"Browser"},`+
			`{"Name":"HardwareVendor","Type":"String","Category":"Device"},`+
			`{"Name":"HardwareName","Type":"Array","Category":"Device"},`+
			`{"Name":"DeviceType","Type":"String","Category":"Device"}`,
		`"ismobile":true,"platformname":"iOS","platformversion":"7.1",`+
			`"browsername":"Mobile Safari","browserversion":"7.0",`+
			`"hardwarevendor":"Apple","hardwarename":["iPhone 5S"],"devicetype":"SmartPhone"`)
}

// standInCloudWith answers as the cloud service does for a Resource Key of
// the tier given that includes the properties given, with the values given.
func standInCloudWith(tier, properties, values string) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/accessibleproperties", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"Products":{"device":{"DataTier":"` + tier +
			`","Properties":[` + properties + `]}}}`))
	})
	mux.HandleFunc("/evidencekeys", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`["header.user-agent"]`))
	})
	mux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"device":{` + values + `}}`))
	})
	return httptest.NewServer(mux)
}

// optionsAt writes the example's options file with the cloud end point set
// to url, and gives its path.
func optionsAt(t *testing.T, url string) string {
	t.Helper()
	body, err := os.ReadFile(optionsFile)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(body), `"ResourceKey"`,
		`"EndPoint": "`+url+`/", "ResourceKey"`, 1)
	path := filepath.Join(t.TempDir(), "options.json")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// The Device Detection console example builds its Pipeline from an options
// file and gives the Properties of the device it detects in the cloud.
// See https://github.com/51Degrees/specifications/blob/dbaf099c712e2bd3a2a80bfb4eaf284b079f05eb/device-detection-specification/required-examples.md?plain=1#L237-L243
func TestCloudExampleIsBuiltFromAnOptionsFile(t *testing.T) {
	srv := standInCloud()
	defer srv.Close()
	var out strings.Builder
	if err := run(optionsAt(t, srv.URL), "test-resource-key", &out); err != nil {
		t.Fatalf("the example gave %v", err)
	}
	for _, want := range []string{"IsMobile: true", "DeviceType: SmartPhone"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the output lacks %q:\n%s", want, out.String())
		}
	}
}

// paidNote is the start of the first line the example prints when the Resource
// Key does not include a property that needs a paid one. It ends with the link
// to create a new Resource Key, because a Resource Key's properties cannot be
// changed after it is created.
const paidNote = "Some of these properties need a paid Resource Key. A Resource Key's properties are chosen when it is created and cannot be changed, so create a new Resource Key that includes them at "

// paidKeyNote is the second line, which ends with the link to contact us for a
// paid Resource Key.
const paidKeyNote = "A paid Resource Key needs a paid License Key. If you do not have one, contact us at "

// contactUsLink is the form of the link to contact us: the five parameters in
// order, with the repository as the campaign and a term of at most 60
// characters.
var contactUsLink = regexp.MustCompile(`^https://51degrees\.com/contact-us\?` +
	`utm_source=code&utm_medium=example&utm_campaign=51degrees-go&` +
	`utm_content=[a-z0-9][a-z0-9._-]*&utm_term=[a-z0-9][a-z0-9._-]{0,59}$`)

// With a Resource Key that lacks the properties that need a paid one, the
// example says they need a paid Resource Key and gives the link to contact
// us once, before Find out more.
func TestCloudExampleLinksToContactUsForPaidProperties(t *testing.T) {
	if !contactUsLink.MatchString(contactUs) {
		t.Errorf("the contact link is not tagged as the convention says, %s", contactUs)
	}
	srv := standInCloud()
	defer srv.Close()
	var out strings.Builder
	if err := run(optionsAt(t, srv.URL), "test-resource-key", &out); err != nil {
		t.Fatalf("the example gave %v", err)
	}
	output := out.String()
	if count := strings.Count(output, paidNote+configuratorURL+"\n"); count != 1 {
		t.Errorf("the output gives the paid Resource Key note %d times, not once:\n%s",
			count, output)
	}
	if !strings.Contains(output, paidKeyNote+contactUs+"\n") {
		t.Errorf("the note does not say to contact us for a paid Resource Key:\n%s", output)
	}
	if note, more := strings.Index(output, paidNote), strings.LastIndex(output, "Find out more"); note > more {
		t.Errorf("the paid Resource Key note comes after Find out more:\n%s", output)
	}
	checkFindOutMore(t, output)
}

// With a Resource Key that includes the properties that need a paid one, the
// example shows them and gives no link to contact us.
func TestCloudExampleWithAPaidResourceKey(t *testing.T) {
	srv := paidStandInCloud()
	defer srv.Close()
	var out strings.Builder
	if err := run(optionsAt(t, srv.URL), "test-resource-key", &out); err != nil {
		t.Fatalf("the example gave %v", err)
	}
	output := out.String()
	for _, want := range []string{"HardwareVendor: Apple", "HardwareName: iPhone 5S", "DeviceType: SmartPhone"} {
		if !strings.Contains(output, want) {
			t.Errorf("the output lacks %q:\n%s", want, output)
		}
	}
	if strings.Contains(output, contactUs) {
		t.Errorf("the output links to contact us with a paid Resource Key:\n%s", output)
	}
}

// standInWithout answers for a Resource Key that includes every Property the
// example shows but the one named, at the tier given.
func standInWithout(tier, omit string) *httptest.Server {
	var props, values []string
	for _, name := range properties {
		if name == omit {
			continue
		}
		props = append(props, `{"Name":"`+name+`","Type":"String","Category":"Device"}`)
		values = append(values, `"`+strings.ToLower(name)+`":"x"`)
	}
	return standInCloudWith(tier, strings.Join(props, ","), strings.Join(values, ","))
}

// With a Resource Key that leaves out one Property that needs a paid Resource
// Key, here PlatformName, the example still gives the paid note, so the note is
// not tied to a fixed list. This fails on the old hard-coded list, which did
// not count PlatformName.
func TestCloudExampleNotesAPaidPropertyTheOldListMissed(t *testing.T) {
	srv := standInWithout("CloudV5Essentials", "PlatformName")
	defer srv.Close()
	var out strings.Builder
	if err := run(optionsAt(t, srv.URL), "test-resource-key", &out); err != nil {
		t.Fatalf("the example gave %v", err)
	}
	if !strings.Contains(out.String(), paidNote+configuratorURL+"\n") {
		t.Errorf("the output does not note PlatformName needs a paid Resource Key:\n%s", out.String())
	}
}

// With a Resource Key that leaves out only a free Property, here DeviceType, the
// example gives no paid note, because a missing free Property does not need a
// paid Resource Key. DeviceType guards the fixed mistake, because the old
// hard-coded list counted it as paid, so the old code would have given a note.
func TestCloudExampleDoesNotNoteAMissingFreeProperty(t *testing.T) {
	srv := standInWithout("CloudV5Pro", "DeviceType")
	defer srv.Close()
	var out strings.Builder
	if err := run(optionsAt(t, srv.URL), "test-resource-key", &out); err != nil {
		t.Fatalf("the example gave %v", err)
	}
	if strings.Contains(out.String(), contactUs) {
		t.Errorf("the output notes a paid Resource Key when only the free DeviceType is missing:\n%s", out.String())
	}
}

// With no Resource Key, the example names the variable to set, gives the
// link to where a Resource Key is created, ends with Find out more and gives
// no error, so it runs with no settings.
// See https://github.com/51Degrees/specifications/blob/dbaf099c712e2bd3a2a80bfb4eaf284b079f05eb/device-detection-specification/required-examples.md?plain=1#L140-L150
func TestCloudExampleWithNoResourceKey(t *testing.T) {
	var out strings.Builder
	if err := run(optionsFile, "", &out); err != nil {
		t.Fatalf("the example gave %v", err)
	}
	if !strings.Contains(out.String(), resourceKeyVariable) {
		t.Errorf("the output does not name %s:\n%s", resourceKeyVariable, out.String())
	}
	if !strings.Contains(out.String(), configuratorURL) {
		t.Errorf("the output does not link to %s:\n%s", configuratorURL, out.String())
	}
	checkFindOutMore(t, out.String())
}

// The built example, started from a folder that does not hold its options
// file, still finds the file and detects the device. An IDE starts it from
// the module's folder, two folders above this one. It prints which file it
// reads.
func TestCloudExampleRunsFromAnotherFolder(t *testing.T) {
	output := runBuilt(t, false, t.TempDir())
	checkDetects(t, output)
	path, err := filepath.Abs(optionsFile)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Options file: " + filepath.ToSlash(path) + "\n"; !strings.Contains(filepath.ToSlash(output), want) {
		t.Errorf("the output lacks %q:\n%s", want, output)
	}
}

// The options file beside the source wins over one in the folder the
// example runs in, as in examples/pipeline/7_derived_property, so a stray
// file of the same name does not change the example. The stray file here
// names a builder that does not exist, so the example fails if it reads it.
func TestCloudExampleUsesItsOwnOptionsFileFirst(t *testing.T) {
	dir := t.TempDir()
	stray := `{"PipelineOptions":{"Elements":[{"BuilderName":"NoSuchBuilder"}]}}`
	if err := os.WriteFile(filepath.Join(dir, optionsFile), []byte(stray), 0o600); err != nil {
		t.Fatal(err)
	}
	checkDetects(t, runBuilt(t, false, dir))
}

// Built with -trimpath, the program records no folder for its source, so it
// reads the options file from the folder it runs in.
func TestCloudExampleBuiltWithTrimpathUsesTheFolderItRunsIn(t *testing.T) {
	body, err := os.ReadFile(optionsFile)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, optionsFile), body, 0o600); err != nil {
		t.Fatal(err)
	}
	output := runBuilt(t, true, dir)
	checkDetects(t, output)
	if want := "Options file: " + optionsFile + "\n"; !strings.Contains(output, want) {
		t.Errorf("the output lacks %q:\n%s", want, output)
	}
}

// runBuilt builds the example, with -trimpath where trimpath, and runs it in
// dir against a stand-in for the cloud service, and gives its output.
func runBuilt(t *testing.T, trimpath bool, dir string) string {
	t.Helper()
	srv := standInCloud()
	defer srv.Close()
	program := filepath.Join(t.TempDir(), "getting_started")
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	build := exec.Command("go", "build", fmt.Sprintf("-trimpath=%t", trimpath), "-o", program, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("the example did not build: %v\n%s", err, output)
	}
	example := exec.Command(program)
	example.Dir = dir
	// The options file names no end point, so the Cloud Request Engine
	// takes the stand-in's from the environment.
	example.Env = append(os.Environ(),
		resourceKeyVariable+"=test-resource-key",
		requestengine.EnvCloudEndpoint+"="+srv.URL+"/")
	output, err := example.CombinedOutput()
	if err != nil {
		t.Fatalf("the example gave %v:\n%s", err, output)
	}
	return string(output)
}

// checkDetects fails the test unless output shows the values the stand-in
// gives for the device.
func checkDetects(t *testing.T, output string) {
	t.Helper()
	for _, want := range []string{"IsMobile: true", "DeviceType: SmartPhone"} {
		if strings.Contains(output, want) == false {
			t.Errorf("the output lacks %q:\n%s", want, output)
		}
	}
}

// checkFindOutMore fails the test unless output ends with a Find out more
// section that names the repository and carries the example's campaign
// tags.
func checkFindOutMore(t *testing.T, output string) {
	t.Helper()
	at := strings.LastIndex(output, "Find out more")
	if at < 0 {
		t.Fatalf("the output has no Find out more section:\n%s", output)
	}
	section := output[at:]
	for _, want := range []string{
		"https://github.com/51Degrees/51degrees-go",
		"utm_source=code&utm_medium=example&utm_campaign=51degrees-go",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the Find out more section lacks %q:\n%s", want, section)
		}
	}
}
