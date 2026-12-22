package update

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cloudn8ive/hermes-safe-update/internal/config"
	"github.com/cloudn8ive/hermes-safe-update/internal/hermes"
	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
)

// Tests of the final review of the offline hooks (v4 -> v5): a debt that is
// stale or already paid never holds back the gateway this run stopped, a dead
// update's debt is repaid by any run that can (an up-to-date one too), and
// the edges around them.

// reviewMaintain reproduces D1: a maintain run that
// stops the running gateway itself, while a dead update's lock still owes a
// gateway and a process Safe Update does not classify (a `hermes chat`) has
// state.db open.
func reviewMaintain(t *testing.T, withDebt bool) (*offlineWorld, string) {
	t.Helper()
	w := maintainWorld(t)
	w.gw.onStart = func() { w.procs.Add(gatewayProc()) }
	path := ""
	if withDebt {
		path = w.withLock(t)
		w.otherRun(t, path, 4002, false, hermes.RunKindRun, 1, false)
	}
	w.procs.Remove(100) // no desktop app
	w.cfg.Desktop.Relaunch = config.RelaunchNever
	access := w.plat.Access.(*platform.FakeAccess)
	access.Set(platform.AccessModify, filepath.Join(tHome, "state.db"), platform.AccessResult{Busy: true}) // a `hermes chat`
	return w, path
}

// D1: the gateway that ran is what the dead lock owed; it runs, so nothing is
// owed, and the run that stops and restarts it is not held back.
func TestAMaintainThatStopsTheGatewayRestartsItWhateverAStaleDebtSays(t *testing.T) {
	w, path := reviewMaintain(t, true)
	err := w.run("unattended")
	if w.gw.stops == 0 {
		t.Fatalf("the run never stopped the gateway (err=%v)\n%s", err, w.output())
	}
	if !w.procs.Alive(200) || w.gw.starts != 1 {
		t.Errorf("starts=%d alive=%v: the gateway this run stopped itself is left down\n%s", w.gw.starts, w.procs.Alive(200), w.output())
	}
	if strings.Contains(w.output(), "may have left a process with state.db open") {
		t.Errorf("a debt that was already paid held the restart back:\n%s", w.output())
	}
	if got := readLock(path); got != "" {
		t.Errorf("the lock of the paid debt is still there: %q", got)
	}
	if w.lastRun.owedGateways != 0 {
		t.Errorf("owedGateways = %d: a gateway that runs was kept as a debt", w.lastRun.owedGateways)
	}
}

func TestAMaintainWithoutADebtRestartsTheGatewayItStopped(t *testing.T) {
	w, _ := reviewMaintain(t, false)
	_ = w.run("unattended")
	if w.gw.stops == 0 || !w.procs.Alive(200) || w.gw.starts != 1 {
		t.Errorf("stops=%d starts=%d alive=%v", w.gw.stops, w.gw.starts, w.procs.Alive(200))
	}
}

// D1 (b): even where the pre-flight could not tell (an owed debt that is
// still unpaid when the run stops a gateway), a gateway this run stopped is
// put back: the debt gate is for gateways the run did not stop.
func TestAGatewayThisRunStoppedIsNeverHeldBackByAnOwedDebt(t *testing.T) {
	w, _ := reviewMaintain(t, false)
	w.onRun = func(r *Run) { r.owedGateways = 1 }
	_ = w.run("unattended")
	if w.gw.stops == 0 || !w.procs.Alive(200) || w.gw.starts != 1 {
		t.Errorf("stops=%d starts=%d alive=%v: an owed debt stranded the gateway this run stopped\n%s", w.gw.stops, w.gw.starts, w.procs.Alive(200), w.output())
	}
}

