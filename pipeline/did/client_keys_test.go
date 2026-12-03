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
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

const clientDay = 24 * time.Hour

// clientKeys is a Client over a stand-in cloud that answers key requests,
// with a clock the test moves.
type clientKeys struct {
	t        *testing.T
	cloud    *clientCloud
	clock    *clientClock
	c        *Client
	schedule *clientSchedule
}

func newClientKeys(t *testing.T, schedule *clientSchedule, now time.Time) *clientKeys {
	t.Helper()
	k := &clientKeys{t: t, cloud: newClientCloud(t), clock: newClientClock(now), schedule: schedule}
	k.cloud.noKeepAlives()
	if schedule != nil {
		k.cloud.answer("id/key", schedule.answer())
	}
	k.c = clientBuild(t, k.cloud, clientLicense, k.clock)
	return k
}

func (k *clientKeys) fetches() int { return k.cloud.count("id/key") }

// since returns the start the latest key request asked from, and false
// where it asked for the whole list.
func (k *clientKeys) since() (time.Time, bool) {
	k.t.Helper()
	r := k.cloud.last()
	return r.since(k.t)
}

func (k *clientKeys) keys() []PublicKey {
	k.t.Helper()
	keys, err := k.c.PublicKeys(context.Background())
	if err != nil {
		k.t.Fatal(err)
	}
	return keys
}

func (k *clientKeys) keyFor(id *FodID) (PublicKey, bool) {
	k.t.Helper()
	key, ok, err := k.c.PublicKeyFor(context.Background(), id)
	if err != nil {
		k.t.Fatal(err)
	}
	return key, ok
}

func (k *clientKeys) check(id *FodID) SignatureCheck {
	k.t.Helper()
	check, err := k.c.VerifySignatureDetailed(context.Background(), id)
	if err != nil {
		k.t.Fatal(err)
	}
	return check
}

func (k *clientKeys) verify(s *didTestSigner, date time.Time) SignatureCheck {
	k.t.Helper()
	return k.check(didTestID(k.t, s, date))
}

func clientStarts(keys []PublicKey) []time.Time {
	var starts []time.Time
	for _, k := range keys {
		starts = append(starts, k.StartsAt)
	}
	return starts
}

func clientSameTimes(a, b []time.Time) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].Equal(b[i]) {
			return false
		}
	}
	return true
}

func (k *clientKeys) starts(n int) []time.Time {
	var s []time.Time
	for i := 0; i < n; i++ {
		s = append(s, k.schedule.start(i))
	}
	return s
}

// ---------------------------------------------------------------------
// The key list
// ---------------------------------------------------------------------

// newClientKeyList is the PublicKeyTests fixture: a schedule with no ends
// answered whole, as an older remote server sends it, and a clock two days
// into the second period.
func newClientKeyList(t *testing.T) *clientKeys {
	schedule := newClientSchedule(t, 4, false)
	k := newClientKeys(t, schedule, schedule.start(1).Add(2*clientDay))
	k.cloud.reply("id/key", http.StatusOK, schedule.json("startsAt", nil))
	return k
}

// Python test_starts_at_is_read_and_the_list_is_sorted_oldest_first, .NET PublicKeys_ReadsStartsAtAndPublicKey.
func TestPublicKeys_ReadsStartsAtAndSortsOldestFirst(t *testing.T) {
	k := newClientKeyList(t)
	keys := k.keys()
	if !clientSameTimes(clientStarts(keys), k.starts(4)) {
		t.Errorf("starts = %v", clientStarts(keys))
	}
	if keys[0].PEM != k.schedule.signer(0).pem {
		t.Error("the first key is not the first signer's")
	}
	for _, key := range keys {
		if key.StartsAt.Location() != time.UTC {
			t.Errorf("%v is not UTC", key.StartsAt)
		}
	}
}

// Python test_request_is_a_get_to_the_key_route_with_user_agent, .NET PublicKeys_ReadsStartsAtAndPublicKey (request).
func TestPublicKeys_SendsAGetToTheKeyRoute(t *testing.T) {
	k := newClientKeyList(t)
	k.keys()
	r := k.cloud.last()
	if r.Method != http.MethodGet || r.RequestURI != "/api/v4/id/key/"+clientResource {
		t.Errorf("request = %s %s", r.Method, r.RequestURI)
	}
	if r.Header.Get("User-Agent") != UserAgent {
		t.Errorf("User-Agent = %q", r.Header.Get("User-Agent"))
	}
}

// Python test_created_is_read_where_starts_at_is_absent, .NET PublicKeys_FallsBackToCreated.
func TestPublicKeys_ReadsCreatedWhereStartsAtIsAbsent(t *testing.T) {
	k := newClientKeyList(t)
	k.cloud.reply("id/key", http.StatusOK, k.schedule.json("created", nil))
	if got := clientStarts(k.keys()); !clientSameTimes(got, k.starts(4)) {
		t.Errorf("starts = %v", got)
	}
}

// Python test_ends_at_is_read_where_present, test_entries_without_ends_at_are_valid, test_a_null_ends_at_is_read_as_absent, .NET ParseKeys_ReadsEndsAtWhereGiven.
func TestPublicKeys_ReadsEndsAtWherePresent(t *testing.T) {
	k := newClientKeyList(t)
	k.cloud.reply("id/key", http.StatusOK,
		`[{"startsAt":"2026-08-10T00:00:00Z","endsAt":"2026-08-17T00:00:00Z","publicKey":"pem1"},`+
			`{"startsAt":"2026-08-03T00:00:00Z","endsAt":null,"publicKey":"pem0"},`+
			`{"startsAt":"2026-07-27T00:00:00Z","publicKey":"pem9"}]`)
	keys := k.keys()
	if len(keys) != 3 {
		t.Fatalf("%d keys", len(keys))
	}
	if !keys[0].EndsAt.IsZero() || !keys[1].EndsAt.IsZero() {
		t.Errorf("ends = %v, %v", keys[0].EndsAt, keys[1].EndsAt)
	}
	want := time.Date(2026, 8, 17, 0, 0, 0, 0, time.UTC)
	if !keys[2].EndsAt.Equal(want) || keys[2].EndsAt.Location() != time.UTC || keys[2].PEM != "pem1" {
		t.Errorf("newest = %+v", keys[2])
	}
}

// Python test_iso_8601_forms_the_cloud_writes.
func TestPublicKeys_ReadsTheDateFormsTheRemoteServerWrites(t *testing.T) {
	k := newClientKeyList(t)
	k.cloud.reply("id/key", http.StatusOK,
		`[{"startsAt":"2026-08-24T00:00:00.0000000Z","publicKey":"a"},`+
			`{"startsAt":"2026-08-07T09:15:32Z","publicKey":"b"},`+
			`{"startsAt":"2026-08-07T09:15:32+01:00","publicKey":"c"}]`)
	keys := k.keys()
	want := []time.Time{
		time.Date(2026, 8, 7, 8, 15, 32, 0, time.UTC),
		time.Date(2026, 8, 7, 9, 15, 32, 0, time.UTC),
		time.Date(2026, 8, 24, 0, 0, 0, 0, time.UTC),
	}
	if !clientSameTimes(clientStarts(keys), want) {
		t.Errorf("starts = %v", clientStarts(keys))
	}
}

