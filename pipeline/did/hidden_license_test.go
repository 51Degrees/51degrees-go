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

package did

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// No error of either client holds any part of a License Key the remote server
// repeats, in any letter case or form, or of one key of several in a setting.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/human-confidence.md#what-a-package-never-exposes
func TestErrorsHideTheLicenseKeyInEveryForm(t *testing.T) {
	cloud := newClientCloud(t)
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	ctx := context.Background()
	for _, c := range []struct{ name, license, repeated string }{
		{"as written", "SECRET+KEY123", "SECRET+KEY123"},
		{"lower case", "SECRET+KEY123", "secret+key123"},
		{"JSON escaped", "SECRET+KEY123", `secret\u002bkey123`},
		{"percent encoded", "SECRET+KEY123", "SECRET%2BKEY123"},
		{"percent encoded in lower case", "SECRET+KEY123", "SECRET%2bKEY123"},
		{"one key of two", "SECRET+KEY123|OTHER/KEY456", "OTHER/KEY456"},
		{"one key of a list", "SECRET+KEY123, OTHER/KEY456", "other%2fkey456"},
	} {
		client := clientBuild(t, cloud, c.license, nil)
		human, err := NewHumanConfidenceClientBuilder().
			SetLicenseKey(c.license).SetEndpoint(cloud.endpoint()).Build()
		if err != nil {
			t.Fatal(err)
		}
		for _, body := range []string{
			`{"errors":["Bad ` + c.repeated + `"]}`,
			`{"detail":"Bad ` + c.repeated + `"}`,
			"Bad " + c.repeated,
		} {
			for _, status := range []int{http.StatusBadRequest,
				http.StatusNotFound, http.StatusInternalServerError} {
				for _, route := range []string{"id/redeem", "id/verify", "hc/redeem"} {
					cloud.reply(route, status, body)
				}
				_, redeem := client.Redeem(ctx, id, clientSealed, clientTransaction)
				_, verify := client.VerifyDetailed(ctx, id)
				_, confidence := human.Redeem(ctx, clientSealed, clientTransaction)
				for call, err := range map[string]error{"Redeem": redeem,
					"VerifyDetailed": verify, "human confidence": confidence} {
					ce := clientErrorOf(t, err)
					if !strings.Contains(ce.Body, "Bad "+hiddenText) {
						t.Errorf("%s, %s, %d: the body is %q", c.name, call, status, ce.Body)
					}
					for _, text := range clientErrorTexts(err) {
						text = strings.ToLower(text)
						for _, part := range []string{"secret", "key123", "other", "key456"} {
							if strings.Contains(text, part) {
								t.Errorf("%s, %s, %d: %q is in %q", c.name, call,
									status, part, text)
							}
						}
					}
				}
			}
		}
	}
}

// A page can guess the words around the License Key in an answer and send them
// with part of the key as its sealed result. No part of the key is left where
// the two overlap.
func TestErrorsHideALicenseKeyTheSealedResultOverlaps(t *testing.T) {
	cloud := newClientCloud(t)
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	ctx := context.Background()
	const license = "TESTKEYNOTREALABCDEFGH1234"
	const after = " for this account of yours, sorry"
	client := clientBuild(t, cloud, license, nil)
	human, err := NewHumanConfidenceClientBuilder().
		SetLicenseKey(license).SetEndpoint(cloud.endpoint()).Build()
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"id/redeem", "hc/redeem"} {
		cloud.reply(route, http.StatusInternalServerError,
			"The license key "+license+after)
	}
	for sealed, want := range map[string]string{
		"4" + after:         "The license key " + hiddenText,
		"The license key T": hiddenText + after,
	} {
		_, redeem := client.Redeem(ctx, id, sealed, clientTransaction)
		_, confidence := human.Redeem(ctx, sealed, clientTransaction)
		for call, err := range map[string]error{
			"Redeem": redeem, "human confidence": confidence} {
			if got := clientErrorOf(t, err).Body; got != want {
				t.Errorf("%s with %q: the body is %q", call, sealed, got)
			}
		}
	}
}
