package hermes

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
)

// lockVectors are shared with gateway_watchdog.py's tests: both sides must
// read a lock body the same way.
type lockVectors struct {
	Parse []struct {
		Name      string   `json:"name"`
		Body      string   `json:"body"`
		Pid       int      `json:"pid"`
		Started   int64    `json:"started"`
		CT        *float64 `json:"ct"`
		Kind      string   `json:"kind"`
		Gateways  int      `json:"gateways"`
		Desktop   bool     `json:"desktop"`
		Malformed bool     `json:"malformed"`
	} `json:"parse"`
	Live []struct {
		Name    string          `json:"name"`
		Body    string          `json:"body"`
		Alive   bool            `json:"alive"`
		Created json.RawMessage `json:"created"` // unix seconds, "same" or null (unreadable)
		Boot    *float64        `json:"boot"`
		Live    bool            `json:"live"`
	} `json:"live"`
}

func loadVectors(t *testing.T) lockVectors {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "runlock_vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v lockVectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Parse) < 40 || len(v.Live) < 10 {
		t.Fatalf("vector file looks cut: %d parse, %d live", len(v.Parse), len(v.Live))
	}
	return v
}

func deref(f *float64) any {
	if f == nil {
		return nil
	}
	return *f
}

func TestRunLockParsesTheSharedVectors(t *testing.T) {
	for _, c := range loadVectors(t).Parse {
		got := parseRunLock([]byte(c.Body))
		ok := got.Pid == c.Pid && got.Started == c.Started && got.Kind == c.Kind && got.Gateways == c.Gateways &&
			got.Desktop == c.Desktop && got.Malformed == c.Malformed && (got.CT == nil) == (c.CT == nil) &&
			(got.CT == nil || *got.CT == *c.CT)
		if !ok {
			t.Errorf("%s: parse(%q) = %+v (ct %v), want pid %d started %d ct %v kind %q gateways %d desktop %v malformed %v",
				c.Name, c.Body, got, deref(got.CT), c.Pid, c.Started, deref(c.CT), c.Kind, c.Gateways, c.Desktop, c.Malformed)
		}
	}
}

func TestRunLockJudgesTheSharedLivenessVectors(t *testing.T) {
	for _, c := range loadVectors(t).Live {
		procs := platform.NewFakeProcs()
		if c.Alive {
			procs.Add(platform.Process{PID: 4242})
			procs.Add(platform.Process{PID: 4}) // what an oversized pid truncated to 32 bits would hit
		}
		home := t.TempDir()
		l := &RunLock{Home: home, Pid: 1, Procs: procs}
		var created float64
		switch s := strings.TrimSpace(string(c.Created)); s {
		case "null":
			l.Created = func(int) (time.Time, bool) { return time.Time{}, false }
		case `"same"`:
			l.Created = func(int) (time.Time, bool) { return epochTime(1790000000), true }
		default:
			if err := json.Unmarshal(c.Created, &created); err != nil {
				t.Fatalf("%s: created %s", c.Name, s)
			}
			l.Created = func(int) (time.Time, bool) { return epochTime(created), true }
		}
		if c.Boot != nil {
			boot := epochTime(*c.Boot)
			l.Boot = func() (time.Time, bool) { return boot, true }
		}
		path := filepath.Join(home, RunLockFile)
		if err := os.WriteFile(path, []byte(c.Body), 0o644); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-time.Hour) // an empty lock counts as held only while it is young
		_ = os.Chtimes(path, old, old)
		if st := l.State(); st.Live != c.Live {
			t.Errorf("%s: live = %v (%s), want %v", c.Name, st.Live, st.Why, c.Live)
		}
	}
}

func claimer(t *testing.T, home string, pid int, procs *platform.FakeProcs) *RunLock {
	t.Helper()
	procs.Add(platform.Process{PID: pid})
	return &RunLock{Home: home, Pid: pid, Procs: procs, Now: func() time.Time { return time.Unix(1_790_000_000, 0) }}
}

