package httpguard

import (
	"net/http/httptest"
	"testing"
)

func TestClientIP(t *testing.T) {
	trusted := ProxyTrust{Enabled: true, Hops: 1}
	render := []string{"203.0.113.7, 172.70.1.2, 10.0.4.5"}
	cases := []struct {
		name    string
		remote  string
		xff     []string
		headers map[string]string
		trust   ProxyTrust
		want    string
	}{
		{"no proxy uses remote addr", "10.0.0.9:5000", []string{"1.2.3.4"}, nil, ProxyTrust{}, "10.0.0.9"},
		{"untrusted ignores client ip header", "10.0.0.9:5000", nil, map[string]string{"CF-Connecting-IP": "1.2.3.4"}, ProxyTrust{Header: "CF-Connecting-IP"}, "10.0.0.9"},
		{"one hop uses right-most entry", "10.0.0.9:5000", []string{"6.6.6.6, 1.2.3.4"}, nil, trusted, "1.2.3.4"},
		{"spoofed left entries ignored across headers", "10.0.0.9:5000", []string{"6.6.6.6", "1.2.3.4"}, nil, trusted, "1.2.3.4"},
		{"render chain with one hop picks the proxy", "10.0.0.9:5000", render, nil, trusted, "10.0.4.5"},
		{"render chain with three hops picks the client", "10.0.0.9:5000", render, nil, ProxyTrust{Enabled: true, Hops: 3}, "203.0.113.7"},
		{"spoofed entry left of render chain ignored", "10.0.0.9:5000", []string{"6.6.6.6, 203.0.113.7, 172.70.1.2, 10.0.4.5"}, nil, ProxyTrust{Enabled: true, Hops: 3}, "203.0.113.7"},
		{"chain shorter than hops falls back", "10.0.0.9:5000", []string{"1.2.3.4"}, nil, ProxyTrust{Enabled: true, Hops: 3}, "10.0.0.9"},
		{"client ip header beats forwarded chain", "10.0.0.9:5000", render, map[string]string{"CF-Connecting-IP": "203.0.113.7"}, ProxyTrust{Enabled: true, Header: "CF-Connecting-IP", Hops: 1}, "203.0.113.7"},
		{"missing client ip header uses socket, not chain", "10.0.0.9:5000", render, nil, ProxyTrust{Enabled: true, Header: "CF-Connecting-IP"}, "10.0.0.9"},
		{"garbage client ip header uses socket", "10.0.0.9:5000", nil, map[string]string{"CF-Connecting-IP": "evil"}, ProxyTrust{Enabled: true, Header: "CF-Connecting-IP"}, "10.0.0.9"},
		{"garbage header falls back", "10.0.0.9:5000", []string{"not-an-ip"}, nil, trusted, "10.0.0.9"},
		{"no header falls back", "[::1]:5000", nil, nil, trusted, "::1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = c.remote
			for _, v := range c.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			for k, v := range c.headers {
				r.Header.Set(k, v)
			}
			if got := ClientIP(r, c.trust); got != c.want {
				t.Fatalf("got %q want %q", got, c.want)
			}
		})
	}
}

func TestRateKey(t *testing.T) {
	cases := map[string]string{
		"203.0.113.7":          "203.0.113.7",
		"2001:db8:1:2:aaaa::1": "2001:db8:1:2::/64",
		"2001:db8:1:2:ffff::9": "2001:db8:1:2::/64",
		"::ffff:203.0.113.7":   "::ffff:203.0.113.7",
		"not-an-ip":            "not-an-ip",
	}
	for in, want := range cases {
		if got := RateKey(in); got != want {
			t.Errorf("RateKey(%q) = %q, want %q", in, got, want)
		}
	}
}
