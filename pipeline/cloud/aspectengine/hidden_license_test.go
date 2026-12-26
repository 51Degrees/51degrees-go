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

package aspectengine

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/cloud/requestengine"
	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
	"github.com/51Degrees/51degrees-go/pipeline/v4/engines"
)

// A value, and the reason a Property has none, hold no part of a License Key
// the cloud answer repeats, as either can be sent to the page.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/human-confidence.md#what-a-package-never-exposes
func TestValuesAndReasonsHideTheLicenseKey(t *testing.T) {
	const hidden = "*************"
	for _, c := range []struct{ license, repeated, masked string }{
		{"SECRET+KEY123", "SECRET+KEY123", hidden},
		{"SECRET+KEY123", "secret+key123", hidden},
		{"SECRET+KEY123", `SECRET\u002BKEY123`, hidden},
		{"SECRET+KEY123", "SECRET%2BKEY123", hidden + "**"},
		{"OTHER|SECRET+KEY123", "SECRET+KEY123", hidden},
	} {
		srv := httptest.NewServer(http.HandlerFunc(
			func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/accessibleproperties":
					io.WriteString(w, `{"Products":{"device":{"Properties":[`+
						`{"Name":"name"},{"Name":"none"}]}}}`)
				case "/evidencekeys":
					io.WriteString(w, `["header.user-agent"]`)
				default:
					io.WriteString(w, `{"device":{"name":"Is `+c.repeated+
						`","none":null,"nonenullreason":"Not with `+c.repeated+`."}}`)
				}
			}))
		defer srv.Close()
		re, err := requestengine.NewBuilder().
			SetLicenseKey(c.license).
			SetRequestedProperties("device.name", "device.none").
			SetEndpoint(srv.URL + "/").
			SetLogger(quietLogger()).
			Build()
		if err != nil {
			t.Fatalf("build the request engine: %v", err)
		}
		p, err := core.NewPipelineBuilder().
			SetLogger(quietLogger()).
			AddFlowElement(re).
			AddFlowElement(&keepingEngine{NewBaseCloudAspectEngine("device", quietLogger())}).
			Build()
		if err != nil {
			t.Fatalf("build the Pipeline: %v", err)
		}
		defer p.Close()
		data := processed(t, p, "device")
		read := func(name string) engines.AspectPropertyValue[json.RawMessage] {
			v, err := data.Get(name)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			return v.(engines.AspectPropertyValue[json.RawMessage])
		}
		value, err := read("name").Value()
		if want := `"Is ` + c.masked + `"`; err != nil || string(value) != want {
			t.Errorf("%s: the value is %s, %v, want %s", c.repeated, value, err, want)
		}
		if got, want := read("none").NoValueMessage(),
			"Not with "+c.masked+"."; got != want {
			t.Errorf("%s: the reason is %q, want %q", c.repeated, got, want)
		}
	}
}
