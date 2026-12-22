package statedb

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestFakeHermesPython is re-executed as the stand-in for Hermes' Python (the
// request's ArgsBeforeScript points the test binary here). FAKE_HERMES_MODE
// says what it does; argv after "--" is: script, checkout, database copy.
func TestFakeHermesPython(t *testing.T) {
	mode := os.Getenv("FAKE_HERMES_MODE")
	if mode == "" {
		return
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	db := args[2]
	// Record what the child sees, so the tests can check the environment.
	if f := os.Getenv("FAKE_HERMES_SEEN"); f != "" {
		wd, _ := os.Getwd()
		_ = os.WriteFile(f, []byte(strings.Join([]string{os.Getenv("HERMES_HOME"), os.Getenv("PYTHONIOENCODING"), db, wd}, "\n")), 0o600)
	}
	line := func(s string) { fmt.Println(HermesCheckTag + s) }
	switch mode {
	case "nowork":
		line(`{"ok":true,"work":false,"hermes":"0.23.5","api":"persistence_assembly.open_store_admin"}`)
	case "work":
		line(`{"ok":true,"work":true,"hermes":"0.23.2","api":"hermes_state.SessionDB"}`)
	case "noisy": // other output around the one result line is fine
		fmt.Println("warning: something from an import")
		fmt.Fprintln(os.Stderr, "stderr noise")
		line(`{"ok":true,"work":false,"hermes":"","api":"x"}`)
	case "importfail":
		fmt.Fprintln(os.Stderr, "Traceback (most recent call last):\nModuleNotFoundError: No module named 'psutil'")
		os.Exit(1)
	case "exception":
		line(`{"ok":false,"error":"OperationalError: database disk image is malformed"}`)
	case "garbage":
		fmt.Println("hello, this is not the result")
	case "notjson":
		line("{oops")
	case "twolines":
		line(`{"ok":true,"work":true}`)
		line(`{"ok":true,"work":false}`)
	case "nowork-field": // ok without an answer
		line(`{"ok":true}`)
	case "badexit": // a good line but a failing exit is still a failure
		line(`{"ok":true,"work":false}`)
		os.Exit(3)
	case "hang": // starts a grandchild, then never answers
		gc := exec.Command(os.Args[0], "-test.run=TestFakeHermesPython", "--", "x", "y", "z")
		gc.Env = append(os.Environ(), "FAKE_HERMES_MODE=sleep")
		if err := gc.Start(); err == nil {
			_ = os.WriteFile(os.Getenv("FAKE_HERMES_PIDS"), []byte(strconv.Itoa(os.Getpid())+"\n"+strconv.Itoa(gc.Process.Pid)), 0o600)
		}
		time.Sleep(time.Minute)
	case "sleep":
		time.Sleep(time.Minute)
	case "writesource": // changes the verified copy while it runs (must not happen)
		_ = os.WriteFile(os.Getenv("FAKE_HERMES_SOURCE"), []byte("changed"), 0o600)
		line(`{"ok":true,"work":false}`)
	case "mutate": // Hermes migrating its own (throwaway) copy is expected
		f, err := os.OpenFile(db, os.O_WRONLY|os.O_APPEND, 0)
		if err == nil {
			_, _ = f.WriteString("migrated")
			_ = f.Close()
		}
		_ = os.WriteFile(filepath.Join(os.Getenv("HERMES_HOME"), "hermes.log"), []byte("log"), 0o600)
		line(`{"ok":true,"work":false}`)
	}
	os.Exit(0)
}

type fakeEnv struct {
	req    HermesCheckReq
	source string
	scr    string
}

func newFakeEnv(t *testing.T, mode string) *fakeEnv {
	t.Helper()
	t.Setenv("FAKE_HERMES_MODE", mode)
	dir := t.TempDir()
	src := filepath.Join(dir, "backup", "default-20261201-100000.db")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte(strings.Repeat("SQLite format 3\x00", 4096)), 0o600); err != nil {
		t.Fatal(err)
	}
	scr := filepath.Join(dir, "cache", "scratch")
	ck := filepath.Join(dir, "hermes-agent")
	_ = os.MkdirAll(ck, 0o755)
	t.Setenv("FAKE_HERMES_SOURCE", src)
	return &fakeEnv{source: src, scr: scr, req: HermesCheckReq{
		Python: os.Args[0], ArgsBeforeScript: []string{"-test.run=TestFakeHermesPython", "--"},
		Checkout: ck, Source: src, ScratchRoot: scr,
		Free:    func(string) (uint64, error) { return 100 << 30, nil },
		MinFree: 5 << 30, Timeout: 30 * time.Second,
	}}
}

func scratchLeft(t *testing.T, scr string) []string {
	t.Helper()
	ents, err := os.ReadDir(scr)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out
}

