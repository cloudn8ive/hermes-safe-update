//go:build windows

package platform

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procNtQuerySystemInformation = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQuerySystemInformation")

// systemTimeOfDayInformation is SYSTEM_TIME_OF_DAY_INFORMATION (class 3).
type systemTimeOfDayInformation struct {
	BootTime      int64 // 100 ns ticks since 1601-01-01 UTC
	CurrentTime   int64
	TimeZoneBias  int64
	TimeZoneID    uint32
	Reserved      uint32
	BootTimeBias  uint64
	SleepTimeBias uint64
}

// BootTime is when Windows last started (wall clock). The kernel's own
// boot time is used, not "now minus the tick count": the tick count can leave
// out time spent asleep, which would move the boot time forward and make a
// run that started after the real boot look older than it. ok=false when the
// kernel cannot say.
func BootTime() (time.Time, bool) {
	var info systemTimeOfDayInformation
	var n uint32
	r, _, _ := procNtQuerySystemInformation.Call(3, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), uintptr(unsafe.Pointer(&n)))
	if r != 0 || info.BootTime <= 0 {
		return time.Time{}, false
	}
	ft := windows.Filetime{LowDateTime: uint32(info.BootTime), HighDateTime: uint32(info.BootTime >> 32)}
	return time.Unix(0, ft.Nanoseconds()), true
}
