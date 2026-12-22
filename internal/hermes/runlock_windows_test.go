//go:build windows

package hermes

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// A dead lock that cannot be moved away (somebody has it open without
// delete sharing) must stop the claim with an error that names the file;
// the run never goes on without the lock.
func TestRunLockAReplaceThatFailsFailsClosedAndNamesTheFile(t *testing.T) {
	l, _, path := newRunLock(t, 4242)
	if err := os.WriteFile(path, []byte("99\n1\nkind:maintain\ngateways:1\ndesktop:1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hold, err := os.Open(path) // Go opens without FILE_SHARE_DELETE: the rename is refused
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	_, err = l.Claim(RunKindRun, false)
	if !errors.Is(err, ErrRunLockUnusable) || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "by hand") {
		t.Fatalf("claim = %v, want ErrRunLockUnusable naming %s", err, path)
	}
	if rerr := l.Remove(); !errors.Is(rerr, ErrRunLockUnusable) {
		t.Errorf("Remove = %v, want ErrRunLockUnusable", rerr)
	}
	hold.Close()
	if _, err := l.Claim(RunKindRun, false); err != nil {
		t.Errorf("claim after the handle closed: %v", err)
	}
}
