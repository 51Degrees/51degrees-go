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
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"time"
)

// KeyListMaxAge is how old the cached key list may be before it is fetched
// again, whole. A key may be replaced before its end, and the Client picks
// up the replacement on the first signature failure or at this refresh, so
// this also bounds how long a replaced key is trusted offline.
const KeyListMaxAge = 24 * time.Hour

// boundaryTolerance is how near a key's start or end an identifier's date
// may be for the neighboring key to be tried as well.
const boundaryTolerance = 15 * time.Minute

// refetchInterval is the shortest time between two fetches made for a date
// the keys held do not cover, or for a signature that failed with every key
// held, so that a forged date or signature cannot make every call reach the
// remote server.
const refetchInterval = time.Minute

// supportedEnvelopeVersion is the only envelope version the remote server
// signs.
const supportedEnvelopeVersion = 3

// PublicKey is a published signing key and the period it is in force.
type PublicKey struct {
	// StartsAt is when the key came, or comes, into force.
	StartsAt time.Time

	// EndsAt is when the key stops being in force, or the zero time where
	// the remote server sent no end, in which case it is in force until the
	// next key starts.
	EndsAt time.Time

	// PEM is the key in SPKI PEM form.
	PEM string
}

// SignatureCheck is the reason an offline signature check gave its answer.
type SignatureCheck int

const (
	// SignatureCheckVerified is a key that verified the signature.
	SignatureCheckVerified SignatureCheck = iota

	// SignatureCheckInvalid is every key that could have signed the
	// identifier tried, and none verified it.
	SignatureCheckInvalid

	// SignatureCheckNoKeyForDate is no published key in force at the
	// identifier's date.
	SignatureCheckNoKeyForDate

	// SignatureCheckUnsupportedVersion is an envelope version the remote
	// server does not sign.
	SignatureCheckUnsupportedVersion
)

// String returns the name of the reason, such as NoKeyForDate.
func (s SignatureCheck) String() string {
	switch s {
	case SignatureCheckVerified:
		return "Verified"
	case SignatureCheckInvalid:
		return "Invalid"
	case SignatureCheckNoKeyForDate:
		return "NoKeyForDate"
	case SignatureCheckUnsupportedVersion:
		return "UnsupportedVersion"
	default:
		return fmt.Sprintf("SignatureCheck(%d)", int(s))
	}
}

// PublicKeys returns the published signing keys, oldest first. They are
// fetched on first use and then held, and fetched again, whole, once
// KeyListMaxAge old. Each answer is merged into the keys held, so no key is
// dropped and 51Dids made long ago still verify.
func (c *Client) PublicKeys(ctx context.Context) ([]PublicKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	keys, err := c.currentKeys(ctx)
	if err != nil {
		return nil, err
	}
	return append([]PublicKey(nil), keys...), nil
}

// PublicKeyFor returns the key in force when the identifier was created,
// and false where no key held was in force then.
func (c *Client) PublicKeyFor(ctx context.Context, id *FodID) (PublicKey, bool, error) {
	if id == nil {
		return PublicKey{}, false, &ClientError{
			kind:    ErrInvalidArgument,
			Message: "a 51Did is required",
		}
	}
	keys, _, err := c.keysFor(ctx, id.Date())
	if err != nil {
		return PublicKey{}, false, err
	}
	k, ok := inForceAt(keys, id.Date())
	return k, ok, nil
}

// VerifySignature checks the identifier's signature offline against the
// published keys, as the remote server's own verify endpoint does. It
// reaches the remote server only where the key list needs fetching.
func (c *Client) VerifySignature(ctx context.Context, id *FodID) (bool, error) {
	check, err := c.VerifySignatureDetailed(ctx, id)
	return check == SignatureCheckVerified, err
}

// VerifySignatureDetailed is VerifySignature with the reason for the
// answer, so a caller can tell an identifier no key covers from one whose
// signature failed.
//
// The envelope version must be the one the remote server signs, and the
// signature must verify against the key in force at the identifier's date
// or, near a period boundary, the neighboring key. No earlier key is tried.
// Where every candidate fails, the keys are fetched again once, within the
// once a minute limit, because a key may be replaced before its end.
func (c *Client) VerifySignatureDetailed(ctx context.Context, id *FodID) (SignatureCheck, error) {
	if id == nil {
		return SignatureCheckInvalid, &ClientError{
			kind:    ErrInvalidArgument,
			Message: "a 51Did is required",
		}
	}
	if id.Version() != supportedEnvelopeVersion {
		return SignatureCheckUnsupportedVersion, nil
	}
	date := id.Date()
	keys, fetched, err := c.keysFor(ctx, date)
	if err != nil {
		return SignatureCheckInvalid, err
	}
	candidates := candidatesFor(keys, date)
	if len(candidates) == 0 {
		return SignatureCheckNoKeyForDate, nil
	}
	if verifiedByAny(id, candidates) {
		return SignatureCheckVerified, nil
	}
	if fetched {
		return SignatureCheckInvalid, nil
	}
	keys, err = c.keysAfterFailure(ctx, date)
	if err != nil {
		return SignatureCheckInvalid, err
	}
	if keys != nil {
		candidates = candidatesFor(keys, date)
		if len(candidates) == 0 {
			return SignatureCheckNoKeyForDate, nil
		}
		if verifiedByAny(id, candidates) {
			return SignatureCheckVerified, nil
		}
	}
	return SignatureCheckInvalid, nil
}