// D1: once a holder check of this run came back clean, the hook of the killed
// run is not writing and the debt holds nothing back.
func TestACleanHolderCheckClearsTheSuspicionOfAnOrphanHook(t *testing.T) {
	w := maintainWorld(t)
	w.cfg.Hooks = nil
	if err := w.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	r := w.lastRun
	access := w.plat.Access.(*platform.FakeAccess)
	db := filepath.Join(tHome, "state.db")
	access.Set(platform.AccessModify, db, platform.AccessResult{Busy: true})
	w.procs.Remove(200)
	w.procs.Remove(100)
	r.owedGateways, r.holdersClean, r.Facts.GatewaysStopped = 1, false, 0
	if ok, _ := r.gatewayStartAllowed(context.Background(), false); ok {
		t.Fatal("an unknown holder of state.db did not hold back a debt start")
	}
	if ok, _ := r.gatewayStartAllowed(context.Background(), false); ok || r.holdersClean {
		t.Fatalf("a check that found an unknown holder cleared the suspicion (ok=%v clean=%v)", ok, r.holdersClean)
	}
	access.Set(platform.AccessModify, db, platform.AccessResult{})
	if h := r.holdersNow(context.Background()); h.unreadable || len(h.foreign) != 0 {
		t.Fatalf("the check was not clean: %+v", h)
	}
	access.Set(platform.AccessModify, db, platform.AccessResult{Busy: true})
	if ok, why := r.gatewayStartAllowed(context.Background(), false); !ok {
		t.Errorf("a clean check earlier in the run did not clear the suspicion: %s", why)
	}
}

// D2: an up-to-date run never closes Hermes, yet it
// puts back what a dead update stopped, and says so.
func TestAnUpToDateRunPutsBackAGatewayADeadUpdateStopped(t *testing.T) {
	h := holdHarnessCheck(t, "update-check-stable-uptodate.txt")
	path := h.withLock(t)
	h.otherRun(t, path, 4002, false, hermes.RunKindRun, 1, false)
	h.procs.Remove(200)
	if err := h.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if h.gw.starts != 1 {
		t.Errorf("gw.starts = %d: the up-to-date run left the gateway down\n%s", h.gw.starts, h.output())
	}
	if got := readLock(path); got != "" {
		t.Errorf("the repaid lock is still there: %q", got)
	}
	h.mustContain("an earlier update (pid 4002) was stopped part-way", "the gateway was started again")
}

// D2: an up-to-date run that cannot pay (a holder) keeps the lock and says
// only what is true: it does not claim that this run puts the gateway back.
func TestAnUpToDateRunThatCannotPayDoesNotPromiseIt(t *testing.T) {
	h := holdHarnessCheck(t, "update-check-stable-uptodate.txt")
	path := h.withLock(t)
	h.otherRun(t, path, 4002, false, hermes.RunKindRun, 1, false)
	h.procs.Remove(200)
	h.procs.Remove(100) // no Hermes process explains the open file
	h.plat.Access.(*platform.FakeAccess).Set(platform.AccessModify, filepath.Join(tHome, "state.db"), platform.AccessResult{Busy: true})
	if err := h.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if h.gw.starts != 0 {
		t.Errorf("a gateway was started on top of a holder (%d starts)", h.gw.starts)
	}
	if got := readLock(path); !strings.Contains(got, "gateways:1") {
		t.Errorf("the debt was dropped: %q", got)
	}
	if strings.Contains(h.output(), "this run puts back") {
		t.Errorf("an up-to-date run claims a repayment it does not make:\n%s", h.output())
	}
	h.mustContain("still owes 1 gateway process(es)", "the next run that finds nothing holding state.db")
}

// D1 (a), the other side: a desktop app that already runs pays the desktop
// debt; the gateway debt is still paid.
func TestARunningDesktopAppPaysItsPartOfTheDebt(t *testing.T) {
	h := newHarness(t)
	h.mode = ModeMaintain
	h.cfg.Hooks = nil
	path := h.withLock(t)
	h.otherRun(t, path, 4002, false, hermes.RunKindMaintain, 1, true)
	h.procs.Remove(200) // the gateway is down, the desktop app (100) runs
	if err := h.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if h.gw.starts != 1 || slices.Contains(h.app.Calls(), "launch "+tDesktop) {
		t.Errorf("starts=%d app=%v", h.gw.starts, h.app.Calls())
	}
	if got := readLock(path); got != "" {
		t.Errorf("lock = %q", got)
	}
}