func TestRunLockAProcessThisUserCannotOpenIsNotARun(t *testing.T) {
	l, procs, path := newRunLock(t, 4242)
	procs.Add(platform.Process{PID: 4}) // alive, but its creation time cannot be read (access denied)
	l.Created = func(pid int) (time.Time, bool) { return time.Time{}, false }
	if err := os.WriteFile(path, []byte("4\n1790000000\nct:1790000000.000\nkind:maintain\ngateways:1\ndesktop:1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st := l.State()
	if st.Live || !st.Exists || st.Info.Gateways != 1 || !strings.Contains(st.Why, "cannot be opened") {
		t.Fatalf("an un-openable pid held the lock live: %+v", st)
	}
	// and the lock is replaced, with what it owed handed back
	replaced, err := l.Claim(RunKindRun, false)
	if err != nil || replaced == nil || replaced.Gateways != 1 || !replaced.Desktop {
		t.Fatalf("claim over it = %+v, %v", replaced, err)
	}
	if got := readMarker(t, path); !strings.Contains(got, "gateways:1\ndesktop:1\n") || !strings.HasPrefix(got, "4242\n") {
		t.Errorf("the new lock lost the debt: %q", got)
	}
}

func TestRunLockStartedBeforeTheLastBootIsDead(t *testing.T) {
	l, procs, path := newRunLock(t, 4242)
	procs.Add(platform.Process{PID: 77})
	if err := os.WriteFile(path, []byte("77\n1789000000\nkind:run\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st := l.State(); !st.Live {
		t.Fatalf("no boot time known: must stay live: %+v", st)
	}
	l.Boot = func() (time.Time, bool) { return time.Unix(1789500000, 0), true }
	if st := l.State(); st.Live || !strings.Contains(st.Why, "boot") {
		t.Errorf("a lock from before the boot is live: %+v", st)
	}
	l.Boot = func() (time.Time, bool) { return time.Unix(1788000000, 0), true }
	if st := l.State(); !st.Live {
		t.Errorf("a lock from after the boot is dead: %+v", st)
	}
}

func TestRunLockAFreshEmptyLockIsHeldAnOldOneIsDead(t *testing.T) {
	l, _, path := newRunLock(t, 4242)
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	st := l.State()
	if !st.Exists || !st.Live {
		t.Fatalf("a fresh empty lock must count as held: %+v", st)
	}
	if _, err := l.Claim(RunKindRun, false); !errors.Is(err, ErrRunLockHeld) {
		t.Fatalf("claim over a fresh empty lock = %v, want ErrRunLockHeld", err)
	}
	if err := l.Remove(); !errors.Is(err, ErrRunLockHeld) {
		t.Fatalf("Remove of a fresh empty lock = %v, want ErrRunLockHeld", err)
	}
	if b, _ := os.ReadFile(path); len(b) != 0 {
		t.Fatalf("a refused claim wrote into the lock: %q", b)
	}
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if st := l.State(); st.Live {
		t.Fatalf("an old empty lock must be dead: %+v", st)
	}
	if _, err := l.Claim(RunKindRun, false); err != nil {
		t.Fatalf("claim over an old empty lock: %v", err)
	}
	// a malformed body is dead at once, however fresh
	if _, err := l.Release(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("4294967300\n1\nkind:maintain\ngateways:1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st := l.State(); st.Live || !st.Info.Malformed {
		t.Errorf("a pid beyond 32 bits must be a malformed, dead lock: %+v", st)
	}
}

func TestRunLockIsNeverVisibleEmptyWhileItIsBeingClaimed(t *testing.T) {
	l, _, path := newRunLock(t, 4242)
	var sawBody string
	l.link = func(oldname, newname string) error {
		// the moment before the name appears: the body is already complete
		b, _ := os.ReadFile(oldname)
		sawBody = string(b)
		if _, err := os.Stat(newname); err == nil {
			t.Error("the lock name exists before the link")
		}
		return os.Link(oldname, newname)
	}
	if _, err := l.Claim(RunKindMaintain, true); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sawBody, "4242\n1790000000\n") || !strings.Contains(sawBody, "kind:maintain") {
		t.Errorf("body at link time = %q", sawBody)
	}
	if got := readMarker(t, path); got != sawBody {
		t.Errorf("published %q, was linked as %q", got, sawBody)
	}
	left, _ := filepath.Glob(path + ".*")
	if len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

func TestRunLockWithoutHardLinksFallsBackToAnExclusiveCreate(t *testing.T) {
	l, _, path := newRunLock(t, 4242)
	l.link = func(string, string) error { return errors.New("hard links are not supported here") }
	if _, err := l.Claim(RunKindRun, false); err != nil {
		t.Fatal(err)
	}
	if got := readMarker(t, path); !strings.HasPrefix(got, "4242\n") {
		t.Errorf("lock = %q", got)
	}
	// and the second run still finds it taken
	procs := platform.NewFakeProcs()
	procs.Add(platform.Process{PID: 4242})
	other := claimer(t, l.Home, 4343, procs)
	other.link = l.link
	if _, err := other.Claim(RunKindRun, false); !errors.Is(err, ErrRunLockHeld) {
		t.Errorf("second claim = %v", err)
	}
}

func TestRunLockOnlyOneOfManyConcurrentClaimsWins(t *testing.T) {
	home := t.TempDir()
	procs := platform.NewFakeProcs()
	const n = 12
	var wg sync.WaitGroup
	results := make([]error, n)
	// a dead lock is there to start with: all of them race to replace it
	if err := os.WriteFile(filepath.Join(home, RunLockFile), []byte("99\n1\nkind:maintain\ngateways:1\ndesktop:0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	locks := make([]*RunLock, n)
	for i := range locks {
		locks[i] = claimer(t, home, 5000+i, procs)
	}
	start := make(chan struct{})
	for i := range locks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, results[i] = locks[i].Claim(RunKindRun, false)
		}()
	}
	close(start)
	wg.Wait()
	wins := 0
	for i, err := range results {
		switch {
		case err == nil:
			wins++
		case !errors.Is(err, ErrRunLockHeld):
			t.Errorf("claimer %d: %v (a loser must see ErrRunLockHeld)", i, err)
		}
	}
	if wins != 1 {
		t.Fatalf("%d claimers won the lock, want exactly 1", wins)
	}
	b, _ := os.ReadFile(filepath.Join(home, RunLockFile))
	holder := parseRunLock(b).Pid
	for i, l := range locks {
		if (results[i] == nil) != (l.Pid == holder) {
			t.Errorf("the lock names pid %d, but claimer %d (pid %d) got %v", holder, i, l.Pid, results[i])
		}
	}
	if left, _ := filepath.Glob(filepath.Join(home, RunLockFile+".*")); len(left) != 0 {
		t.Errorf("files left behind: %v", left)
	}
}

// A racer that judged the old dead lock and then finds a fresh live lock
// where it looks must not delete that one.
func TestRunLockReplacingADeadLockPutsBackALiveOneThatAppearedMeanwhile(t *testing.T) {
	l, procs, path := newRunLock(t, 4242)
	deadBody := []byte("99\n1\nkind:maintain\ngateways:1\ndesktop:0\n")
	if err := os.WriteFile(path, deadBody, 0o644); err != nil {
		t.Fatal(err)
	}
	st := l.State() // judged dead
	if st.Live || !st.Exists {
		t.Fatalf("setup: %+v", st)
	}
	// another run replaces it right now
	procs.Add(platform.Process{PID: 77})
	liveBody := []byte("77\n1790000000\nkind:run\ngateways:0\ndesktop:0\n")
	if err := os.WriteFile(path, liveBody, 0o644); err != nil {
		t.Fatal(err)
	}
	taken, err := l.takeDead(st)
	if err != nil || taken {
		t.Fatalf("takeDead = %v, %v; want it to leave the live lock alone", taken, err)
	}
	if got := readMarker(t, path); got != string(liveBody) {
		t.Fatalf("the live lock was lost or changed: %q", got)
	}
	if left, _ := filepath.Glob(path + ".dead.*"); len(left) != 0 {
		t.Errorf("moved file left behind: %v", left)
	}
}

func TestRunLockSetGatewaysNeverLowersWhatAnEarlierRunOwed(t *testing.T) {
	l, _, path := newRunLock(t, 4242)
	if err := os.WriteFile(path, []byte("99\n1\nkind:maintain\ngateways:3\ndesktop:1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Claim(RunKindMaintain, false); err != nil {
		t.Fatal(err)
	}
	if err := l.SetGateways(1); err != nil {
		t.Fatal(err)
	}
	if got := readMarker(t, path); !strings.Contains(got, "gateways:3\ndesktop:1\n") {
		t.Errorf("the owed debt was lowered or lost: %q", got)
	}
}
