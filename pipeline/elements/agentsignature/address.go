/* *********************************************************************
 * This Original Work is copyright of 51 Degrees Mobile Experts Limited.
 * Copyright 2027 51 Degrees Mobile Experts Limited, Davidson House,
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
	"context"
	"errors"
	"net"
	"net/netip"
	"time"
)

// errRefusedAddress is the error of a fetch whose address the Element does
// not connect to.
var errRefusedAddress = errors.New("the address may not be fetched")

// notGloballyReachable holds every block the IANA IPv4 and IPv6
// Special-Purpose Address Registries mark False in the Globally Reachable
// column, with the blocks marked N/A, or left blank, read as False too.
// RFC 6890 sections 2.2.2 and 2.2.3 hold the two registries' entries, and
// RFC 8190 section 2.1 defines globally reachable. The versions used are the
// IPv4 registry updated 2026-12-08 and the IPv6 registry updated 2025-10-09.
// https://www.iana.org/assignments/iana-ipv4-special-registry/
// https://www.iana.org/assignments/iana-ipv6-special-registry/
var notGloballyReachable = prefixes(
	"0.0.0.0/8",
	"0.0.0.0/32",
	"10.0.0.0/8",
	"100.64.0.0/10",
	"127.0.0.0/8",
	"169.254.0.0/16",
	"172.16.0.0/12",
	"192.0.0.0/24",
	"192.0.0.0/29",
	"192.0.0.8/32",
	"192.0.0.170/32",
	"192.0.0.171/32",
	"192.0.2.0/24",
	"192.88.99.0/24",
	"192.88.99.2/32",
	"192.168.0.0/16",
	"198.18.0.0/15",
	"198.51.100.0/24",
	"203.0.113.0/24",
	"240.0.0.0/4",
	"255.255.255.255/32",
	"::1/128",
	"::/128",
	"::ffff:0:0/96",
	"64:ff9b:1::/48",
	"100::/64",
	"100:0:0:1::/64",
	"2001::/23",
	"2001::/32",
	"2001:2::/48",
	"2001:10::/28",
	"2001:db8::/32",
	"2002::/16",
	"3fff::/20",
	"5f00::/16",
	"fc00::/7",
	"fe80::/10",
)

// globallyReachableWithin holds the blocks the same registries mark True
// that lie inside a block above. The registries say those larger blocks
// hold no usable address except by a more specific entry, so these stay
// reachable.
var globallyReachableWithin = prefixes(
	"192.0.0.9/32",
	"192.0.0.10/32",
	"2001:1::1/128",
	"2001:1::2/128",
	"2001:1::3/128",
	"2001:3::/32",
	"2001:4:112::/48",
	"2001:20::/28",
	"2001:30::/28",
)

// multicast holds the IPv4 and IPv6 multicast blocks.
var multicast = prefixes("224.0.0.0/4", "ff00::/8")

// siteLocal holds the IPv6 site-local block, which RFC 3879 section 4
// deprecates and the registries do not list.
var siteLocal = prefixes("fec0::/10")

// The IPv6 blocks whose addresses carry an IPv4 address.
var (
	ipv4Compatible = netip.MustParsePrefix("::/96")
	nat64Wellknown = netip.MustParsePrefix("64:ff9b::/96")
	nat64Local     = netip.MustParsePrefix("64:ff9b:1::/48")
	sixToFour      = netip.MustParsePrefix("2002::/16")
)

func prefixes(blocks ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(blocks))
	for i, block := range blocks {
		out[i] = netip.MustParsePrefix(block)
	}
	return out
}

func inAny(blocks []netip.Prefix, a netip.Addr) bool {
	for _, block := range blocks {
		if block.Contains(a) {
			return true
		}
	}
	return false
}

// refusedAddress reports whether the Element does not connect to a. That is
// a multicast or site-local address, or one the registries mark as not
// globally reachable. An IPv6 address that carries an IPv4 address is
// refused where the IPv4 address it carries is refused as well.
func refusedAddress(a netip.Addr) bool {
	a = a.WithZone("")
	if !a.IsValid() || inAny(multicast, a) || inAny(siteLocal, a) ||
		(inAny(notGloballyReachable, a) && !inAny(globallyReachableWithin, a)) {
		return true
	}
	if v4, ok := carriedIPv4(a); ok {
		return refusedAddress(v4)
	}
	return false
}

// carriedIPv4 gives the IPv4 address an IPv6 address carries, being an
// IPv4-mapped or IPv4-compatible address (RFC 4291 section 2.5.5), a NAT64
// address (RFC 6052 section 2.2) or a 6to4 address (RFC 3056 section 2).
func carriedIPv4(a netip.Addr) (netip.Addr, bool) {
	if !a.Is6() {
		return netip.Addr{}, false
	}
	b := a.As16()
	switch {
	case a.Is4In6(), ipv4Compatible.Contains(a), nat64Wellknown.Contains(a):
		return netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}), true
	case nat64Local.Contains(a):
		// A /48 prefix puts the first two octets in bits 48 to 63, and the
		// last two after the eight reserved bits 64 to 71.
		return netip.AddrFrom4([4]byte{b[6], b[7], b[9], b[10]}), true
	case sixToFour.Contains(a):
		return netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]}), true
	}
	return netip.Addr{}, false
}

// lookupFunc resolves a host name to its addresses.
type lookupFunc func(ctx context.Context, network, host string) ([]netip.Addr, error)

// boundedLookup resolves names with the system's resolver, for no more than a
// set number of names at once, each counted until the resolver returns. Go's own
// resolver resolves any others.
type boundedLookup struct {
	system, direct lookupFunc
	running        chan struct{}
}

func newBoundedLookup(system, direct lookupFunc) *boundedLookup {
	return &boundedLookup{system: system, direct: direct,
		running: make(chan struct{}, maximumSystemLookups)}
}

func (b *boundedLookup) lookup(ctx context.Context, network, host string) ([]netip.Addr, error) {
	select {
	case b.running <- struct{}{}:
	default:
		return b.direct(ctx, network, host)
	}
	type outcome struct {
		addresses []netip.Addr
		err       error
	}
	found := make(chan outcome, 1)
	go func() {
		defer func() { <-b.running }()
		addresses, err := b.system(context.WithoutCancel(ctx), network, host)
		found <- outcome{addresses, err}
	}()
	select {
	case o := <-found:
		return o.addresses, o.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// dialFunc connects to an address written as an IP address and a port.
type dialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// checkedDialer connects the Element's own client. It resolves the host
// itself, checks every address it gets, and connects only to an address that
// passed, so the address connected to is always one that was checked.
type checkedDialer struct {
	lookup lookupFunc
	dial   dialFunc
}

func newCheckedDialer(lookup lookupFunc, dial dialFunc) *checkedDialer {
	if lookup == nil {
		lookup = newBoundedLookup(net.DefaultResolver.LookupNetIP,
			(&net.Resolver{PreferGo: true}).LookupNetIP).lookup
	}
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	return &checkedDialer{lookup: lookup, dial: dial}
}

// DialContext connects to the first address of the host that passes the
// checks and answers. It gives errRefusedAddress where none passes.
func (d *checkedDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	var candidates []netip.Addr
	if a, err := netip.ParseAddr(host); err == nil {
		candidates = []netip.Addr{a}
	} else {
		resolved, err := d.lookup(ctx, lookupNetwork(network), host)
		if err != nil {
			return nil, err
		}
		// The resolver can give an IPv4 address in its IPv4-mapped form, as
		// it does for one read from the hosts file, so each is checked and
		// dialed as the IPv4 address it is.
		for _, a := range resolved {
			candidates = append(candidates, a.Unmap())
		}
	}
	var passed []netip.Addr
	for _, a := range candidates {
		if !refusedAddress(a) {
			passed = append(passed, a)
		}
	}
	failure := errRefusedAddress
	for i, a := range passed {
		conn, err := d.dialShare(ctx, network, net.JoinHostPort(a.String(), port), len(passed)-i)
		if err == nil {
			return conn, nil
		}
		failure = err
	}
	return nil, failure
}

// dialShare dials one address with an equal share of the time left among the
// addresses still to try, as Go's own dialer does, so an address that never
// answers leaves time for the next.
func (d *checkedDialer) dialShare(ctx context.Context, network, address string, remaining int) (net.Conn, error) {
	deadline, ok := ctx.Deadline()
	if !ok || remaining <= 1 {
		return d.dial(ctx, network, address)
	}
	share, cancel := context.WithTimeout(ctx, time.Until(deadline)/time.Duration(remaining))
	defer cancel()
	return d.dial(share, network, address)
}

// lookupNetwork gives the network to resolve a name in for a dial network.
func lookupNetwork(network string) string {
	switch network {
	case "tcp4", "udp4":
		return "ip4"
	case "tcp6", "udp6":
		return "ip6"
	}
	return "ip"
}
