package hermes

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
)

func newRunLock(t *testing.T, pid int) (*RunLock, *platform.FakeProcs, string) {
	t.Helper()
	procs := platform.NewFakeProcs()
	procs.Add(platform.Process{PID: pid, Name: "hermes-safe-update.exe"})
	home := t.TempDir()
	l := &RunLock{Home: home, Pid: pid, Procs: procs, Now: func() time.Time { return time.Unix(1_790_000_000, 0) }}
	return l, procs, filepath.Join(home, RunLockFile)
}

func TestRunLockClaimWritesItsBodyAndIsExclusive(t *testing.T) {
	l, procs, path := newRunLock(t, 4242)
	l.Created = created(map[int]time.Time{4242: time.Unix(1_789_999_000, 123_456_789)})
	if _, err := l.Claim(RunKindMaintain, true); err != nil {
		t.Fatal(err)
	}
	if err := l.SetGateways(2); err != nil {
		t.Fatal(err)
	}
	if got, want := readMarker(t, path), "4242\n1790000000\nct:1789999000.123\nkind:maintain\ngateways:2\ndesktop:1\n"; got != want {
		t.Errorf("lock = %q, want %q", got, want)
	}
	// a second run, while this one lives, is refused and changes nothing
	procs.Add(platform.Process{PID: 4343})
	other := &RunLock{Home: l.Home, Pid: 4343, Procs: procs}
	_, err := other.Claim(RunKindRun, false)
	if !errors.Is(err, ErrRunLockHeld) || !strings.Contains(err.Error(), "4242") {
		t.Fatalf("second claim err = %v, want ErrRunLockHeld naming pid 4242", err)
	}
	if got := readMarker(t, path); !strings.HasPrefix(got, "4242\n") {
		t.Errorf("a refused claim changed the lock: %q", got)
	}
}

func TestRunLockStateTellsLiveFromDead(t *testing.T) {
	l, procs, path := newRunLock(t, 4242)
	if st := l.State(); st.Exists || st.Live {
		t.Fatalf("no file: %+v", st)
	}
	// somebody else's lock, alive
	procs.Add(platform.Process{PID: 77})
	if err := os.WriteFile(path, []byte("77\n1790000000\nkind:run\ngateways:0\ndesktop:0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st := l.State(); !st.Exists || !st.Live || st.Info.Pid != 77 || st.Info.Kind != RunKindRun {
		t.Errorf("live lock: %+v", st)
	}
	// the same pid, a different incarnation (creation time differs): dead
	l.Created = created(map[int]time.Time{77: epochTime(1_789_000_000)})
	if err := os.WriteFile(path, []byte("77\n1790000000\nct:1789999000.000\nkind:maintain\ngateways:1\ndesktop:1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := l.State()
	if st.Live || !st.Exists || st.Info.Kind != RunKindMaintain || st.Info.Gateways != 1 || !st.Info.Desktop {
		t.Errorf("reused pid must be a dead lock that still says what it owed: %+v", st)
	}
	// a pid that is gone
	if err := os.WriteFile(path, []byte("99\n1\nkind:maintain\ngateways:1\ndesktop:0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st := l.State(); st.Live || st.Info.Pid != 99 {
		t.Errorf("gone pid: %+v", st)
	}
	// our own pid in the file is never "another run"
	if err := os.WriteFile(path, []byte("4242\n1\nkind:run\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st := l.State(); st.Live {
		t.Errorf("own lock read as another live run: %+v", st)
	}
	// garbage: exists, not live, no pid
	if err := os.WriteFile(path, []byte("\xef\xbb\xbfnot a lock\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st := l.State(); !st.Exists || st.Live || st.Info.Pid != 0 {
		t.Errorf("garbage: %+v", st)
	}
}

func TestRunLockClaimReplacesADeadLockButNeverALiveOne(t *testing.T) {
	l, _, path := newRunLock(t, 4242)
	if err := os.WriteFile(path, []byte("99\n1\nkind:maintain\ngateways:1\ndesktop:1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Claim(RunKindRun, false); err != nil {
		t.Fatalf("a dead lock must be replaced: %v", err)
	}
	if got := readMarker(t, path); !strings.HasPrefix(got, "4242\n") || !strings.Contains(got, "kind:run\n") || !strings.Contains(got, "gateways:1\ndesktop:1\n") { // the dead lock's debt is carried over, not dropped
		t.Errorf("lock = %q", got)
	}
}

func TestRunLockReleaseAndRemoveOnlyWhatTheyMay(t *testing.T) {
	l, procs, path := newRunLock(t, 4242)
	if ok, err := l.Release(); ok || err != nil {
		t.Errorf("release with no lock = %v, %v", ok, err)
	}
	procs.Add(platform.Process{PID: 77})
	if err := os.WriteFile(path, []byte("77\n1\nkind:run\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok, _ := l.Release(); ok {
		t.Error("released a lock that is not ours")
	}
	if err := l.Remove(); !errors.Is(err, ErrRunLockHeld) {
		t.Errorf("Remove of a live lock = %v, want ErrRunLockHeld", err)
	}
	if err := l.SetGateways(3); err != nil || strings.Contains(readMarker(t, path), "gateways:3") {
		t.Errorf("SetGateways touched a lock that is not ours: %q (%v)", readMarker(t, path), err)
	}
	procs.Remove(77)
	if err := l.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("dead lock still there: %v", err)
	}
	if _, err := l.Claim(RunKindRepair, false); err != nil {
		t.Fatal(err)
	}
	if ok, err := l.Release(); !ok || err != nil {
		t.Errorf("release of our own lock = %v, %v", ok, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("released lock still there: %v", err)
	}
}
