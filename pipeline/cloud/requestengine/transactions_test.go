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

package requestengine

// The transaction the engine issues and keeps for each page, and how a
// sealed Human Confidence result is redeemed with it.
// See https://github.com/51Degrees/specifications/blob/989cd787712b130bfa2a221011087586676dd9d8/pipeline-specification/features/human-confidence.md#the-transaction

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
)

func TestAPageTransactionIsTakenOnce(t *testing.T) {
	r := newRedeemer(t, &cloudServer{jsonBody: `{}`}, "test-license", nil)
	page := r.page()
	if len(page.ID()) != 24 || len(page.transaction) != 24 {
		t.Errorf("the id %q and transaction have %d and %d characters, want 24",
			page.ID(), len(page.ID()), len(page.transaction))
	}
	r.send(HumanConfidenceEvidence, "sealed", PageEvidence, page.ID())
	if r.cs.lastForm.Get("transaction") != page.transaction ||
		r.cs.lastForm.Get("humanconfidence") != "sealed" {
		t.Errorf("the redeem was %v", r.cs.lastForm)
	}
	// Used once, so the page's next sealed result isn't sent.
	fd := r.send(HumanConfidenceEvidence, "sealed-again", PageEvidence, page.ID())
	if r.cs.lastForm.Has("transaction") || r.cs.lastForm.Has("humanconfidence") {
		t.Errorf("a used transaction redeemed again: %v", r.cs.lastForm)
	}
	wantSealed(t, fd, "Medium", "", msgNoTransaction)
}

// A transaction is taken whether or not it's used, so a sealed result sent
// with no License Key uses up the page.
func TestAPageTransactionIsTakenWithNoLicenseKey(t *testing.T) {
	r := newRedeemer(t, &cloudServer{jsonBody: `{}`}, "", nil)
	page := r.page()
	fd := r.send(HumanConfidenceEvidence, "sealed", PageEvidence, page.ID())
	if r.cs.lastForm.Has("humanconfidence") || r.cs.lastForm.Has("transaction") {
		t.Errorf("a sealed result was sent with no License Key: %v", r.cs.lastForm)
	}
	wantSealed(t, fd, "Medium", "", msgNoLicenseKey)
	if r.e.transactions.holds(page.ID(), time.Now()) {
		t.Error("the page's transaction is still kept")
	}
}

// A sealed result is never sent with no transaction: with no page id, a
// page id never issued, or one of another process.
func TestASealedResultWithNoKeptTransactionIsNotSent(t *testing.T) {
	for name, evidence := range map[string][]string{
		"no page id":       {HumanConfidenceEvidence, "sealed"},
		"an unknown id":    {HumanConfidenceEvidence, "sealed", PageEvidence, "never-issued"},
		"an empty page id": {HumanConfidenceEvidence, "sealed", PageEvidence, ""},
	} {
		r := newRedeemer(t, &cloudServer{jsonBody: `{}`}, "test-license", nil)
		r.page()
		fd := r.send(append(evidence, "query.transaction", "from-the-page")...)
		if r.cs.lastForm.Has("humanconfidence") || r.cs.lastForm.Has("transaction") {
			t.Errorf("%s: the call held %v", name, r.cs.lastForm)
		}
		wantSealed(t, fd, "Medium", "", msgNoTransaction)
	}
}

func TestTwoPagesNeverShareAnIDOrATransaction(t *testing.T) {
	r := newRedeemer(t, &cloudServer{jsonBody: `{}`}, "test-license", nil)
	first, second := r.page(), r.page()
	if first.ID() == second.ID() || first.transaction == second.transaction {
		t.Error("two pages share an id or a transaction")
	}
}

func TestAnExpiredTransactionIsNotUsed(t *testing.T) {
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	r := newRedeemer(t, &cloudServer{jsonBody: `{}`}, "test-license", nil,
		func(b *Builder) { b.setClock(func() time.Time { return now }) })
	page := r.page()
	now = now.Add(transactionLifetime)
	fd := r.send(HumanConfidenceEvidence, "sealed", PageEvidence, page.ID())
	if r.cs.lastForm.Has("transaction") {
		t.Error("an expired transaction was used")
	}
	wantSealed(t, fd, "Medium", "", msgNoTransaction)
}

// The oldest page is let go when the store is full, so a new page always
// gets a transaction.
func TestTheOldestPageIsLetGoWhenTheStoreIsFull(t *testing.T) {
	var kept transactions
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	oldest, err := kept.issue(now)
	if err != nil {
		t.Fatal(err)
	}
	var newest HumanConfidencePage
	for i := 0; i < maxTransactions; i++ {
		if newest, err = kept.issue(now); err != nil {
			t.Fatal(err)
		}
	}
	if len(kept.kept) != maxTransactions {
		t.Errorf("%d are kept, want %d", len(kept.kept), maxTransactions)
	}
	if _, ok := kept.take(oldest.ID(), now); ok {
		t.Error("the oldest page was kept")
	}
	if got, ok := kept.take(newest.ID(), now); !ok || got != newest.transaction {
		t.Error("the newest page got no transaction")
	}
}

