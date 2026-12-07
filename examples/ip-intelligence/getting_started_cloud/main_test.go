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
func standInCloud(t *testing.T, tier, properties, values string) {
	mux := http.NewServeMux()
	mux.HandleFunc("/accessibleproperties", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"Products":{"ip":{"DataTier":"` + tier + `",` +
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

// freeKey stands in for a free Resource Key, which includes Country but not
// the other properties the example shows.
func freeKey(t *testing.T) {
	standInCloud(t, "CloudV5Basic",
		`{"Name":"Country","Type":"IReadOnlyList<IWeightedValue<String>>","Category":"Location"}`,
		`"country":[{"value":"GB","rawweighting":65535}]`)
}

// createNote is the start of the first line of the note the example prints when
// the Resource Key does not include a property that needs a paid one. It says a
// Resource Key's properties cannot be changed after it is created and ends with
// the link to create a new Resource Key.
const createNote = "Some of these properties are not in your Resource Key, and a Resource Key's properties cannot be changed after it is created. Create a new Resource Key that includes the ones you need at "

// paidNote is the start of the second line, which says several properties are
// only in the Pro and Bespoke Resource Keys and ends with the link to contact
// us. It does not promise the configuration page can change a key.
const paidNote = "Several of them are only in the Pro and Bespoke Resource Keys, so contact us about one at "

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
	if !strings.Contains(output, "\tCountry: GB (1.00)") {
		t.Errorf("the output lacks Country:\n%s", output)
	}
	if !strings.Contains(output, createNote+configuratorURL+"\n") {
		t.Errorf("the output does not say to create a new Resource Key:\n%s", output)
	}
	if count := strings.Count(output, paidNote+contactUs+"\n"); count != 1 {
		t.Errorf("the output gives the paid Resource Key note %d times, not once:\n%s",
			count, output)
	}
	if note, more := strings.Index(output, createNote), strings.LastIndex(output, "Find out more"); note > more {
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
	standInCloud(t, "CloudV5Pro", strings.Join(included, ","), strings.Join(values, ","))
	var out strings.Builder
	if err := run("test-resource-key", &out); err != nil {
		t.Fatalf("the example gave %v", err)
	}
	if strings.Contains(out.String(), contactUs) {
		t.Errorf("the output links to contact us with a paid Resource Key:\n%s", out.String())
	}
}

// standInWithout points the example at a Resource Key that includes every
// Property it shows but the one named, with the tier given.
func standInWithout(t *testing.T, tier, omit string) {
	var included, values []string
	for _, name := range properties {
		if name == omit {
			continue
		}
		included = append(included, `{"Name":"`+name+`","Type":"String","Category":"Location"}`)
		values = append(values, `"`+strings.ToLower(name)+`":"x"`)
	}
	standInCloud(t, tier, strings.Join(included, ","), strings.Join(values, ","))
}

// With a Resource Key that leaves out one Property that needs a paid Resource
// Key, here RegisteredName, which is only in the Pro and Bespoke keys, the
// example still gives the paid note. This fails on the old hard-coded list,
// which counted RegisteredName as free.
func TestCloudExampleNotesAPaidPropertyTheOldListMissed(t *testing.T) {
	standInWithout(t, "CloudV5Pro", "RegisteredName")
	var out strings.Builder
	if err := run("test-resource-key", &out); err != nil {
		t.Fatalf("the example gave %v", err)
	}
	if !strings.Contains(out.String(), paidNote+contactUs+"\n") {
		t.Errorf("the output does not note RegisteredName needs a paid Resource Key:\n%s", out.String())
	}
}

// With a Resource Key that leaves out only a free Property, here Country, the
// example gives no paid note, because a missing free Property does not need a
// paid Resource Key.
func TestCloudExampleDoesNotNoteAMissingFreeProperty(t *testing.T) {
	standInWithout(t, "CloudV5Pro", "Country")
	var out strings.Builder
	if err := run("test-resource-key", &out); err != nil {
		t.Fatalf("the example gave %v", err)
	}
	if strings.Contains(out.String(), contactUs) {
		t.Errorf("the output notes a paid Resource Key when only the free Country is missing:\n%s", out.String())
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
