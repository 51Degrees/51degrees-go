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
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/51Degrees/51degrees-go/pipeline/v4/core"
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
	"fec0::/10":                 "https://[fec0::1]",
	"fec0::/10 at its top":      "https://[feff::1]",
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
// multicast or site-local block, is not fetched. The request reports
// Unverified with the reason DirectoryUnavailable, and the log says the
// address may not be fetched.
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

// fakeNetwork resolves names from a table and records every lookup and
// every connection the Element's own client makes. connect, where it is set,
// makes the connection.
type fakeNetwork struct {
	mu      sync.Mutex
	names   map[string][]netip.Addr
	lookups []string
	dials   []string
	connect func(ctx context.Context) (net.Conn, error)
}

func (n *fakeNetwork) lookup(_ context.Context, _, host string) ([]netip.Addr, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.lookups = append(n.lookups, host)
	addrs, ok := n.names[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return addrs, nil
}

func (n *fakeNetwork) dial(ctx context.Context, _, address string) (net.Conn, error) {
	n.mu.Lock()
	n.dials = append(n.dials, address)
	n.mu.Unlock()
	if n.connect == nil {
		return nil, errors.New("the fake network makes no connection")
	}
	return n.connect(ctx)
}

func (n *fakeNetwork) recorded() (lookups, dials []string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.lookups...), append([]string(nil), n.dials...)
}

func addrs(values ...string) []netip.Addr {
	out := make([]netip.Addr, len(values))
	for i, v := range values {
		out[i] = netip.MustParseAddr(v)
	}
	return out
}

// newOwnClientHarness builds the harness with the Element's own client,
// resolving and connecting through network.
func newOwnClientHarness(t *testing.T, network *fakeNetwork, roots *x509.CertPool) *harness {
	t.Helper()
	log := &strings.Builder{}
	b := NewBuilder().setClock(func() time.Time { return testNow }).
		SetLogger(logTo(log)).SetWaitBudget(2*time.Second).
		setDialing(network.lookup, network.dial, roots)
	e, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	p, err := core.NewPipelineBuilder().SetLogger(logTo(log)).AddFlowElement(e).Build()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return &harness{pipeline: p, element: e, log: log}
}

// A key directory at a name that resolves only to addresses the Element
// does not connect to is not fetched, and no connection is made. The
// request reports Unverified with the reason DirectoryUnavailable, and the
// log says the address may not be fetched.
func TestADirectoryAtANameResolvingToARefusedAddressIsNotFetched(t *testing.T) {
	for name, resolved := range map[string][]netip.Addr{
		"loopback":              addrs("127.0.0.1"),
		"private":               addrs("10.0.0.1"),
		"loopback in both":      addrs("::1", "127.0.0.1"),
		"link local":            addrs("169.254.169.254"),
		"unique local":          addrs("fd12:3456::1"),
		"mapped loopback":       addrs("::ffff:127.0.0.1"),
		"NAT64 private":         addrs("64:ff9b::c0a8:101"),
		"6to4 private":          addrs("2002:a00:1::1"),
		"benchmarking":          addrs("198.18.0.1"),
		"this network":          addrs("0.0.0.1"),
		"multicast":             addrs("239.1.2.3", "ff05::2"),
		"site-local":            addrs("fec0::1", "feff::1"),
		"IPv4-compatible":       addrs("::a00:1"),
		"documentation in both": addrs("192.0.2.10", "2001:db8::10"),
	} {
		t.Run(name, func(t *testing.T) {
			network := &fakeNetwork{names: map[string][]netip.Addr{"signature-agent.test": resolved}}
			h := newOwnClientHarness(t, network, nil)
			d := h.process(t, newSigner().signRequest().evidence("header"))
			wantOutcome(t, d, StatusUnverified, ReasonDirectoryUnavailable)
			lookups, dials := network.recorded()
			if len(lookups) != 1 || lookups[0] != "signature-agent.test" {
				t.Errorf("the lookups were %v, want signature-agent.test once", lookups)
			}
			if len(dials) != 0 {
				t.Errorf("the client connected to %v", dials)
			}
			if !strings.Contains(h.log.String(), refusedLog) {
				t.Errorf("the log does not say the address may not be fetched:\n%s", h.log)
			}
		})
	}
}

