//go:build linux

package power

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const sysPowerSupply = "/sys/class/power_supply"

func readSystem() Status {
	entries, err := os.ReadDir(sysPowerSupply)
	if err != nil {
		return Status{Percent: -1}
	}
	var supplies []linuxSupply
	online := false
	for _, e := range entries {
		dir := filepath.Join(sysPowerSupply, e.Name())
		s := linuxSupply{Type: readSmall(filepath.Join(dir, "type"))}
		switch strings.TrimSpace(s.Type) {
		case "Mains", "USB":
			if strings.TrimSpace(readSmall(filepath.Join(dir, "online"))) == "1" {
				online = true
			}
		case "Battery":
			s.Status = readSmall(filepath.Join(dir, "status"))
			s.Capacity = readSmall(filepath.Join(dir, "capacity"))
			supplies = append(supplies, s)
		}
	}
	st := fromSupplies(supplies, online)
	st.Thermal = hotZone()
	return st
}

// hotZone reports a thermal zone at or above 95 C.
func hotZone() bool {
	zones, _ := filepath.Glob("/sys/class/thermal/thermal_zone*/temp")
	for _, z := range zones {
		if n, err := strconv.Atoi(strings.TrimSpace(readSmall(z))); err == nil && n >= 95000 {
			return true
		}
	}
	return false
}

// readSmall reads a sysfs attribute, which is a few bytes.
func readSmall(path string) string {
	f, err := os.Open(path) //nolint:gosec // G304: a fixed /sys/class attribute path this package globs
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, 64)
	n, _ := f.Read(buf)
	return string(buf[:n])
}
