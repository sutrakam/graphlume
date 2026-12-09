//go:build windows

package cli

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// platformProcessSnapshot lists the processes with CreateToolhelp32Snapshot
// and marks those whose token user is the user running this command.
func platformProcessSnapshot() ([]procEntry, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(snap) }()

	me, err := currentUserSID()
	if err != nil {
		return nil, err
	}
	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		return nil, err
	}
	var out []procEntry
	for {
		out = append(out, procEntry{
			PID:   int(pe.ProcessID),
			Exe:   windows.UTF16ToString(pe.ExeFile[:]),
			Owned: processOwnedBy(pe.ProcessID, me),
		})
		if err := windows.Process32Next(snap, &pe); err != nil {
			break // ERROR_NO_MORE_FILES ends the list
		}
	}
	return out, nil
}

func currentUserSID() (*windows.SID, error) {
	tok := windows.GetCurrentProcessToken()
	u, err := tok.GetTokenUser()
	if err != nil {
		return nil, err
	}
	return u.User.Sid, nil
}

// processOwnedBy is false when the process cannot be opened: another user's
// process, which is none of this command's to stop.
func processOwnedBy(pid uint32, sid *windows.SID) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var tok windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &tok); err != nil {
		return false
	}
	defer func() { _ = tok.Close() }()
	u, err := tok.GetTokenUser()
	if err != nil {
		return false
	}
	return windows.EqualSid(u.User.Sid, sid)
}
