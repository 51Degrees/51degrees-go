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
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
)

// noModelReason is the reason the stand-in cloud gives for a profile with
// no hardware model.
const noModelReason = "The model is not known for this profile."

// hardwareProduct is the hardware product of a Resource Key that includes
// TAC lookup, as the cloud lists it, with the Profiles Property and its
// sub-properties.
const hardwareProduct = `"hardware":{"DataTier":"CloudV5Bespoke","Properties":[` +
	`{"Name":"Profiles","Type":"Array","Category":"Device","ItemProperties":[` +
	`{"Name":"HardwareModel","Type":"String","Category":"Device"},` +
	`{"Name":"HardwareName","Type":"Array","Category":"Device"},` +
	`{"Name":"HardwareVendor","Type":"String","Category":"Device"}]}]}`

// deviceProduct is the device product of a Resource Key, which has no TAC
// lookup.
const deviceProduct = `"device":{"DataTier":"CloudV4Free","Properties":[` +
	`{"Name":"IsMobile","Type":"Boolean","Category":"Device"}]}`

// lookups are the stand-in cloud's answers, by TAC. The second TAC matches
// two devices, one of which has no model.
var lookups = map[string]string{
	"35925406": `{"hardware":{"profiles":[` +
		`{"hardwarevendor":"Apple","hardwarename":["iPhone 11"],"hardwaremodel":"iPhone12,1"}]}}`,
	"86386802": `{"hardware":{"profiles":[` +
		`{"hardwarevendor":"Coolpad","hardwarename":["5217","Note"],"hardwaremodel":"5217"},` +
		`{"hardwarevendor":"Coolpad","hardwarename":["Unknown"],"hardwaremodel":null,` +
		`"hardwaremodelnullreason":"` + noModelReason + `"}]}}`,
}

// standIn stands in for the cloud service, listing the products given for
// the Resource Key and answering each lookup from lookups. It counts the
// lookups it is sent.
type standIn struct {
	*httptest.Server
	lookups atomic.Int32
}

