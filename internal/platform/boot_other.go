//go:build !windows

package platform

import "time"

// BootTime is only implemented on Windows. Elsewhere it reports "unknown":
// no run lock is judged by the last boot there.
func BootTime() (time.Time, bool) { return time.Time{}, false }