// D1: the replaced lock's own numbers are stale once the pre-flight dealt
// with it; a gateway that already runs is no debt even when the lock appears
// only at the claim.
func TestAdoptingADeadLockSubtractsWhatAlreadyRuns(t *testing.T) {
	procs := platform.NewFakeProcs()
	procs.Add(gatewayProc())
	mk := func() *Run {
		return &Run{Deps: Deps{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Platform: &platform.Platform{Procs: procs}, Classify: func(p platform.Process) string {
			return hermes.Classify(p, tHome, tHome+`hermes-agent`, []string{"win-unpacked"})
		}}}
	}
	r := mk()
	r.adoptDeadLock(context.Background(), &hermes.RunLockInfo{Pid: 9, Gateways: 1})
	if r.owedGateways != 0 || r.Facts.GatewayBefore {
		t.Errorf("a gateway that runs was taken over as a debt: owed=%d before=%v", r.owedGateways, r.Facts.GatewayBefore)
	}
	// what the pre-flight left is what is owed, not what the stale lock says
	// (no gateway runs here: only the pre-flight's own account can lower the debt)
	q := mk()
	q.Platform = &platform.Platform{Procs: platform.NewFakeProcs()}
	q.deadHandled, q.owedDesktop = true, true
	stale := &hermes.RunLockInfo{Pid: 9, Gateways: 3, Desktop: true}
	q.deadID = idOf(stale) // the claim replaces the very lock the pre-flight handled
	q.adoptDeadLock(context.Background(), stale)
	if q.owedGateways != 0 || !q.owedDesktop || !q.Facts.DesktopWas {
		t.Errorf("a part-paid debt was taken over whole: owed=%d desktop=%v", q.owedGateways, q.owedDesktop)
	}
}

// D11: a desktop reopen that fails in the restore is still owed.
func TestAFailedReopenKeepsTheDesktopDebtInTheLock(t *testing.T) {
	h, path, _ := deadMaintenance(t)
	h.app.NoLaunch = "no display"
	if err := h.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if got := readLock(path); !strings.Contains(got, "desktop:1") {
		t.Errorf("the lock was removed with the desktop app unreopened: %q", got)
	}
	h.mustContain("still owes the desktop app")
}

// D17: a debt that stays unpayable for more than a week is given up, with a
// warning, instead of a lock and a warning on every run.
func TestADebtOlderThanAWeekThatCannotBePaidIsGivenUp(t *testing.T) {
	h, path, access := deadMaintenance(t)
	access.Set(platform.AccessModify, filepath.Join(tHome, "state.db"), platform.AccessResult{Busy: true})
	old := h.clock.Now().Add(-8 * 24 * time.Hour).Unix()
	body := fmt.Sprintf("4002\n%d\nkind:maintain\ngateways:1\ndesktop:1\n", old)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := h.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if got := readLock(path); got != "" {
		t.Errorf("the lock of a debt owed for 8 days is still there: %q", got)
	}
	h.mustContain("has owed 1 gateway process(es) and the desktop app for 8 days", "gives it up")
	// a younger one is kept
	h2, path2, access2 := deadMaintenance(t)
	access2.Set(platform.AccessModify, filepath.Join(tHome, "state.db"), platform.AccessResult{Busy: true})
	body = fmt.Sprintf("4002\n%d\nkind:maintain\ngateways:1\ndesktop:1\n", h2.clock.Now().Add(-2*24*time.Hour).Unix())
	if err := os.WriteFile(path2, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := h2.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, h2.output())
	}
	if got := readLock(path2); !strings.Contains(got, "gateways:1") {
		t.Errorf("a two-day-old debt was given up: %q", got)
	}
}

