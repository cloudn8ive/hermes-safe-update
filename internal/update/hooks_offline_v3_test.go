package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// Tests of the second review of the offline hooks (v2 -> v3): the run lock,
// the holder check after every hook, which copy a hook gets, and the maintain
// flow's own edges.

const lockerPID = 7777 // the pid Safe Update has in these tests' process table

// withLock gives the run a real run lock in a temp folder; the process table
// knows our pid. It returns the lock file's path.
func (h *harness) withLock(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	h.procs.Add(platform.Process{PID: lockerPID, Name: "hermes-safe-update.exe"})
	h.runLock = &hermes.RunLock{Home: dir, Pid: lockerPID, Procs: h.procs}
	return filepath.Join(dir, hermes.RunLockFile)
}

// otherRun claims the lock as another Safe Update process (pid); alive says
// whether that process exists.
func (h *harness) otherRun(t *testing.T, path string, pid int, alive bool, kind string, gateways int, desktop bool) {
	t.Helper()
	if alive {
		h.procs.Add(platform.Process{PID: pid, Name: "hermes-safe-update.exe"})
	}
	o := &hermes.RunLock{Home: filepath.Dir(path), Pid: pid, Procs: h.procs}
	if _, err := o.Claim(kind, desktop); err != nil {
		t.Fatal(err)
	}
	if gateways > 0 {
		if err := o.SetGateways(gateways); err != nil {
			t.Fatal(err)
		}
	}
}

