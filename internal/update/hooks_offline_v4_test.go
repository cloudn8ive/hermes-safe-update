package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudn8ive/hermes-safe-update/internal/apperr"
	"github.com/cloudn8ive/hermes-safe-update/internal/config"
	"github.com/cloudn8ive/hermes-safe-update/internal/execx"
	"github.com/cloudn8ive/hermes-safe-update/internal/hermes"
	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
	"github.com/cloudn8ive/hermes-safe-update/internal/statedb"
	"github.com/cloudn8ive/hermes-safe-update/internal/ui"
)

// Tests of the final review of the offline hooks (v3 -> v4): the holder check
// after every hook, the run lock that is never stale-live and never fails
// open, the debt of a dead run, and the probe's edges.

// ---- 1: one hook at a time, a holder check after each ----

// twoHooks gives the world a second offline hook, "tidy"; it counts its runs.
func twoHooks(w *offlineWorld) *int {
	w.cfg.Hooks = []config.Hook{
		{Name: "archive", When: config.HookOffline, Run: []string{"archive.exe"}},
		{Name: "tidy", When: config.HookOffline, Run: []string{"tidy.exe"}},
	}
	n := new(int)
	w.runner.OnFunc([]string{"tidy.exe"}, func(execx.Cmd) execx.Result {
		*n++
		*w.order = append(*w.order, "tidy")
		return execx.Result{Output: "tidied"}
	})
	return n
}

func TestAGatewayThatComesBackDuringHookOneStopsHookTwo(t *testing.T) {
	for name, w := range map[string]*offlineWorld{"maintain": maintainWorld(t), "update": newOfflineWorld(t)} {
		t.Run(name, func(t *testing.T) {
			tidy := twoHooks(w)
			w.onHook = func() *execx.Result { w.procs.Add(extraGateway(201)); return nil } // hook 1: a supervisor restarts the gateway
			_ = w.run()
			if w.ran != 1 || *tidy != 0 {
				t.Fatalf("archive ran %d times, tidy %d: hook 2 must not start while a gateway holds state.db\n%s", w.ran, *tidy, w.output())
			}
			w.mustContain("the hook ran with a holder present", "still held by gateway (pid 201)",
				"tidy (offline)", "skipped: a process held the session database after the offline hook archive",
				"the remaining 1 offline hook(s) did not start")
			if !slices.ContainsFunc(w.lastRun.Facts.OfflineProblems, func(p string) bool { return strings.Contains(p, "1 offline hook(s) did not start") }) {
				t.Errorf("OfflineProblems = %v", w.lastRun.Facts.OfflineProblems)
			}
			var skipped bool
			for _, row := range w.lastRun.Facts.HookRows {
				skipped = skipped || (row.Key == "tidy (offline)" && row.Verdict != nil && *row.Verdict == ui.VerdictAttention)
			}
			if !skipped {
				t.Errorf("no attention row for the skipped hook: %+v", w.lastRun.Facts.HookRows)
			}
		})
	}
}

func TestAHolderAfterTheSecondOfThreeHooksStopsTheThird(t *testing.T) {
	w := newOfflineWorld(t)
	tidy, third := 0, 0
	w.cfg.Hooks = []config.Hook{
		{Name: "archive", When: config.HookOffline, Run: []string{"archive.exe"}},
		{Name: "tidy", When: config.HookOffline, Run: []string{"tidy.exe"}},
		{Name: "vacuum", When: config.HookOffline, Run: []string{"vacuum.exe"}},
	}
	w.runner.OnFunc([]string{"tidy.exe"}, func(execx.Cmd) execx.Result {
		tidy++
		w.procs.Add(extraGateway(201)) // a gateway appears during hook 2
		return execx.Result{Output: "tidied"}
	})
	w.runner.OnFunc([]string{"vacuum.exe"}, func(execx.Cmd) execx.Result { third++; return execx.Result{} })
	_ = w.run()
	if w.ran != 1 || tidy != 1 || third != 0 {
		t.Fatalf("archive %d, tidy %d, vacuum %d; want 1, 1, 0\n%s", w.ran, tidy, third, w.output())
	}
	w.mustContain("vacuum (offline)", "skipped: a process held the session database after the offline hook tidy")
}

