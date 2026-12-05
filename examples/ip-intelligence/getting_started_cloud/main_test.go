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
	"regexp"
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
)

// standInCloud answers as the cloud service does for a Resource Key that
// includes the properties given, with the values given, for every address.
// The example's Cloud Request Engine is pointed at it through the
// environment variable the engine reads its address from.
func standInCloud(t *testing.T, properties, values string) {
	mux := http.NewServeMux()
	mux.HandleFunc("/accessibleproperties", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"Products":{"ip":{"DataTier":"CloudV5Free",` +
			`"Properties":[` + properties + `]}}}`))
	})
	mux.HandleFunc("/evidencekeys", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`["query.client-ip"]`))
	})
	mux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"ip":{` + values + `}}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv(requestengine.EnvCloudEndpoint, srv.URL+"/")
}

// freeKey stands in for a free Resource Key, which includes only the
// freeProperties.
func freeKey(t *testing.T) {
	standInCloud(t,
		`{"Name":"RegisteredName","Type":"IReadOnlyList<IWeightedValue<String>>","Category":"Network"},`+
			`{"Name":"RegisteredOwner","Type":"IReadOnlyList<IWeightedValue<String>>","Category":"Network"},`+
			`{"Name":"RegisteredCountry","Type":"IReadOnlyList<IWeightedValue<String>>","Category":"Network"}`,
		`"registeredname":[{"value":"VMCBBUK","rawweighting":65535}],`+
			`"registeredowner":[{"value":"Virgin Media","rawweighting":65535}],`+
			`"registeredcountry":[{"value":"GB","rawweighting":65535}]`)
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

// With a free Resource Key, the example shows the free properties, says the
// others need a paid Resource Key and gives the link to contact us once,
// before Find out more.
func TestCloudExampleLinksToContactUsForPaidProperties(t *testing.T) {
	if !contactUsLink.MatchString(contactUs) {
		t.Errorf("the contact link is not tagged as the convention says, %s", contactUs)
	}
	freeKey(t)
	var out strings.Builder
	if err := run("test-resource-key", &out); err != nil {
		t.Fatalf("the example gave %v", err)
	}
	output := out.String()
	if !strings.Contains(output, "\tRegisteredCountry: GB (1.00)") {
		t.Errorf("the output lacks RegisteredCountry:\n%s", output)
	}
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
	if !strings.Contains(output[strings.LastIndex(output, "Find out more"):],
		"https://github.com/51Degrees/51degrees-go") {
		t.Errorf("the output does not end with Find out more:\n%s", output)
	}
}

// With a Resource Key that includes every property the example shows, it
// gives no link to contact us.
func TestCloudExampleWithAPaidResourceKey(t *testing.T) {
	var included, values []string
	for _, name := range properties {
		included = append(included, `{"Name":"`+name+`","Type":"String","Category":"Location"}`)
		values = append(values, `"`+strings.ToLower(name)+`":"x"`)
	}
	standInCloud(t, strings.Join(included, ","), strings.Join(values, ","))
	var out strings.Builder
	if err := run("test-resource-key", &out); err != nil {
		t.Fatalf("the example gave %v", err)
	}
	if strings.Contains(out.String(), contactUs) {
		t.Errorf("the output links to contact us with a paid Resource Key:\n%s", out.String())
	}
}

// With no Resource Key, the example gives no link to contact us, as it looks
// nothing up.
func TestCloudExampleWithNoResourceKeyDoesNotLinkToContactUs(t *testing.T) {
	var out strings.Builder
	if err := run("", &out); err != nil {
		t.Fatalf("the example gave %v", err)
	}
	if strings.Contains(out.String(), contactUs) {
		t.Errorf("the output links to contact us with no Resource Key:\n%s", out.String())
	}
	if !strings.Contains(out.String(), configuratorURL) {
		t.Errorf("the output does not link to %s:\n%s", configuratorURL, out.String())
	}
}
