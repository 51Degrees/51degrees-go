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
	"bytes"
	"encoding/base64"
	"fmt"
	"time"
)

// ExampleFodID_MatchKey shows why 51Dids are compared by Match Key and never
// by envelope. The same payload is issued twice, five minutes apart, as the
// remote server would issue it for the same inputs. The envelopes differ,
// because the date and the signature change on every call, and the Match
// Keys are equal. It runs offline with a key made for the example.
func ExampleFodID_MatchKey() {
	issuer, err := newFactory()
	if err != nil {
		panic(err)
	}
	first := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	var ids []*FodID
	for _, date := range []time.Time{first, first.Add(5 * time.Minute)} {
		envelope, err := issuer.envelope(canonicalPayload(), date, testDomain)
		if err != nil {
			panic(err)
		}
		id, err := FromBase64(base64.StdEncoding.EncodeToString(envelope))
		if err != nil {
			panic(err)
		}
		ids = append(ids, id)
	}
	a, b := ids[0], ids[1]

	fmt.Println("dates:", a.Date().Format(time.RFC3339), b.Date().Format(time.RFC3339))
	fmt.Println("same envelope:", a.AsBase64() == b.AsBase64())
	fmt.Println("same match key:", bytes.Equal(a.MatchKey(), b.MatchKey()))
	// Output:
	// dates: 2026-01-01T00:00:00Z 2026-01-01T00:05:00Z
	// same envelope: false
	// same match key: true
}