func TestEveryOfflineHookIsCheckedAfterItAndAllRunWhenNothingHoldsTheDatabase(t *testing.T) {
	w := newOfflineWorld(t)
	tidy := twoHooks(w)
	var run *Run
	w.onRun = func(r *Run) { run = r }
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.ran != 1 || *tidy != 1 || strings.Join(*w.order, ",") != "hook,tidy" {
		t.Fatalf("order = %v", *w.order)
	}
	// one before the copy, one right before the hooks, one after each hook
	if run.holderChecks != 4 {
		t.Errorf("holder checks = %d, want 4", run.holderChecks)
	}
}

// A hook that fails does not make the next one wait: only a holder does.
func TestAFailedHookStillLetsTheNextOneRun(t *testing.T) {
	w := newOfflineWorld(t)
	tidy := twoHooks(w)
	w.onHook = func() *execx.Result { return &execx.Result{Code: 3, Output: "boom"} }
	_ = w.run()
	if w.ran != 1 || *tidy != 1 {
		t.Fatalf("archive %d, tidy %d", w.ran, *tidy)
	}
}

// ---- 2: the lock is never stale-live, and says how to clear it ----

func TestALockOfAProcessThisUserCannotOpenIsDeadNotLiveForever(t *testing.T) {
	h := newHarness(t)
	h.mode = ModeMaintain
	h.cfg.Hooks = nil
	path := h.withLock(t)
	h.runLock.(*hermes.RunLock).Created = func(int) (time.Time, bool) { return time.Time{}, false }
	// pid 4 exists but cannot be opened by this user: no Safe Update run
	h.procs.Add(platform.Process{PID: 4, Name: "svchost.exe"})
	if err := os.WriteFile(path, []byte("4\n1790000000\nct:1790000000.000\nkind:maintain\ngateways:0\ndesktop:0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := h.run("unattended"); err != nil {
		t.Fatalf("a stale lock of an un-openable pid blocked the run: %v\n%s", err, h.output())
	}
	if got := readLock(path); got != "" {
		t.Errorf("the stale lock is still there: %q", got)
	}
}

func TestTheStopForALiveLockNamesTheFileAndHowToClearIt(t *testing.T) {
	w := maintainWorld(t)
	path := w.withLock(t)
	w.otherRun(t, path, 4001, true, hermes.RunKindMaintain, 0, false)
	err := w.run()
	if !errors.Is(err, apperr.ErrPreflightStop) || apperr.ExitCode(err) != apperr.PreflightStop {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	w.mustContain(hermes.RunLockFile, "delete the file", "If no Safe Update run is going")
}

// A lock file that is still being written (empty, a moment old) is a run in
// progress, not a dead lock to delete.
func TestAFreshEmptyLockFileStopsTheRunAndIsLeftAlone(t *testing.T) {
	w := maintainWorld(t)
	path := w.withLock(t)
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	err := w.run()
	if !errors.Is(err, apperr.ErrPreflightStop) || apperr.ExitCode(err) != apperr.PreflightStop {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if _, serr := os.Stat(path); serr != nil {
		t.Errorf("the lock file was removed: %v", serr)
	}
	if calls := w.app.Calls(); len(calls) != 0 || w.ran != 0 || w.gw.stops != 0 {
		t.Errorf("something was done: app=%v ran=%d stops=%d", calls, w.ran, w.gw.stops)
	}
	w.mustContain("empty and was written just now")
}

// unusableLock is a lock that can never be claimed (a read-only home, a dead
// lock that cannot be deleted).
type unusableLock struct{ path string }

func (unusableLock) State() hermes.RunLockState { return hermes.RunLockState{} }
func (u unusableLock) Claim(string, bool) (*hermes.RunLockInfo, error) {
	return nil, fmt.Errorf("%w: create %q: access is denied", hermes.ErrRunLockUnusable, u.path)
}
func (unusableLock) SetGateways(int) error  { return nil }
func (unusableLock) Release() (bool, error) { return false, nil }
func (unusableLock) Remove() error          { return nil }
func (u unusableLock) Path() string         { return u.path }
func (u unusableLock) String() string       { return u.path }
func TestALockThatCannotBeClaimedStopsTheRunBeforeAnythingIsClosed(t *testing.T) {
	for name, w := range map[string]*offlineWorld{"maintain": maintainWorld(t), "update": newOfflineWorld(t)} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(tHome, hermes.RunLockFile)
			w.runLock = unusableLock{path: path}
			err := w.run()
			if !errors.Is(err, apperr.ErrPreflightStop) || apperr.ExitCode(err) != apperr.PreflightStop {
				t.Fatalf("err = %v, want exit 4\n%s", err, w.output())
			}
			if calls := w.app.Calls(); len(calls) != 0 || w.ran != 0 || w.gw.stops != 0 || w.updates != 0 {
				t.Errorf("the run went on without its lock: app=%v ran=%d stops=%d updates=%d", calls, w.ran, w.gw.stops, w.updates)
			}
			w.mustContain("the run lock cannot be used", "delete the file "+path)
		})
	}
}

