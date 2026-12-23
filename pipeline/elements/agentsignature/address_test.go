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
	"net/netip"
	"strings"
	"testing"
	"time"
)

// refusedLog is what the Element logs for a key directory at an address it
// does not connect to.
const refusedLog = "could not be read because the address may not be fetched"

// refusedOrigins are agents written as IP addresses the Element does not
// connect to, by the block each comes from.
var refusedOrigins = map[string]string{
	"0.0.0.0/8":                 "https://0.1.2.3",
	"198.18.0.0/15":             "https://198.19.255.1",
	"224.0.0.0/4":               "https://224.0.0.1",
	"224.0.0.0/4 at its top":    "https://239.255.255.250",
	"ff00::/8":                  "https://[ff02::1]",
	"ff00::/8 global scope":     "https://[ff0e::1]",
	"127.0.0.0/8":               "https://127.0.0.1",
	"::1/128":                   "https://[::1]",
	"10.0.0.0/8":                "https://10.1.2.3",
	"172.16.0.0/12":             "https://172.31.0.1",
	"192.168.0.0/16":            "https://192.168.1.1",
	"100.64.0.0/10":             "https://100.64.0.1",
	"169.254.0.0/16":            "https://169.254.169.254",
	"fe80::/10":                 "https://[fe80::1]",
	"fc00::/7":                  "https://[fd00::1]",
	"192.0.0.0/24":              "https://192.0.0.1",
	"192.0.2.0/24":              "https://192.0.2.1",
	"240.0.0.0/4":               "https://240.0.0.1",
	"255.255.255.255/32":        "https://255.255.255.255",
	"2001:db8::/32":             "https://[2001:db8::1]",
	"::ffff:0:0/96 private":     "https://[::ffff:10.0.0.1]",
	"::ffff:0:0/96 loopback":    "https://[::ffff:127.0.0.1]",
	"::/96 private":             "https://[::10.0.0.1]",
	"64:ff9b::/96 loopback":     "https://[64:ff9b::7f00:1]",
	"64:ff9b::/96 private":      "https://[64:ff9b::a00:1]",
	"64:ff9b::/96 link local":   "https://[64:ff9b::a9fe:a9fe]",
	"64:ff9b:1::/48 private":    "https://[64:ff9b:1:a00:0:100::]",
	"2002::/16 loopback":        "https://[2002:7f00:1::1]",
	"2002::/16 private":         "https://[2002:c0a8:101::1]",
	"2002::/16 benchmarking":    "https://[2002:c612:1::1]",
	"2001::/32 under 2001::/23": "https://[2001:0:4136:e378::1]",
}

// processSignedBy processes a request signed by an agent at origin,
// whose directory the client serves, and gives the Element Data and the
// log.
func processSignedBy(t *testing.T, origin string) (*Data, *harness) {
	t.Helper()
	transport := newFakeTransport().with(origin+DirectoryPath,
		directoryResponse(testDirectory("")))
	h := newHarness(t, transport, func(b *Builder) *Builder {
		return b.SetWaitBudget(2 * time.Second)
	})
	s := newSigner()
	s.agent = origin
	return h.process(t, s.signRequest().evidence("header")), h
}

// A key directory whose address is written as an IP address in a block the
// IANA special-purpose registries mark as not globally reachable, or in a
// multicast block, is not fetched. The request reports Unverified with the
// reason DirectoryUnavailable, and the log says the address may not be
// fetched.
func TestADirectoryWrittenAsARefusedAddressIsNotFetched(t *testing.T) {
	for block, origin := range refusedOrigins {
		t.Run(block, func(t *testing.T) {
			d, h := processSignedBy(t, origin)
			wantOutcome(t, d, StatusUnverified, ReasonDirectoryUnavailable)
			if got := h.transport.count(origin + DirectoryPath); got != 0 {
				t.Errorf("%s was fetched %d times", origin, got)
			}
			if !strings.Contains(h.log.String(), refusedLog) {
				t.Errorf("the log does not say the address may not be fetched:\n%s", h.log)
			}
		})
	}
}

// A key directory written as a globally reachable IP address is fetched and
// verifies, including an IPv6 address that carries a globally reachable
// IPv4 address, and a block the registries mark reachable inside a larger
// block they do not.
func TestADirectoryWrittenAsAGloballyReachableAddressIsFetched(t *testing.T) {
	for _, origin := range []string{"https://8.8.8.8", "https://[2001:4860:4860::8888]",
		"https://[64:ff9b::808:808]", "https://192.0.0.9", "https://[2001:3::1]"} {
		t.Run(origin, func(t *testing.T) {
			d, h := processSignedBy(t, origin)
			wantOutcome(t, d, StatusVerified, ReasonVerified)
			if got := h.transport.count(origin + DirectoryPath); got != 1 {
				t.Errorf("%s was fetched %d times, want once", origin, got)
			}
		})
	}
}

// The IPv4 address an IPv6 address carries is read from where each form
// puts it.
func TestTheCarriedIPv4AddressIsRead(t *testing.T) {
	for v6, v4 := range map[string]string{
		"::ffff:10.1.2.3":         "10.1.2.3",
		"::10.1.2.3":              "10.1.2.3",
		"64:ff9b::a01:203":        "10.1.2.3",
		"64:ff9b:1:a01:2:300::":   "10.1.2.3",
		"2002:a01:203:1:2:3:4:5":  "10.1.2.3",
		"2002:808:808::":          "8.8.8.8",
		"64:ff9b::808:808":        "8.8.8.8",
		"64:ff9b:1:808:8:800:0:0": "8.8.8.8",
	} {
		got, ok := carriedIPv4(netip.MustParseAddr(v6))
		if !ok || got != netip.MustParseAddr(v4) {
			t.Errorf("%s carries %v %v, want %s", v6, got, ok, v4)
		}
	}
	for _, v6 := range []string{"2001:4860:4860::8888", "fe80::1", "10.1.2.3"} {
		if got, ok := carriedIPv4(netip.MustParseAddr(v6)); ok {
			t.Errorf("%s carries %v, want none", v6, got)
		}
	}
}