// The script address carries the transaction, and formatting a page shows
// only its id.
func TestTheScriptURLCarriesTheTransactionAndFormattingDoesNot(t *testing.T) {
	r := newRedeemer(t, &cloudServer{jsonBody: `{}`}, "test-license", nil)
	page := r.page()
	got := page.ScriptURL("https://cloud.example.test/api/v4/", "a key/x")
	want := "https://cloud.example.test/api/v4/a%20key%2Fx.js?transaction=" +
		page.transaction
	if got != want {
		t.Errorf("ScriptURL is %q, want %q", got, want)
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		shown := fmt.Sprintf(verb, page)
		if !strings.Contains(shown, page.ID()) || strings.Contains(shown, page.transaction) {
			t.Errorf("%s shows %q", verb, shown)
		}
	}
}

// No error and no log entry holds the sealed result, the transaction or the
// License Key, in whole or in part, even where the cloud service writes them
// in its answer.
func TestNoMessageHoldsTheSealedResultTheTransactionOrTheLicenseKey(t *testing.T) {
	const license, sealed = "license-key-0123456789", "sealed-result-ABCDEFGH"
	cs := &cloudServer{}
	var log bytes.Buffer
	r := newRedeemer(t, cs, license, nil, func(b *Builder) {
		b.SetLogger(slog.New(slog.NewTextHandler(&log, nil)))
	})
	for _, errorsList := range []bool{false, true} {
		page := r.page()
		echo := " " + license + " " + sealed + " " + page.transaction + " "
		secrets := []string{license, sealed, page.transaction,
			license[len(license)-4:], sealed[len(sealed)-6:],
			page.transaction[len(page.transaction)-6:]}
		if errorsList {
			cs.jsonStatus, cs.jsonBody = 0, fmt.Sprintf(`{"errors":[%q]}`, echo)
		} else {
			cs.jsonStatus = http.StatusInternalServerError
			cs.jsonBody = fmt.Sprintf(`{"warnings":[%q],"detail":%q}`, echo, echo)
		}
		fd := r.p.CreateFlowData()
		fd.AddEvidence(HumanConfidenceEvidence, sealed)
		fd.AddEvidence(PageEvidence, page.ID())
		err := processAndRead(fd)
		if err == nil {
			t.Fatal("a failed request gave no error")
		}
		for _, text := range []string{err.Error(), log.String()} {
			for _, secret := range secrets {
				if strings.Contains(text, secret) {
					t.Errorf("errors list %v: %q holds %q", errorsList, text, secret)
				}
			}
		}
	}
}

// A page's transaction is still known once it's taken, for as long as one is
// kept. It can't be taken again, and the oldest is let go once there are
// maxTransactions.
func TestATakenTransactionIsKnownAndNotUsedAgain(t *testing.T) {
	now := time.Now()
	var store transactions
	page, err := store.issue(now)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := store.take(page.ID(), now); !ok {
		t.Fatal("the transaction wasn't kept")
	}
	if got, ok := store.known(page.ID(), now.Add(transactionLifetime-1)); !ok || got != page.transaction {
		t.Errorf("got %q, %t, want the one taken", got, ok)
	}
	if store.holds(page.ID(), now) {
		t.Error("it's still kept")
	}
	if _, ok := store.take(page.ID(), now); ok {
		t.Error("it was taken twice")
	}
	if _, ok := store.known("", now); ok {
		t.Error("no page has a transaction")
	}
	if _, ok := store.known(page.ID(), now.Add(transactionLifetime)); ok {
		t.Error("it's known past its time")
	}
	var pages []string
	for range maxTransactions + 1 {
		p, err := store.issue(now)
		if err != nil {
			t.Fatal(err)
		}
		store.take(p.ID(), now)
		pages = append(pages, p.ID())
	}
	if _, ok := store.known(pages[0], now); ok {
		t.Error("the oldest is still known")
	}
	if _, ok := store.known(pages[1], now); !ok {
		t.Error("the one after the oldest isn't known")
	}
}

// A later request of the same page, whose transaction another has taken, has it
// left out of its texts too.
func TestATextLeavesOutATransactionAnotherRequestTook(t *testing.T) {
	r := newRedeemer(t, &cloudServer{jsonBody: `{}`}, "test-license", nil)
	page := r.page()
	r.send(HumanConfidenceEvidence, "q1Z-9_xK.sealed", PageEvidence, page.ID())
	later := r.send(PageEvidence, page.ID())
	if got := core.ErrorLogText("<"+page.transaction+">", later); strings.Contains(got, page.transaction) {
		t.Error("the text has the transaction")
	}
}