// ---- 3, 5, 7, 12: the restore after a dead maintenance ----

func deadMaintenance(t *testing.T) (*harness, string, *platform.FakeAccess) {
	t.Helper()
	h := newHarness(t)
	h.mode = ModeMaintain
	h.cfg.Hooks = nil // nothing to do: the run ends right after the pre-flight
	path := h.withLock(t)
	h.otherRun(t, path, 4002, false, hermes.RunKindMaintain, 1, true)
	h.procs.Remove(200) // the gateway and the desktop app it stopped are down
	h.procs.Remove(100)
	return h, path, h.plat.Access.(*platform.FakeAccess)
}

// The killed maintenance's hook may still be writing state.db: nothing is
// started while something unknown has it open, the debt stays in the lock, and
// the next run that finds the file free puts it back.
func TestDeadMaintenanceRestoreWaitsForAProcessThatHasTheDatabaseOpen(t *testing.T) {
	h, path, access := deadMaintenance(t)
	db := filepath.Join(tHome, "state.db")
	access.Set(platform.AccessModify, db, platform.AccessResult{Busy: true})
	if err := h.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if h.gw.starts != 0 || slices.Contains(h.app.Calls(), "launch "+tDesktop) {
		t.Fatalf("starts=%d app=%v: something was started while a process had state.db open", h.gw.starts, h.app.Calls())
	}
	if got := readLock(path); !strings.Contains(got, "gateways:1\ndesktop:1\n") {
		t.Errorf("the debt was dropped with the lock: %q", got)
	}
	h.mustContain("nothing was started: still held by a process that has state.db open", "may be a hook of that maintenance", "still owes 1 gateway process(es) and the desktop app")
	// the holder is gone: the next run puts everything back and removes the lock
	access.Set(platform.AccessModify, db, platform.AccessResult{})
	if err := h.run("unattended"); err != nil {
		t.Fatalf("second run: %v\n%s", err, h.output())
	}
	if h.gw.starts != 1 || !slices.Contains(h.app.Calls(), "launch "+tDesktop) {
		t.Errorf("starts=%d app=%v: the debt was not repaid", h.gw.starts, h.app.Calls())
	}
	if got := readLock(path); got != "" {
		t.Errorf("the repaid lock is still there: %q", got)
	}
}

// A gateway or desktop app that already runs explains the open files: it is
// no reason to wait, and nothing is started twice.
func TestDeadMaintenanceRestoreIsNotHeldUpByTheGatewayItselfRunning(t *testing.T) {
	h, path, access := deadMaintenance(t)
	h.procs.Add(gatewayProc())
	access.Set(platform.AccessModify, filepath.Join(tHome, "state.db"), platform.AccessResult{Busy: true}) // the gateway has it open
	if err := h.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if h.gw.starts != 0 {
		t.Errorf("a running gateway was started again")
	}
	if !slices.Contains(h.app.Calls(), "launch "+tDesktop) {
		t.Errorf("app = %v: the desktop app was not reopened, although only the gateway had the file", h.app.Calls())
	}
	if got := readLock(path); got != "" {
		t.Errorf("lock = %q", got)
	}
}

