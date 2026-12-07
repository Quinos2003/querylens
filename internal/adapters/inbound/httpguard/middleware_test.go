package httpguard

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func ok(w http.ResponseWriter, r *http.Request) {
	if _, err := io.ReadAll(r.Body); err != nil {
		http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
		return
	}
	_, _ = w.Write([]byte(KeyID(r.Context())))
}

func TestRequireKey(t *testing.T) {
	h := RequireKey(NewKeys([]string{"first-key-0123456789abcd", "second-key-0123456789abc"}), http.HandlerFunc(ok))
	for _, c := range []struct {
		auth   string
		status int
		id     string
	}{
		{"", 401, ""},
		{"Bearer wrong", 401, ""},
		{"Basic second-key-0123456789abc", 401, ""},
		{"Bearer second-key-0123456789abc", 200, "key:1"},
		{"bearer first-key-0123456789abcd", 200, "key:0"},
	} {
		r := httptest.NewRequest("POST", "/mcp", nil)
		if c.auth != "" {
			r.Header.Set("Authorization", c.auth)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.status || (c.status == 200 && w.Body.String() != c.id) {
			t.Errorf("%q: status %d body %q", c.auth, w.Code, w.Body.String())
		}
		if c.status == 401 && w.Header().Get("WWW-Authenticate") == "" {
			t.Errorf("%q: missing WWW-Authenticate", c.auth)
		}
	}
}

func TestRateLimitMiddleware(t *testing.T) {
	h := RateLimit(NewLimiter(1, 2), func(r *http.Request) string { return r.Header.Get("X-Who") }, http.HandlerFunc(ok))
	codes := func(who string, n int) []int {
		var out []int
		for range n {
			r := httptest.NewRequest("GET", "/", nil)
			r.Header.Set("X-Who", who)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			out = append(out, w.Code)
			if w.Code == 429 && w.Header().Get("Retry-After") == "" {
				t.Fatal("429 without Retry-After")
			}
		}
		return out
	}
	if got := codes("a", 3); got[0] != 200 || got[1] != 200 || got[2] != 429 {
		t.Fatalf("a: %v", got)
	}
	if got := codes("b", 1); got[0] != 200 {
		t.Fatalf("b limited by a's bucket: %v", got)
	}
}

func TestLimitBody(t *testing.T) {
	h := LimitBody(10, http.HandlerFunc(ok))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/", strings.NewReader(strings.Repeat("x", 11))))
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: status %d", w.Code)
	}
}
