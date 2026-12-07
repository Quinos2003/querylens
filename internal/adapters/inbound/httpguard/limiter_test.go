package httpguard

import (
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }
func newClock() *clock               { return &clock{t: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)} }

func TestLimiterBurstThenRefill(t *testing.T) {
	c := newClock()
	l := NewLimiter(6, 3)
	l.Now = c.now
	for i := range 3 {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("request %d within burst denied", i)
		}
	}
	ok, retry := l.Allow("a")
	if ok || retry != 10*time.Second {
		t.Fatalf("over burst: ok=%v retry=%v", ok, retry)
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Fatal("keys must not share a bucket")
	}
	c.add(10 * time.Second)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("token not refilled after 10s at 6/min")
	}
	if ok, _ := l.Allow("a"); ok {
		t.Fatal("only one token should have refilled")
	}
}

func TestLimiterSweepsIdleKeys(t *testing.T) {
	c := newClock()
	l := NewLimiter(60, 5)
	l.Now = c.now
	for _, k := range []string{"x", "y", "z"} {
		l.Allow(k)
	}
	c.add(2 * time.Minute)
	l.Allow("w")
	if len(l.buckets) != 1 {
		t.Fatalf("buckets after sweep = %d", len(l.buckets))
	}
}
