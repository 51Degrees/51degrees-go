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

package agentsignature

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
)

// readFixture reads a JSON file of the shared test material.
func readFixture(t *testing.T, name string, into any) {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatal(err)
	}
}

// valuesResolver gives each component the value a test vector records.
type valuesResolver map[string]string

func (v valuesResolver) resolve(_ string, component sfItem) (string, bool) {
	value, ok := v[serializeItem(component)]
	return value, ok
}

// The six worked examples of RFC 9421 Appendix B.2 give the signature base
// the RFC prints, from the two headers it prints, and each signature in an
// algorithm the Element verifies checks out against the Appendix B.1 key.
// See https://www.rfc-editor.org/rfc/rfc9421.html#appendix-B.2
func TestTheRFC9421ExamplesVerify(t *testing.T) {
	var vectors []struct {
		Name, Algorithm, Label string
		Supported              bool
		SignatureBase          string `json:"signature_base"`
		SignatureInputHeader   string `json:"signature_input_header"`
		SignatureHeader        string `json:"signature_header"`
		Components             []struct{ Identifier, Value string }
		Key                    map[string]any
	}
	readFixture(t, "rfc9421_appendix_b.json", &vectors)
	if len(vectors) != 6 {
		t.Fatalf("%d vectors, want 6", len(vectors))
	}
	for _, v := range vectors {
		t.Run(v.Name, func(t *testing.T) {
			input, ok1 := parseDictionary(v.SignatureInputHeader)
			signature, ok2 := parseDictionary(v.SignatureHeader)
			candidates, ok3 := buildCandidates(input, signature)
			if !ok1 || !ok2 || !ok3 || len(candidates) != 1 {
				t.Fatal("the headers could not be read")
			}
			values := valuesResolver{}
			for _, c := range v.Components {
				values[c.Identifier] = c.Value
			}
			base, built := buildSignatureBase(candidates[0].covered, candidates[0].params, values)
			if built != baseBuilt || base != v.SignatureBase {
				t.Fatalf("the signature base is\n%s\nwant\n%s", base, v.SignatureBase)
			}
			key, ok := parseKey(v.Key)
			if !ok {
				t.Fatal("the key could not be read")
			}
			algorithm := resolveAlgorithm(key, v.Algorithm)
			if algorithm.supported != v.Supported {
				t.Fatalf("%s supported is %v, want %v", v.Algorithm, algorithm.supported, v.Supported)
			}
			if v.Supported && !verify(algorithm.name, key, asciiBytes(base), candidates[0].signature) {
				t.Error("the signature does not check out")
			}
		})
	}
}

// The thumbprints of the published vectors, RFC 7638's own example among
// them, are the ones published.
// See https://www.rfc-editor.org/rfc/rfc7638.html#section-3.1
func TestTheThumbprintsAreThePublishedOnes(t *testing.T) {
	var vectors []struct{ Name, JWK, Thumbprint string }
	readFixture(t, "jwk_thumbprint_vectors.json", &vectors)
	for _, v := range vectors {
		root, ok := jsonObject(v.JWK)
		if !ok {
			t.Fatalf("%s could not be read", v.Name)
		}
		key, _ := parseKey(root)
		if key.thumbprint != v.Thumbprint {
			t.Errorf("%s has the thumbprint %q, want %q", v.Name, key.thumbprint, v.Thumbprint)
		}
	}
	d, _ := parseDirectoryText(testDirectory(""))
	if d.keys[0].thumbprint != testThumbprint || d.findKey(testThumbprint) == nil ||
		d.findKey("test-key-ed25519") == nil || d.findKey("other") != nil || d.findKey("") != nil {
		t.Error("the test key is not matched on its thumbprint and then its kid")
	}
}

// Key times served in milliseconds are read as seconds, and a key is valid
// only between them.
func TestKeyTimesInMillisecondsAreReadAsSeconds(t *testing.T) {
	d, ok := parseDirectoryText(`{"keys":[{"kty":"OKP","crv":"Ed25519","x":"AA",` +
		`"nbf":1735689600000,"exp":"4889289600"}]}`)
	if !ok || !d.inMilliseconds {
		t.Fatal("the directory was not read, or not as milliseconds")
	}
	k := d.keys[0]
	if k.validAt(1_735_689_599) || !k.validAt(1_735_689_600) || k.validAt(4_889_289_601) {
		t.Error("the key's times were not applied")
	}
}