// The desktop app is not reopened on an unfinished update either, and the
// gateway's debt stays in the lock for the run that finishes the update.
func TestDeadMaintenanceRestoreLeavesTheDesktopAndTheGatewayAloneOnAnUnfinishedUpdate(t *testing.T) {
	h, path, _ := deadMaintenance(t)
	h.receipts = &fakeReceipts{prev: receiptDied()}
	err := h.run("unattended")
	if !errors.Is(err, apperr.ErrPreflightStop) {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if h.gw.starts != 0 || slices.Contains(h.app.Calls(), "launch "+tDesktop) {
		t.Errorf("starts=%d app=%v: started on a half-updated tree", h.gw.starts, h.app.Calls())
	}
	if got := readLock(path); !strings.Contains(got, "gateways:1\ndesktop:1\n") {
		t.Errorf("the debt was dropped: %q", got)
	}
	h.mustContain("closed the desktop app, but the last update did not finish", "had stopped the gateway, but the last update did not finish", "still owes 1 gateway process(es) and the desktop app")
}

// The repair that finishes the update repays what the dead maintenance owed.
func TestTheRunThatFinishesAnUpdateRepaysTheDebtOfADeadMaintenance(t *testing.T) {
	h := newHarness(t)
	path := h.withLock(t)
	h.otherRun(t, path, 4002, false, hermes.RunKindMaintain, 1, true)
	h.procs.Remove(200)
	h.receipts = &fakeReceipts{prev: receiptDied()}
	h.con.Keys = []platform.Key{key('y')}
	if err := h.run(); err != nil {
		t.Logf("run: %v", err)
	}
	if h.gw.starts < 1 {
		t.Errorf("gateway starts = %d: the owed gateway was not started by the run that closed Hermes\n%s", h.gw.starts, h.output())
	}
	if strings.Contains(readLock(path), "4002") {
		t.Errorf("the dead lock is still there: %q", readLock(path))
	}
}

// The gateway a dead *update* had stopped is started by the next update.
func TestADeadUpdateLocksGatewayIsStartedByTheNextRun(t *testing.T) {
	h := newHarness(t)
	path := h.withLock(t)
	h.otherRun(t, path, 4002, false, hermes.RunKindRun, 1, false)
	h.procs.Remove(200)
	h.con.Keys = []platform.Key{key('y')}
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if h.gw.starts != 1 || !h.procs.Alive(200) {
		t.Errorf("starts=%d alive=%v: the gateway the dead update had stopped stays down\n%s", h.gw.starts, h.procs.Alive(200), h.output())
	}
	if strings.Contains(readLock(path), "4002") {
		t.Errorf("the dead lock is still there: %q", readLock(path))
	}
}

// A refusal during the restore must not become this run's own "not started".
func TestTheRestoresRefusalDoesNotBlockThisRunsOwnGatewayRestart(t *testing.T) {
	h, _, _ := deadMaintenance(t)
	h.onRun = func(r *Run) { r.Facts.GW.NotStarted = "an earlier refusal" }
	if err := h.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if h.gw.starts != 1 {
		t.Errorf("starts = %d: the restore did not start the gateway", h.gw.starts)
	}
	if got := h.lastRun.Facts.GW.NotStarted; got != "an earlier refusal" {
		t.Errorf("GW.NotStarted = %q: the run's own value was lost", got)
	}
}

// ---- 9, 10: the probe's edges ----

// flakyAccess answers Busy for the first n probes of one path.
type flakyAccess struct {
	platform.Access
	mu    sync.Mutex
	path  string
	n     int
	calls map[string]int
}

func (f *flakyAccess) Probe(p string, m platform.AccessMask) platform.AccessResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[p]++
	if p == f.path && f.calls[p] <= f.n {
		return platform.AccessResult{Busy: true}
	}
	return f.Access.Probe(p, m)
}

func TestAFileThatIsOpenForAMomentIsNotAHolder(t *testing.T) {
	w := newOfflineWorld(t)
	wal := filepath.Join(tHome, "state.db-wal")
	fa := &flakyAccess{Access: w.plat.Access, path: wal, n: 1} // an indexer looks at the file once
	w.plat.Access = fa
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.ran != 1 || strings.Contains(w.output(), "offline hooks skipped") {
		t.Fatalf("a transient open skipped the hook (ran=%d)\n%s", w.ran, w.output())
	}
}