// Python test_an_ends_at_that_is_not_a_date_raises, test_an_ends_at_not_after_its_start_makes_the_answer_unreadable, test_body_that_is_not_a_list_raises, .NET ParseKeys_NotAnArray_Throws, ParseKeys_EntryWithoutPublicKey_Throws, ParseKeys_EndNotAfterStart_IsUnreadable.
func TestPublicKeys_RefusesAnUnreadableAnswer(t *testing.T) {
	for _, body := range []string{
		`{"not":"a list"}`,
		`{"errors":["x"]}`,
		`not json`,
		`[{"startsAt":"2026-08-03T00:00:00Z"}]`,
		`[{"publicKey":"pem0"}]`,
		`[{"startsAt":"yesterday","publicKey":"pem0"}]`,
		`[{"startsAt":"2026-08-03T00:00:00Z","endsAt":"next week","publicKey":"pem0"}]`,
		`[{"startsAt":"2026-08-03T00:00:00Z","endsAt":7,"publicKey":"pem0"}]`,
		`[{"startsAt":"2026-08-03T00:00:00Z","endsAt":"2026-08-03T00:00:00Z","publicKey":"pem0"}]`,
		`[{"startsAt":"2026-08-10T00:00:00Z","endsAt":"2026-08-03T00:00:00Z","publicKey":"pem0"}]`,
	} {
		k := newClientKeyList(t)
		k.cloud.reply("id/key", http.StatusOK, body)
		keys, err := k.c.PublicKeys(context.Background())
		if keys != nil || !errors.Is(err, ErrResponse) {
			t.Errorf("%s: got %v, %v", body, keys, err)
		}
	}
}

// Python test_non_200_raises_with_status_and_body, .NET PublicKeys_NonSuccess_ThrowsWithStatus.
func TestPublicKeys_ANon200IsAnErrorWithTheStatusAndBody(t *testing.T) {
	k := newClientKeyList(t)
	k.cloud.reply("id/key", http.StatusUnauthorized, `{"errors":["bad key"]}`)
	_, err := k.c.PublicKeys(context.Background())
	ce := clientErrorOf(t, err)
	if ce.StatusCode != 401 || !strings.Contains(ce.Body, "bad key") ||
		!strings.Contains(ce.Message, "bad key") || !errors.Is(err, ErrResponse) {
		t.Errorf("got %+v", *ce)
	}
}

// Python test_second_call_is_a_cache_hit, .NET PublicKeys_SecondCallAnswersFromCache.
func TestPublicKeys_ASecondCallIsACacheHit(t *testing.T) {
	k := newClientKeyList(t)
	first := k.keys()
	first[0].PEM = "changed"
	second := k.keys()
	if k.fetches() != 1 {
		t.Errorf("%d fetches", k.fetches())
	}
	if second[0].PEM == "changed" {
		t.Error("the keys held were changed through the copy returned")
	}
}

// Python test_key_for_a_covered_date_does_not_refetch.
func TestPublicKeyFor_ACoveredDateDoesNotRefetch(t *testing.T) {
	k := newClientKeyList(t)
	id := didTestID(t, k.schedule.signer(1), k.schedule.start(1).Add(3*clientDay))
	key, ok := k.keyFor(id)
	k.keyFor(id)
	if !ok || !key.StartsAt.Equal(k.schedule.start(1)) || k.fetches() != 1 {
		t.Errorf("key %v %v, %d fetches", key.StartsAt, ok, k.fetches())
	}
}

// Python test_date_past_the_newest_start_fetches_at_most_once_a_minute, .NET PublicKeyFor_RefetchesWhenDateIsLaterThanNewestStart.
func TestPublicKeyFor_ADatePastTheNewestStartFetchesAtMostOnceAMinute(t *testing.T) {
	k := newClientKeyList(t)
	k.keys()
	id := didTestID(t, k.schedule.signer(3), k.schedule.start(3).Add(clientDay))
	k.clock.advance(2 * time.Minute)
	key, ok := k.keyFor(id)
	if !ok || !key.StartsAt.Equal(k.schedule.start(3)) || k.fetches() != 2 {
		t.Errorf("key %v %v, %d fetches", key.StartsAt, ok, k.fetches())
	}
	if since, ok := k.since(); !ok || !since.Equal(k.schedule.start(3)) {
		t.Errorf("asked from %v %v", since, ok)
	}
	k.keyFor(id)
	if k.fetches() != 2 {
		t.Errorf("%d fetches inside the minute", k.fetches())
	}
	k.clock.advance(2 * time.Minute)
	k.keyFor(id)
	if k.fetches() != 3 {
		t.Errorf("%d fetches after the minute", k.fetches())
	}
}

// Python test_date_past_the_newest_start_on_a_fresh_list_is_not_fetched_twice.
func TestPublicKeyFor_AFreshListIsNotFetchedTwice(t *testing.T) {
	k := newClientKeyList(t)
	id := didTestID(t, k.schedule.signer(3), k.schedule.start(3).Add(clientDay))
	if key, ok := k.keyFor(id); !ok || !key.StartsAt.Equal(k.schedule.start(3)) {
		t.Errorf("key %v %v", key.StartsAt, ok)
	}
	if k.fetches() != 1 {
		t.Errorf("%d fetches", k.fetches())
	}
}

// Python test_date_before_the_schedule_answers_none_with_no_request, .NET PublicKeyFor_DateBeforeEveryKey_MakesNoFetch.
func TestPublicKeyFor_ADateBeforeTheScheduleAnswersNoneWithNoRequest(t *testing.T) {
	k := newClientKeyList(t)
	k.keys()
	k.clock.advance(2 * time.Minute)
	if _, ok := k.keyFor(didTestID(t, k.schedule.signer(0), k.schedule.start(0).Add(-clientDay))); ok {
		t.Error("a key was found")
	}
	if k.fetches() != 1 {
		t.Errorf("%d fetches", k.fetches())
	}
}

// Python test_list_older_than_a_day_is_refetched, .NET PublicKeyFor_RefetchesWhenCacheIsADayOld.
func TestPublicKeys_AListOlderThanADayIsFetchedAgain(t *testing.T) {
	k := newClientKeyList(t)
	k.keys()
	k.clock.advance(23 * time.Hour)
	k.keys()
	if k.fetches() != 1 {
		t.Errorf("%d fetches under a day", k.fetches())
	}
	k.clock.advance(2 * time.Hour)
	k.keys()
	if k.fetches() != 2 {
		t.Errorf("%d fetches over a day", k.fetches())
	}
	if _, ok := k.since(); ok {
		t.Error("the daily fetch asked from a start")
	}
	if KeyListMaxAge != clientDay {
		t.Errorf("KeyListMaxAge = %v", KeyListMaxAge)
	}
}

