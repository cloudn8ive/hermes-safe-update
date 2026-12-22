//go:build windows

package platform

import (
	"os"
	"testing"
	"time"
)

// BootTime must be a believable wall-clock moment in the past: after the
// year 2000 (a wrong epoch or unit lands in 1601 or far in the future) and
// before this test process started.
func TestBootTimeIsInThePastAndBeforeThisProcess(t *testing.T) {
	boot, ok := BootTime()
	if !ok {
		t.Fatal("BootTime() = unknown")
	}
	if boot.Year() < 2000 || boot.After(time.Now()) {
		t.Fatalf("boot time %v is not a past moment", boot)
	}
	if created, ok := ProcessCreated(os.Getpid()); ok && created.Before(boot.Add(-5*time.Second)) {
		t.Errorf("this process (%v) is older than the boot (%v)", created, boot)
	}
}