// The signed key directory response published with the Web Bot Auth library
// is accepted, and the same response with its body changed is refused.
func TestASignedDirectoryResponseIsChecked(t *testing.T) {
	var vectors []struct {
		Request struct {
			TargetURL string `json:"target_url"`
		}
		Response struct {
			Headers map[string]string
			Body    string
		}
		SignatureBase string `json:"signature_base"`
	}
	readFixture(t, "web_bot_auth_directory_response_v1.json", &vectors)
	v := vectors[0]
	response := func(body string) *http.Response {
		header := http.Header{}
		for k, value := range v.Response.Headers {
			header.Set(k, value)
		}
		u, _ := url.Parse(v.Request.TargetURL)
		return &http.Response{StatusCode: http.StatusOK, Header: header,
			Body: io.NopCloser(strings.NewReader(body)), Request: &http.Request{URL: u}}
	}
	d, ok := parseDirectoryText(v.Response.Body)
	if !ok {
		t.Fatal("the directory could not be read")
	}
	if reason := verifyResponseSignature(v.Request.TargetURL, response(v.Response.Body),
		[]byte(v.Response.Body), d); reason != "" {
		t.Errorf("the response was refused because %s", reason)
	}
	changed := strings.Replace(v.Response.Body, "sig", "enc", 1)
	if reason := verifyResponseSignature(v.Request.TargetURL, response(changed),
		[]byte(changed), d); reason == "" {
		t.Error("a response whose body was changed was accepted")
	}
	r := response(v.Response.Body)
	input, _ := parseDictionary(headerOf(r, "signature-input"))
	signature, _ := parseDictionary(headerOf(r, "signature"))
	candidates, _ := buildCandidates(input, signature)
	base, _ := buildSignatureBase(candidates[0].covered, candidates[0].params,
		responseResolver{authority: requestAuthority(v.Request.TargetURL), response: r})
	if base != v.SignatureBase {
		t.Errorf("the signature base is\n%s\nwant\n%s", base, v.SignatureBase)
	}
}

// The directory tag is a String. The published response with its tag written
// as a Token, and its body changed, is accepted as an unsigned response is,
// while the same response with the tag as a String is refused.
func TestADirectoryTagWrittenAsATokenIsNotTheDirectoryTag(t *testing.T) {
	var vectors []struct {
		Request struct {
			TargetURL string `json:"target_url"`
		}
		Response struct {
			Headers map[string]string
			Body    string
		}
	}
	readFixture(t, "web_bot_auth_directory_response_v1.json", &vectors)
	v := vectors[0]
	d, ok := parseDirectoryText(v.Response.Body)
	if !ok {
		t.Fatal("the directory could not be read")
	}
	changed := strings.Replace(v.Response.Body, "sig", "enc", 1)
	for _, c := range []struct {
		tag  string
		want bool
	}{
		{`tag=http-message-signatures-directory`, true},
		{`tag="http-message-signatures-directory"`, false},
	} {
		header := http.Header{}
		for k, value := range v.Response.Headers {
			header.Set(k, value)
		}
		header.Set("Signature-Input", strings.Replace(header.Get("Signature-Input"),
			`tag="http-message-signatures-directory"`, c.tag, 1))
		u, _ := url.Parse(v.Request.TargetURL)
		r := &http.Response{StatusCode: http.StatusOK, Header: header,
			Body: io.NopCloser(strings.NewReader(changed)), Request: &http.Request{URL: u}}
		reason := verifyResponseSignature(v.Request.TargetURL, r, []byte(changed), d)
		if got := reason == ""; got != c.want {
			t.Errorf("with %s the response was accepted %v, want %v (%s)",
				c.tag, got, c.want, reason)
		}
	}
}

// A response that carries no signature under the directory tag is accepted,
// and its keys used, as one with neither header is. That covers one header
// alone and headers that can't be read, over a body the published signature
// doesn't sign.
func TestAResponseWithNoReadableDirectorySignatureIsAccepted(t *testing.T) {
	var vectors []struct {
		Request struct {
			TargetURL string `json:"target_url"`
		}
		Response struct {
			Headers map[string]string
			Body    string
		}
	}
	readFixture(t, "web_bot_auth_directory_response_v1.json", &vectors)
	v := vectors[0]
	d, ok := parseDirectoryText(v.Response.Body)
	if !ok {
		t.Fatal("the directory could not be read")
	}
	changed := strings.Replace(v.Response.Body, "sig", "enc", 1)
	for name, edit := range map[string]func(http.Header){
		"Signature alone":         func(h http.Header) { h.Del("Signature-Input") },
		"Signature-Input alone":   func(h http.Header) { h.Del("Signature") },
		"an unreadable Signature": func(h http.Header) { h.Set("Signature", "(") },
		"an unreadable Signature-Input": func(h http.Header) {
			h.Set("Signature-Input", h.Get("Signature-Input")+",(")
		},
	} {
		t.Run(name, func(t *testing.T) {
			header := http.Header{}
			for k, value := range v.Response.Headers {
				header.Set(k, value)
			}
			edit(header)
			u, _ := url.Parse(v.Request.TargetURL)
			r := &http.Response{StatusCode: http.StatusOK, Header: header,
				Body: io.NopCloser(strings.NewReader(changed)), Request: &http.Request{URL: u}}
			if reason := verifyResponseSignature(v.Request.TargetURL, r, []byte(changed), d); reason != "" {
				t.Errorf("the response was refused because %s", reason)
			}
		})
	}
}

// The Element serves the signed directory through a fetch, and a request
// signed with the key in it is Verified.
func TestASignedDirectoryIsFetched(t *testing.T) {
	var vectors []struct {
		Response struct {
			Headers map[string]string
			Body    string
		}
	}
	readFixture(t, "web_bot_auth_directory_response_v1.json", &vectors)
	r := directoryResponse(vectors[0].Response.Body)
	r.headers = vectors[0].Response.Headers
	h := newHarness(t, newFakeTransport().with(testDirectoryURL, r), nil)
	wantOutcome(t, h.process(t, newSigner().signRequest().evidence("header")),
		StatusVerified, ReasonVerified)
}
