package hermes

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
)

// Tests of the final review of the run lock (v4 -> v5).

const liveBody = "77\n1790000000\nkind:run\ngateways:0\ndesktop:0\n"

// D3: where creation times are not readable the lookup is not wired (nil); a
// live pid then is the holder, whatever else cannot be told.
func TestRunLockWithoutACreationTimeLookupTrustsALivePid(t *testing.T) {
	l, procs, path := newRunLock(t, 4242)
	procs.Add(platform.Process{PID: 77})
	body := "77\n1790000000\nct:1789999000.000\nkind:run\ngateways:1\ndesktop:0\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	l.Created = nil
	if st := l.State(); !st.Live {
		t.Fatalf("a live pid with no creation-time lookup was judged dead: %+v", st)
	}
	// with a lookup that reads nothing for any pid, the same lock is dead
	// (that is where the lookup is wired only because it can read)
	l.Created = func(int) (time.Time, bool) { return time.Time{}, false }
	if st := l.State(); st.Live {
		t.Errorf("a pid this user cannot open stayed live: %+v", st)
	}
}

// D5: with a ct: line the boot time proves nothing; without one it still does.
func TestRunLockBootRuleAppliesOnlyWithoutACtLine(t *testing.T) {
	l, procs, path := newRunLock(t, 4242)
	procs.Add(platform.Process{PID: 77})
	l.Boot = func() (time.Time, bool) { return time.Unix(1790003700, 0), true } // a clock step moved the boot forward
	l.Created = func(int) (time.Time, bool) { return time.Unix(1790000000, 0), true }
	withCT := "77\n1790000100\nct:1790000000.000\nkind:run\n"
	if err := os.WriteFile(path, []byte(withCT), 0o644); err != nil {
		t.Fatal(err)
	}
	if st := l.State(); !st.Live {
		t.Errorf("a lock whose ct matches the process was judged dead by the boot time: %+v", st)
	}
	if err := os.WriteFile(path, []byte("77\n1790000100\nkind:run\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st := l.State(); st.Live || !strings.Contains(st.Why, "boot") {
		t.Errorf("a lock without a ct line from before the boot was judged live: %+v", st)
	}
}

// D14: the boot time is cut to whole seconds on both sides.
func TestRunLockBootIsTruncatedToTheSecond(t *testing.T) {
	l, procs, path := newRunLock(t, 4242)
	procs.Add(platform.Process{PID: 77})
	if err := os.WriteFile(path, []byte("77\n1790000100\nkind:run\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l.Boot = func() (time.Time, bool) { return time.Unix(1790000102, 900_000_000), true }
	if st := l.State(); !st.Live {
		t.Errorf("102.9 s is 102 s: started+2 is not before it, the lock is live: %+v", st)
	}
	l.Boot = func() (time.Time, bool) { return time.Unix(1790000103, 0), true }
	if st := l.State(); st.Live {
		t.Errorf("a boot a whole second beyond the slack left the lock live: %+v", st)
	}
}

// D7: what was moved away is judged again when it could not be compared.
func TestTakeDeadPutsBackAMovedLockThatWasNotReadWhenJudged(t *testing.T) {
	l, procs, path := newRunLock(t, 4242)
	procs.Add(platform.Process{PID: 77})
	if err := os.WriteFile(path, []byte(liveBody), 0o644); err != nil {
		t.Fatal(err)
	}
	// judged unreadable (raw nil), but what is there now is a live lock
	taken, err := l.takeDead(RunLockState{Exists: true, Path: path})
	if err != nil || taken {
		t.Fatalf("taken=%v err=%v: a live lock was taken", taken, err)
	}
	if got := readMarker(t, path); got != liveBody {
		t.Errorf("the live lock was not put back: %q", got)
	}
	assertNoStray(t, filepath.Dir(path))
}

func TestTakeDeadTakesAnUnreadJudgedLockThatIsDeadOrEmpty(t *testing.T) {
	l, _, path := newRunLock(t, 4242) // pid 77 is not alive
	for name, body := range map[string]string{"dead": liveBody, "empty": "  \n", "malformed": "abc\n"} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		taken, err := l.takeDead(RunLockState{Exists: true, Path: path})
		if err != nil || !taken {
			t.Errorf("%s: taken=%v err=%v", name, taken, err)
		}
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: the lock is still there", name)
		}
	}
}

func TestTakeDeadDoesNotDeleteWhatItCannotRead(t *testing.T) {
	l, procs, path := newRunLock(t, 4242)
	procs.Add(platform.Process{PID: 77})
	if err := os.WriteFile(path, []byte(liveBody), 0o644); err != nil {
		t.Fatal(err)
	}
	l.readFile = func(name string) ([]byte, error) {
		if strings.Contains(name, ".dead.") {
			return nil, errors.New("virus scanner")
		}
		return os.ReadFile(name)
	}
	taken, err := l.takeDead(RunLockState{Exists: true, Path: path, raw: []byte(liveBody)})
	if taken || !errors.Is(err, ErrRunLockUnusable) {
		t.Fatalf("taken=%v err=%v: an unreadable moved lock was deleted", taken, err)
	}
	if got := readMarker(t, path); got != liveBody {
		t.Errorf("the lock was not put back: %q", got)
	}
	assertNoStray(t, filepath.Dir(path))
}

func assertNoStray(t *testing.T, dir string) {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.Name() != RunLockFile {
			t.Errorf("stray file left: %s", e.Name())
		}
	}
}

