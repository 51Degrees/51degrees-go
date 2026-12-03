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

import (
	"crypto/rand"
	"encoding/base64"
	"net/url"
	"strings"
	"sync"
	"time"
)

// The transaction binds a sealed Human Confidence result to the page that
// asked for it.
//
//   - HumanConfidencePage gives a page an id, and a transaction the engine
//     keeps.
//   - The page loads the 51Degrees client script from the page's ScriptURL,
//     which carries the transaction to the cloud service, so the page's
//     sealed result is bound to it.
//   - The page sends the id back beside its sealed result as the parameter
//     humanconfidencepage, the Evidence PageEvidence. The id is only a
//     handle. The transaction is never taken from the request.
//   - The engine takes the kept transaction for that id when it redeems, so
//     it's used once. A page with none kept isn't redeemed.
//
// The transactions are kept in this process, so every request for a page
// has to reach the process that served it.
// See https://github.com/51Degrees/specifications/blob/989cd787712b130bfa2a221011087586676dd9d8/pipeline-specification/features/human-confidence.md#the-transaction

// PageEvidence is the Evidence a request names its page in, being the id of
// the HumanConfidencePage the server gave that page. It's never sent to the
// cloud service.
const PageEvidence = "query.humanconfidencepage"

// transactionLifetime is how long a transaction is kept for a page whose
// sealed result hasn't come back.
const transactionLifetime = 10 * time.Minute

// maxTransactions is the most pages a transaction is kept for at once. The
// oldest is let go when another page needs room, and that page is then not
// redeemed.
const maxTransactions = 10_000

// randomBytes is the number of random bytes in a page id and a transaction.
const randomBytes = 18

// HumanConfidencePage is the id and transaction of one page, from
// CloudRequestEngine.HumanConfidencePage. Formatting it shows the id only,
// so no log of the page holds the transaction.
type HumanConfidencePage struct {
	id          string
	transaction string
}

// ID is the id the page sends back as the parameter humanconfidencepage,
// beside its sealed result.
func (p HumanConfidencePage) ID() string { return p.id }

// ScriptURL is the address of the 51Degrees client script for this page,
// under the cloud API base endpoint, which ends in /api/v4/. It carries the
// page's transaction, so the cloud service binds the sealed result the page
// gets to it.
func (p HumanConfidencePage) ScriptURL(endpoint, resourceKey string) string {
	return strings.TrimRight(endpoint, "/") + "/" +
		url.PathEscape(resourceKey) + ".js?transaction=" +
		url.QueryEscape(p.transaction)
}

// String shows the page's id, and never its transaction.
func (p HumanConfidencePage) String() string {
	return "HumanConfidencePage{id: " + p.id + "}"
}

// GoString shows the page's id, and never its transaction.
func (p HumanConfidencePage) GoString() string { return p.String() }

// transactions keeps the transaction issued for each page, oldest first.
type transactions struct {
	mu   sync.Mutex
	kept []keptTransaction
}

type keptTransaction struct {
	page        string
	transaction string
	until       time.Time
}

// issue gives a new page id and transaction, the transaction kept here,
// letting the oldest go where there's no room.
func (t *transactions) issue(now time.Time) (HumanConfidencePage, error) {
	id, err := randomText()
	if err != nil {
		return HumanConfidencePage{}, err
	}
	transaction, err := randomText()
	if err != nil {
		return HumanConfidencePage{}, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.dropOld(now)
	if over := len(t.kept) - maxTransactions + 1; over > 0 {
		t.kept = t.kept[over:]
	}
	t.kept = append(t.kept, keptTransaction{id, transaction,
		now.Add(transactionLifetime)})
	return HumanConfidencePage{id, transaction}, nil
}

// take gives the transaction kept for the page and lets it go, so it's used
// once. It gives false where none is kept for the page.
func (t *transactions) take(page string, now time.Time) (string, bool) {
	if page == "" {
		return "", false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.dropOld(now)
	for i, k := range t.kept {
		if k.page == page {
			t.kept = append(t.kept[:i:i], t.kept[i+1:]...)
			return k.transaction, true
		}
	}
	return "", false
}

// holds reports whether a transaction is kept for the page, leaving it kept.
func (t *transactions) holds(page string, now time.Time) bool {
	if page == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.dropOld(now)
	for _, k := range t.kept {
		if k.page == page {
			return true
		}
	}
	return false
}

// dropOld lets go of every transaction kept past its time. They're kept in
// the order issued, so these are at the front.
func (t *transactions) dropOld(now time.Time) {
	i := 0
	for i < len(t.kept) && !now.Before(t.kept[i].until) {
		i++
	}
	if i > 0 {
		t.kept = append(t.kept[:0:0], t.kept[i:]...)
	}
}

// randomText gives random bytes written as base64url with no padding.
func randomText() (string, error) {
	b := make([]byte, randomBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