// A key directory at a name that resolves to a globally reachable address is
// fetched over a connection to the address that was checked, with the name
// resolved once, and verifies. An address that fails the check is skipped.
func TestADirectoryAtAGloballyReachableNameIsFetchedFromTheCheckedAddress(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != DirectoryPath || r.Host != "example.com" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", DirectoryMediaType)
		_, _ = w.Write([]byte(testDirectory("")))
	}))
	defer server.Close()
	network := &fakeNetwork{
		names: map[string][]netip.Addr{"example.com": addrs("127.0.0.1", "8.8.8.8")},
		connect: func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
		},
	}
	h := newOwnClientHarness(t, network, server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs)
	s := newSigner()
	s.agent = "https://example.com"
	wantOutcome(t, h.process(t, s.signRequest().evidence("header")), StatusVerified, ReasonVerified)
	lookups, dials := network.recorded()
	if len(lookups) != 1 || lookups[0] != "example.com" {
		t.Errorf("the lookups were %v, want example.com once", lookups)
	}
	if len(dials) != 1 || dials[0] != "8.8.8.8:443" {
		t.Errorf("the client connected to %v, want 8.8.8.8:443 only", dials)
	}
}

// A connection is closed after its fetch, so another fetch from the same host
// makes its own.
func TestAConnectionIsClosedAfterItsFetch(t *testing.T) {
	for name, http2 := range map[string]bool{"HTTP/1.1": false, "HTTP/2": true} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if (r.ProtoMajor == 2) != http2 {
					t.Errorf("the request came over %s", r.Proto)
				}
				w.Header().Set("Content-Type", DirectoryMediaType)
				_, _ = w.Write([]byte(testDirectory("")))
			}))
			server.EnableHTTP2 = http2
			server.StartTLS()
			defer server.Close()
			network := &fakeNetwork{
				names: map[string][]netip.Addr{"example.com": addrs("8.8.8.8")},
				connect: func(ctx context.Context) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
				},
			}
			h := newOwnClientHarness(t, network, server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs)
			for _, path := range []string{"/one", "/two"} {
				response, err := h.element.client.Get("https://example.com" + path)
				if err != nil {
					t.Fatal(err)
				}
				_, _ = io.Copy(io.Discard, response.Body)
				_ = response.Body.Close()
			}
			if _, dials := network.recorded(); len(dials) != 2 {
				t.Errorf("two fetches made %d connections, want 2", len(dials))
			}
		})
	}
}

// The Element's own client closes a connection that was not used.
func TestTheOwnClientClosesAConnectionThatWasNotUsed(t *testing.T) {
	for name, http2 := range map[string]bool{"HTTP/1.1": false, "HTTP/2": true} {
		t.Run(name, func(t *testing.T) {
			ready, closed := make(chan struct{}), make(chan struct{})
			server := httptest.NewUnstartedServer(http.NotFoundHandler())
			server.EnableHTTP2 = http2
			server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
				if state == http.StateClosed {
					close(closed)
				}
			}
			server.StartTLS()
			defer server.Close()
			ctx, end := context.WithCancel(context.Background())
			defer end()
			network := &fakeNetwork{
				names: map[string][]netip.Addr{"example.com": addrs("8.8.8.8")},
				connect: func(context.Context) (net.Conn, error) {
					end()
					<-ready
					return net.Dial("tcp", server.Listener.Addr().String())
				},
			}
			h := newOwnClientHarness(t, network, server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs)
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.com/", nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := h.element.client.Do(request); !errors.Is(err, context.Canceled) {
				t.Fatalf("the fetch gave %v, want %v", err, context.Canceled)
			}
			close(ready)
			select {
			case <-closed:
			case <-time.After(20 * time.Second):
				t.Error("the connection is still open")
			}
		})
	}
}

