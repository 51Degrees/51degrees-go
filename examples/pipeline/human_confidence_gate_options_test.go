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

package examples

import (
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"testing"
)

// Keys given in the environment, which differ from the ones the options give.
const (
	otherLicense  = "other-license-key"
	otherResource = "other-resource-key"
)

// Each gate takes its keys as options, with the environment variables set to
// other keys and without them, and prints none of them.
// See https://github.com/51Degrees/specifications/blob/main/device-detection-specification/required-examples.md#execution
func TestGatesTakeTheirKeysAsOptions(t *testing.T) {
	for _, test := range []struct {
		name        string
		environment []string
	}{
		{"with no variables", nil},
		{"with the variables set to other keys", []string{
			"_51DEGREES_RESOURCE_KEY=" + otherResource,
			"_51DEGREES_LICENSE_KEY=" + otherLicense}},
	} {
		t.Run("human_confidence_gate "+test.name, func(t *testing.T) {
			cloud := newStandIn(t, redeemAnswer(200,
				`{"status":"success","humanConfidence":"High"}`))
			v := newVisitor(t, startGateWithOptions(t, "human_confidence_gate",
				[]string{"-resource-key", testResource, "-license-key=" + testLicense},
				append(test.environment,
					"_51DEGREES_CLOUD_ENDPOINT="+cloud.endpoint())...))
			if _, body := v.get("/products/1"); !strings.Contains(body,
				cloud.endpoint()+testResource+".js?transaction=") {
				t.Errorf("the holding page does not use the Resource Key given:\n%s", body)
			}
			v.holdingPage()
			v.humanCheck("sealed-value")
			v.expectServed()
			calls := cloud.callsTo("hc/redeem")
			if len(calls) != 1 || calls[0].license != testLicense {
				t.Error("the redeem does not use the License Key given")
			}
			checkPrintsNoKey(t, v.gate.written())
		})
		t.Run("human_confidence_ja4_gate "+test.name, func(t *testing.T) {
			cloud := newStandIn(t, ja4Answer(200, high))
			v := newJA4Visitor(t, startGateWithOptions(t, "human_confidence_ja4_gate",
				[]string{"-license-key", testLicense},
				append(test.environment,
					"_51DEGREES_CLOUD_ENDPOINT="+cloud.endpoint(),
					"_51DEGREES_JA4_HEADER=x-ja4",
					"_51DEGREES_H2_HEADER=x-h2")...))
			v.expectServed()
			calls := cloud.callsTo("json")
			if len(calls) != 1 || calls[0].method != http.MethodPost {
				t.Fatalf("made %d calls for the values, want 1 POST", len(calls))
			}
			if form, _ := url.ParseQuery(calls[0].body); form.Get("license") != testLicense {
				t.Error("the call does not use the License Key given")
			}
			checkPrintsNoKey(t, v.gate.written())
		})
	}
}

// Each gate describes its options when asked, and when it is given one it
// doesn't have or one with no value, and prints no key. It doesn't listen, so
// the port it is given is one already in use.
func TestGatesDescribeTheirOptions(t *testing.T) {
	listener, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	for folder, options := range map[string][]string{
		"human_confidence_gate":     {"-resource-key", "-license-key"},
		"human_confidence_ja4_gate": {"-license-key"},
	} {
		binary := buildGate(t, folder)
		for _, test := range []struct {
			name      string
			arguments []string
			exit      int
		}{
			{"help", []string{"-help"}, 0},
			{"help after a key", []string{"-license-key", testLicense, "-h"}, 0},
			{"another option", []string{"-licence-key=" + testLicense}, 2},
			{"a key as an option", []string{"-" + testLicense}, 2},
			{"no option name", []string{"-=" + testLicense}, 2},
			{"no value", []string{"-license-key"}, 2},
		} {
			t.Run(folder+" "+test.name, func(t *testing.T) {
				cmd := exec.Command(binary, test.arguments...)
				cmd.Env = append(withoutVariables(),
					"_51DEGREES_EXAMPLE_HTTP_PORTS="+port,
					"_51DEGREES_RESOURCE_KEY="+otherResource,
					"_51DEGREES_LICENSE_KEY="+otherLicense)
				output, _ := cmd.CombinedOutput()
				if got := cmd.ProcessState.ExitCode(); got != test.exit {
					t.Errorf("exit code %d, want %d", got, test.exit)
				}
				for _, option := range options {
					if !strings.Contains(string(output), "  "+option+" ") {
						t.Errorf("does not describe %s:\n%s", option, output)
					}
				}
				checkPrintsNoKey(t, string(output))
			})
		}
	}
}

// checkPrintsNoKey checks that text, which a gate printed, has no key.
func checkPrintsNoKey(t *testing.T, text string) {
	t.Helper()
	for _, key := range []string{testResource, testLicense, otherResource, otherLicense} {
		if strings.Contains(text, key) {
			t.Errorf("printed the key %s", key)
		}
	}
}