// .NET PublicKeyFor_EmptyAnswer_FetchesAgainAtMostOnceAMinute.
func TestPublicKeyFor_AnEmptyAnswerIsFetchedAgainAtMostOnceAMinute(t *testing.T) {
	k := newClientKeys(t, nil, didTestFirstStart.Add(clientDay))
	k.cloud.queue("id/key",
		clientReply(200, "[]"), clientReply(200, "[]"),
		clientReply(200, `[{"startsAt":"`+clientISO(didTestFirstStart)+`","publicKey":"pem0"}]`))
	id := didTestID(t, didTestNewSigner(t), didTestFirstStart.Add(clientDay))
	for i := 0; i < 3; i++ {
		if _, ok := k.keyFor(id); ok {
			t.Error("a key was found in an empty answer")
		}
	}
	if k.fetches() != 2 {
		t.Errorf("%d fetches", k.fetches())
	}
	k.clock.advance(time.Minute)
	key, ok := k.keyFor(id)
	if !ok || key.PEM != "pem0" || k.fetches() != 3 {
		t.Errorf("key %v %v, %d fetches", key.PEM, ok, k.fetches())
	}
	for _, r := range k.cloud.all() {
		if _, asked := r.since(t); asked {
			t.Errorf("%s asked from a start", r.RequestURI)
		}
	}
}

// .NET PublicKeys_LaterAnswerWithEnd_ReplacesTheEntryHeld.
func TestPublicKeyFor_ALaterAnswerWithAnEndReplacesTheEntryHeld(t *testing.T) {
	t0, t1 := didTestFirstStart, didTestFirstStart.Add(7*clientDay)
	k := newClientKeys(t, nil, t0.Add(clientDay))
	k.cloud.queue("id/key",
		clientReply(200, `[{"startsAt":"`+clientISO(t0)+`","publicKey":"pem0"},`+
			`{"startsAt":"`+clientISO(t1)+`","publicKey":"pem1"}]`),
		clientReply(200, `[{"startsAt":"`+clientISO(t1)+`","endsAt":"`+
			clientISO(t1.Add(7*clientDay))+`","publicKey":"pem1"}]`))
	if !k.keys()[1].EndsAt.IsZero() {
		t.Error("an end before the answer gave one")
	}
	key, ok := k.keyFor(didTestID(t, didTestNewSigner(t), t1.Add(clientDay)))
	if !ok || key.PEM != "pem1" || k.fetches() != 2 {
		t.Errorf("key %q %v, %d fetches", key.PEM, ok, k.fetches())
	}
	if since, ok := k.since(); !ok || !since.Equal(t1) {
		t.Errorf("asked from %v %v", since, ok)
	}
	keys := k.keys()
	if len(keys) != 2 || !keys[0].EndsAt.IsZero() || !keys[1].EndsAt.Equal(t1.Add(7*clientDay)) {
		t.Errorf("keys = %+v", keys)
	}
	k.clock.advance(2 * time.Minute)
	k.keyFor(didTestID(t, didTestNewSigner(t), t1.Add(3*clientDay)))
	if k.fetches() != 2 {
		t.Errorf("%d fetches", k.fetches())
	}
}

// .NET PublicKeyFor_DayOldList_FetchesTheWholeList.
func TestPublicKeyFor_ADayOldListFetchesTheWholeList(t *testing.T) {
	t0, t1 := didTestFirstStart, didTestFirstStart.Add(7*clientDay)
	keys := `[{"startsAt":"` + clientISO(t0) + `","publicKey":"pem0"},` +
		`{"startsAt":"` + clientISO(t1) + `","publicKey":"pem1"}]`
	k := newClientKeys(t, nil, t0.Add(clientDay))
	k.cloud.queue("id/key",
		clientReply(200, `[{"startsAt":"`+clientISO(t0)+`","publicKey":"pem0"}]`),
		clientReply(200, keys), clientReply(200, keys))
	k.keys()
	k.clock.advance(clientDay - 30*time.Second)
	k.keyFor(didTestID(t, didTestNewSigner(t), t1.Add(clientDay)))
	k.clock.advance(40 * time.Second)
	k.keyFor(didTestID(t, didTestNewSigner(t), t0.Add(clientDay)))
	all := k.cloud.all()
	if len(all) != 3 {
		t.Fatalf("%d fetches", len(all))
	}
	if _, ok := all[0].since(t); ok {
		t.Error("the first fetch asked from a start")
	}
	if since, ok := all[1].since(t); !ok || !since.Equal(t0) {
		t.Errorf("the second fetch asked from %v %v", since, ok)
	}
	if _, ok := all[2].since(t); ok {
		t.Error("the daily fetch asked from a start")
	}
}

// .NET PublicKeyFor_LongDomainAndContext_IsServedAKey.
func TestPublicKeyFor_ALongDomainAndContextIsServedAKey(t *testing.T) {
	k := newClientKeyList(t)
	id := didTestIDWith(t, k.schedule.signer(0), k.schedule.start(0).Add(clientDay),
		append(didTestContextPayload(), make([]byte, 128)...), 3,
		"a-very-long-self-hosted-creator-domain.example.com")
	key, ok := k.keyFor(id)
	if !ok || key.PEM != k.schedule.signer(0).pem || k.fetches() != 1 {
		t.Errorf("key %v, %d fetches", ok, k.fetches())
	}
}

// ---------------------------------------------------------------------
// Coverage of the list held, and the refetch rules
// ---------------------------------------------------------------------

// newClientCoverage is the KeyListCoverageTests fixture: a schedule with
// ends that answers the datetime parameter, and a clock a day into the
// newest period.
func newClientCoverage(t *testing.T) *clientKeys {
	schedule := newClientSchedule(t, 4, true)
	return newClientKeys(t, schedule, schedule.start(3).Add(clientDay))
}

// Python test_dates_inside_the_newest_period_verify_with_no_request.
func TestVerifySignature_DatesInsideTheNewestPeriodVerifyWithNoRequest(t *testing.T) {
	k := newClientCoverage(t)
	k.clock.set(k.schedule.start(3).Add(6 * clientDay))
	for _, offset := range []time.Duration{time.Hour, clientDay, 2 * clientDay, 4 * clientDay, 5*clientDay + 12*time.Hour} {
		k.clock.advance(2 * time.Minute)
		if check := k.verify(k.schedule.signer(3), k.schedule.start(3).Add(offset)); check != SignatureCheckVerified {
			t.Errorf("%v: %v", offset, check)
		}
	}
	if k.fetches() != 1 {
		t.Errorf("%d fetches", k.fetches())
	}
}

// Python test_a_date_past_the_coverage_fetches_once_from_the_newest_start.
func TestVerifySignature_ADatePastTheCoverageFetchesOnceFromTheNewestStart(t *testing.T) {
	k := newClientCoverage(t)
	k.clock.set(k.schedule.end(3).Add(-time.Hour))
	k.keys()
	index := k.schedule.publishNext()
	k.clock.advance(2 * time.Hour)
	if check := k.verify(k.schedule.signer(index), k.schedule.start(index).Add(30*time.Minute)); check != SignatureCheckVerified {
		t.Errorf("check = %v", check)
	}
	if k.fetches() != 2 {
		t.Errorf("%d fetches", k.fetches())
	}
	if since, ok := k.since(); !ok || !since.Equal(k.schedule.start(3)) {
		t.Errorf("asked from %v %v", since, ok)
	}
	if got := k.cloud.last().RequestURI; got != "/api/v4/id/key/"+clientResource+"?datetime=2026-08-24T00%3A00%3A00Z" {
		t.Errorf("RequestURI = %q", got)
	}
	keys := k.keys()
	if !clientSameTimes(clientStarts(keys), k.starts(5)) || !keys[4].EndsAt.Equal(k.schedule.end(index)) {
		t.Errorf("keys = %+v", keys)
	}
	if k.fetches() != 2 {
		t.Errorf("%d fetches", k.fetches())
	}
}