// D10: a sharing violation on the read or the delete is retried; a lock that
// still cannot be deleted no longer reads as a debt.
func TestReleaseRetriesASharingViolation(t *testing.T) {
	l, _, path := newRunLock(t, 4242)
	if _, err := l.Claim(RunKindRun, true); err != nil {
		t.Fatal(err)
	}
	reads, removes := 0, 0
	l.readFile = func(name string) ([]byte, error) {
		reads++
		if reads == 1 {
			return nil, &os.PathError{Op: "read", Path: name, Err: syscall.Errno(32)}
		}
		return os.ReadFile(name)
	}
	l.remove = func(name string) error {
		removes++
		if removes == 1 {
			return &os.PathError{Op: "remove", Path: name, Err: syscall.Errno(5)}
		}
		return os.Remove(name)
	}
	ok, err := l.Release()
	if !ok || err != nil || reads != 2 || removes != 2 {
		t.Fatalf("ok=%v err=%v reads=%d removes=%d", ok, err, reads, removes)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Error("the lock is still there")
	}
}

func TestReleaseThatCannotDeleteLeavesNoDebtBehind(t *testing.T) {
	l, _, path := newRunLock(t, 4242)
	if _, err := l.Claim(RunKindMaintain, true); err != nil {
		t.Fatal(err)
	}
	if err := l.SetGateways(2); err != nil {
		t.Fatal(err)
	}
	l.remove = func(name string) error { return &os.PathError{Op: "remove", Path: name, Err: syscall.Errno(32)} }
	ok, err := l.Release()
	if ok || err == nil {
		t.Fatalf("ok=%v err=%v: a failed delete was reported as released", ok, err)
	}
	got := readMarker(t, path)
	if !strings.Contains(got, "gateways:0\ndesktop:0\n") || !strings.HasPrefix(got, "4242\n") {
		t.Errorf("the undeletable lock still reads as a debt: %q", got)
	}
}

// D11: a claim that fails after it took a dead lock away hands the debt back.
func TestClaimThatLosesTheGapHandsTheDeadLocksDebtToTheOtherRun(t *testing.T) {
	l, procs, path := newRunLock(t, 4242)
	procs.Add(platform.Process{PID: 4300})
	dead := "4001\n1789990000\nkind:maintain\ngateways:2\ndesktop:1\n"
	if err := os.WriteFile(path, []byte(dead), 0o644); err != nil {
		t.Fatal(err)
	}
	n := 0
	l.link = func(oldname, newname string) error {
		n++
		if n == 2 { // our publish, after the dead lock was taken: another run got there first
			if err := os.WriteFile(newname, []byte("4300\n1790000050\nkind:run\ngateways:0\ndesktop:0\n"), 0o644); err != nil {
				return err
			}
			return fs.ErrExist
		}
		return os.Link(oldname, newname)
	}
	_, err := l.Claim(RunKindMaintain, false)
	if !errors.Is(err, ErrRunLockHeld) {
		t.Fatalf("err = %v, want the lock held by the other run", err)
	}
	got := readMarker(t, path)
	if !strings.HasPrefix(got, "4300\n") || !strings.Contains(got, "gateways:2\ndesktop:1\n") || !strings.Contains(got, "debtsince:1789990000\n") {
		t.Errorf("the dead lock's debt was lost with the failed claim: %q", got)
	}
}

