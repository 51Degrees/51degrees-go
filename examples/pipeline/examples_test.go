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

// Package examples runs each Pipeline example as a fresh clone would, with no
// settings, and checks that it ends with a Find out more section.
package examples

import (
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// examples are the Pipeline examples, each a folder here.
var examples = []string{
	"1_simple_element",
	"2_onpremise_engine",
	"3_clientside_evidence",
	"4_cloud_engine",
	"5_usage_sharing",
	"6_caching",
	"7_derived_property",
}

// gates are the Human Confidence gate examples, each a folder here. They
// serve until stopped, so each is started, checked and stopped.
var gates = []string{
	"human_confidence_gate",
	"human_confidence_ja4_gate",
}

func TestExamplesEndWithFindOutMore(t *testing.T) {
	for _, name := range examples {
		t.Run(name, func(t *testing.T) {
			output, err := exec.Command("go", "run", "./"+name).CombinedOutput()
			os.Stdout.Write(output)
			if err != nil {
				t.Fatal(err)
			}
			at := strings.LastIndex(string(output), "Find out more")
			if at < 0 || !strings.Contains(string(output[at:]),
				"https://github.com/51Degrees/51degrees-go") {
				t.Errorf("%s does not end with a Find out more section "+
					"naming this repository", name)
			}
		})
	}
}

// Each gate prints where to open it and ends its start with a Find out more
// section of tagged links, each naming the gate.
func TestGatesPrintFindOutMore(t *testing.T) {
	for _, folder := range gates {
		t.Run(folder, func(t *testing.T) {
			g := startGate(t, folder, "_51DEGREES_CLOUD_ENDPOINT="+closedEndpoint(t),
				"_51DEGREES_RESOURCE_KEY="+testResource)
			g.waitFor("find-out-more-contact")
			// The links of the first gate, named for this one.
			text := strings.ReplaceAll(g.written(),
				strings.ReplaceAll(folder, "_", "-")+"&", "human-confidence-gate&")
			for _, want := range []string{
				"Find out more:",
				"https://github.com/51Degrees/51degrees-go/tree/main/pipeline",
				"https://51degrees.com/documentation/_services__cloud__human_confidence.html?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-gate&utm_term=find-out-more-guide",
				"https://51degrees.com/documentation/_human_confidence__quickstart.html?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-gate&utm_term=find-out-more-quickstart",
				"https://51degrees.com/contact-us?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-gate&utm_term=find-out-more-contact",
			} {
				if !strings.Contains(text, want) {
					t.Errorf("%s does not print %q", folder, want)
				}
			}
		})
	}
}

// The Human Confidence example, run as a fresh clone would with no Resource
// Key, says a Resource Key is needed and where to create one, links to
// contact us, ends with a Find out more section and gives no error, rather
// than starting a server it cannot use.
func TestHumanConfidenceWithNoResourceKey(t *testing.T) {
	cmd := exec.Command("go", "run", "./human_confidence")
	cmd.Env = withoutResourceKey(os.Environ())
	output, err := cmd.CombinedOutput()
	os.Stdout.Write(output)
	if err != nil {
		t.Fatalf("human_confidence gave %v with no Resource Key", err)
	}
	text := string(output)
	for _, want := range []string{
		"No Resource Key was given",
		"_51DEGREES_RESOURCE_KEY",
		"https://51degrees.com/configure/?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence&utm_term=resource-key-required",
		"https://51degrees.com/contact-us?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence&utm_term=contact-us",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("human_confidence does not print %q", want)
		}
	}
	at := strings.LastIndex(text, "Find out more")
	if at < 0 || !strings.Contains(text[at:], "https://github.com/51Degrees/51degrees-go") {
		t.Error("human_confidence does not end with a Find out more section " +
			"naming this repository")
	}
}

// The Human Confidence gate example, run as a fresh clone would with no
// Resource Key, says a Resource Key is needed and where to create one, links
// to contact us, ends with a Find out more section and gives no error,
// rather than starting a server it cannot use.
func TestHumanConfidenceRedeemWithNoResourceKey(t *testing.T) {
	cmd := exec.Command("go", "run", "./human_confidence_redeem")
	cmd.Env = withoutResourceKey(os.Environ())
	output, err := cmd.CombinedOutput()
	os.Stdout.Write(output)
	if err != nil {
		t.Fatalf("human_confidence_redeem gave %v with no Resource Key", err)
	}
	text := string(output)
	for _, want := range []string{
		"No Resource Key was given",
		"_51DEGREES_RESOURCE_KEY",
		"https://51degrees.com/configure/?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-redeem&utm_term=resource-key-required",
		"https://51degrees.com/contact-us?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-redeem&utm_term=contact-us",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("human_confidence_redeem does not print %q", want)
		}
	}
	at := strings.LastIndex(text, "Find out more")
	if at < 0 || !strings.Contains(text[at:], "https://github.com/51Degrees/51degrees-go") {
		t.Error("human_confidence_redeem does not end with a Find out more " +
			"section naming this repository")
	}
}

// The Human Confidence gate example, run as a fresh clone would with no
// Resource Key, says a Resource Key is needed and where to create one, links
// to contact us, ends with a Find out more section and gives no error. It
// never listens, so the port it is given is one already in use.
func TestHumanConfidenceGateWithNoResourceKey(t *testing.T) {
	listener, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	cmd := exec.Command("go", "run", "./human_confidence_gate")
	cmd.Env = append(withoutResourceKey(os.Environ()),
		"_51DEGREES_EXAMPLE_HTTP_PORTS="+port)
	output, err := cmd.CombinedOutput()
	os.Stdout.Write(output)
	if err != nil {
		t.Fatalf("human_confidence_gate gave %v with no Resource Key", err)
	}
	text := string(output)
	for _, want := range []string{
		"No Resource Key was given",
		"_51DEGREES_RESOURCE_KEY",
		"https://51degrees.com/configure/?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-gate&utm_term=resource-key-required",
		"https://51degrees.com/contact-us?utm_source=code&utm_medium=example&utm_campaign=51degrees-go&utm_content=human-confidence-gate&utm_term=contact-us",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("human_confidence_gate does not print %q", want)
		}
	}
	at := strings.LastIndex(text, "Find out more")
	if at < 0 || !strings.Contains(text[at:], "https://github.com/51Degrees/51degrees-go") {
		t.Error("human_confidence_gate does not end with a Find out more " +
			"section naming this repository")
	}
}

// withoutResourceKey returns the environment without the Resource Key.
func withoutResourceKey(environment []string) []string {
	kept := make([]string, 0, len(environment))
	for _, variable := range environment {
		name := strings.SplitN(variable, "=", 2)[0]
		if strings.EqualFold(name, "_51DEGREES_RESOURCE_KEY") {
			continue
		}
		kept = append(kept, variable)
	}
	return kept
}