// The dialer tries each address that passes the check in the order the
// resolver gave them, and connects to nothing else. Where none passes it
// gives errRefusedAddress.
func TestTheDialerConnectsOnlyToCheckedAddresses(t *testing.T) {
	network := &fakeNetwork{names: map[string][]netip.Addr{
		"mixed.test":   addrs("10.0.0.1", "2606:4700::1", "fe80::1", "8.8.8.8"),
		"private.test": addrs("192.168.0.1", "fc00::1"),
	}}
	d := newCheckedDialer(network.lookup, network.dial)
	if _, err := d.DialContext(context.Background(), "tcp", "mixed.test:443"); err == nil ||
		errors.Is(err, errRefusedAddress) {
		t.Errorf("mixed.test gave %v, want the fake network's error", err)
	}
	if _, err := d.DialContext(context.Background(), "tcp", "private.test:443"); !errors.Is(err, errRefusedAddress) {
		t.Errorf("private.test gave %v, want errRefusedAddress", err)
	}
	if _, err := d.DialContext(context.Background(), "tcp", "[::ffff:127.0.0.1]:443"); !errors.Is(err, errRefusedAddress) {
		t.Errorf("an IPv4-mapped loopback address gave %v, want errRefusedAddress", err)
	}
	_, dials := network.recorded()
	want := []string{"[2606:4700::1]:443", "8.8.8.8:443"}
	if strings.Join(dials, " ") != strings.Join(want, " ") {
		t.Errorf("the client connected to %v, want %v", dials, want)
	}
}

// Each address gets a share of the time left, so an address that never
// answers leaves time for the next one.
func TestAnAddressThatNeverAnswersLeavesTimeForTheNext(t *testing.T) {
	network := &fakeNetwork{names: map[string][]netip.Addr{
		"dropped.test": addrs("2606:4700::1", "8.8.8.8"),
	}}
	dial := func(ctx context.Context, n, address string) (net.Conn, error) {
		network.dial(ctx, n, address)
		if strings.HasPrefix(address, "[") {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		// A dial whose time has run out fails, as a real one does.
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		client, server := net.Pipe()
		server.Close()
		return client, nil
	}
	d := newCheckedDialer(network.lookup, dial)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := d.DialContext(ctx, "tcp", "dropped.test:443")
	if err != nil {
		t.Fatalf("the dial gave %v, want a connection to 8.8.8.8", err)
	}
	conn.Close()
	if _, dials := network.recorded(); strings.Join(dials, " ") != "[2606:4700::1]:443 8.8.8.8:443" {
		t.Errorf("the client dialed %v", dials)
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

// Names past the bound on the system's resolver are resolved by the other one,
// and each is counted until the resolver returns.
func TestLookupsPastTheBoundUseTheOtherResolver(t *testing.T) {
	system, direct := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")
	hold := make(chan struct{})
	b := newBoundedLookup(func(ctx context.Context, _, _ string) ([]netip.Addr, error) {
		<-hold
		return []netip.Addr{system}, ctx.Err()
	}, func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{direct}, nil
	})
	want := func(address netip.Addr) {
		t.Helper()
		got, err := b.lookup(context.Background(), "ip", "agent.test")
		if err != nil || len(got) != 1 || got[0] != address {
			t.Errorf("the lookup gave %v and %v, want %v", got, err, address)
		}
	}
	over, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < maximumSystemLookups; i++ {
		if _, err := b.lookup(over, "ip", "agent.test"); err != context.Canceled {
			t.Fatalf("lookup %d gave %v, want it to end with its fetch", i, err)
		}
	}
	want(direct)
	close(hold)
	for len(b.running) > 0 {
		time.Sleep(time.Millisecond)
	}
	want(system)
}