func readLock(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

// ---- the run lock ----

func TestMaintainHoldsTheRunLockFromTheCloseToTheEnd(t *testing.T) {
	w := maintainWorld(t)
	path := w.withLock(t)
	var atHook, atGatewayStart string
	w.onHook = func() *execx.Result { atHook = readLock(path); return nil }
	w.gw.onStart = func() { atGatewayStart = readLock(path); w.procs.Add(gatewayProc()) }
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	for _, want := range []string{"7777\n", "kind:maintain\n", "gateways:1\n", "desktop:1\n"} {
		if !strings.Contains(atHook, want) {
			t.Errorf("lock while the hook ran = %q, want it to hold %q", atHook, want)
		}
	}
	// the gateway comes back while the lock is still held (a supervisor that
	// reads it must not race the restore)
	if !strings.Contains(atGatewayStart, "kind:maintain") {
		t.Errorf("lock when the gateway was started = %q", atGatewayStart)
	}
	if got := readLock(path); got != "" {
		t.Errorf("lock left behind after the run: %q", got)
	}
	if w.marker.claims != 0 {
		t.Errorf("maintain claimed Hermes' update marker %d times", w.marker.claims)
	}
}

func TestUpdateHoldsTheRunLockWhileHermesUpdates(t *testing.T) {
	w := newOfflineWorld(t)
	path := w.withLock(t)
	var atUpdate string
	orig := w.update
	w.update = func(n int) execx.Result { atUpdate = readLock(path); return orig(n) }
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if !strings.Contains(atUpdate, "kind:run\n") || !strings.Contains(atUpdate, "gateways:1\n") {
		t.Errorf("lock while `hermes update` ran = %q", atUpdate)
	}
	if readLock(path) != "" {
		t.Error("lock left behind after the update")
	}
}

func TestRepairAndFinishAreKindRepair(t *testing.T) {
	for name, tc := range map[string]struct {
		mode   Mode
		repair bool
		again  Again
		want   string
	}{
		"plain update": {ModeUpdate, false, AgainNone, hermes.RunKindRun},
		"repair cmd":   {ModeUpdate, true, AgainNone, hermes.RunKindRepair},
		"R key":        {ModeUpdate, false, AgainRepair, hermes.RunKindRepair},
		"finish":       {ModeUpdate, false, AgainFinish, hermes.RunKindRepair},
		"maintain":     {ModeMaintain, false, AgainNone, hermes.RunKindMaintain},
	} {
		t.Run(name, func(t *testing.T) {
			r := &Run{Deps: Deps{Mode: tc.mode, Repair: tc.repair}}
			r.Facts.Again = tc.again
			if got := r.runKind(); got != tc.want {
				t.Errorf("runKind = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSecondRunWhileAnotherHoldsTheLockIsRefusedAndClosesNothing(t *testing.T) {
	for name, w := range map[string]*offlineWorld{"maintain": maintainWorld(t), "update": newOfflineWorld(t)} {
		t.Run(name, func(t *testing.T) {
			path := w.withLock(t)
			w.otherRun(t, path, 4001, true, hermes.RunKindMaintain, 1, true)
			err := w.run()
			if !errors.Is(err, apperr.ErrPreflightStop) || apperr.ExitCode(err) != apperr.PreflightStop {
				t.Fatalf("err = %v, want exit 4\n%s", err, w.output())
			}
			w.mustContain("another Safe Update run is in progress (pid 4001, maintain)")
			if calls := w.app.Calls(); len(calls) != 0 || w.ran != 0 || w.gw.stops != 0 || w.updates != 0 {
				t.Errorf("something was done: app=%v ran=%d stops=%d updates=%d", calls, w.ran, w.gw.stops, w.updates)
			}
			if got := readLock(path); !strings.HasPrefix(got, "4001\n") {
				t.Errorf("the other run's lock was touched: %q", got)
			}
		})
	}
}

func TestACheckIsAlsoRefusedWhileARunHoldsTheLock(t *testing.T) {
	h := newHarness(t)
	h.mode = ModeCheck
	path := h.withLock(t)
	h.otherRun(t, path, 4001, true, hermes.RunKindRun, 0, false)
	if err := h.run(); !errors.Is(err, apperr.ErrPreflightStop) {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
}

// A maintenance that was killed after it had stopped the gateway and closed
// the desktop app is not an unfinished update (it never wrote the marker); the
// next run puts back what it owed.
func TestDeadMaintenanceLockPutsBackTheGatewayAndTheDesktopAtTheNextStart(t *testing.T) {
	h := newHarness(t)
	h.mode = ModeMaintain
	h.cfg.Hooks = nil // nothing to do: the run ends right after the pre-flight
	path := h.withLock(t)
	h.otherRun(t, path, 4002, false, hermes.RunKindMaintain, 1, true)
	h.procs.Remove(200)
	h.procs.Remove(100)
	var cards []ui.Card
	h.cards = &cards
	if err := h.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if h.gw.starts != 1 || !h.procs.Alive(200) {
		t.Errorf("gateway starts=%d alive=%v, want it started again", h.gw.starts, h.procs.Alive(200))
	}
	if calls := h.app.Calls(); !slices.Contains(calls, "launch "+tDesktop) {
		t.Errorf("app calls = %v, want the desktop app reopened", calls)
	}
	if readLock(path) != "" {
		t.Errorf("the dead lock was not removed: %q", readLock(path))
	}
	h.mustContain("an earlier maintenance (pid 4002) was stopped part-way")
	if strings.Contains(h.output(), "did not finish") || strings.Contains(h.output(), "stale update marker") {
		t.Errorf("a killed maintenance was read as an unfinished update:\n%s", h.output())
	}
	if h.marker.claims != 0 || h.updates != 0 {
		t.Errorf("marker claims=%d updates=%d", h.marker.claims, h.updates)
	}
}

func TestDeadMaintenanceLockLeavesARunningGatewayAndDesktopAlone(t *testing.T) {
	h := newHarness(t)
	h.mode = ModeMaintain
	h.cfg.Hooks = nil
	path := h.withLock(t)
	h.otherRun(t, path, 4002, false, hermes.RunKindMaintain, 1, true)
	if err := h.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if h.gw.starts != 0 || slices.Contains(h.app.Calls(), "launch "+tDesktop) {
		t.Errorf("starts=%d app=%v: something that already runs was started again", h.gw.starts, h.app.Calls())
	}
	if readLock(path) != "" {
		t.Error("the dead lock was not removed")
	}
}

// A dead update's debt is put back by whatever run comes next, where no
// update is unfinished (v5, D2): the gateway and the desktop app are back, the
// lock is gone.
func TestDeadUpdateLockDebtIsPutBackByTheNextRunWhereNoUpdateIsUnfinished(t *testing.T) {
	h := newHarness(t)
	h.mode = ModeMaintain
	h.cfg.Hooks = nil
	path := h.withLock(t)
	h.otherRun(t, path, 4002, false, hermes.RunKindRun, 1, true)
	h.procs.Remove(200)
	h.procs.Remove(100)
	if err := h.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if h.gw.starts != 1 || !slices.Contains(h.app.Calls(), "launch "+tDesktop) {
		t.Errorf("starts=%d app=%v: the debt of a dead update was not put back", h.gw.starts, h.app.Calls())
	}
	if got := readLock(path); got != "" {
		t.Errorf("the repaid lock is still there: %q", got)
	}
	h.mustContain("an earlier update (pid 4002) was stopped part-way")
}

// With an update unfinished nothing is started on that tree: the debt stays
// in the lock, and the message does not promise that this run pays it.
func TestDeadUpdateLockDebtStaysOwedWhileAnUpdateIsUnfinished(t *testing.T) {
	h := newHarness(t)
	h.mode = ModeMaintain
	h.cfg.Hooks = nil
	path := h.withLock(t)
	h.otherRun(t, path, 4002, false, hermes.RunKindRun, 1, true)
	h.procs.Remove(200)
	h.procs.Remove(100)
	h.receipts = &fakeReceipts{prev: receiptDied()}
	err := h.run("unattended")
	if !errors.Is(err, apperr.ErrPreflightStop) {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if h.gw.starts != 0 {
		t.Errorf("a gateway was started on a half-updated tree (%d starts)", h.gw.starts)
	}
	if got := readLock(path); !strings.Contains(got, "gateways:1\ndesktop:1\n") {
		t.Errorf("the dead lock's debt was dropped without being repaid: %q", got)
	}
	h.mustContain("an earlier update (pid 4002) was stopped part-way", "still owes 1 gateway process(es) and the desktop app", "it stays owed until that update is finished")
	if strings.Contains(h.output(), "this run puts back") {
		t.Errorf("the message promises a repayment this run does not make:\n%s", h.output())
	}
}

func TestACheckDoesNotPutBackWhatADeadMaintenanceOwed(t *testing.T) {
	h := newHarness(t)
	h.mode = ModeCheck
	path := h.withLock(t)
	h.otherRun(t, path, 4002, false, hermes.RunKindMaintain, 1, true)
	h.procs.Remove(200)
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if h.gw.starts != 0 || len(h.app.Calls()) != 0 {
		t.Errorf("a check changed something: starts=%d app=%v", h.gw.starts, h.app.Calls())
	}
	if !strings.Contains(readLock(path), "kind:maintain") {
		t.Error("a check removed the lock that the next real run needs")
	}
	h.mustContain("an earlier maintenance (pid 4002) was stopped part-way")
}

func TestRunLockIsReleasedAfterCtrlCAndTheGatewayIsBackFirst(t *testing.T) {
	w := maintainWorld(t)
	path := w.withLock(t)
	ctx, cancel := context.WithCancel(context.Background())
	w.ctx = ctx
	w.onHook = func() *execx.Result {
		cancel()
		return &execx.Result{Code: execx.CodeNotFound, Output: "context canceled"}
	}
	var atStart string
	w.gw.onStart = func() { atStart = readLock(path); w.procs.Add(gatewayProc()) }
	if err := w.run(); !errors.Is(err, apperr.ErrCancelled) {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if !strings.Contains(atStart, "kind:maintain") {
		t.Errorf("the lock was already gone when the gateway was restarted: %q", atStart)
	}
	if readLock(path) != "" {
		t.Error("lock left behind after Ctrl+C")
	}
}

// ---- the holder check after every hook ----

func TestAGatewayThatAppearsDuringAHookThatExitsZeroIsExitOneInMaintain(t *testing.T) {
	w := maintainWorld(t)
	w.onHook = func() *execx.Result { w.procs.Add(extraGateway(202)); return nil } // exit 0
	var cards []ui.Card
	w.cards = &cards
	err := w.run()
	if !errors.Is(err, apperr.ErrMaintenanceProblem) || apperr.ExitCode(err) != apperr.Failure {
		t.Fatalf("err = %v, want exit 1\n%s", err, w.output())
	}
	w.mustContain("the hook ran with a holder present", "gateway (pid 202)", "Maintenance needs attention")
	row := findRow(cards, "state.db")
	if row == nil || row.Verdict == nil || *row.Verdict != ui.VerdictAttention {
		t.Errorf("state.db row = %+v, want an attention row", row)
	}
	w.mustContain("already running again while a hook ran")
	if w.holderChecks() < 3 {
		t.Errorf("holder checks = %d, want one after the hook too", w.holderChecks())
	}
}

func TestAProcessHoldingTheFileAfterAHookThatExitsZeroIsExitOneInMaintain(t *testing.T) {
	w := maintainWorld(t)
	access := w.plat.Access.(*platform.FakeAccess)
	db := filepath.Join(tHome, "state.db")
	w.onHook = func() *execx.Result {
		access.Set(platform.AccessModify, db, platform.AccessResult{Busy: true})
		return nil
	}
	if err := w.run(); !errors.Is(err, apperr.ErrMaintenanceProblem) {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	w.mustContain("a process that has state.db open (default)", "the hook ran with a holder present")
}

func TestAHolderThatAppearsDuringAnUpdatesHookIsAWarningRowAndTheUpdateGoesOn(t *testing.T) {
	w := newOfflineWorld(t)
	w.onHook = func() *execx.Result { w.procs.Add(extraGateway(202)); return nil }
	var cards []ui.Card
	w.cards = &cards
	if err := w.run(); err != nil {
		t.Fatalf("an update must go on: %v\n%s", err, w.output())
	}
	w.mustContain("RESULT: OK", "the hook ran with a holder present")
	row := findRow(cards, "state.db")
	if row == nil || row.Verdict == nil || *row.Verdict != ui.VerdictAttention {
		t.Errorf("state.db row = %+v", row)
	}
	if w.Facts().Warnings == 0 {
		t.Error("no warning counted")
	}
}

func TestAHookThatLeavesNothingBehindHasNoHolderRow(t *testing.T) {
	w := maintainWorld(t)
	var cards []ui.Card
	w.cards = &cards
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if row := findRow(cards, "state.db"); row != nil {
		t.Errorf("a row for a clean run: %+v", row)
	}
}

// ---- which copy the hooks get (D2) ----

// bigDBWorld is a maintain run with two compactable databases, a hook, and
// the compaction question answered N. Each copy records what ran at that moment.
func bigDBWorld(t *testing.T, mode Mode) (*harness, *fakeSD, *[]string) {
	t.Helper()
	h, sd := sdHarness(t, v0231)
	h.mode = mode
	var seen []string
	sd.backupFn = func(req statedb.BackupReq) (statedb.BackupResult, error) {
		state := "desktop closed"
		if h.procs.Alive(100) {
			state = "desktop open"
		}
		if h.procs.Alive(200) {
			state += ", gateway running"
		} else {
			state += ", gateway stopped"
		}
		seen = append(seen, req.Src.Profile+": "+state)
		return statedb.BackupResult{Path: req.Dir + `\` + req.Src.Profile + "-" + req.Stamp + ".db", Size: req.Src.Size / 2}, nil
	}
	h.cfg.Hooks = []config.Hook{{Name: "archive", When: config.HookOffline, Run: []string{"archive.exe"}}}
	h.runner.OnFunc([]string{"archive.exe"}, func(execx.Cmd) execx.Result {
		seen = append(seen, "hook")
		return execx.Result{Output: "archived"}
	})
	return h, sd, &seen
}

func TestAHookGetsACopyMadeAfterTheCloseEvenWhenTheEarlyCopyExists(t *testing.T) {
	for name, mode := range map[string]Mode{"maintain": ModeMaintain, "update": ModeUpdate} {
		t.Run(name, func(t *testing.T) {
			h, sd, seen := bigDBWorld(t, mode)
			h.con.Keys = []platform.Key{key('y'), key('n')} // go on; do not compact
			var cards []ui.Card
			h.cards = &cards
			if err := h.run(); err != nil {
				t.Fatalf("err = %v\n%s", err, h.output())
			}
			if len(sd.earlyBackedUp()) == 0 {
				t.Fatalf("the test needs the early copy to exist: %v", *seen)
			}
			// the last copy before the hook was made with Hermes closed and the gateway stopped
			hookAt := slices.Index(*seen, "hook")
			if hookAt < 2 {
				t.Fatalf("order = %v", *seen)
			}
			for _, profile := range []string{"default", "work"} {
				var after bool
				for _, e := range (*seen)[:hookAt] {
					after = after || e == profile+": desktop closed, gateway stopped"
				}
				if !after {
					t.Errorf("%s: no copy after the close and the gateway stop before the hook: %v", profile, *seen)
				}
			}
			row := findRow(cards, "state.db copy")
			if row == nil || !strings.Contains(row.Value, "verified copy before the offline hooks") {
				t.Errorf("no card row for the copy the hook relies on: %+v\n%s", row, h.output())
			}
		})
	}
}

func TestACopyMadeAfterTheCompactionStopCountsAsTheHooksRollbackPoint(t *testing.T) {
	h, sd, seen := bigDBWorld(t, ModeMaintain)
	h.compactOK(sd)
	h.con.Keys = []platform.Key{key('y'), key('y')} // go on; compact
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	copies := 0
	for _, e := range *seen {
		if strings.HasSuffix(e, "desktop closed, gateway stopped") {
			copies++
		}
	}
	if copies != 2 {
		t.Errorf("copies after the close = %d, want exactly the two the compaction made (no third for the hook): %v", copies, *seen)
	}
}

// ---- nothing to do after the question (D3) and an unfinished update (D6) ----

func TestMaintainWhereTheIndexIsAlreadyCompactAndNoHookClosesNothing(t *testing.T) {
	h, sd := sdHarness(t, v0231)
	h.mode = ModeMaintain
	h.con.Keys = []platform.Key{key('y')}
	sd.work = map[string]statedb.Compaction{
		"default": {Verdict: statedb.NoWork, Reason: "scripted"},
		"work":    {Verdict: statedb.NoWork, Reason: "scripted"},
	}
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if calls := h.app.Calls(); len(calls) != 0 || h.gw.stops != 0 {
		t.Errorf("app=%v stops=%d: Hermes was closed for nothing", calls, h.gw.stops)
	}
	h.mustContain("Nothing to maintain; Hermes was left running")
}

func TestMaintainRefusesWhileAnUpdateIsUnfinishedAndClosesNothing(t *testing.T) {
	w := maintainWorld(t)
	w.marker.stale = true // an update that died leaves a dead marker
	err := w.run()
	if !errors.Is(err, apperr.ErrPreflightStop) || apperr.ExitCode(err) != apperr.PreflightStop {
		t.Fatalf("err = %v, want exit 4\n%s", err, w.output())
	}
	w.mustContain("the last update did not finish", "hermes-safe-update repair")
	if calls := w.app.Calls(); len(calls) != 0 || w.gw.stops != 0 || w.ran != 0 {
		t.Errorf("app=%v stops=%d ran=%d: something was done on a half-updated tree", calls, w.gw.stops, w.ran)
	}
}

func TestDeadMaintenanceLockDoesNotStartAGatewayOnAHalfUpdatedTree(t *testing.T) {
	w := maintainWorld(t)
	path := w.withLock(t)
	w.marker.stale = true
	w.otherRun(t, path, 4002, false, hermes.RunKindMaintain, 1, false)
	w.procs.Remove(200)
	if err := w.run(); !errors.Is(err, apperr.ErrPreflightStop) {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.gw.starts != 0 {
		t.Errorf("a gateway was started on a tree whose update did not finish (%d)", w.gw.starts)
	}
	w.mustContain("the last update did not finish")
}

// ---- gateway count and an unreadable process list (D7, D8) ----

// lateStart adds the second gateway only some listings after the first came up.
type lateStart struct {
	platform.Procs
	armed bool
	n, at int
	add   func()
}

func (l *lateStart) List(ctx context.Context) ([]platform.Process, error) {
	if l.armed {
		l.n++
		if l.n == l.at {
			l.add()
		}
	}
	return l.Procs.List(ctx)
}

func TestASecondGatewayThatStartsLateIsWaitedFor(t *testing.T) {
	w := maintainWorld(t)
	w.procs.Add(extraGateway(201))
	w.gw.onStop = func() { w.procs.Remove(200); w.procs.Remove(201) }
	late := &lateStart{Procs: w.procs, at: 4, add: func() { w.procs.Add(extraGateway(201)) }}
	w.plat.Procs = late
	w.gw.onStart = func() { w.procs.Add(gatewayProc()); late.armed = true }
	if err := w.run(); err != nil {
		t.Fatalf("a slower second gateway is not a shortfall: %v\n%s", err, w.output())
	}
	if strings.Contains(w.output(), "of the 2 gateway processes") {
		t.Errorf("false shortfall:\n%s", w.output())
	}
}

func TestAnUnreadableProcessListAfterTheRestartIsNotKnownNotNone(t *testing.T) {
	w := maintainWorld(t)
	started := false
	w.plat.Procs = listWhenClosed{Procs: w.procs, fail: func() bool { return started }}
	w.gw.onStart = func() { w.procs.Add(gatewayProc()); started = true }
	err := w.run()
	if !errors.Is(err, apperr.ErrMaintenanceProblem) {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	w.mustContain("it is not known whether the gateway came back")
	if strings.Contains(w.output(), "did not come back") {
		t.Errorf("an unreadable list was reported as a gateway that did not come back:\n%s", w.output())
	}
}

// ---- the file probe fails closed (D9) ----

func TestAnExistingFileTheProbeCannotOpenIsAHolder(t *testing.T) {
	db := filepath.Join(tHome, "state.db")
	for name, tc := range map[string]struct {
		res  platform.AccessResult
		want string // "" = the hook runs
	}{
		"denied":         {platform.AccessResult{Denied: true}, "access was denied"},
		"link":           {platform.AccessResult{Reparse: true}, "is a link"},
		"other error":    {platform.AccessResult{Err: errors.New("device not ready")}, "device not ready"},
		"no probe":       {platform.AccessResult{Err: platform.ErrNotSupported}, ""},
		"file not there": {platform.AccessResult{Missing: true}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			w := newOfflineWorld(t)
			w.plat.Access.(*platform.FakeAccess).Set(platform.AccessModify, db+"-wal", tc.res)
			if err := w.run(); err != nil {
				t.Fatalf("err = %v\n%s", err, w.output())
			}
			if tc.want == "" {
				if w.ran != 1 {
					t.Errorf("the hook did not run (ran=%d)\n%s", w.ran, w.output())
				}
				return
			}
			if w.ran != 0 {
				t.Error("the hook ran although the file could not be checked")
			}
			w.mustContain("offline hooks skipped:", tc.want)
		})
	}
}

// ---- wording (D10), disk (D11), the gateway line (D12), the CLI probe (D15) ----

func TestMaintainQuestionAndCancelDoNotTalkAboutAnUpdate(t *testing.T) {
	h, _ := sdHarness(t, v0231)
	h.mode = ModeMaintain
	h.con.Keys = nil
	h.cfg.Tunables.ConfirmTimeoutS = 1
	h.askSecs = 1 // the compaction question's timeout is a real timer: not the 120 s of production
	var cards []ui.Card
	h.cards = &cards
	h.con.Keys = []platform.Key{key('y')} // the maintenance question; then no key: it times out
	began := time.Now()
	_ = h.run()
	if took := time.Since(began); took > 30*time.Second {
		t.Errorf("the run waited %v: the compaction question must not wait its production 120 s here", took)
	}
	out := h.output()
	if !strings.Contains(out, "Compact the session database(s) in this maintenance?") {
		t.Fatalf("question not asked in maintain wording:\n%s", out)
	}
	for _, bad := range []string{"before updating", "then the update goes on", "Safe Update copies the database now instead"} {
		if strings.Contains(out, bad) {
			t.Errorf("maintain question says %q:\n%s", bad, out)
		}
	}
	for _, c := range cards {
		if strings.Contains(c.Headline, "Update cancelled") {
			t.Errorf("card %q", c.Headline)
		}
	}
}

func TestMaintainCancelledBeforeTheCloseSaysMaintenance(t *testing.T) {
	w := maintainWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w.ctx = ctx
	var cards []ui.Card
	w.cards = &cards
	_ = w.run()
	if len(cards) != 1 || !strings.HasPrefix(cards[0].Headline, "Maintenance cancelled.") {
		t.Errorf("cards = %+v", cards)
	}
}

func TestInterruptedCardOnlyClaimsAChangeWhenSomethingRan(t *testing.T) {
	w := maintainWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	w.ctx = ctx
	w.gw.onStop = func() { w.procs.Remove(200); cancel() } // Ctrl+C while the gateway is stopped
	var cards []ui.Card
	w.cards = &cards
	if err := w.run(); !errors.Is(err, apperr.ErrCancelled) {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if len(cards) != 1 || strings.Contains(cards[0].Headline, "may have changed the database") || w.ran != 0 {
		t.Errorf("ran=%d cards = %+v", w.ran, cards)
	}
}

// cancelAfterHooks returns outs and then Ctrl+C arrives.
type cancelAfterHooks struct {
	cancel func()
	outs   []HookOutcome
}

func (c cancelAfterHooks) Run(context.Context, config.HookWhen, map[string]string, func(HookOutcome) bool) []HookOutcome {
	c.cancel()
	return c.outs
}

func TestCtrlCTextNamesWhereTheHooksWere(t *testing.T) {
	for name, tc := range map[string]struct {
		hooks, ran int
		want       string
	}{
		"before the first hook": {2, 0, "the offline hooks (before the first one started)"},
		"after the last hook":   {2, 2, "the offline hooks (after the last one finished)"},
		"between two hooks":     {2, 1, "the offline hooks (between two hooks)"},
	} {
		t.Run(name, func(t *testing.T) {
			w := maintainWorld(t)
			ctx, cancel := context.WithCancel(context.Background())
			w.ctx = ctx
			w.cfg.Hooks = nil
			for i := 0; i < tc.hooks; i++ {
				w.cfg.Hooks = append(w.cfg.Hooks, config.Hook{Name: "h" + string(rune('a'+i)), When: config.HookOffline, Run: []string{"archive.exe"}})
			}
			// the hooks that ran finished cleanly; then Ctrl+C
			var outs []HookOutcome
			for i := 0; i < tc.ran; i++ {
				outs = append(outs, HookOutcome{Name: w.cfg.Hooks[i].Name, LastLine: "done"})
			}
			w.hooks = cancelAfterHooks{cancel: cancel, outs: outs}
			_ = w.run()
			w.mustContain(tc.want)
		})
	}
}

func TestMaintainFromTheUpToDateScreenGoesOnOnLowDisk(t *testing.T) {
	w := newOfflineWorld(t) // an update run: its low-disk stop is about the desktop rebuild
	upToDate(w.harness)
	w.con.Terminal = true
	w.plat.Disk.(*platform.FakeDisk).FreeBytes = 1_000_000_000 // far below min_free_gb
	w.con.Keys = []platform.Key{key('m')}
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.ran != 1 || w.updates != 0 {
		t.Errorf("ran=%d updates=%d\n%s", w.ran, w.updates, w.output())
	}
	w.mustContain("a maintenance does not rebuild the desktop app", "Maintenance done.")
}

func TestCompactionProbeStartsTheHermesCLIOncePerRun(t *testing.T) {
	h, _ := sdHarness(t, v0231)
	h.mode = ModeMaintain
	h.con.Keys = []platform.Key{key('y'), key('n')}
	_ = h.run()
	n := 0
	for _, c := range h.runner.Calls() {
		if slices.Equal(c.Argv[1:], hermes.OptimizeStorageHelpArgv()) {
			n++
		}
	}
	if n != 1 {
		t.Errorf("`sessions optimize-storage --help` ran %d times, want once", n)
	}
}

func (h *harness) Facts() *Facts     { return &h.lastRun.Facts }
func (h *harness) holderChecks() int { return h.lastRun.holderChecks }

func TestInterruptedCardDoesNotClaimARestartThatFailed(t *testing.T) {
	w := maintainWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	w.ctx = ctx
	w.onHook = func() *execx.Result { cancel(); return &execx.Result{Code: execx.CodeNotFound} }
	w.gw.onStart = func() {} // `gateway start` returns, but no gateway appears
	var cards []ui.Card
	w.cards = &cards
	if err := w.run(); !errors.Is(err, apperr.ErrCancelled) {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	row := findRow(cards, "Gateway")
	if row == nil || !strings.Contains(row.Value, "NOT restarted") || strings.Contains(row.Value, "restarted after") {
		t.Errorf("Gateway row = %+v, want the failed restart named", row)
	}
}

// ---- Ctrl+C and a stuck desktop in the other stages of maintain (D16) ----

func TestMaintainCtrlCInTheCompactionRestoresEverythingAndSaysItMayHaveChanged(t *testing.T) {
	h, _ := sdHarness(t, v0231)
	h.mode = ModeMaintain
	path := h.withLock(t)
	ctx, cancel := context.WithCancel(context.Background())
	h.ctx = ctx
	h.wrap = &optProbe{Fake: h.runner, cancel: cancel}
	h.runner.OnFunc([]string{tLauncher, "sessions", "optimize-storage", "--yes"}, func(execx.Cmd) execx.Result {
		return execx.Result{Code: 130, Output: "Interrupted"}
	})
	h.con.Keys = []platform.Key{key('y'), key('y')}
	var cards []ui.Card
	h.cards = &cards
	if err := h.run(); !errors.Is(err, apperr.ErrCancelled) {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if !h.procs.Alive(200) || !slices.Contains(h.app.Calls(), "launch "+tDesktop) || readLock(path) != "" {
		t.Errorf("gateway alive=%v app=%v lock=%q", h.procs.Alive(200), h.app.Calls(), readLock(path))
	}
	if len(cards) != 1 || !strings.Contains(cards[0].Headline, "may have changed the database") {
		t.Errorf("cards = %+v", cards)
	}
}

func TestMaintainCtrlCInTheCopyRunsNoHookAndSaysNothingChanged(t *testing.T) {
	w := maintainWorld(t)
	path := w.withLock(t)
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
	if err := w.run(); !errors.Is(err, apperr.ErrCancelled) {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.ran != 0 {
		t.Error("a hook ran after Ctrl+C in the copy")
	}
	if !w.procs.Alive(200) || !slices.Contains(w.app.Calls(), "launch "+tDesktop) || readLock(path) != "" {
		t.Errorf("gateway alive=%v app=%v lock=%q", w.procs.Alive(200), w.app.Calls(), readLock(path))
	}
	if len(cards) != 1 || strings.Contains(cards[0].Headline, "may have changed") {
		t.Errorf("cards = %+v", cards)
	}
	w.mustContain("Ctrl+C during the copy of default's state.db", "The rest of the maintenance was not run")
}

func TestMaintainCtrlCWhileTheGatewayIsRestartedStillReopensAndReleases(t *testing.T) {
	w := maintainWorld(t)
	path := w.withLock(t)
	ctx, cancel := context.WithCancel(context.Background())
	w.ctx = ctx
	w.gw.onStart = func() { cancel() } // Ctrl+C while the restore stage waits: the gateway never shows up
	if err := w.run(); !errors.Is(err, apperr.ErrCancelled) {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.ran != 1 {
		t.Errorf("hook ran %d times", w.ran)
	}
	if !slices.Contains(w.app.Calls(), "launch "+tDesktop) || readLock(path) != "" {
		t.Errorf("app=%v lock=%q", w.app.Calls(), readLock(path))
	}
}

func TestMaintainWithADesktopThatWillNotCloseChangesNothingAndReleasesTheLock(t *testing.T) {
	w := maintainWorld(t)
	path := w.withLock(t)
	w.app.CloseBehaviour = platform.CloseIgnored
	stuck := &stuckProcs{FakeProcs: w.procs, pid: 100}
	w.plat.Procs = stuck
	w.app.Procs = w.procs
	var cards []ui.Card
	w.cards = &cards
	err := w.run()
	if !errors.Is(err, apperr.ErrCancelled) {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.ran != 0 || w.gw.stops != 0 || readLock(path) != "" {
		t.Errorf("ran=%d stops=%d lock=%q", w.ran, w.gw.stops, readLock(path))
	}
	w.mustContain("desktop app did not exit")
	if len(cards) != 1 || !strings.HasPrefix(cards[0].Headline, "Maintenance cancelled.") {
		t.Errorf("cards = %+v", cards)
	}
}

// The lock is claimed before anything of the close stage: a run that finds the
// lock taken at that moment runs no pre-close hook and logs no "finishing" line.
func TestRunThatLosesTheRaceForTheLockRunsNoPreCloseHook(t *testing.T) {
	w := newOfflineWorld(t)
	path := w.withLock(t)
	var log strings.Builder
	w.logSink = &log
	preClose := 0
	w.cfg.Hooks = append(w.cfg.Hooks, config.Hook{Name: "before", When: config.HookPreClose, Run: []string{"before.exe"}})
	w.runner.OnFunc([]string{"before.exe"}, func(execx.Cmd) execx.Result { preClose++; return execx.Result{} })
	// the other run takes the lock after our pre-flight and before our close
	w.onCheck = func() { w.otherRun(t, path, 4001, true, hermes.RunKindRun, 0, false) }
	err := w.run()
	if !errors.Is(err, apperr.ErrPreflightStop) {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if preClose != 0 || strings.Contains(log.String(), "finishing") || len(w.app.Calls()) != 0 {
		t.Errorf("preClose=%d app=%v log has finishing line=%v", preClose, w.app.Calls(), strings.Contains(log.String(), "finishing"))
	}
}
