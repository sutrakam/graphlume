package watch

import (
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/power"
)

func TestWatchDefersOnBattery(t *testing.T) {
	st := power.Status{OnBattery: true, Percent: 15}
	clock := NewManualClock(time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC))
	d := &Deferral{Source: power.SourceFunc(func() power.Status { return st }), Clock: clock, Max: 10 * time.Minute}

	hold, why, until := d.Hold()
	if !hold || why == "" || !until.Equal(clock.Now().Add(10*time.Minute)) {
		t.Fatalf("low battery: hold=%v why=%q until=%v", hold, why, until)
	}
	clock.Advance(9 * time.Minute)
	if hold, _, u := d.Hold(); !hold || !u.Equal(until) {
		t.Fatalf("still within max_defer: hold=%v until=%v", hold, u)
	}
	clock.Advance(time.Minute)
	if hold, _, _ := d.Hold(); hold {
		t.Fatal("max_defer reached: the refresh must run")
	}

	// A later refresh gets a full wait again once the first one ran.
	d.Done()
	if hold, _, _ := d.Hold(); !hold {
		t.Fatal("after Done a new wait starts")
	}

	// Thermal pressure defers as well; mains and a healthy charge do not.
	d.Done()
	st = power.Status{Percent: -1, Thermal: true}
	if hold, why, _ := d.Hold(); !hold || why == "" {
		t.Fatalf("thermal: hold=%v why=%q", hold, why)
	}
	st = power.Status{OnBattery: true, Percent: 60}
	if hold, _, _ := d.Hold(); hold {
		t.Fatal("battery at 60% must not defer")
	}
	d.Max = 0
	st = power.Status{OnBattery: true, Percent: 5}
	if hold, _, _ := d.Hold(); hold {
		t.Fatal("max_defer 0 turns deferral off")
	}
}
