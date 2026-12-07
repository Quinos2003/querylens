package httpguard

import (
	"net/http/httptest"
	"testing"
)

func TestClientIP(t *testing.T) {
	cases := []struct {
		name       string
		remote     string
		xff        []string
		trustProxy bool
		want       string
	}{
		{"no proxy uses remote addr", "10.0.0.9:5000", []string{"1.2.3.4"}, false, "10.0.0.9"},
		{"trusted proxy uses right-most entry", "10.0.0.9:5000", []string{"6.6.6.6, 1.2.3.4"}, true, "1.2.3.4"},
		{"spoofed left entries ignored across headers", "10.0.0.9:5000", []string{"6.6.6.6", "1.2.3.4"}, true, "1.2.3.4"},
		{"garbage header falls back", "10.0.0.9:5000", []string{"not-an-ip"}, true, "10.0.0.9"},
		{"no header falls back", "[::1]:5000", nil, true, "::1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = c.remote
			for _, v := range c.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			if got := ClientIP(r, c.trustProxy); got != c.want {
				t.Fatalf("got %q want %q", got, c.want)
			}
		})
	}
}
