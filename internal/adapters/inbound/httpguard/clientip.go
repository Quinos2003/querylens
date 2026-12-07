package httpguard

import (
	"net"
	"net/http"
	"strings"
)

// ClientIP returns the caller's address. With trustProxy it uses the right-most X-Forwarded-For entry,
// the one appended by the proxy in front of us; entries to its left are client-controlled and ignored.
func ClientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
			parts := strings.Split(xff[len(xff)-1], ",")
			if ip := strings.TrimSpace(parts[len(parts)-1]); net.ParseIP(ip) != nil {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