func TestHandBackWritesTheDeadLockBackWhereNoLockIsLeft(t *testing.T) {
	l, _, path := newRunLock(t, 4242)
	l.handBack(&RunLockInfo{Pid: 4001, Started: 1789990000, Kind: RunKindMaintain, Gateways: 2, Desktop: true})
	st := l.State()
	if !st.Exists || st.Info.Pid != 4001 || st.Info.Gateways != 2 || !st.Info.Desktop || st.Live {
		t.Errorf("state = %+v", st)
	}
	_ = path
	// a lock that owes nothing is not written back
	l2, _, path2 := newRunLock(t, 4242)
	l2.handBack(&RunLockInfo{Pid: 4001, Started: 1789990000, Kind: RunKindRun})
	if _, err := os.Stat(path2); !errors.Is(err, fs.ErrNotExist) {
		t.Error("an empty debt was written back")
	}
}

// D17: the age of a debt survives being carried from lock to lock.
func TestClaimCarriesTheAgeOfTheDebt(t *testing.T) {
	l, _, path := newRunLock(t, 4242)
	if err := os.WriteFile(path, []byte("4001\n1789990000\nkind:maintain\ngateways:1\ndesktop:0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	replaced, err := l.Claim(RunKindRun, false)
	if err != nil || replaced == nil {
		t.Fatalf("replaced=%v err=%v", replaced, err)
	}
	if got := readMarker(t, path); !strings.Contains(got, "debtsince:1789990000\n") {
		t.Errorf("the new lock does not say when the debt began: %q", got)
	}
	// and the next one carries that, not the started time of the one it replaces
	l2 := &RunLock{Home: l.Home, Pid: 5151, Procs: l.Procs, Now: func() time.Time { return time.Unix(1_790_500_000, 0) }}
	if _, err := l2.Claim(RunKindRun, false); !errors.Is(err, ErrRunLockHeld) {
		t.Fatalf("the first run still lives: %v", err)
	}
	l.Procs.(*platform.FakeProcs).Remove(4242)
	l.Procs.(*platform.FakeProcs).Add(platform.Process{PID: 5151})
	if _, err := l2.Claim(RunKindRun, false); err != nil {
		t.Fatal(err)
	}
	if got := readMarker(t, path); !strings.Contains(got, "debtsince:1789990000\n") {
		t.Errorf("the age of the debt was reset by the second carry: %q", got)
	}
	// a lock without a debt says nothing about one
	if info := parseRunLock([]byte("4242\n1790000000\nkind:run\ngateways:0\ndesktop:0\ndebtsince:5\n")); info.DebtSince != 5 {
		t.Errorf("debtsince not parsed: %+v", info)
	}
	if b := l.body(RunLockInfo{Pid: 1, Started: 2, Kind: RunKindRun, DebtSince: 5}); strings.Contains(string(b), "debtsince") {
		t.Errorf("a lock without a debt carries an age: %q", b)
	}
}

// D15: a modification time in the future is not "written just now".
func TestRunLockEmptyFileWithAFutureMtimeIsNotHeldForever(t *testing.T) {
	l, _, path := newRunLock(t, 4242)
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if st := l.State(); !st.Live {
		t.Fatalf("a just-written empty lock must be held: %+v", st)
	}
	future := time.Now().Add(3 * time.Hour)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}
	if st := l.State(); st.Live {
		t.Errorf("an empty lock with a future mtime is held until the clock catches up: %+v", st)
	}
}

// D16: leftovers of a killed claim are swept at the next claim, young ones and
// foreign files stay.
func TestClaimSweepsOldStrayFiles(t *testing.T) {
	l, _, path := newRunLock(t, 4242)
	dir := filepath.Dir(path)
	old := time.Now().Add(-2 * time.Hour)
	mk := func(name string, mtime time.Time) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatal(err)
		}
		return p
	}
	gone := []string{
		mk(RunLockFile+".4001.1.1.tmp", old),
		mk(RunLockFile+".dead.4001.1.1", old),
		mk("."+RunLockFile+".tmp-123", old),
	}
	keep := []string{
		mk(RunLockFile+".4002.2.2.tmp", time.Now()),
		mk(RunLockFile+".dead.4002.2.2", time.Now()),
		mk("notes.tmp", old),
		mk("other.dead.1", old),
	}
	if _, err := l.Claim(RunKindRun, false); err != nil {
		t.Fatal(err)
	}
	for _, p := range gone {
		if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s was not swept", filepath.Base(p))
		}
	}
	for _, p := range keep {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was swept: %v", filepath.Base(p), err)
		}
	}
}
