package egress

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"time"
)

// refused is a policy decision; its text is safe to log and to show to the caller.
type refused string

func (r refused) Error() string { return string(r) }

// The log tells these apart; the caller must not, or it could ask which names exist inside the company.
const (
	unresolved = refused("name does not resolve")
	notPublic  = refused("address is not public")
)

func prefixes(list ...string) (out []netip.Prefix) {
	for _, p := range list {
		out = append(out, netip.MustParsePrefix(p))
	}
	return out
}

var (
	blocked4 = prefixes(
		"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
		"192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
		"168.63.129.16/32", // Azure's host service sits in public space
	)
	// Only 2000::/3 is global unicast, which leaves out loopback, ULA, link- and site-local,
	// multicast, IPv4-mapped and -compatible and NAT64. These are the exceptions inside it.
	global6  = netip.MustParsePrefix("2000::/3")
	blocked6 = prefixes(
		"2001::/23",                  // IETF assignments, with Teredo and benchmarking
		"2001:db8::/32", "3fff::/20", // documentation
		"2002::/16", // 6to4
	)
)

func public(a netip.Addr) bool {
	contains := func(p netip.Prefix) bool { return p.Contains(a) }
	switch {
	case a.Zone() != "":
		return false
	case a.Is4():
		return !slices.ContainsFunc(blocked4, contains)
	default:
		return global6.Contains(a) && !slices.ContainsFunc(blocked6, contains)
	}
}

type lookupFunc func(ctx context.Context, host string) ([]netip.Addr, error)

type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

func lookupDNS(ctx context.Context, host string) ([]netip.Addr, error) {
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	for i := range addrs {
		addrs[i] = addrs[i].Unmap() // the resolver may hand out A records in mapped form
	}
	return addrs, err
}

// publicAddrs resolves an address with an allowed port, and refuses it unless every result is public.
func publicAddrs(ctx context.Context, lookup lookupFunc, hostport string) ([]netip.Addr, error) {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil || host == "" {
		return nil, refused("bad address")
	}
	if port != "80" && port != "443" {
		return nil, refused("port not allowed")
	}
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{a}
	} else if addrs, err = lookup(ctx, host); err != nil || len(addrs) == 0 {
		return nil, unresolved
	}
	for _, a := range addrs {
		if !public(a) {
			return nil, notPublic
		}
	}
	return addrs, nil
}

// publicDialer resolves once and dials only the addresses it checked, never the name.
func publicDialer(lookup lookupFunc, dial dialFunc) dialFunc {
	return func(ctx context.Context, network, hostport string) (net.Conn, error) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		addrs, err := publicAddrs(ctx, lookup, hostport)
		if err != nil {
			return nil, err
		}
		_, port, _ := net.SplitHostPort(hostport)
		for _, a := range addrs {
			var c net.Conn
			if c, err = dial(ctx, network, net.JoinHostPort(a.String(), port)); err == nil {
				return c, nil
			}
		}
		return nil, err
	}
}
