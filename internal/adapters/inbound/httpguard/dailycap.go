package httpguard

import (
	"sync"
	"time"
)

// DailyCap counts uses per UTC day and refuses past Max; Max <= 0 means unlimited.
type DailyCap struct {
	Max int
	Now func() time.Time

	mu   sync.Mutex
	day  string
	used int
}

func NewDailyCap(max int) *DailyCap { return &DailyCap{Max: max, Now: time.Now} }

// Take reserves one use and reports whether it was available.
func (d *DailyCap) Take() bool {
	if d.Max <= 0 {
		return true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if today := d.Now().UTC().Format(time.DateOnly); today != d.day {
		d.day, d.used = today, 0
	}
	if d.used >= d.Max {
		return false
	}
	d.used++
	return true
}