// newStandIn starts a stand-in whose Resource Key includes products, and
// makes it the cloud service the example calls.
func newStandIn(t *testing.T, products ...string) *standIn {
	t.Helper()
	s := &standIn{}
	mux := http.NewServeMux()
	mux.HandleFunc("/accessibleproperties", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"Products":{` + strings.Join(products, ",") + `}}`))
	})
	mux.HandleFunc("/evidencekeys", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`["query.tac","query.nativemodel"]`))
	})
	mux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
		s.lookups.Add(1)
		answer, ok := lookups[r.FormValue("tac")]
		if !ok {
			answer = `{"hardware":{"profiles":[]}}`
		}
		w.Write([]byte(answer))
	})
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	t.Setenv(requestengine.EnvCloudEndpoint, s.URL+"/")
	return s
}

// The example looks up each TAC and lists every device that matches it,
// with its vendor, name and model, as the other languages do.
// See https://github.com/51Degrees/specifications/blob/0dbb50966a22658724e32f407fc95c5ff4776a99/device-detection-specification/required-examples.md?plain=1#L280-L295
func TestTACLookupListsEachMatchingDevice(t *testing.T) {
	newStandIn(t, hardwareProduct)
	var out strings.Builder
	if err := run("test-resource-key", &out); err != nil {
		t.Fatalf("the example gave %v", err)
	}
	for _, want := range []string{
		"Which devices are associated with the TAC '35925406'?\n" +
			"\tApple iPhone 11 (iPhone12,1)\n" +
			"Which devices are associated with the TAC '86386802'?\n" +
			"\tCoolpad 5217, Note (5217)\n" +
			"\tCoolpad Unknown (" + noModelReason + ")\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the output lacks\n%s\nin:\n%s", want, out.String())
		}
	}
	checkFindOutMore(t, out.String())
}

// A TAC that matches no device is said to, rather than giving a heading
// with nothing under it.
func TestTACLookupWithNoMatchingDevice(t *testing.T) {
	newStandIn(t, hardwareProduct)
	saved := tacs
	tacs = []string{"00000000"}
	t.Cleanup(func() { tacs = saved })
	var out strings.Builder
	if err := run("test-resource-key", &out); err != nil {
		t.Fatalf("the example gave %v", err)
	}
	want := "Which devices are associated with the TAC '00000000'?\n" +
		"\t" + noDevices + "\n"
	if !strings.Contains(out.String(), want) {
		t.Errorf("the output lacks\n%s\nin:\n%s", want, out.String())
	}
}

// With a Resource Key that does not include TAC lookup, the example says
// so, says where to get one that does, sends no lookup and ends without an
// error.
// See https://github.com/51Degrees/specifications/blob/0dbb50966a22658724e32f407fc95c5ff4776a99/device-detection-specification/required-examples.md?plain=1#L285-L286
func TestTACLookupWithAKeyThatLacksIt(t *testing.T) {
	cloud := newStandIn(t, deviceProduct)
	var out strings.Builder
	if err := run("test-resource-key", &out); err != nil {
		t.Fatalf("the example gave %v", err)
	}
	for _, want := range []string{"does not include TAC lookup", pricingURL, configuratorURL} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the output lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "Which devices are associated") {
		t.Errorf("the output lists devices:\n%s", out.String())
	}
	if n := cloud.lookups.Load(); n != 0 {
		t.Errorf("the example sent %d lookups, where it should send none", n)
	}
	checkFindOutMore(t, out.String())
}

// With no Resource Key, the example names the variable to set, says that
// TAC lookup needs a paid subscription, gives the links to where a Resource
// Key is created, ends with Find out more and gives no error, so it runs
// with no settings.
// See https://github.com/51Degrees/specifications/blob/0dbb50966a22658724e32f407fc95c5ff4776a99/device-detection-specification/required-examples.md?plain=1#L142-L153
func TestTACLookupWithNoResourceKey(t *testing.T) {
	var out strings.Builder
	if err := run("", &out); err != nil {
		t.Fatalf("the example gave %v", err)
	}
	for _, want := range []string{resourceKeyVariable, "paid subscription", pricingURL, configuratorURL} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the output lacks %q:\n%s", want, out.String())
		}
	}
	checkFindOutMore(t, out.String())
}

// bespokeKeyVariable holds the Resource Key the example is checked with
// against the cloud service, which includes every property. The tests of
// the cloud examples in the other languages use the same key.
const bespokeKeyVariable = "_51DEGREES_RESOURCE_KEY_BESPOKE"

// deviceLine matches a device as the example lists it, with a vendor and a
// model that are not empty.
var deviceLine = regexp.MustCompile(`^\t\S.* \(.+\)$`)

// The example run against the cloud service lists at least one device for
// each TAC. It is skipped when the Resource Key is not set.
func TestTACLookupAgainstTheCloud(t *testing.T) {
	key := strings.TrimSpace(os.Getenv(bespokeKeyVariable))
	if key == "" {
		t.Skipf("%s is not set, so the example is not run against the "+
			"cloud service", bespokeKeyVariable)
	}
	var out strings.Builder
	if err := run(key, &out); err != nil {
		t.Fatalf("the example gave %v", err)
	}
	if strings.Contains(out.String(), "does not include TAC lookup") {
		t.Fatalf("the Resource Key in %s does not include TAC lookup:\n%s",
			bespokeKeyVariable, out.String())
	}
	for _, tac := range tacs {
		if devicesFor(out.String(), tac) == 0 {
			t.Errorf("no device was listed for the TAC %s:\n%s", tac, out.String())
		}
	}
}

// devicesFor counts the device lines under the heading for tac in output.
func devicesFor(output, tac string) int {
	heading := "Which devices are associated with the TAC '" + tac + "'?"
	at := strings.Index(output, heading)
	if at < 0 {
		return 0
	}
	count := 0
	for _, line := range strings.Split(output[at+len(heading):], "\n")[1:] {
		if !strings.HasPrefix(line, "\t") {
			break
		}
		if deviceLine.MatchString(line) && line != "\t"+noDevices {
			count++
		}
	}
	return count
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
		"utm_source=code&utm_medium=example&utm_campaign=51degrees-go" +
			"&utm_content=examples-device-detection-cloud-tac_lookup-main.go",
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the Find out more section lacks %q:\n%s", want, section)
		}
	}
}