// D12: the rescue trusts the state record's pid only where stateGatewayPID
// does: a stopped record's pid that another process now has is not a gateway.
func TestRescueIgnoresAReusedPidInAStoppedRecord(t *testing.T) {
	h := newHarness(t)
	h.mode = ModeMaintain
	h.cfg.Hooks = nil
	if err := h.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	r := h.lastRun
	h.procs.Remove(200)
	h.procs.Add(platform.Process{PID: 777, Name: "python.exe", Cmdline: `D:\elsewhere\python.exe -m something_else`})
	h.gw.state = hermes.GatewayState{PID: 777, GatewayState: "stopped"}
	before := h.gw.starts
	r.Facts.GatewayBefore, r.Facts.Closed, r.Facts.VerifyLine, r.Facts.GateStopped = true, true, "", false
	r.rescueGateway(context.Background())
	if h.gw.starts != before+1 {
		t.Errorf("starts = %d (was %d): the rescue gave up because a reused pid is alive", h.gw.starts, before)
	}
}

// D13: where creation times are readable, a pid whose creation time cannot be
// read is not the gateway; where they are not, nothing is concluded.
func TestAnUnreadableCreationTimeIsNotTheGatewayWhereTimesAreReadable(t *testing.T) {
	gw := &fakeGateway{state: hermes.GatewayState{PID: 777, GatewayState: "running", UpdatedAt: "2026-09-30T08:00:00+00:00"}}
	r := &Run{Deps: Deps{Gateway: gw, Created: func(int) (time.Time, bool) { return time.Time{}, false }}}
	if got := r.stateGatewayPID(); got != 777 {
		t.Errorf("creation times unreadable everywhere: pid = %d, want it kept", got)
	}
	r.CreateTimeReadable = true
	if got := r.stateGatewayPID(); got != 0 {
		t.Errorf("a pid this user cannot open stayed a holder: %d", got)
	}
}

// The pre-flight handled dead lock A and left
// nothing owed; before the claim a second run B took the lock, stopped the
// gateway and was killed. The claim replaces B's lock, not A's: B's debt must
// be taken over, not dropped on the strength of A's account.
func TestAClaimThatReplacesADifferentDeadLockKeepsThatLocksDebt(t *testing.T) {
	r := &Run{Deps: Deps{Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Platform: &platform.Platform{Procs: platform.NewFakeProcs()}, Classify: func(p platform.Process) string {
		return hermes.Classify(p, tHome, tHome+`hermes-agent`, []string{"win-unpacked"})
	}}}
	r.deadHandled = true // the pre-flight handled lock A (pid 4002) and left nothing owed
	r.adoptDeadLock(context.Background(), &hermes.RunLockInfo{Pid: 4003, Started: 1_790_000_500, Kind: hermes.RunKindMaintain, Gateways: 1})
	if r.owedGateways != 1 || !r.Facts.GatewayBefore {
		t.Errorf("the debt of a second dead run (pid 4003) was dropped at the claim: owed=%d before=%v", r.owedGateways, r.Facts.GatewayBefore)
	}
}

// F2 wiring: the pre-flight records which dead lock it handled, so the claim
// can tell that lock from a different one.
func TestThePreflightRecordsWhichDeadLockItHandled(t *testing.T) {
	h, path, access := deadMaintenance(t)
	access.Set(platform.AccessModify, filepath.Join(tHome, "state.db"), platform.AccessResult{Busy: true})
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := hermes.ParseRunLock(b)
	if err := h.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	r := h.lastRun
	if !r.deadHandled || r.deadID != idOf(&want) || r.deadID.pid != 4002 {
		t.Errorf("handled=%v id=%+v, want the id of the dead lock %+v", r.deadHandled, r.deadID, idOf(&want))
	}
}