// currentKeys returns the keys held, fetching the whole list first where
// none is held or the list is stale. The caller holds the lock.
func (c *Client) currentKeys(ctx context.Context) ([]PublicKey, error) {
	if c.keys == nil || c.now().Sub(c.fetchedAt) > KeyListMaxAge {
		return c.refresh(ctx, nil)
	}
	return c.keys, nil
}

// keysFor returns the keys to choose from for the date, and whether they
// were fetched for this call. Where the date is near or past the end of
// what the keys held cover, the keys from the newest start held are fetched
// first, within the once a minute limit.
func (c *Client) keysFor(ctx context.Context, date time.Time) ([]PublicKey, bool, error) {
	// The count is read before waiting for the lock, so a fetch that
	// completes while this call waits counts as this call's own, and calls
	// waiting together share that one fetch.
	before := c.fetches.Load()
	c.mu.Lock()
	defer c.mu.Unlock()
	keys, err := c.currentKeys(ctx)
	if err != nil {
		return nil, false, err
	}
	if c.fetches.Load() == before && !covers(keys, date) && c.mayRefetch() {
		var since *time.Time
		if len(keys) > 0 {
			s := keys[len(keys)-1].StartsAt
			since = &s
		}
		if keys, err = c.refetch(ctx, since); err != nil {
			return nil, false, err
		}
	}
	return keys, c.fetches.Load() != before, nil
}

// keysAfterFailure returns the keys fetched again after a signature failed
// with every key that could have signed it, or nil where the once a minute
// limit stops the fetch.
func (c *Client) keysAfterFailure(ctx context.Context, date time.Time) ([]PublicKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.mayRefetch() {
		return nil, nil
	}
	return c.refetch(ctx, startedBy(c.keys, date))
}

// mayRefetch reports whether the once a minute limit allows a fetch. A
// clock set back is no reason to wait.
func (c *Client) mayRefetch() bool {
	if c.refetchedAt.IsZero() {
		return true
	}
	elapsed := c.now().Sub(c.refetchedAt)
	return elapsed < 0 || elapsed >= refetchInterval
}

// refetch fetches the keys from since, as a fetch the once a minute limit
// counts. The limit is measured from before the request, so a failed
// attempt counts as well.
func (c *Client) refetch(ctx context.Context, since *time.Time) ([]PublicKey, error) {
	c.refetchedAt = c.now()
	return c.refresh(ctx, since)
}

// refresh fetches the keys and merges them into the keys held. Only a fetch
// of the whole list restarts the list's age.
func (c *Client) refresh(ctx context.Context, since *time.Time) ([]PublicKey, error) {
	answer, err := c.fetchKeys(ctx, since)
	if err != nil {
		return nil, err
	}
	c.keys = merge(c.keys, answer)
	if since == nil {
		c.fetchedAt = c.now()
	}
	c.fetches.Add(1)
	return c.keys, nil
}

// fetchKeys reads id/key/{resource}, with the datetime parameter asking for
// only the keys that start at or after since, where it is given.
func (c *Client) fetchKeys(ctx context.Context, since *time.Time) ([]PublicKey, error) {
	address := c.endpoint + "id/key/" + url.PathEscape(c.resourceKey)
	if since != nil {
		address += "?datetime=" + url.QueryEscape(
			since.UTC().Format("2006-01-02T15:04:05.999999Z"))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	status, body, err := c.send(req)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, c.failure(ErrResponse, status, body, fmt.Sprintf(
			"Cloud service at '%s' returned status code '%d'",
			c.endpoint+"id/key", status), nil)
	}
	var entries []map[string]interface{}
	if err := json.Unmarshal([]byte(body), &entries); err != nil {
		return nil, c.failure(ErrResponse, status, body,
			"public keys answered with a body that is not a JSON array", nil)
	}
	keys := make([]PublicKey, 0, len(entries))
	for _, entry := range entries {
		k, ok := keyOf(entry)
		if !ok {
			text, _ := json.Marshal(entry)
			return nil, c.failure(ErrResponse, status, body, fmt.Sprintf(
				"public keys entry is not a key with a start, a publicKey "+
					"and an end after its start, where it has one: %s",
				text), nil)
		}
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		return keys[i].StartsAt.Before(keys[j].StartsAt)
	})
	return keys, nil
}

