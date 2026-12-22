// Package httpguard holds the HTTP-facing protections shared by the MCP and web adapters:
// bearer keys, per-client rate limits, a daily cap on LLM calls and request size limits.
package httpguard

import (
	"sync"
	"time"
)

// Limiter is a token bucket per key: each key may burst up to Burst requests and refills at PerMinute.
type Limiter struct {
	PerMinute float64
	Burst     float64
	Now       func() time.Time

	mu      sync.Mutex
	buckets map[string]*bucket
	swept   time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

func NewLimiter(perMinute, burst int) *Limiter {
	return &Limiter{PerMinute: float64(perMinute), Burst: float64(burst), Now: time.Now, buckets: map[string]*bucket{}}
}

// Allow spends one token for key. When it returns false, retryAfter says when the next token is due.
func (l *Limiter) Allow(key string) (ok bool, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Now()
	l.sweep(now)
	b, found := l.buckets[key]
	if !found {
		b = &bucket{tokens: l.Burst, last: now}
		l.buckets[key] = b
	}
	b.tokens = min(l.Burst, b.tokens+now.Sub(b.last).Minutes()*l.PerMinute)
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	return false, time.Duration((1 - b.tokens) / l.PerMinute * float64(time.Minute))
}

// sweep drops buckets that have refilled completely, so one-off clients do not accumulate in memory.
func (l *Limiter) sweep(now time.Time) {
	if now.Sub(l.swept) < time.Minute {
		return
	}
	l.swept = now
	full := time.Duration(l.Burst / l.PerMinute * float64(time.Minute))
	for k, b := range l.buckets {
		if now.Sub(b.last) > full {
			delete(l.buckets, k)
		}
	}
}
