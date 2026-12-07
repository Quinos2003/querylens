package httpguard

import (
	"testing"
	"time"
)

func TestDailyCapResetsAtUTCMidnight(t *testing.T) {
	c := newClock()
	d := NewDailyCap(2)
	d.Now = c.now
	if !d.Take() || !d.Take() {
		t.Fatal("uses within cap denied")
	}
	if d.Take() {
		t.Fatal("third use allowed")
	}
	c.add(14 * time.Hour)
	if !d.Take() {
		t.Fatal("cap did not reset on the next UTC day")
	}
}

func TestDailyCapZeroIsUnlimited(t *testing.T) {
	d := NewDailyCap(0)
	for range 1000 {
		if !d.Take() {
			t.Fatal("unlimited cap refused")
		}
	}
}
