package httpguard

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

type ctxKey struct{}

// RequireKey rejects requests without a configured bearer key and stores the key id for later limits.
func RequireKey(keys Keys, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := keys.Match(bearer(r))
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer realm="querylens"`)
			writeError(w, http.StatusUnauthorized, "missing or invalid API key")
			return
		}
		next.ServeHTTP(w, r.WithContext(withKeyID(r.Context(), id)))
	})
}

// RateLimit applies limiter to the key returned by keyOf, answering 429 with Retry-After when exhausted.
func RateLimit(l *Limiter, keyOf func(*http.Request) string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ok, retry := l.Allow(keyOf(r)); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(retry.Round(time.Second).Seconds())+1))
			writeError(w, http.StatusTooManyRequests, "rate limit exceeded; slow down")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// LimitBody caps request bodies; larger ones fail when read.
func LimitBody(max int64, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, max)
		next.ServeHTTP(w, r)
	})
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
