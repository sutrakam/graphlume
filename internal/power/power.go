// Package power reports whether this machine is short of power or running
// hot, so background work (the watcher's index refresh) can wait. It reads
// the operating system's own battery and thermal state and never changes
// anything. An unreadable source reports "mains power, no pressure": a laptop
// whose battery cannot be read is never made to wait.
package power

import (
	"fmt"
	"strconv"
	"strings"
)

// LowBatteryPercent is the charge below which a machine on battery is
// considered short of power.
const LowBatteryPercent = 20

// Status is one reading of the machine's power state.
type Status struct {
	// OnBattery is true when the machine runs on battery, not mains.
	OnBattery bool
	// Percent is the battery charge, 0 to 100; -1 when unknown.
	Percent int
	// Thermal is true when the system is throttling or reports thermal
	// pressure.
	Thermal bool
}

// Source reads the current Status. Tests supply a fake.
type Source interface {
	Status() Status
}

// SourceFunc adapts a function to Source.
type SourceFunc func() Status

// Status implements Source.
func (f SourceFunc) Status() Status { return f() }

// Constrained reports whether background work should wait, and why. The
// reason is a sentence fragment suitable for a status line.
func (s Status) Constrained() (bool, string) {
	if s.Thermal {
		return true, "the machine is under thermal pressure"
	}
	if s.OnBattery && s.Percent >= 0 && s.Percent < LowBatteryPercent {
		return true, fmt.Sprintf("on battery at %d%% (below %d%%)", s.Percent, LowBatteryPercent)
	}
	return false, ""
}

// System is the Source that reads this operating system.
func System() Source { return SourceFunc(readSystem) }

// parsePmsetBatt reads `pmset -g batt`: a first line naming the power source
// ("Now drawing from 'Battery Power'") and a line with the charge ("-InternalBattery-0 ... 17%; ...").
func parsePmsetBatt(out string) Status {
	st := Status{Percent: -1}
	if strings.Contains(out, "'Battery Power'") {
		st.OnBattery = true
	}
	if i := strings.Index(out, "%"); i > 0 {
		j := i
		for j > 0 && out[j-1] >= '0' && out[j-1] <= '9' {
			j--
		}
		if n, err := strconv.Atoi(out[j:i]); err == nil && n <= 100 {
			st.Percent = n
		}
	}
	return st
}

// parsePmsetTherm reports whether `pmset -g therm` shows the CPU limited:
// "CPU_Speed_Limit = 70" (below 100) or a scheduler limit below 100.
func parsePmsetTherm(out string) bool {
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		if k != "CPU_Speed_Limit" && k != "CPU_Scheduler_Limit" {
			continue
		}
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n < 100 {
			return true
		}
	}
	return false
}

// linuxSupply is one /sys/class/power_supply entry's files, as read.
type linuxSupply struct {
	Type, Status, Capacity string
}

// fromSupplies combines the supplies: a Battery that is "Discharging" with
// no mains supply online means on battery, at the lowest battery charge.
func fromSupplies(supplies []linuxSupply, online bool) Status {
	st := Status{Percent: -1}
	for _, s := range supplies {
		if !strings.EqualFold(strings.TrimSpace(s.Type), "Battery") {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(s.Status), "Discharging") {
			st.OnBattery = true
		}
		if n, err := strconv.Atoi(strings.TrimSpace(s.Capacity)); err == nil && n >= 0 && n <= 100 {
			if st.Percent < 0 || n < st.Percent {
				st.Percent = n
			}
		}
	}
	if online {
		st.OnBattery = false
	}
	return st
}
