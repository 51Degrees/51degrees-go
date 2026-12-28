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
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// The License Key is hidden in each error of either client, in any letter case
// or form, and so is one key of several in a setting.
// See https://github.com/51Degrees/specifications/blob/main/pipeline-specification/features/human-confidence.md
func TestErrorsHideTheLicenseKeyInEveryForm(t *testing.T) {
	cloud := newClientCloud(t)
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	ctx := context.Background()
	for _, c := range []struct{ name, license, form string }{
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
			`{"errors":["Bad ` + c.form + `"]}`,
			`{"detail":"Bad ` + c.form + `"}`,
			"Bad " + c.form,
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

// The error hides the License Key, and is the same for every sealed result that
// overlaps it.
func TestErrorsHideTheKeyAndLeaveOutWhatOverlapsIt(t *testing.T) {
	const license = "TESTKEYNOTREALABCDEFGH12WZ"
	const before = "Sorry, but this call was refused. The key is "
	const after = " for this account of yours, sorry"
	const want = before + hiddenText + after
	for _, sealed := range []string{"Z" + after, "Y" + after, before + "T",
		before + "S", before + "TESTKEYNOT", before + "TESTKEYNOR",
		"TREALABC", clientSealed} {
		for call, err := range redeemErrors(t, license, sealed, clientTransaction,
			http.StatusInternalServerError, before+license+after) {
			clientAssertNoPart(t, clientErrorTexts(err), license)
			if got := clientErrorOf(t, err).Body; got != want {
				t.Errorf("%s with %q: the body is %q", call, sealed, got)
			}
		}
		for call, err := range redeemErrors(t, license, sealed, clientTransaction,
			http.StatusBadRequest, mustJSON(map[string]any{
				"errors": []string{before + license + after}})) {
			clientAssertNoPart(t, clientErrorTexts(err), license)
			if got := clientErrorOf(t, err).Message; got != want {
				t.Errorf("%s with %q: the message is %q", call, sealed, got)
			}
		}
	}
}

// redeemErrors gives the error of each client's Redeem where the remote server
// answers with the status and body.
func redeemErrors(t *testing.T, license, sealed, transaction string,
	status int, body string) map[string]error {
	t.Helper()
	cloud := newClientCloud(t)
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	client := clientBuild(t, cloud, license, nil)
	human, err := NewHumanConfidenceClientBuilder().
		SetLicenseKey(license).SetEndpoint(cloud.endpoint()).Build()
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"id/redeem", "hc/redeem"} {
		cloud.reply(route, status, body)
	}
	_, redeem := client.Redeem(context.Background(), id, sealed, transaction)
	_, confidence := human.Redeem(context.Background(), sealed, transaction)
	return map[string]error{"Redeem": redeem, "human confidence": confidence}
}

// What is written in place of the License Key is not searched, so a sealed
// result or a transaction that is part of it changes nothing.
func TestErrorsDoNotSearchWhatReplacedTheLicenseKey(t *testing.T) {
	const license = "SECRET+KEY123"
	for _, c := range []struct{ sealed, transaction string }{
		{"hidden", clientTransaction}, {"idde", clientTransaction},
		{clientSealed, "hidden"}, {"(", ")"},
	} {
		for status, body := range map[int]string{
			http.StatusBadRequest:          `{"errors":["Refused ` + license + `."]}`,
			http.StatusInternalServerError: "Refused " + license + ".",
		} {
			for call, err := range redeemErrors(t, license, c.sealed,
				c.transaction, status, body) {
				ce := clientErrorOf(t, err)
				if want := strings.ReplaceAll(body, license, hiddenText); ce.Body != want {
					t.Errorf("%s with %+v: the body is %q", call, c, ce.Body)
				}
				if !strings.HasSuffix(ce.Message, "Refused "+hiddenText+".") {
					t.Errorf("%s with %+v: the message is %q", call, c, ce.Message)
				}
			}
		}
	}
}

// The License Key and a sealed result are hidden in an answer that has other
// entries.
func TestErrorsHideASealedResultAmongOtherEntries(t *testing.T) {
	const license = "SECRET+KEY123"
	sealed := strings.Repeat("b", 100)
	entries := make([]string, 20)
	for i := range entries {
		entries[i] = fmt.Sprintf("entry %d", i)
	}
	want := strings.Join(entries, " ") + " " + hiddenText + " " + hiddenText
	body := mustJSON(map[string]any{"errors": append(entries, license, sealed)})
	for call, err := range redeemErrors(t, license, sealed, clientTransaction,
		http.StatusBadRequest, body) {
		if clientErrorOf(t, err).Message != want {
			t.Errorf("%s: the message is not as it should be", call)
		}
	}
}

// The License Key is hidden, in any form, in each body, word, reason, and
// factor name read from an answer that worked.
func TestResultsHideTheLicenseKey(t *testing.T) {
	cloud := newClientCloud(t)
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	ctx := context.Background()
	for _, c := range []struct{ license, form string }{
		{"SECRET+KEY123", `"SECRET+KEY123"`},
		{"SECRET+KEY123", `"\u0053ECRET\u002bKEY123"`},
		{"123456789", `123456789`},
	} {
		client := clientBuild(t, cloud, c.license, nil)
		human, err := NewHumanConfidenceClientBuilder().
			SetLicenseKey(c.license).SetEndpoint(cloud.endpoint()).Build()
		if err != nil {
			t.Fatal(err)
		}
		name := `"` + strings.Trim(c.form, `"`) + `"`
		body := `{"valid":true,"status":` + name + `,"context":` + name +
			`,"factors":{` + name + `:"match"},"humanConfidence":null,` +
			`"humanConfidenceNullReason":` + name + `,"note":` + c.form + `}`
		for _, route := range []string{"id/redeem", "id/verify", "hc/redeem"} {
			cloud.reply(route, http.StatusOK, body)
		}
		redeemed, err := client.Redeem(ctx, id, clientSealed, clientTransaction)
		if err != nil {
			t.Fatal(err)
		}
		verified, err := client.VerifyDetailed(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		confidence, err := human.Redeem(ctx, clientSealed, clientTransaction)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(redeemed.Body(), `"note":"`+hiddenText+`"`) ||
			redeemed.RedemptionWord() != hiddenText {
			t.Errorf("the result is %+v", redeemed)
		}
		clientAssertNoPart(t, []string{redeemed.Body(), confidence.Body(),
			fmt.Sprintf("%+v %+v %+v", redeemed, verified, confidence)}, c.license, "KEY123")
	}
}

// A License Key of digits only is hidden where the answer has it as a number.
func TestErrorsHideALicenseKeySentAsANumber(t *testing.T) {
	cloud := newClientCloud(t)
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	const license = "123456789012345678901234"
	client := clientBuild(t, cloud, license, nil)
	cloud.reply("id/redeem", http.StatusBadRequest,
		`{"errors":[`+license+`,{"key":`+license+`}]}`)
	_, err := client.Redeem(context.Background(), id, clientSealed, clientTransaction)
	if got := clientErrorOf(t, err).Message; got != hiddenText+" map[key:"+hiddenText+"]" {
		t.Errorf("the message is %q", got)
	}
	clientAssertNoPart(t, append(clientErrorTexts(err), strings.ReplaceAll(
		err.Error(), ".", "")), license)
}

// formTransport fails with a text made from the form. It fails where the
// answer's body is read when late is set.
type formTransport struct{ late bool }

func (q formTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	form := req.Header.Get(licenseKeyHeader)
	if req.Body != nil {
		sent, _ := io.ReadAll(req.Body)
		form = string(sent)
	}
	err := fmt.Errorf("cannot send %s: %w", form, context.Canceled)
	if q.late {
		return &http.Response{StatusCode: http.StatusOK, Request: req,
			Body: failingBody{err}}, nil
	}
	return nil, err
}

// failingBody fails when it is read.
type failingBody struct{ err error }

func (b failingBody) Read([]byte) (int, error) { return 0, b.err }
func (b failingBody) Close() error             { return nil }

// What the request sent is hidden in the message of a failed request, and the
// caller can still tell that the request was canceled.
func TestAFailedRequestHidesWhatItSent(t *testing.T) {
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	ctx := context.Background()
	const license = "SECRET+KEY123"
	for _, transport := range []formTransport{{}, {late: true}} {
		own := &http.Client{Transport: transport}
		client, err := NewClientBuilder().SetResourceKey(clientResource).
			SetLicenseKey(license).SetHTTPClient(own).Build()
		if err != nil {
			t.Fatal(err)
		}
		human, err := NewHumanConfidenceClientBuilder().
			SetLicenseKey(license).SetHTTPClient(own).Build()
		if err != nil {
			t.Fatal(err)
		}
		_, redeem := client.Redeem(ctx, id, clientSealed, clientTransaction)
		_, verify := client.VerifyDetailed(ctx, id)
		_, confidence := human.Redeem(ctx, clientSealed, clientTransaction)
		for call, err := range map[string]error{"Redeem": redeem,
			"VerifyDetailed": verify, "human confidence": confidence} {
			if !errors.Is(err, context.Canceled) {
				t.Errorf("%s, %+v: %v is not a canceled request", call, transport, err)
			}
			clientAssertNoPart(t, []string{err.Error(), fmt.Sprintf("%+v", err),
				fmt.Sprintf("%#v", err)}, license, url.QueryEscape(license),
				clientSealed, url.QueryEscape(clientSealed), clientTransaction)
		}
	}
}

// An error that holds none of the values reaches the caller as it came.
func TestAFailedRequestKeepsItsError(t *testing.T) {
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	own := errors.New("no route")
	client, err := NewClientBuilder().SetResourceKey(clientResource).
		SetLicenseKey("SECRET+KEY123").SetHTTPClient(&http.Client{
		Transport: failingWith{own}}).Build()
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Redeem(context.Background(), id, clientSealed, clientTransaction)
	var failed *url.Error
	if !errors.As(err, &failed) || failed.Err != own {
		t.Errorf("the error is %#v", err)
	}
}

// failingWith fails with an error.
type failingWith struct{ err error }

func (f failingWith) RoundTrip(*http.Request) (*http.Response, error) { return nil, f.err }

// libraryError is an error as an HTTP library gives.
type libraryError struct {
	Status  int
	Code    string
	Message string
	Cause   error
}

func (e *libraryError) Error() string { return e.Code + ": " + e.Message }
func (e *libraryError) Unwrap() error { return e.Cause }

// errors.As finds the caller's own error, as it was, whatever the sealed result
// is.
func TestAFailedRequestKeepsTheCallersError(t *testing.T) {
	const license = "SECRET+KEY123"
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	for _, sealed := range []string{clientSealed, "o", "5"} {
		for _, message := range []string{"no route", "sent " + license} {
			own := &libraryError{503, "ECONN5", message, io.EOF}
			client, err := NewClientBuilder().SetResourceKey(clientResource).
				SetLicenseKey(license).SetHTTPClient(&http.Client{
				Transport: failingWith{own}}).Build()
			if err != nil {
				t.Fatal(err)
			}
			_, err = client.Redeem(context.Background(), id, sealed, clientTransaction)
			clientAssertNoPart(t, []string{err.Error()}, license)
			var got *libraryError
			var failed *url.Error
			if !errors.As(err, &got) || got != own || !errors.As(err, &failed) ||
				*got != (libraryError{503, "ECONN5", message, io.EOF}) || !errors.Is(err, io.EOF) {
				t.Errorf("%q: the error is %#v", sealed, err)
			}
		}
	}
}

// listError is an error of a type that has no ==.
type listError []error

func (e listError) Error() string { return fmt.Sprint([]error(e)) }

// An error of any type reaches the caller where the answer's body is read.
func TestAFailedReadKeepsItsError(t *testing.T) {
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart)
	client, err := NewClientBuilder().SetResourceKey(clientResource).
		SetLicenseKey("SECRET+KEY123").SetHTTPClient(&http.Client{
		Transport: unreadable{listError{errors.New("no route")}}}).Build()
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Redeem(context.Background(), id, clientSealed, clientTransaction)
	var list listError
	if !errors.As(err, &list) || err.Error() != "[no route]" {
		t.Errorf("the error is %#v", err)
	}
}

// unreadable gives an answer whose body fails with an error.
type unreadable struct{ err error }

func (u unreadable) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Request: req,
		Body: failingBody{u.err}}, nil
}

// Printing a pointer to a client, or a builder, hides the License Key.
func TestPrintingAClientHidesTheLicenseKey(t *testing.T) {
	const license = "SECRET+KEY123"
	b := NewClientBuilder().SetResourceKey(clientResource).SetLicenseKey(license)
	client, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	hb := NewHumanConfidenceClientBuilder().SetLicenseKey(license)
	human, err := hb.Build()
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{b, *b, client, hb, *hb, human} {
		clientAssertNoPart(t, []string{fmt.Sprint(value),
			fmt.Sprintf("%+v %#v", value, value)}, license)
	}
}