func TestAFileThatStaysOpenIsAHolderAfterThreeLooks(t *testing.T) {
	w := newOfflineWorld(t)
	wal := filepath.Join(tHome, "state.db-wal")
	fa := &flakyAccess{Access: w.plat.Access, path: wal, n: 100}
	w.plat.Access = fa
	_ = w.run()
	if w.ran != 0 {
		t.Fatal("the hook ran with state.db-wal open")
	}
	if fa.calls[wal] != dbProbeTries {
		t.Errorf("state.db-wal was probed %d times, want %d", fa.calls[wal], dbProbeTries)
	}
	w.mustContain("a process that has state.db-wal open (default)")
}

// A classified Hermes process is a holder at once: no retry.
func TestAHermesProcessIsAHolderWithoutLookingAgain(t *testing.T) {
	w := newOfflineWorld(t)
	w.gw.onStop = func() { w.procs.Remove(200); w.procs.Add(extraGateway(201)) }
	wal := filepath.Join(tHome, "state.db-wal")
	fa := &flakyAccess{Access: w.plat.Access, path: wal, n: 100}
	w.plat.Access = fa
	_ = w.run()
	if fa.calls[wal] > 1 {
		t.Errorf("state.db-wal was probed %d times with a gateway running: want no retry", fa.calls[wal])
	}
}

// gateway_state.json keeps the pid of a stopped gateway; Windows hands the
// number to another process after a while.
func TestAStoppedGatewaysReusedPidIsNotAHolder(t *testing.T) {
	w := newOfflineWorld(t)
	w.procs.Remove(200)
	w.procs.Add(platform.Process{PID: 777, Name: "python.exe", Cmdline: `D:\elsewhere\python.exe -m something_else`})
	w.gw.state = hermes.GatewayState{PID: 777, GatewayState: "stopped", UpdatedAt: "2026-09-30T08:00:00+00:00"}
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.ran != 1 || strings.Contains(w.output(), "not recognised") {
		t.Errorf("a reused pid in a stopped record blocked the hook (ran=%d)\n%s", w.ran, w.output())
	}
}

func TestAProcessCreatedAfterTheStateRecordIsNotTheGateway(t *testing.T) {
	w := newOfflineWorld(t)
	w.procs.Remove(200)
	w.procs.Add(platform.Process{PID: 777, Name: "python.exe", Cmdline: `D:\elsewhere\python.exe -m something_else`})
	w.gw.state = hermes.GatewayState{PID: 777, GatewayState: "running", UpdatedAt: "2026-09-30T08:00:00+00:00"}
	w.onRun = func(r *Run) {
		r.Created = func(pid int) (time.Time, bool) { return time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC), pid == 777 }
	}
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.ran != 1 {
		t.Errorf("a process younger than the record blocked the hook\n%s", w.output())
	}
}

// The other side: a record that says running, with a process older than the
// record, is a gateway Safe Update does not know, and still blocks.
func TestARunningRecordWithALivePidStillBlocks(t *testing.T) {
	w := newOfflineWorld(t)
	w.procs.Remove(200)
	w.procs.Add(platform.Process{PID: 777, Name: "python.exe", Cmdline: `D:\elsewhere\python.exe -m hermes_cli.main gateway run`})
	w.gw.state = hermes.GatewayState{PID: 777, GatewayState: "running", UpdatedAt: "2026-09-30T08:00:00+00:00"}
	w.onRun = func(r *Run) {
		r.Created = func(pid int) (time.Time, bool) { return time.Date(2026, 9, 29, 12, 0, 0, 0, time.UTC), true }
	}
	_ = w.run()
	if w.ran != 0 {
		t.Errorf("a live gateway that Safe Update does not know did not block the hook")
	}
}

// ---- 11: an interrupted copy leaves no claim of a copy ----