// Python test_todays_shape_makes_no_request_for_a_current_date.
func TestVerifySignature_TodaysShapeMakesNoRequestForACurrentDate(t *testing.T) {
	schedule := newClientSchedule(t, 8, false)
	k := newClientKeys(t, schedule, schedule.start(2).Add(3*clientDay))
	for _, hours := range []int{0, 1, 6, 24, 48} {
		k.clock.advance(2 * time.Minute)
		date := k.clock.Now().Add(-time.Duration(hours) * time.Hour)
		if check := k.verify(schedule.signer(2), date); check != SignatureCheckVerified {
			t.Errorf("%dh: %v", hours, check)
		}
	}
	if k.fetches() != 1 {
		t.Errorf("%d fetches", k.fetches())
	}
}

// Python test_dates_past_the_coverage_fetch_once_a_minute_and_find_no_key, .NET VerifySignature_AfterTheNewestEnd_FetchesAtMostOnceAMinute.
func TestVerifySignature_DatesPastTheCoverageFetchOnceAMinuteAndFindNoKey(t *testing.T) {
	k := newClientCoverage(t)
	k.keys()
	k.clock.advance(2 * time.Minute)
	unpublished := didTestNewSigner(t)
	first := didTestID(t, unpublished, k.schedule.end(3).Add(3*clientDay))
	second := didTestID(t, unpublished, k.schedule.end(3).Add(30*clientDay))
	for _, id := range []*FodID{first, second} {
		if check := k.check(id); check != SignatureCheckNoKeyForDate {
			t.Errorf("check = %v", check)
		}
	}
	if _, ok := k.keyFor(first); ok {
		t.Error("a key was found")
	}
	if k.fetches() != 2 {
		t.Errorf("%d fetches", k.fetches())
	}
	if since, ok := k.since(); !ok || !since.Equal(k.schedule.start(3)) {
		t.Errorf("asked from %v %v", since, ok)
	}
	k.clock.advance(time.Minute)
	if check := k.check(didTestID(t, unpublished, k.schedule.end(3).Add(4*clientDay))); check != SignatureCheckNoKeyForDate {
		t.Errorf("check = %v", check)
	}
	if k.fetches() != 3 {
		t.Errorf("%d fetches a minute later", k.fetches())
	}
}

// Python test_a_later_answer_with_an_end_replaces_the_held_entry.
func TestVerifySignature_ALaterAnswerWithAnEndReplacesTheHeldEntry(t *testing.T) {
	schedule := newClientSchedule(t, 4, false)
	k := newClientKeys(t, schedule, schedule.start(3).Add(clientDay))
	k.keys()
	schedule.addEnds()
	k.clock.advance(2 * time.Minute)
	k.verify(schedule.signer(3), schedule.start(3).Add(2*clientDay))
	if k.fetches() != 2 {
		t.Errorf("%d fetches", k.fetches())
	}
	if since, ok := k.since(); !ok || !since.Equal(schedule.start(3)) {
		t.Errorf("asked from %v %v", since, ok)
	}
	keys := k.keys()
	if !clientSameTimes(clientStarts(keys), k.starts(4)) || !keys[3].EndsAt.Equal(schedule.end(3)) {
		t.Errorf("keys = %+v", keys)
	}
	for _, key := range keys[:3] {
		if !key.EndsAt.IsZero() {
			t.Errorf("an older entry gained an end: %+v", key)
		}
	}
	k.clock.advance(2 * time.Minute)
	k.verify(schedule.signer(3), schedule.start(3).Add(4*clientDay))
	if k.fetches() != 2 {
		t.Errorf("%d fetches", k.fetches())
	}
}

// Python test_a_key_replaced_mid_period_is_picked_up_on_a_signature_failure, .NET VerifySignature_KeyReplacedMidPeriod_FetchesOnceThenVerifies.
func TestVerifySignature_AKeyReplacedMidPeriodIsPickedUpOnASignatureFailure(t *testing.T) {
	k := newClientCoverage(t)
	k.keys()
	replacedAt := k.clock.Now().Add(time.Hour)
	index := k.schedule.replace(3, replacedAt)
	k.clock.advance(3 * time.Hour)
	dated := replacedAt.Add(time.Hour)
	if check := k.verify(k.schedule.signer(index), dated); check != SignatureCheckVerified {
		t.Errorf("replacement: %v", check)
	}
	if k.fetches() != 2 {
		t.Errorf("%d fetches", k.fetches())
	}
	if since, ok := k.since(); !ok || !since.Equal(k.schedule.start(3)) {
		t.Errorf("asked from %v %v", since, ok)
	}
	if check := k.verify(k.schedule.signer(3), dated); check != SignatureCheckInvalid {
		t.Errorf("old key after the replacement: %v", check)
	}
	if check := k.verify(k.schedule.signer(3), replacedAt.Add(-time.Hour)); check != SignatureCheckVerified {
		t.Errorf("old key before the replacement: %v", check)
	}
	keys := k.keys()
	if !keys[3].EndsAt.Equal(replacedAt) || !keys[4].StartsAt.Equal(replacedAt) {
		t.Errorf("keys = %+v", keys)
	}
	if k.fetches() != 2 {
		t.Errorf("%d fetches", k.fetches())
	}
}

// Python test_a_key_ended_before_the_date_leaves_no_key_after_the_fetch.
func TestVerifySignature_AKeyEndedBeforeTheDateLeavesNoKeyAfterTheFetch(t *testing.T) {
	k := newClientCoverage(t)
	k.keys()
	endsAt := k.clock.Now().Add(2 * clientDay)
	k.schedule.endEarly(3, endsAt)
	k.clock.advance(2 * time.Minute)
	if check := k.verify(didTestNewSigner(t), endsAt.Add(clientDay)); check != SignatureCheckNoKeyForDate {
		t.Errorf("check = %v", check)
	}
	if k.fetches() != 2 {
		t.Errorf("%d fetches", k.fetches())
	}
}

// Python test_a_signature_failure_fetches_at_most_once_a_minute, .NET VerifySignature_FailsWithEveryKeyHeld_FetchesAtMostOnceAMinute.
func TestVerifySignature_ASignatureFailureFetchesAtMostOnceAMinute(t *testing.T) {
	k := newClientCoverage(t)
	k.keys()
	forged := didTestID(t, didTestNewSigner(t), k.schedule.start(2).Add(2*clientDay))
	k.clock.advance(2 * time.Minute)
	for i := 0; i < 2; i++ {
		if check := k.check(forged); check != SignatureCheckInvalid {
			t.Errorf("check = %v", check)
		}
		if k.fetches() != 2 {
			t.Errorf("%d fetches", k.fetches())
		}
	}
	k.clock.advance(2 * time.Minute)
	k.check(forged)
	if k.fetches() != 3 {
		t.Errorf("%d fetches after the minute", k.fetches())
	}
}

