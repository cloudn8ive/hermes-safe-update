package platform

import (
	"runtime"
	"testing"
)

// Creation times are readable only where ProcessCreated reads them (Windows).
// Elsewhere "unreadable" says nothing about a pid, and the run lock must not
// read it as "not ours" (every live run would look dead). Checked on every OS.
func TestCreateTimeReadableIsTrueOnlyWhereProcessCreatedReads(t *testing.T) {
	if want := runtime.GOOS == "windows"; CreateTimeReadable != want {
		t.Errorf("CreateTimeReadable = %v on %s, want %v", CreateTimeReadable, runtime.GOOS, want)
	}
}