func TestHermesCheckAnswers(t *testing.T) {
	for _, tc := range []struct {
		mode string
		work bool
		api  string
	}{
		{"nowork", false, "persistence_assembly.open_store_admin"},
		{"work", true, "hermes_state.SessionDB"},
		{"noisy", false, "x"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			e := newFakeEnv(t, tc.mode)
			sum, _ := FileSHA256(e.source)
			res := HermesOptimizeCheck(context.Background(), e.req)
			if !res.Answered || res.Work != tc.work || res.API != tc.api {
				t.Fatalf("res = %+v", res)
			}
			if left := scratchLeft(t, e.scr); len(left) != 0 {
				t.Errorf("throwaway not deleted: %v", left)
			}
			if after, _ := FileSHA256(e.source); after != sum {
				t.Error("the verified copy changed")
			}
		})
	}
}

func TestHermesCheckEnvironment(t *testing.T) {
	e := newFakeEnv(t, "nowork")
	seen := filepath.Join(t.TempDir(), "seen.txt")
	t.Setenv("FAKE_HERMES_SEEN", seen)
	t.Setenv("HERMES_HOME", "should-be-replaced")
	if res := HermesOptimizeCheck(context.Background(), e.req); !res.Answered {
		t.Fatalf("res = %+v", res)
	}
	b, _ := os.ReadFile(seen)
	got := strings.Split(string(b), "\n")
	if len(got) != 4 {
		t.Fatalf("seen = %q", b)
	}
	home, enc, db, wd := got[0], got[1], got[2], got[3]
	if !strings.HasPrefix(home, e.scr) || strings.Contains(home, "should-be-replaced") {
		t.Errorf("HERMES_HOME = %q, want a folder under the scratch root", home)
	}
	if enc != "utf-8" {
		t.Errorf("PYTHONIOENCODING = %q", enc)
	}
	if !strings.HasPrefix(db, e.scr) || db == e.source {
		t.Errorf("database path = %q, must be a throwaway under the scratch root, not the copy", db)
	}
	if !samePath(wd, e.req.Checkout) {
		t.Errorf("cwd = %q, want the checkout %q", wd, e.req.Checkout)
	}
}

func samePath(a, b string) bool {
	ai, e1 := os.Stat(a)
	bi, e2 := os.Stat(b)
	return e1 == nil && e2 == nil && os.SameFile(ai, bi)
}

func TestHermesCheckFailures(t *testing.T) {
	for _, tc := range []struct{ mode, want string }{
		{"importfail", "psutil"},
		{"exception", "malformed"},
		{"garbage", "no single result line"},
		{"notjson", "not JSON"},
		{"twolines", "no single result line"},
		{"nowork-field", "no answer"},
		{"badexit", "exit code 3"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			e := newFakeEnv(t, tc.mode)
			sum, _ := FileSHA256(e.source)
			res := HermesOptimizeCheck(context.Background(), e.req)
			if res.Answered || !strings.Contains(res.Reason, tc.want) {
				t.Fatalf("res = %+v, want a failure containing %q", res, tc.want)
			}
			if left := scratchLeft(t, e.scr); len(left) != 0 {
				t.Errorf("throwaway not deleted after a failure: %v", left)
			}
			if after, _ := FileSHA256(e.source); after != sum {
				t.Error("the verified copy changed")
			}
		})
	}
}

func TestHermesCheckTimeoutKillsTreeAndDeletesThrowaway(t *testing.T) {
	e := newFakeEnv(t, "hang")
	pids := filepath.Join(t.TempDir(), "pids.txt")
	t.Setenv("FAKE_HERMES_PIDS", pids)
	e.req.Timeout = 3 * time.Second
	var killed []int
	e.req.KillTree = func(pid int) error {
		killed = append(killed, pid)
		// Stand-in for a real tree kill: stop the child and the grandchild it
		// recorded (the real one is platform.Procs.KillTree).
		if b, err := os.ReadFile(pids); err == nil {
			for _, f := range strings.Fields(string(b)) {
				if n, err := strconv.Atoi(f); err == nil {
					if p, err := os.FindProcess(n); err == nil {
						_ = p.Kill()
					}
				}
			}
		}
		return nil
	}
	start := time.Now()
	res := HermesOptimizeCheck(context.Background(), e.req)
	if res.Answered || !strings.Contains(res.Reason, "no answer within 3 s") {
		t.Fatalf("res = %+v", res)
	}
	if time.Since(start) > 25*time.Second {
		t.Errorf("took %v", time.Since(start))
	}
	if len(killed) != 1 {
		t.Errorf("KillTree calls = %v, want one", killed)
	}
	b, _ := os.ReadFile(pids)
	if f := strings.Fields(string(b)); len(f) != 2 {
		t.Errorf("child and grandchild pids = %q", b)
	}
	if left := scratchLeft(t, e.scr); len(left) != 0 {
		t.Errorf("throwaway not deleted after the timeout: %v", left)
	}
}