// Python test_a_signature_failure_fetches_from_the_key_in_force_at_its_date, .NET VerifySignature_OlderKeyReplaced_FetchesFromTheKeyInForce.
func TestVerifySignature_ASignatureFailureFetchesFromTheKeyInForceAtItsDate(t *testing.T) {
	k := newClientCoverage(t)
	k.keys()
	replacedAt := k.schedule.start(2).Add(3 * clientDay)
	index := k.schedule.replace(2, replacedAt)
	if check := k.verify(k.schedule.signer(index), replacedAt.Add(time.Hour)); check != SignatureCheckVerified {
		t.Errorf("check = %v", check)
	}
	if k.fetches() != 2 {
		t.Errorf("%d fetches", k.fetches())
	}
	if since, ok := k.since(); !ok || !since.Equal(k.schedule.start(2)) {
		t.Errorf("asked from %v %v", since, ok)
	}
	keys := k.keys()
	if !keys[2].EndsAt.Equal(replacedAt) || !keys[3].StartsAt.Equal(replacedAt) {
		t.Errorf("keys = %+v", keys)
	}
}

// Python test_a_list_fetched_for_the_lookup_is_not_fetched_again, .NET VerifySignature_FalseWithTheWrongKey.
func TestVerifySignature_AListFetchedForTheLookupIsNotFetchedAgain(t *testing.T) {
	k := newClientCoverage(t)
	forged := didTestID(t, didTestNewSigner(t), k.schedule.start(2).Add(2*clientDay))
	if check := k.check(forged); check != SignatureCheckInvalid {
		t.Errorf("check = %v", check)
	}
	if k.fetches() != 1 {
		t.Errorf("%d fetches", k.fetches())
	}
	// A second check fails with keys it did not fetch, so it fetches once
	// more in case the key was replaced.
	if ok, err := k.c.VerifySignature(context.Background(), forged); ok || err != nil {
		t.Errorf("VerifySignature = %v, %v", ok, err)
	}
	if k.fetches() != 2 {
		t.Errorf("%d fetches", k.fetches())
	}
}

// Python test_the_first_fetch_does_not_hold_back_a_fetch_for_the_coverage.
func TestPublicKeyFor_TheFirstFetchDoesNotHoldBackAFetchForTheCoverage(t *testing.T) {
	k := newClientCoverage(t)
	k.keys()
	k.keyFor(didTestID(t, didTestNewSigner(t), k.schedule.end(3).Add(3*clientDay)))
	if k.fetches() != 2 {
		t.Errorf("%d fetches", k.fetches())
	}
}

// Python test_the_daily_refresh_neither_waits_for_nor_counts_toward_the_limit.
func TestPublicKeys_TheDailyRefreshNeitherWaitsForNorCountsTowardTheLimit(t *testing.T) {
	k := newClientCoverage(t)
	k.keys()
	later := didTestID(t, didTestNewSigner(t), k.schedule.end(3).Add(3*clientDay))
	k.clock.advance(KeyListMaxAge - 20*time.Second)
	k.keyFor(later)
	if k.fetches() != 2 {
		t.Errorf("%d fetches", k.fetches())
	}
	k.clock.advance(30 * time.Second)
	k.keys()
	if k.fetches() != 3 {
		t.Errorf("%d fetches after a day", k.fetches())
	}
	if _, ok := k.since(); ok {
		t.Error("the daily fetch asked from a start")
	}
	k.keyFor(later)
	if k.fetches() != 3 {
		t.Errorf("%d fetches inside the minute", k.fetches())
	}
	k.clock.advance(40 * time.Second)
	k.keyFor(later)
	if k.fetches() != 4 {
		t.Errorf("%d fetches after the minute", k.fetches())
	}
}

// Python test_a_clock_set_back_does_not_hold_back_a_fetch, .NET PublicKeyFor_ClockSetBack_DoesNotHoldAFetchBack.
func TestPublicKeyFor_AClockSetBackDoesNotHoldBackAFetch(t *testing.T) {
	k := newClientCoverage(t)
	k.keys()
	later := didTestID(t, didTestNewSigner(t), k.schedule.end(3).Add(3*clientDay))
	k.keyFor(later)
	if k.fetches() != 2 {
		t.Errorf("%d fetches", k.fetches())
	}
	k.clock.advance(-5 * time.Minute)
	k.keyFor(later)
	if k.fetches() != 3 {
		t.Errorf("%d fetches", k.fetches())
	}
}

// Python test_an_unreadable_answer_leaves_the_keys_held_as_they_were, .NET PublicKeyFor_AnswerWithAnEndNotAfterItsStart_MergesNothing.
func TestPublicKeyFor_AnUnreadableAnswerLeavesTheKeysHeldAsTheyWere(t *testing.T) {
	k := newClientCoverage(t)
	k.keys()
	index := k.schedule.publishNext()
	var body []map[string]interface{}
	_ = json.Unmarshal([]byte(k.schedule.json("startsAt", nil)), &body)
	body[len(body)-1]["endsAt"] = body[len(body)-1]["startsAt"]
	k.cloud.reply("id/key", http.StatusOK, mustJSON(body))
	_, _, err := k.c.PublicKeyFor(context.Background(),
		didTestID(t, k.schedule.signer(index), k.schedule.start(index).Add(time.Hour)))
	if !errors.Is(err, ErrResponse) {
		t.Errorf("got %v", err)
	}
	if got := clientStarts(k.keys()); !clientSameTimes(got, k.starts(4)) {
		t.Errorf("starts = %v", got)
	}
}

// Python test_a_failed_fetch_raises_and_is_not_retried_inside_the_minute, .NET VerifySignature_FetchThatFails_CountsTowardTheMinute.
func TestVerifySignature_AFailedFetchIsAnErrorAndCountsTowardTheMinute(t *testing.T) {
	k := newClientCoverage(t)
	k.keys()
	k.cloud.answer("id/key", clientHangUp())
	k.clock.advance(2 * time.Minute)
	later := didTestID(t, didTestNewSigner(t), k.schedule.end(3).Add(3*clientDay))
	if ok, err := k.c.VerifySignature(context.Background(), later); err == nil || ok {
		t.Errorf("VerifySignature = %v, %v", ok, err)
	}
	if check := k.check(later); check != SignatureCheckNoKeyForDate {
		t.Errorf("check = %v", check)
	}
	if check := k.verify(k.schedule.signer(3), k.schedule.start(3).Add(clientDay)); check != SignatureCheckVerified {
		t.Errorf("held key: %v", check)
	}
	if k.fetches() != 2 {
		t.Errorf("%d fetches", k.fetches())
	}
}

// Python test_the_daily_refresh_asks_for_the_whole_list.
func TestPublicKeys_TheDailyRefreshAsksForTheWholeList(t *testing.T) {
	k := newClientCoverage(t)
	k.keys()
	if _, ok := k.since(); ok {
		t.Error("the first fetch asked from a start")
	}
	k.clock.advance(12 * time.Hour)
	k.keyFor(didTestID(t, didTestNewSigner(t), k.schedule.end(3).Add(clientDay)))
	if since, ok := k.since(); !ok || !since.Equal(k.schedule.start(3)) {
		t.Errorf("asked from %v %v", since, ok)
	}
	k.clock.advance(13 * time.Hour)
	k.keys()
	if k.fetches() != 3 {
		t.Errorf("%d fetches", k.fetches())
	}
	if _, ok := k.since(); ok {
		t.Error("the daily fetch asked from a start")
	}
}