func TestCtrlCInTheCopyLeavesNoRowAndNoRecordOfACopy(t *testing.T) {
	w := maintainWorld(t)
	sd := &fakeSD{dbs: []statedb.DB{{Profile: "default", Path: filepath.Join(tHome, "state.db"), Size: 50 << 20}}}
	w.sd = sd
	ctx, cancel := context.WithCancel(context.Background())
	w.ctx = ctx
	sd.backupFn = func(req statedb.BackupReq) (statedb.BackupResult, error) {
		cancel()
		return statedb.BackupResult{}, ctx.Err()
	}
	var cards []ui.Card
	w.cards = &cards
	_ = w.run()
	if len(w.lastRun.Facts.OfflineCopies) != 0 {
		t.Errorf("OfflineCopies = %+v: a copy that was never made is on record", w.lastRun.Facts.OfflineCopies)
	}
	if strings.Contains(w.output(), "verified copy before the offline hooks") {
		t.Errorf("a green 'verified copy' row on a Ctrl+C-interrupted run:\n%s", w.output())
	}
	for _, c := range cards {
		for _, row := range c.Rows {
			if strings.Contains(row.Value, "verified copy") {
				t.Errorf("the card claims a copy: %+v", row)
			}
		}
	}
}

// ---- 5: what a run that could not repay the debt leaves behind ----

// A run that finds a dead maintenance's debt and still cannot repay it at its
// end (a process still has state.db open) does not release the lock: the next
// run finds the debt in the file.
func TestARunThatCannotRepayADeadRunsDebtKeepsTheLockForTheNextOne(t *testing.T) {
	w := maintainWorld(t)
	path := w.withLock(t)
	w.otherRun(t, path, 4002, false, hermes.RunKindMaintain, 1, true)
	w.procs.Remove(200)
	w.procs.Remove(100)
	access := w.plat.Access.(*platform.FakeAccess)
	db := filepath.Join(tHome, "state.db")
	access.Set(platform.AccessModify, db, platform.AccessResult{Busy: true})
	_ = w.run("unattended")
	if w.gw.starts != 0 || slices.Contains(w.app.Calls(), "launch "+tDesktop) {
		t.Fatalf("starts=%d app=%v: something was started on top of a process that has state.db open\n%s", w.gw.starts, w.app.Calls(), w.output())
	}
	if got := readLock(path); !strings.Contains(got, "gateways:1\ndesktop:1\n") {
		t.Errorf("the lock was released with the debt unpaid: %q", got)
	}
	w.mustContain("is kept: the gateway and the desktop app is still owed")
	// the holder is gone: the next run repays and the lock goes
	access.Set(platform.AccessModify, db, platform.AccessResult{})
	if err := w.run("unattended"); err != nil {
		t.Logf("second run: %v", err)
	}
	if w.gw.starts < 1 || !slices.Contains(w.app.Calls(), "launch "+tDesktop) {
		t.Errorf("starts=%d app=%v: the debt was not repaid by the next run\n%s", w.gw.starts, w.app.Calls(), w.output())
	}
	if got := readLock(path); got != "" {
		t.Errorf("the repaid lock is still there: %q", got)
	}
}

func TestAdoptingADeadLockMakesItThisRunsDebt(t *testing.T) {
	r := &Run{Deps: Deps{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}}
	r.adoptDeadLock(context.Background(), &hermes.RunLockInfo{Pid: 9, Gateways: 2, Desktop: true})
	if r.owedGateways != 2 || !r.owedDesktop || !r.Facts.GatewayBefore || !r.Facts.GatewayKnown || !r.Facts.DesktopWas {
		t.Errorf("owed=%d/%v facts=%+v", r.owedGateways, r.owedDesktop, r.Facts)
	}
	q := &Run{Deps: Deps{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}}
	q.adoptDeadLock(context.Background(), &hermes.RunLockInfo{Pid: 9})
	if q.owedGateways != 0 || q.owedDesktop || q.Facts.GatewayBefore || q.Facts.DesktopWas {
		t.Errorf("a lock that owed nothing changed the run: %+v", q.Facts)
	}
}

// An unreadable process list is a reason to start nothing.
func TestAStartThatWasOwedWaitsWhenTheProcessListCannotBeRead(t *testing.T) {
	procs := platform.NewFakeProcs()
	r := &Run{Deps: Deps{Platform: &platform.Platform{Procs: listWhenClosed{Procs: procs, fail: func() bool { return true }}}}}
	if why := r.debtStartBlocked(context.Background()); !strings.Contains(why, "process list could not be read") {
		t.Errorf("debtStartBlocked = %q", why)
	}
}
