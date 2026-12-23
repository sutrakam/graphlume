//go:build windows

package power

import (
	"syscall"
	"unsafe"
)

type systemPowerStatus struct {
	ACLineStatus        byte
	BatteryFlag         byte
	BatteryLifePercent  byte
	SystemStatusFlag    byte
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

var procGetSystemPowerStatus = syscall.NewLazyDLL("kernel32.dll").NewProc("GetSystemPowerStatus")

func readSystem() Status {
	var s systemPowerStatus
	r, _, _ := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&s)))
	if r == 0 {
		return Status{Percent: -1}
	}
	st := Status{Percent: -1, OnBattery: s.ACLineStatus == 0}
	if s.BatteryLifePercent <= 100 {
		st.Percent = int(s.BatteryLifePercent)
	}
	return st
}