// .NET VerifySignature_KeysWithEnds_VerifyOfflineUntilTheNewestEnd.
func TestVerifySignature_KeysWithEndsVerifyOfflineUntilTheNewestEnd(t *testing.T) {
	t0, t1 := didTestFirstStart, didTestFirstStart.Add(7*clientDay)
	earlier, signer := didTestNewSigner(t), didTestNewSigner(t)
	k := newClientKeys(t, nil, t1.Add(-16*time.Minute))
	k.cloud.reply("id/key", http.StatusOK, mustJSON([]map[string]string{
		{"startsAt": clientISO(t0.Add(-7 * clientDay)), "endsAt": clientISO(t0), "publicKey": earlier.pem},
		{"startsAt": clientISO(t0), "endsAt": clientISO(t1), "publicKey": signer.pem},
	}))
	for _, date := range []time.Time{t0, t0.Add(clientDay), t0.Add(3 * clientDay), t0.Add(6 * clientDay), t1.Add(-16 * time.Minute)} {
		if check := k.verify(signer, date); check != SignatureCheckVerified {
			t.Errorf("%v: %v", date, check)
		}
	}
	if k.fetches() != 1 {
		t.Errorf("%d fetches", k.fetches())
	}
}

// .NET VerifySignature_AtTheNewestEndLessTolerance_FetchesOnce.
func TestVerifySignature_AtTheNewestEndLessTheToleranceFetchesOnce(t *testing.T) {
	t0, t1 := didTestFirstStart, didTestFirstStart.Add(7*clientDay)
	earlier, signer, next := didTestNewSigner(t), didTestNewSigner(t), didTestNewSigner(t)
	k := newClientKeys(t, nil, t1.Add(-20*time.Minute))
	k.cloud.queue("id/key",
		clientReply(200, mustJSON([]map[string]string{
			{"startsAt": clientISO(t0.Add(-7 * clientDay)), "endsAt": clientISO(t0), "publicKey": earlier.pem},
			{"startsAt": clientISO(t0), "endsAt": clientISO(t1), "publicKey": signer.pem},
		})),
		clientReply(200, mustJSON([]map[string]string{
			{"startsAt": clientISO(t0), "endsAt": clientISO(t1), "publicKey": signer.pem},
			{"startsAt": clientISO(t1), "endsAt": clientISO(t1.Add(7 * clientDay)), "publicKey": next.pem},
		})))
	k.keys()
	k.clock.set(t1.Add(-10 * time.Minute))
	if check := k.verify(signer, t1.Add(-15*time.Minute)); check != SignatureCheckVerified {
		t.Errorf("held key: %v", check)
	}
	if k.fetches() != 2 {
		t.Errorf("%d fetches", k.fetches())
	}
	if check := k.verify(next, t1.Add(-15*time.Minute)); check != SignatureCheckVerified {
		t.Errorf("next key at the boundary: %v", check)
	}
	k.clock.set(t1.Add(2 * time.Hour))
	if check := k.verify(next, t1.Add(time.Hour)); check != SignatureCheckVerified {
		t.Errorf("next key: %v", check)
	}
	if k.fetches() != 2 {
		t.Errorf("%d fetches", k.fetches())
	}
	all := k.cloud.all()
	if all[1].Path != "/api/v4/id/key/"+clientResource {
		t.Errorf("path = %q", all[1].Path)
	}
	if since, ok := all[1].since(t); !ok || !since.Equal(t0) {
		t.Errorf("asked from %v %v", since, ok)
	}
	if got := clientStarts(k.keys()); !clientSameTimes(got, []time.Time{t0.Add(-7 * clientDay), t0, t1}) {
		t.Errorf("starts = %v", got)
	}
}

// ---------------------------------------------------------------------
// Key selection
// ---------------------------------------------------------------------

// Python KeySelectionTests.test_key_in_force_is_the_latest_start_on_or_before_the_date.
func TestPublicKeyFor_TheKeyInForceIsTheLatestStartOnOrBeforeTheDate(t *testing.T) {
	k := newClientKeyList(t)
	for _, date := range []time.Time{k.schedule.start(2).Add(3 * clientDay), k.schedule.start(2)} {
		key, ok := k.keyFor(didTestID(t, k.schedule.signer(2), date))
		if !ok || !key.StartsAt.Equal(k.schedule.start(2)) {
			t.Errorf("%v: key %v %v", date, key.StartsAt, ok)
		}
	}
}

// Python KeySelectionTests neighbor tests, .NET VerifySignature_TriesTheNeighbourAtABoundary.
func TestVerifySignature_TriesTheNeighborOnlyWithinTheTolerance(t *testing.T) {
	k := newClientKeyList(t)
	ctx := context.Background()
	for _, tc := range []struct {
		signer int
		date   time.Time
		want   bool
	}{
		{1, k.schedule.start(2).Add(time.Minute), true},
		{2, k.schedule.start(2).Add(time.Minute), true},
		{1, k.schedule.start(2).Add(time.Hour), false},
		{2, k.schedule.start(2).Add(time.Hour), true},
		{2, k.schedule.start(2).Add(-time.Minute), true},
		{1, k.schedule.start(2).Add(-time.Minute), true},
		{2, k.schedule.start(2).Add(-time.Hour), false},
	} {
		ok, err := k.c.VerifySignature(ctx, didTestID(t, k.schedule.signer(tc.signer), tc.date))
		if err != nil || ok != tc.want {
			t.Errorf("key %d at %v: %v, %v", tc.signer, tc.date, ok, err)
		}
	}
}

// .NET VerifySignature_TriesTheNeighbourAtABoundary (request count).
func TestVerifySignature_ANeighborFailureFetchesOnceMore(t *testing.T) {
	t0, t1 := didTestFirstStart, didTestFirstStart.Add(7*clientDay)
	signer := didTestNewSigner(t)
	keys := mustJSON([]map[string]string{
		{"startsAt": clientISO(t0), "publicKey": signer.pem},
		{"startsAt": clientISO(t1), "publicKey": didTestNewSigner(t).pem},
		{"startsAt": clientISO(t1.Add(7 * clientDay)), "publicKey": "pem2"},
	})
	k := newClientKeys(t, nil, t0.Add(clientDay))
	k.cloud.reply("id/key", http.StatusOK, keys)
	if ok, _ := k.c.VerifySignature(context.Background(), didTestID(t, signer, t1.Add(time.Minute))); !ok {
		t.Error("the earlier neighbor was not tried")
	}
	if ok, _ := k.c.VerifySignature(context.Background(), didTestID(t, signer, t1.Add(time.Hour))); ok {
		t.Error("the earlier key verified beyond the tolerance")
	}
	if k.fetches() != 2 {
		t.Errorf("%d fetches", k.fetches())
	}
}

