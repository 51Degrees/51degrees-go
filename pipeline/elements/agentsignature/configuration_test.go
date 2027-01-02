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

package agentsignature

import (
	"strings"
	"testing"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

// "Every option except the HTTP client MUST also be settable from a Pipeline
// configuration file, so that the Element can be added by name without
// writing code."
// See https://github.com/51Degrees/specifications/blob/7597e33/pipeline-specification/pipeline-elements/agent-signature-element.md?plain=1#L833-L836
func TestEveryOptionCanBeSetFromAConfiguration(t *testing.T) {
	registry := core.NewBuilderRegistry()
	registry.Register(BuilderName, NewFromConfiguration)
	var options core.PipelineOptions
	if err := options.UnmarshalJSON([]byte(`{"PipelineOptions": {"Elements": [{
		"BuilderName": "AgentSignatureElement",
		"BuildParameters": {
			"CacheSize": 50, "CacheLifetime": "1.00:00:00",
			"SetNegativeCacheLifetime": "00:05:00", "WaitBudget": "00:00:00.5",
			"FetchTimeout": "3s", "ClockSkew": "00:02:00", "MaxLifetime": "02:00:00",
			"Registry": "https://registry.example/cards.txt",
			"TrustForwardedEvidence": "true", "AllowLegacySignatureAgent": false,
			"AllowInlineDirectory": true, "MaxResponseBytes": "1024",
			"MaximumFetches": 300, "MaximumFetchesPerSecond": 200,
			"FixedScheme": "https", "ReachabilityCheckUrl": ""}}]}}`)); err != nil {
		t.Fatal(err)
	}
	p, err := registry.BuildFromConfiguration(options, logTo(&strings.Builder{}))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	e, ok := p.GetElement(DataKey).(*Element)
	if !ok {
		t.Fatal("the Pipeline holds no Agent Signature Element")
	}
	s := e.settings
	want := settings{cacheSize: 50, cacheLifetime: 24 * time.Hour,
		negativeCacheLifetime: 5 * time.Minute, waitBudget: 500 * time.Millisecond,
		fetchTimeout: 3 * time.Second, clockSkew: 2 * time.Minute, maxLifetime: 2 * time.Hour,
		trustForwardedEvidence: true, allowInlineDirectory: true, maxResponseBytes: 1024}
	if s.cacheSize != want.cacheSize || s.cacheLifetime != want.cacheLifetime ||
		s.negativeCacheLifetime != want.negativeCacheLifetime || s.waitBudget != want.waitBudget ||
		s.fetchTimeout != want.fetchTimeout || s.clockSkew != want.clockSkew ||
		s.maxLifetime != want.maxLifetime || !s.trustForwardedEvidence ||
		s.allowLegacySignatureAgent || !s.allowInlineDirectory ||
		s.maximumFetches != 300 || s.maximumFetchesPerSecond != 200 ||
		s.maxResponseBytes != want.maxResponseBytes || s.fixedScheme != "https" ||
		len(s.registries) != 1 || s.registries[0] != "https://registry.example/cards.txt" {
		t.Errorf("the settings are %+v", s)
	}
}

// Without a setting, a request waits at most 350 milliseconds and a fetch takes
// at most 5 seconds.
func TestTheDefaultLimits(t *testing.T) {
	e, err := NewBuilder().Build()
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if got := e.settings.waitBudget; got != 350*time.Millisecond {
		t.Errorf("the wait budget is %v, want 350ms", got)
	}
	if got := e.settings.fetchTimeout; got != 5*time.Second {
		t.Errorf("the fetch timeout is %v, want 5s", got)
	}
}

// A Builder that NewBuilder didn't make has the machine's own clock and timer.
func TestABuilderOfItsOwnHasAClock(t *testing.T) {
	e, err := (&Builder{}).Build()
	if err != nil {
		t.Fatal(err)
	}
	p, err := core.NewPipelineBuilder().AddFlowElement(e).Build()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	h := &harness{pipeline: p, element: e}
	s := newSigner()
	s.created = nil
	wantOutcome(t, h.process(t, s.signRequest().evidence("header")), StatusInvalid, ReasonMissingParameter)
}

// A parameter the Element does not have, the HTTP client, and a period out
// of range are refused.
func TestAConfigurationIsChecked(t *testing.T) {
	for name, params := range map[string]map[string]any{
		"an unknown parameter":   {"Colour": "blue"},
		"the HTTP client":        {"HttpClient": "x"},
		"a period out of range":  {"WaitBudget": "-00:00:01"},
		"text that is no period": {"WaitBudget": "soon"},
		"a cache size of zero":   {"CacheSize": 0},
	} {
		if _, err := NewFromConfiguration(params, nil); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// An address is shown without its user information, query, and fragment. One
// that is no address, and has an '@', is shown with no more than its scheme.
func TestAShownAddress(t *testing.T) {
	for address, want := range map[string]string{
		"https://name:word@registry.test:8443/a%20b?k=v#p": "https://registry.test:8443/a%20b",
		"https://registry.test/@list?mail=a@b":             "https://registry.test/@list",
		"https://a@corp.test:wo?rd@registry.test/list":     "https://...",
		"https://name:wo/rd?s@registry.test/list":          "https://...",
		"https://name:wo#rd@registry.test/list":            "https://...",
		"name:word@registry.test/list":                     "...",
		"a@b://registry.test/list":                         "...",
		"registry.test/list?k=v":                           "registry.test/list",
		"registry.test/list?k=v&back=https://a@b.test":     "...",
		"a:b@c://registry.test/list":                       "...",
		"ftp://name:12/3@registry.test/list":               "ftp://...",
		"//name:word@registry.test/list":                   "...",
		"":                                                 "",
	} {
		if got := shownAddress(address); got != want {
			t.Errorf("%q is shown as %q, want %q", address, got, want)
		}
	}
}

// A registry the Element would not fetch is left out with a warning.
func TestAnUnsafeRegistryIsIgnored(t *testing.T) {
	log := &strings.Builder{}
	e, err := NewBuilder().SetRegistry("https://user:secret@127.0.0.1/cards?key=k").
		SetLogger(logTo(log)).Build()
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if len(e.settings.registries) != 0 {
		t.Errorf("the registries are %v", e.settings.registries)
	}
	if !strings.Contains(log.String(), "is ignored") || strings.Contains(log.String(), "secret") ||
		strings.Contains(log.String(), "key=k") {
		t.Errorf("the log does not say the registry is ignored, or shows its secret:\n%s", log)
	}
}