// keyOf reads a key list entry. The start is read from startsAt, and from
// created where there is no startsAt. The end is read from endsAt where it
// is present and not null.
func keyOf(entry map[string]interface{}) (PublicKey, bool) {
	start, ok := entry["startsAt"].(string)
	if !ok || start == "" {
		start, ok = entry["created"].(string)
	}
	pem, hasPEM := entry["publicKey"].(string)
	if !ok || !hasPEM {
		return PublicKey{}, false
	}
	startsAt, err := time.Parse(time.RFC3339Nano, start)
	if err != nil {
		return PublicKey{}, false
	}
	k := PublicKey{StartsAt: startsAt.UTC(), PEM: pem}
	if end, present := entry["endsAt"]; present && end != nil {
		text, ok := end.(string)
		if !ok {
			return PublicKey{}, false
		}
		endsAt, err := time.Parse(time.RFC3339Nano, text)
		if err != nil || !endsAt.After(startsAt) {
			return PublicKey{}, false
		}
		k.EndsAt = endsAt.UTC()
	}
	return k, true
}

// merge returns the keys held with an answer merged in by start, oldest
// first. An entry in the answer replaces the held entry with the same
// start, as it may carry an end the held copy lacks. No held entry is
// dropped.
func merge(held []PublicKey, answer []PublicKey) []PublicKey {
	byStart := make(map[int64]PublicKey, len(held)+len(answer))
	for _, k := range held {
		byStart[k.StartsAt.UnixNano()] = k
	}
	for _, k := range answer {
		byStart[k.StartsAt.UnixNano()] = k
	}
	merged := make([]PublicKey, 0, len(byStart))
	for _, k := range byStart {
		merged = append(merged, k)
	}
	sort.Slice(merged, func(i, j int) bool {
		return merged[i].StartsAt.Before(merged[j].StartsAt)
	})
	return merged
}

// covers reports whether the keys held, oldest first, answer the date
// without a fetch, being every date more than the tolerance before the
// newest key's end, or before its start where it has no end.
func covers(keys []PublicKey, date time.Time) bool {
	if len(keys) == 0 {
		return false
	}
	newest := keys[len(keys)-1]
	end := newest.EndsAt
	if end.IsZero() {
		end = newest.StartsAt
	}
	return date.Add(boundaryTolerance).Before(end)
}

// startedBy returns the start of the newest key that starts at or before
// the moment, or of the oldest key where none has, and nil where there are
// none.
func startedBy(keys []PublicKey, at time.Time) *time.Time {
	var best *time.Time
	for i := range keys {
		s := keys[i].StartsAt
		if !s.After(at) && (best == nil || s.After(*best)) {
			best = &s
		}
	}
	if best == nil && len(keys) > 0 {
		s := keys[0].StartsAt
		best = &s
	}
	return best
}

// inForceAt returns the key in force at the moment, being the newest whose
// start has passed, unless it has ended by then.
func inForceAt(keys []PublicKey, at time.Time) (PublicKey, bool) {
	var best PublicKey
	found := false
	for _, k := range keys {
		if k.StartsAt.After(at) {
			continue
		}
		if !found || k.StartsAt.After(best.StartsAt) {
			best, found = k, true
		}
	}
	if found && !best.EndsAt.IsZero() && !at.Before(best.EndsAt) {
		return PublicKey{}, false
	}
	return best, found
}

// candidatesFor returns the keys that may have signed something created at
// the moment, best first: the key in force, then the keys in force a
// tolerance earlier and later where those differ.
func candidatesFor(keys []PublicKey, at time.Time) []PublicKey {
	var candidates []PublicKey
	add := func(k PublicKey, ok bool) {
		if !ok {
			return
		}
		for _, c := range candidates {
			if c.StartsAt.Equal(k.StartsAt) {
				return
			}
		}
		candidates = append(candidates, k)
	}
	add(inForceAt(keys, at))
	add(inForceAt(keys, at.Add(-boundaryTolerance)))
	add(inForceAt(keys, at.Add(boundaryTolerance)))
	return candidates
}

func verifiedByAny(id *FodID, keys []PublicKey) bool {
	for _, k := range keys {
		if ok, err := id.Verify(k.PEM); err == nil && ok {
			return true
		}
	}
	return false
}