// Python test_no_candidate_before_the_schedule, test_no_key_for_the_date_is_not_reported_as_a_bad_signature, .NET VerifySignature_NoKeyCoversTheDate, VerifySignature_NoKeyForDate_IsNotInvalid.
func TestVerifySignature_NoKeyForTheDateIsNotABadSignature(t *testing.T) {
	k := newClientKeyList(t)
	for _, date := range []time.Time{k.schedule.start(0).Add(-time.Hour), k.schedule.start(0).Add(-30 * clientDay)} {
		if check := k.verify(k.schedule.signer(0), date); check != SignatureCheckNoKeyForDate {
			t.Errorf("%v: %v", date, check)
		}
	}
	if k.fetches() != 1 {
		t.Errorf("%d fetches", k.fetches())
	}
}

// Python test_key_from_a_much_earlier_period_is_never_tried.
func TestVerifySignature_AKeyFromAMuchEarlierPeriodIsNeverTried(t *testing.T) {
	k := newClientKeyList(t)
	if check := k.verify(k.schedule.signer(0), k.schedule.start(3).Add(2*clientDay)); check != SignatureCheckInvalid {
		t.Errorf("check = %v", check)
	}
}

// .NET InForceAt_NewestStartOnOrBefore, InForceAt_NotAtOrAfterItsEnd.
func TestInForceAt_IsTheNewestStartOnOrBeforeUnlessEnded(t *testing.T) {
	t0, t1 := didTestFirstStart, didTestFirstStart.Add(7*clientDay)
	keys := []PublicKey{{StartsAt: t0, PEM: "pem0"}, {StartsAt: t1, PEM: "pem1"}}
	for _, tc := range []struct {
		at   time.Time
		want string
	}{
		{t0, "pem0"}, {t0.Add(3 * clientDay), "pem0"}, {t1, "pem1"},
		{t1.Add(300 * clientDay), "pem1"}, {t0.Add(-time.Minute), ""},
	} {
		k, ok := inForceAt(keys, tc.at)
		if k.PEM != tc.want || ok != (tc.want != "") {
			t.Errorf("%v: %q %v", tc.at, k.PEM, ok)
		}
	}
	ended := []PublicKey{{StartsAt: t0, EndsAt: t1, PEM: "pem0"}}
	if k, ok := inForceAt(ended, t1.Add(-time.Nanosecond)); !ok || k.PEM != "pem0" {
		t.Error("the key was not in force just before its end")
	}
	if _, ok := inForceAt(ended, t1); ok {
		t.Error("the key was in force at its end")
	}
	// Just after its end the key is still tried as the neighbor, and
	// beyond the boundary tolerance nothing is.
	if c := candidatesFor(ended, t1.Add(time.Minute)); len(c) != 1 || c[0].PEM != "pem0" {
		t.Errorf("candidates just after the end = %v", c)
	}
	if c := candidatesFor(ended, t1.Add(time.Hour)); len(c) != 0 {
		t.Errorf("candidates an hour after the end = %v", c)
	}
}

// .NET Candidates_InsidePeriod_OnlyTheKeyInForce, Candidates_JustAfterBoundary_AddsEarlierNeighbour, Candidates_JustBeforeBoundary_AddsLaterNeighbour, Candidates_OutsideTolerance_OnlyTheKeyInForce, Candidates_BeforeSchedule_NoneBeyondTolerance, Candidates_ExtremeDates_DoNotThrow.
func TestCandidatesFor_AreTheKeyInForceThenItsNeighbors(t *testing.T) {
	t0, t1 := didTestFirstStart, didTestFirstStart.Add(7*clientDay)
	keys := []PublicKey{{StartsAt: t0, PEM: "pem0"}, {StartsAt: t1, PEM: "pem1"}}
	for _, tc := range []struct {
		at   time.Time
		want string
	}{
		{t0.Add(3 * clientDay), "pem0"},
		{t1.Add(time.Minute), "pem1 pem0"},
		{t1.Add(-time.Minute), "pem0 pem1"},
		{t1.Add(time.Hour), "pem1"},
		{t1.Add(-time.Hour), "pem0"},
		{t0.Add(-time.Hour), ""},
		{t0.Add(-time.Minute), "pem0"},
		{time.Time{}, ""},
		{time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC), "pem1"},
	} {
		var pems []string
		for _, c := range candidatesFor(keys, tc.at) {
			pems = append(pems, c.PEM)
		}
		if got := strings.Join(pems, " "); got != tc.want {
			t.Errorf("%v: %q, want %q", tc.at, got, tc.want)
		}
	}
}

// ---------------------------------------------------------------------
// Offline verification
// ---------------------------------------------------------------------

// Python OfflineVerificationTests, .NET VerifySignature_TrueWithTheSigningKey, VerifySignature_TrueForPayloadLongerThanBase, VerifySignature_TrueForRandomTypeAtItsOwnBase.
func TestVerifySignature_VerifiesEachPayloadAndDomainWithTheRealKey(t *testing.T) {
	k := newClientKeyList(t)
	signer, date := k.schedule.signer(1), k.schedule.start(1).Add(2*clientDay)
	for _, tc := range []struct {
		name    string
		payload []byte
		domain  string
	}{
		{"probabilistic", didTestProbabilisticPayload(), didTestDomain},
		{"random", didTestRandomPayload(), didTestDomain},
		{"context", didTestContextPayload(), didTestDomain},
		{"far longer", append(didTestContextPayload(), make([]byte, 200)...), didTestDomain},
		{"long domain", didTestContextPayload(), "identifiers." + strings.Repeat("a", 120) + ".example"},
	} {
		id := didTestIDWith(t, signer, date, tc.payload, 3, tc.domain)
		if check := k.check(id); check != SignatureCheckVerified {
			t.Errorf("%s: %v", tc.name, check)
		}
		if ok, err := k.c.VerifySignature(context.Background(), id); !ok || err != nil {
			t.Errorf("%s: VerifySignature = %v, %v", tc.name, ok, err)
		}
	}
	if k.fetches() != 1 {
		t.Errorf("%d fetches", k.fetches())
	}
}

// Python test_false_with_the_wrong_key.
func TestVerifySignature_IsInvalidWithTheWrongKey(t *testing.T) {
	k := newClientKeyList(t)
	if check := k.verify(didTestNewSigner(t), k.schedule.start(1).Add(2*clientDay)); check != SignatureCheckInvalid {
		t.Errorf("check = %v", check)
	}
}

// Python test_false_for_version_2, .NET VerifySignature_FalseForVersion2.
func TestVerifySignature_RefusesVersion2WithNoRequest(t *testing.T) {
	k := newClientKeyList(t)
	id := didTestIDWith(t, k.schedule.signer(1), k.schedule.start(1).Add(2*clientDay),
		didTestProbabilisticPayload(), 2, didTestDomain)
	if check := k.check(id); check != SignatureCheckUnsupportedVersion {
		t.Errorf("check = %v", check)
	}
	if ok, err := k.c.VerifySignature(context.Background(), id); ok || err != nil {
		t.Errorf("VerifySignature = %v, %v", ok, err)
	}
	if k.fetches() != 0 {
		t.Errorf("%d fetches", k.fetches())
	}
}

