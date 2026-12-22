package httpguard

import (
	"net"
	"net/http"
	"strings"
)

// ProxyTrust says how much of the forwarding headers to believe.
type ProxyTrust struct {
	// Enabled honours forwarding headers; leave it off unless a proxy you control sits in front.
	Enabled bool
	// Header, when set, names a header the edge sets and overwrites, such as CF-Connecting-IP.
	// It takes precedence over X-Forwarded-For.
	Header string
	// Hops is how many trusted proxies append to X-Forwarded-For; the client entry is Hops from the right.
	Hops int
}

// ClientIP returns the caller's address. Without trust, or when the trusted header or hop is missing
// or not an IP, it falls back to the socket address, never to a client-controlled entry.
func ClientIP(r *http.Request, p ProxyTrust) string {
	if p.Enabled {
		if p.Header != "" {
			if ip := net.ParseIP(strings.TrimSpace(r.Header.Get(p.Header))); ip != nil {
				return ip.String()
			}
		} else if ip := forwardedHop(r, max(p.Hops, 1)); ip != nil {
			return ip.String()
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func forwardedHop(r *http.Request, hops int) net.IP {
	var entries []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		entries = append(entries, strings.Split(v, ",")...)
	}
	i := len(entries) - hops
	if i < 0 {
		return nil
	}
	return net.ParseIP(strings.TrimSpace(entries[i]))
}

// RateKey groups IPv6 addresses by /64 so one host cannot mint a bucket per address.
func RateKey(ip string) string {
	parsed := net.ParseIP(ip)
	if parsed == nil || parsed.To4() != nil {
		return ip
	}
	return parsed.Mask(net.CIDRMask(64, 128)).String() + "/64"
}
