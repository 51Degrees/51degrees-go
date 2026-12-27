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

package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// The page's script carries the query values a Flow Element in the Pipeline
// accepts, and each round of the page still brings the server the browser
// test answers, the 51D_ values and the Human Confidence values it posts.
// See https://github.com/51Degrees/specifications/blob/3e83bc71b118402bc37299dd5de10366f23b1d05/pipeline-specification/pipeline-elements/javascript-builder.md#process
func TestThePageKeepsItsValuesOnEveryRound(t *testing.T) {
	const sealed = "a-made-up-sealed-value"
	cloud := &recordingCloud{}
	srv, engine := passThroughServerAndEngine(t, cloud)
	page, err := engine.HumanConfidencePage()
	if err != nil {
		t.Fatalf("issue a page: %v", err)
	}
	pageURL, err := url.Parse(page.ScriptURL("https://cloud.example.test/", "a-key"))
	if err != nil {
		t.Fatalf("the page's script URL: %v", err)
	}
	transaction := pageURL.Query().Get("transaction")
	if transaction == "" {
		t.Fatal("the page has no transaction")
	}

	query := supplied()
	query.Set("51D_field", "left-out")
	query.Set("field", "left-out")
	req, _ := http.NewRequest(http.MethodGet,
		srv.URL+DefaultJavaScriptURL+"?"+query.Encode(), nil)
	script := send(t, srv, req)
	for _, kept := range []string{visitorIP, visitorJA4} {
		if !strings.Contains(script, kept) {
			t.Errorf("the script does not carry %q", kept)
		}
	}
	if strings.Contains(script, "left-out") {
		t.Error("the script carries a value no Flow Element accepts")
	}
	sent := cloud.sentAtLeast(1)
	if len(sent) != 1 {
		t.Fatalf("the page made %d cloud requests, want 1", len(sent))
	}
	sessionID := sent[0].Get("session-id")

	// The script posts its parameters, the 51D_ values the browser has
	// stored, the values the page gives it, and the session id and sequence.
	// The page gives the sealed result once.
	for round := 1; round <= 3; round++ {
		form := supplied()
		form.Set("51D_field", "a-51d-value")
		form.Set(answerName, answers)
		form.Set("session-id", sessionID)
		form.Set("sequence", strconv.Itoa(round))
		if round == 2 {
			form.Set("humanconfidence", sealed)
			form.Set("humanconfidencepage", page.ID())
		}
		req, _ = http.NewRequest(http.MethodPost, srv.URL+DefaultJSONURL,
			strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: secondAnswerName, Value: url.QueryEscape(answers)})
		send(t, srv, req)
		sent = cloud.sentAtLeast(round + 1)
		if len(sent) != round+1 {
			t.Fatalf("%d cloud requests after round %d, want %d", len(sent), round, round+1)
		}
		got := sent[round]
		expect(t, got, "51D_field", "a-51d-value")
		expect(t, got, answerName, answers)
		expect(t, got, secondAnswerName, url.QueryEscape(answers))
		expect(t, got, "session-id", sessionID)
		expect(t, got, "sequence", strconv.Itoa(round+1))
		expect(t, got, "client-ip", visitorIP)
		expect(t, got, "ja4", visitorJA4)
		expect(t, got, "h2", visitorH2)
		if round == 2 {
			expect(t, got, "humanconfidence", sealed)
			expect(t, got, "transaction", transaction)
		} else {
			expect(t, got, "humanconfidence", "")
			expect(t, got, "transaction", "")
		}
		expect(t, got, "humanconfidencepage", "")
	}
}