// Python test_tampered_signature_parses_then_verifies_as_signature, .NET VerifySignature_AlteredSignature_IsInvalidNotAnError.
func TestVerifySignature_AnAlteredSignatureIsInvalidNotAnError(t *testing.T) {
	k := newClientKeyList(t)
	b := didTestEnvelope(t, k.schedule.signer(1), 3, didTestDomain,
		k.schedule.start(1).Add(2*clientDay), didTestProbabilisticPayload())
	b[len(b)-1] ^= 0xFF
	if check := k.check(didTestIDFrom(t, b)); check != SignatureCheckInvalid {
		t.Errorf("check = %v", check)
	}
}

// Python test_key_fetch_failure_is_an_error_not_a_verdict, .NET VerifySignature_KeyFetchFails_IsAnErrorNotInvalid.
func TestVerifySignature_AKeyFetchFailureIsAnErrorNotAVerdict(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer clientAnswer
		status int
	}{
		{"hang up", clientHangUp(), 0},
		{"500", clientReply(500, "boom"), 500},
		{"503", clientReply(503, "down"), 503},
	} {
		k := newClientKeys(t, nil, didTestFirstStart)
		k.cloud.answer("id/key", tc.answer)
		id := didTestID(t, didTestNewSigner(t), didTestFirstStart.Add(clientDay))
		check, err := k.c.VerifySignatureDetailed(context.Background(), id)
		if err == nil || check == SignatureCheckVerified {
			t.Errorf("%s: %v, %v", tc.name, check, err)
		}
		if tc.status != 0 {
			if ce := clientErrorOf(t, err); ce.StatusCode != tc.status || !errors.Is(err, ErrResponse) {
				t.Errorf("%s: got %+v", tc.name, *ce)
			}
		}
	}
}

// .NET SignatureCheck names, spec: What a package exposes.
func TestSignatureCheck_Names(t *testing.T) {
	for check, name := range map[SignatureCheck]string{
		SignatureCheckVerified: "Verified", SignatureCheckInvalid: "Invalid",
		SignatureCheckNoKeyForDate: "NoKeyForDate", SignatureCheckUnsupportedVersion: "UnsupportedVersion",
	} {
		if check.String() != name {
			t.Errorf("String() = %q, want %q", check.String(), name)
		}
	}
}

// ---------------------------------------------------------------------
// Concurrent calls
// ---------------------------------------------------------------------

// clientInFlight runs the first call, and once its request has reached the
// stand-in cloud, which holds it, starts the second, so the second call is
// made while the first fetch is in flight. The held request is then
// answered, and both calls are waited for.
func clientInFlight(started <-chan struct{}, release chan<- struct{}, first, second func()) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		first()
	}()
	<-started
	go func() {
		defer wg.Done()
		second()
	}()
	// Long enough for the second call to reach the lock the first holds.
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
}

// Python test_two_concurrent_key_list_requests_make_one_http_call.
func TestPublicKeys_ConcurrentCallsMakeOneRequest(t *testing.T) {
	schedule := newClientSchedule(t, 4, false)
	k := newClientKeys(t, schedule, schedule.start(1))
	started, release := make(chan struct{}, 4), make(chan struct{})
	k.cloud.answer("id/key", clientHeld(started, release, schedule.answer()))
	var first, second []PublicKey
	var errs [2]error
	clientInFlight(started, release,
		func() { first, errs[0] = k.c.PublicKeys(context.Background()) },
		func() { second, errs[1] = k.c.PublicKeys(context.Background()) })
	if errs[0] != nil || errs[1] != nil {
		t.Fatal(errs)
	}
	if k.fetches() != 1 || len(first) != 4 || len(second) != 4 {
		t.Errorf("%d fetches, %d and %d keys", k.fetches(), len(first), len(second))
	}
}

// Python test_concurrent_selections_past_the_newest_start_share_one_fetch.
func TestPublicKeyFor_ConcurrentLookupsPastTheNewestStartShareOneFetch(t *testing.T) {
	schedule := newClientSchedule(t, 4, false)
	k := newClientKeys(t, schedule, schedule.start(1))
	started, release := make(chan struct{}, 4), make(chan struct{})
	k.cloud.answer("id/key", clientHeld(started, release, schedule.answer()))
	id := didTestID(t, schedule.signer(3), schedule.start(3).Add(clientDay))
	var keys [2]PublicKey
	clientInFlight(started, release,
		func() { keys[0], _, _ = k.c.PublicKeyFor(context.Background(), id) },
		func() { keys[1], _, _ = k.c.PublicKeyFor(context.Background(), id) })
	if k.fetches() != 1 {
		t.Errorf("%d fetches, want 1", k.fetches())
	}
	if !keys[0].StartsAt.Equal(schedule.start(3)) || keys[0] != keys[1] {
		t.Errorf("keys = %v", keys)
	}
}

// Python ConcurrentRefetchTests.test_lookups_past_the_coverage_share_one_fetch, .NET VerifySignature_CallersAtTheEnd_ShareOneFetch.
func TestVerifySignature_ConcurrentLookupsPastTheCoverageShareOneFetch(t *testing.T) {
	k := newClientCoverage(t)
	k.keys()
	k.clock.advance(2 * time.Minute)
	started, release := make(chan struct{}, 4), make(chan struct{})
	k.cloud.answer("id/key", clientHeld(started, release, k.schedule.answer()))
	index := k.schedule.publishNext()
	id := didTestID(t, k.schedule.signer(index), k.schedule.start(index).Add(time.Hour))
	var checks [2]SignatureCheck
	clientInFlight(started, release,
		func() { checks[0], _ = k.c.VerifySignatureDetailed(context.Background(), id) },
		func() { checks[1], _ = k.c.VerifySignatureDetailed(context.Background(), id) })
	if k.fetches() != 2 {
		t.Errorf("%d fetches, want 2", k.fetches())
	}
	if checks[0] != SignatureCheckVerified || checks[1] != SignatureCheckVerified {
		t.Errorf("checks = %v", checks)
	}
}

// Python ConcurrentRefetchTests.test_signature_failures_share_one_fetch_and_its_answer.
func TestVerifySignature_ConcurrentSignatureFailuresShareOneFetch(t *testing.T) {
	k := newClientCoverage(t)
	k.keys()
	replacedAt := k.clock.Now().Add(time.Hour)
	index := k.schedule.replace(3, replacedAt)
	k.clock.advance(3 * time.Hour)
	started, release := make(chan struct{}, 4), make(chan struct{})
	k.cloud.answer("id/key", clientHeld(started, release, k.schedule.answer()))
	id := didTestID(t, k.schedule.signer(index), replacedAt.Add(time.Hour))
	var checks [2]SignatureCheck
	clientInFlight(started, release,
		func() { checks[0], _ = k.c.VerifySignatureDetailed(context.Background(), id) },
		func() { checks[1], _ = k.c.VerifySignatureDetailed(context.Background(), id) })
	if k.fetches() != 2 {
		t.Errorf("%d fetches, want 2", k.fetches())
	}
	if checks[0] != SignatureCheckVerified || checks[1] != SignatureCheckVerified {
		t.Errorf("checks = %v", checks)
	}
}