func TestHermesCheckDiskHeadroom(t *testing.T) {
	e := newFakeEnv(t, "nowork")
	st, _ := os.Stat(e.source)
	for name, free := range map[string]uint64{
		"less than the file":         uint64(st.Size()) / 2,
		"file but not the floor":     uint64(st.Size()) + uint64(WALAllowance) + 4<<30,
		"exactly the file, no floor": uint64(st.Size()) + uint64(WALAllowance) + 5<<30 - 1,
	} {
		e.req.Free = func(string) (uint64, error) { return free, nil }
		res := HermesOptimizeCheck(context.Background(), e.req)
		if res.Answered || !strings.Contains(res.Reason, "throwaway copy needs") {
			t.Errorf("%s: res = %+v", name, res)
		}
		if left := scratchLeft(t, e.scr); len(left) != 0 {
			t.Errorf("%s: left %v", name, left)
		}
	}
	e.req.Free = func(string) (uint64, error) { return uint64(st.Size()) + uint64(WALAllowance) + 5<<30, nil }
	if res := HermesOptimizeCheck(context.Background(), e.req); !res.Answered {
		t.Errorf("exactly enough: %+v", res)
	}
	e.req.Free = func(string) (uint64, error) { return 0, os.ErrPermission }
	if res := HermesOptimizeCheck(context.Background(), e.req); res.Answered || !strings.Contains(res.Reason, "could not be read") {
		t.Errorf("free unreadable: %+v", res)
	}
}

func TestHermesCheckMissingPieces(t *testing.T) {
	e := newFakeEnv(t, "nowork")
	for name, mut := range map[string]func(*HermesCheckReq){
		"python":   func(r *HermesCheckReq) { r.Python = "" },
		"checkout": func(r *HermesCheckReq) { r.Checkout = "" },
		"source":   func(r *HermesCheckReq) { r.Source = "" },
		"gone":     func(r *HermesCheckReq) { r.Source = filepath.Join(r.ScratchRoot, "nope.db") },
	} {
		req := e.req
		mut(&req)
		if res := HermesOptimizeCheck(context.Background(), req); res.Answered || res.Reason == "" {
			t.Errorf("%s: res = %+v", name, res)
		}
	}
}

func TestHermesCheckNeverTouchesSource(t *testing.T) {
	// Hermes migrating its throwaway copy (and writing a log into the throwaway
	// home) must not reach the verified copy.
	e := newFakeEnv(t, "mutate")
	sum, _ := FileSHA256(e.source)
	st, _ := os.Stat(e.source)
	res := HermesOptimizeCheck(context.Background(), e.req)
	if !res.Answered {
		t.Fatalf("res = %+v", res)
	}
	st2, _ := os.Stat(e.source)
	if after, _ := FileSHA256(e.source); after != sum || st2.Size() != st.Size() || !st2.ModTime().Equal(st.ModTime()) {
		t.Error("the verified copy changed (sha256, size or mtime)")
	}
	if left := scratchLeft(t, e.scr); len(left) != 0 {
		t.Errorf("throwaway not deleted: %v", left)
	}
}

func TestHermesCheckSourceChangedIsFailure(t *testing.T) {
	e := newFakeEnv(t, "writesource")
	res := HermesOptimizeCheck(context.Background(), e.req)
	if res.Answered || !strings.Contains(res.Reason, "verified copy changed") {
		t.Fatalf("res = %+v", res)
	}
}

func TestHermesCheckCancelled(t *testing.T) {
	e := newFakeEnv(t, "sleep")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res := HermesOptimizeCheck(ctx, e.req)
	if res.Answered {
		t.Fatalf("res = %+v", res)
	}
	if left := scratchLeft(t, e.scr); len(left) != 0 {
		t.Errorf("throwaway not deleted: %v", left)
	}
}

// TestHermesCheckReal runs the check with a real Hermes Python on a database
// copy. It is off unless HSU_REAL_HERMES_PYTHON, HSU_REAL_HERMES_CHECKOUT and
// HSU_REAL_HERMES_DB are set (the db must be a COPY, never a live file; the
// check itself works on a further throwaway copy of it).
func TestHermesCheckReal(t *testing.T) {
	py, ck, db := os.Getenv("HSU_REAL_HERMES_PYTHON"), os.Getenv("HSU_REAL_HERMES_CHECKOUT"), os.Getenv("HSU_REAL_HERMES_DB")
	if py == "" || ck == "" || db == "" {
		t.Skip("HSU_REAL_HERMES_* not set")
	}
	before, err := FileSHA256(db)
	if err != nil {
		t.Fatal(err)
	}
	res := HermesOptimizeCheck(context.Background(), HermesCheckReq{
		Python: py, Checkout: ck, Source: db, ScratchRoot: filepath.Join(filepath.Dir(db), "scratch"),
		Free: func(string) (uint64, error) { return 1 << 40, nil }, Timeout: 10 * time.Minute,
	})
	t.Logf("RESULT %+v", res)
	if after, _ := FileSHA256(db); after != before {
		t.Error("the source copy changed")
	}
	if !res.Answered {
		t.Fatalf("no answer: %s", res.Reason)
	}
}
