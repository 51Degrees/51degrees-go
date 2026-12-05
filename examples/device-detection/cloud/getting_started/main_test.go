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

package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// standInCloud answers as the cloud service does for a Resource Key that
// includes IsMobile, PlatformName and BrowserName.
func standInCloud() *httptest.Server {
	return standInCloudWith("CloudV4Free",
		`{"Name":"IsMobile","Type":"Boolean","Category":"Device"},`+
			`{"Name":"PlatformName","Type":"String","Category":"Software"},`+
			`{"Name":"BrowserName","Type":"String","Category":"Browser"}`,
		`"ismobile":true,"platformname":"iOS","browsername":"Mobile Safari"`)
}

// paidStandInCloud answers as the cloud service does for a paid Resource
// Key that includes the paidProperties as well.
func paidStandInCloud() *httptest.Server {
	return standInCloudWith("CloudV4Enterprise",
		`{"Name":"IsMobile","Type":"Boolean","Category":"Device"},`+
			`{"Name":"HardwareVendor","Type":"String","Category":"Device"},`+
			`{"Name":"HardwareName","Type":"Array","Category":"Device"},`+
			`{"Name":"DeviceType","Type":"String","Category":"Device"}`,
		`"ismobile":true,"hardwarevendor":"Apple","hardwarename":["iPhone 5S"],"devicetype":"SmartPhone"`)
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
	for _, want := range []string{"IsMobile: true", "PlatformName: iOS", "BrowserName: Mobile Safari"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the output lacks %q:\n%s", want, out.String())
		}
	}
}

// paidNote is the start of the line the example prints when the Resource Key
// does not include a property that needs a paid one.
const paidNote = "Some of these properties need a paid Resource Key. If yours is free, contact us about a paid one at "

// paidKeyNote is how the note goes on for a paid Resource Key that leaves the
// properties out.
const paidKeyNote = "If it is paid, add them to it on the configuration page at "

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
	if count := strings.Count(output, paidNote+contactUs+"\n"); count != 1 {
		t.Errorf("the output gives the paid Resource Key note %d times, not once:\n%s",
			count, output)
	}
	if !strings.Contains(output, paidKeyNote+configuratorURL+"\n") {
		t.Errorf("the note does not say how to add the properties to a paid Resource Key:\n%s", output)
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
