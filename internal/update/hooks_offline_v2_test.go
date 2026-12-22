package update

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cloudn8ive/hermes-safe-update/internal/config"
	"github.com/cloudn8ive/hermes-safe-update/internal/execx"
	"github.com/cloudn8ive/hermes-safe-update/internal/hermes"
	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
	"github.com/cloudn8ive/hermes-safe-update/internal/statedb"
	"github.com/cloudn8ive/hermes-safe-update/internal/ui"
)

// Tests of the offline stage's checks (V1, V2, V5-V13 of the review of the
// first version): the hooks run only when what they are promised is true.

// listWhenClosed fails the process list once the close stage is done.
type listWhenClosed struct {
	platform.Procs
	fail func() bool
}

func (l listWhenClosed) List(ctx context.Context) ([]platform.Process, error) {
	if l.fail() {
		return nil, errors.New("access is denied")
	}
	return l.Procs.List(ctx)
}

// killFails cannot stop one pid.
type killFails struct {
	platform.Procs
	pid int
}

func (k killFails) KillTree(ctx context.Context, p platform.Process) error {
	if p.PID == k.pid {
		return errors.New("access is denied")
	}
	return k.Procs.KillTree(ctx, p)
}

func extraGateway(pid int) platform.Process {
	p := gatewayProc()
	p.PID = pid
	return p
}

// V1: every way the stop can fail open skips the hooks, says why, and the
// update goes on with the gateway running.
func TestOfflineHookIsSkippedWhenNothingProvesTheDatabaseIsFree(t *testing.T) {
	cases := []struct {
		name  string
		setup func(w *offlineWorld)
		want  string
	}{
		{"process list unreadable", func(w *offlineWorld) {
			var run *Run
			w.onRun = func(r *Run) { run = r }
			w.plat.Procs = listWhenClosed{Procs: w.procs, fail: func() bool { return run != nil && run.Facts.Closed }}
		}, "the process list could not be read"},
		{"live gateway that is not classified", func(w *offlineWorld) {
			w.procs.Remove(200)
			w.procs.Add(platform.Process{PID: 777, Name: "python.exe", Cmdline: `D:\elsewhere\python.exe -m hermes_cli.main gateway run`})
			w.gw.state.PID = 777
		}, "a gateway (pid 777) is alive but is not recognised as this install's"},
		{"backend that cannot be stopped", func(w *offlineWorld) {
			w.procs.Add(backendProc())
			w.plat.Procs = killFails{Procs: w.procs, pid: 300}
		}, "still held by backend (pid 300)"},
		{"gateway respawned after the stop", func(w *offlineWorld) {
			w.gw.onStop = func() { w.procs.Remove(200); w.procs.Add(extraGateway(201)) }
		}, "still held by gateway (pid 201)"},
		{"desktop opened again after the close", func(w *offlineWorld) {
			w.gw.onStop = func() {
				w.procs.Remove(200)
				d := desktopProc()
				d.PID = 101
				w.procs.Add(d)
			}
		}, "still held by desktop (pid 101)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newOfflineWorld(t)
			c.setup(w)
			err := w.run()
			if w.ran != 0 {
				t.Errorf("the hook ran with a holder in the way\n%s", w.output())
			}
			if w.updates != 1 {
				t.Errorf("updates = %d, the update goes on\n%s", w.updates, w.output())
			}
			if n := strings.Count(w.output(), "offline hooks skipped"); n != 1 {
				t.Errorf("%d warnings about the skip, want 1\n%s", n, w.output())
			}
			w.mustContain("offline hooks skipped: they need state.db free, and", c.want, "archive (offline)", "skipped:")
			if err != nil && !strings.Contains(err.Error(), "update needs attention") {
				t.Errorf("a skipped hook must not fail the run: %v", err)
			}
			if w.procs.Alive(100) && !slices.Contains(w.app.Calls(), "launch "+tDesktop) {
				t.Logf("desktop state is the test's own doing in this case")
			}
		})
	}
}

// V1: the skip never changes the verified result.
func TestSkippedOfflineHookDoesNotFlipVerified(t *testing.T) {
	w := newOfflineWorld(t)
	w.gw.onStop = func() { w.procs.Remove(200); w.procs.Add(extraGateway(201)) }
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	w.mustContain("RESULT: OK", "Hermes is updated and verified.")
}

// V2: a process Safe Update does not know that has the database open is found
// by file, where the OS can say (the fake probe stands for Windows).
func TestOfflineHookIsSkippedWhenAnUnknownProcessHasTheDatabaseOpen(t *testing.T) {
	w := newOfflineWorld(t)
	access := w.plat.Access.(*platform.FakeAccess)
	db := filepath.Join(tHome, "state.db")
	access.Set(platform.AccessModify, db+"-wal", platform.AccessResult{Busy: true})
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.ran != 0 {
		t.Error("the hook ran with state.db-wal open in another process")
	}
	w.mustContain("a process that has state.db-wal open (default)", "skipped:")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if !slices.Contains(access.Probes(), "modify "+db+suffix) {
			t.Errorf("%s was not probed: %v", db+suffix, access.Probes())
		}
	}
}

// No probe (macOS, Linux) is no finding: the hook runs on what the process
// list showed.
func TestOfflineHookRunsWhereTheOSCannotSayWhoHasTheFiles(t *testing.T) {
	w := newOfflineWorld(t)
	access := w.plat.Access.(*platform.FakeAccess)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		access.Set(platform.AccessModify, filepath.Join(tHome, "state.db")+suffix, platform.AccessResult{Err: platform.ErrNotSupported})
	}
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.ran != 1 {
		t.Errorf("ran = %d\n%s", w.ran, w.output())
	}
}

// V4: an offline hook with no timeout_s gets 30 minutes, the others 5.
func TestOfflineHookDefaultTimeoutIsThirtyMinutes(t *testing.T) {
	for when, want := range map[config.HookWhen]time.Duration{
		config.HookOffline: 30 * time.Minute, config.HookPostUpdate: 5 * time.Minute, config.HookPreClose: 5 * time.Minute,
	} {
		var got time.Duration
		runner := &execx.Fake{}
		runner.OnFunc([]string{"x.exe"}, func(c execx.Cmd) execx.Result { got = c.Timeout; return execx.Result{} })
		h := &ExecHooks{Runner: runner, Hooks: []config.Hook{{Name: "x", When: when, Run: []string{"x.exe"}}}}
		h.Run(context.Background(), when, nil, nil)
		if got != want {
			t.Errorf("%s: timeout = %v, want %v", when, got, want)
		}
	}
}

func TestOfflineHookTimeoutSaysHowToAllowMore(t *testing.T) {
	w := newOfflineWorld(t)
	w.onHook = func() *execx.Result { return &execx.Result{Code: execx.CodeTimeout, TimedOut: true, Output: "partial"} }
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	w.mustContain("hook archive timed out", "raise timeout_s on the hook archive", "default for offline hooks is 30 min", "archive (offline)", "timed out")
}

// V5: a verified copy of every database, any size, right before the hooks.
func smallDBHarness(t *testing.T) (*harness, *fakeSD, *[]string) {
	t.Helper()
	h, sd := sdHarness(t, v0231)
	sd.dbs = []statedb.DB{{Profile: "default", Path: filepath.Join(tHome, "state.db"), Size: 50 << 20}}
	order := &[]string{}
	sd.backupFn = func(req statedb.BackupReq) (statedb.BackupResult, error) {
		*order = append(*order, "backup")
		return statedb.BackupResult{Path: req.Dir + `\` + req.Src.Profile + "-" + req.Stamp + ".db", Size: req.Src.Size}, nil
	}
	h.cfg.Hooks = []config.Hook{{Name: "archive", When: config.HookOffline, Run: []string{"archive.exe"}}}
	h.runner.OnFunc([]string{"archive.exe"}, func(execx.Cmd) execx.Result {
		*order = append(*order, "hook")
		return execx.Result{Output: "archived"}
	})
	h.con.Keys = []platform.Key{key('y')}
	return h, sd, order
}

func TestOfflineHookGetsAVerifiedCopyOfASmallDatabaseFirst(t *testing.T) {
	h, sd, order := smallDBHarness(t)
	var run *Run
	h.onRun = func(r *Run) { run = r }
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if run.holderChecks != 3 {
		t.Errorf("holder checks = %d, want one before the copy, one right before the hooks and one after them", run.holderChecks)
	}
	if got := strings.Join(*order, ","); got != "backup,hook" {
		t.Errorf("order = %s, want the copy, then the hook", got)
	}
	if len(sd.backups) != 1 || sd.backups[0].HolderRuns {
		t.Errorf("backups = %+v, want one copy with nothing holding the database", sd.backups)
	}
	h.mustContain("verified copy before the offline hooks, the rollback point for what they change: default (50.0 MB)")
}

func TestOfflineHookIsSkippedWhenItsCopyCannotBeMade(t *testing.T) {
	h, sd, order := smallDBHarness(t)
	sd.backupFn = func(statedb.BackupReq) (statedb.BackupResult, error) {
		return statedb.BackupResult{Skipped: "only 3.0 GB free, 10.0 GB must stay free"}, nil
	}
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if slices.Contains(*order, "hook") {
		t.Error("the hook ran without the copy it was promised")
	}
	h.mustContain("offline hooks skipped:", "could not make its verified copy first", "statedb.backup: off runs them without a copy", "RESULT: OK")
}

func TestOfflineHookRunsWithoutACopyWhenBackupIsOff(t *testing.T) {
	h, sd, order := smallDBHarness(t)
	h.cfg.StateDB.Backup = config.StateDBBackupOff
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if len(sd.backups) != 0 || strings.Join(*order, ",") != "hook" {
		t.Errorf("backups=%d order=%v", len(sd.backups), *order)
	}
}

// The compaction's copy (made before the compaction) is the rollback point
// for the hook as well: no second copy of what the compaction already copied.
func TestOfflineHookMakesNoSecondCopyAfterTheCompactionsOwn(t *testing.T) {
	h, sd := sdHarness(t, v0231)
	var order []string
	sd.backupFn = func(req statedb.BackupReq) (statedb.BackupResult, error) {
		order = append(order, "backup")
		return statedb.BackupResult{Path: req.Dir + `\` + req.Src.Profile + "-" + req.Stamp + ".db", Size: req.Src.Size}, nil
	}
	h.runner.OnFunc([]string{tLauncher, "sessions", "optimize-storage", "--yes"}, func(execx.Cmd) execx.Result {
		order = append(order, "compact")
		sd.resize("default", gib/2)
		return execx.Result{Output: "✓ Search index optimized."}
	})
	h.runner.OnFunc([]string{tLauncher, "-p", "work", "sessions", "optimize-storage", "--yes"}, func(execx.Cmd) execx.Result {
		order = append(order, "compact")
		sd.resize("work", 2*gib)
		return execx.Result{Output: "✓ Search index optimized."}
	})
	h.cfg.Hooks = []config.Hook{{Name: "archive", When: config.HookOffline, Run: []string{"archive.exe"}}}
	h.runner.OnFunc([]string{"archive.exe"}, func(execx.Cmd) execx.Result { order = append(order, "hook"); return execx.Result{Output: "ok"} })
	h.con.Keys = []platform.Key{key('y'), key('y')}
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	i := slices.Index(order, "hook")
	if i < 1 || order[i-1] != "compact" {
		t.Errorf("order = %v: nothing but the compaction may come right before the hook", order)
	}
}

// V6: a hook killed by its timeout can leave a child that still has the
// database open; the run looks again and says so.
func TestTimedOutOfflineHookIsFollowedByAHolderCheck(t *testing.T) {
	w := newOfflineWorld(t)
	w.onHook = func() *execx.Result {
		w.procs.Add(extraGateway(202))
		return &execx.Result{Code: execx.CodeTimeout, TimedOut: true}
	}
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	w.mustContain("an offline hook ran with state.db not free: still held by gateway (pid 202)", "the hook ran with a holder present (after the timed-out hook")
}

func TestCtrlCDuringAnOfflineHookNamesWhatStillHoldsTheDatabase(t *testing.T) {
	w := newOfflineWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	w.ctx = ctx
	w.onHook = func() *execx.Result {
		w.procs.Add(extraGateway(202))
		cancel()
		return &execx.Result{Code: execx.CodeNotFound, Output: "context canceled"}
	}
	_ = w.run()
	w.mustContain("Ctrl+C during the offline hook archive;", "still held by gateway (pid 202)")
}

// V7: Ctrl+C keeps the rows of the hooks that finished, marks only the one it
// cut off, and starts none of the later ones.
func TestCtrlCKeepsFinishedHookRowsAndStartsNoLaterHook(t *testing.T) {
	w := newOfflineWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	w.ctx = ctx
	w.cfg.Hooks = []config.Hook{
		{Name: "first", When: config.HookOffline, Run: []string{"first.exe"}},
		{Name: "archive", When: config.HookOffline, Run: []string{"archive.exe"}},
		{Name: "third", When: config.HookOffline, Run: []string{"third.exe"}},
	}
	w.runner.On([]string{"first.exe"}, execx.Result{Output: "first done"})
	thirdRan := false
	w.runner.OnFunc([]string{"third.exe"}, func(execx.Cmd) execx.Result { thirdRan = true; return execx.Result{} })
	w.onHook = func() *execx.Result {
		cancel()
		return &execx.Result{Code: execx.CodeNotFound, Output: "context canceled"}
	}
	_ = w.run()
	if thirdRan {
		t.Error("a hook after the interrupted one was started")
	}
	w.mustContain("first (offline)", "first done", "archive (offline)", "interrupted (stopped part-way")
	if strings.Contains(w.output(), "third (offline)") {
		t.Errorf("the hook that never started has a row:\n%s", w.output())
	}
}

func TestExecHooksStartNoHookOnceCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	runner := &execx.Fake{}
	ran := 0
	runner.OnFunc([]string{"a.exe"}, func(execx.Cmd) execx.Result { ran++; cancel(); return execx.Result{Code: execx.CodeNotFound} })
	runner.OnFunc([]string{"b.exe"}, func(execx.Cmd) execx.Result { ran++; return execx.Result{} })
	h := &ExecHooks{Runner: runner, Hooks: []config.Hook{
		{Name: "a", When: config.HookOffline, Run: []string{"a.exe"}},
		{Name: "b", When: config.HookOffline, Run: []string{"b.exe"}},
	}}
	out := h.Run(ctx, config.HookOffline, nil, nil)
	if ran != 1 || len(out) != 1 || out[0].Name != "a" {
		t.Errorf("ran=%d out=%+v, want only the first hook", ran, out)
	}
}

// V9: Ctrl+C inside the gateway stop is not "could not be stopped".
func TestCtrlCInsideTheGatewayStopIsNotReportedAsAFailedStop(t *testing.T) {
	w := newOfflineWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	w.ctx = ctx
	w.gw.stopErr = context.Canceled
	w.gw.onStop = func() { w.procs.Remove(200); cancel() }
	err := w.run()
	if err == nil {
		t.Fatalf("Ctrl+C ended the run with no error\n%s", w.output())
	}
	if strings.Contains(w.output(), "could not be stopped") || strings.Contains(w.output(), "offline hooks skipped") {
		t.Errorf("Ctrl+C was reported as a failed stop:\n%s", w.output())
	}
	if w.ran != 0 || w.updates != 0 {
		t.Errorf("ran=%d updates=%d after Ctrl+C", w.ran, w.updates)
	}
	if !w.procs.Alive(200) {
		t.Error("the gateway was not restored after Ctrl+C in its stop")
	}
}

// V10: skipped, failed and timed-out offline hooks are attention rows with a
// key that tells them from a post-update hook.
func TestOfflineHookRowsCarryAnAttentionVerdictWhenSomethingWentWrong(t *testing.T) {
	cases := map[string]struct {
		setup func(w *offlineWorld)
		value string
	}{
		"skipped": {func(w *offlineWorld) { w.gw.stopErr = errors.New("stuck") }, "skipped: the gateway could not be stopped (stuck)"},
		"failed": {func(w *offlineWorld) {
			w.onHook = func() *execx.Result { return &execx.Result{Code: 3, Output: "disk full"} }
		}, "failed (exit 3): disk full"},
		"timed out": {func(w *offlineWorld) {
			w.onHook = func() *execx.Result { return &execx.Result{Code: execx.CodeTimeout, TimedOut: true} }
		}, "timed out"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newOfflineWorld(t)
			var cards []ui.Card
			w.cards = &cards
			c.setup(w)
			if err := w.run(); err != nil {
				t.Fatalf("err = %v\n%s", err, w.output())
			}
			row := findRow(cards, "archive (offline)")
			if row == nil || row.Value != c.value || row.Verdict == nil || *row.Verdict != ui.VerdictAttention {
				t.Errorf("row = %+v, want %q with an attention verdict", row, c.value)
			}
		})
	}
	w := newOfflineWorld(t)
	var cards []ui.Card
	w.cards = &cards
	if err := w.run(); err != nil {
		t.Fatal(err)
	}
	if row := findRow(cards, "archive (offline)"); row == nil || row.Verdict != nil {
		t.Errorf("a hook that went well has row %+v, want no verdict", row)
	}
}

func findRow(cards []ui.Card, key string) *ui.Row {
	for _, c := range cards {
		for i := range c.Rows {
			if c.Rows[i].Key == key {
				return &c.Rows[i]
			}
		}
	}
	return nil
}

// V11: the estimate counts the hooks, the screen says what runs and for how
// long, a heartbeat shows life, and the end of a failed hook's output is
// logged.
func TestOfflineHooksAreInTheEstimate(t *testing.T) {
	est := func(mut func(*config.Config)) time.Duration {
		cfg := &config.Config{File: config.Defaults()}
		mut(cfg)
		return NewRun(Deps{Config: cfg}).Est.Estimate("hooks_offline")
	}
	two := func(c *config.Config) {
		c.Hooks = []config.Hook{
			{Name: "a", When: config.HookOffline, Run: []string{"a"}, TimeoutS: 1800},
			{Name: "b", When: config.HookOffline, Run: []string{"b"}, TimeoutS: 600},
		}
	}
	if got := est(two); got != 30*time.Minute {
		t.Errorf("two hooks: estimate = %v, want the cap, 30m", got)
	}
	if got := est(func(c *config.Config) {
		c.Hooks = []config.Hook{{Name: "a", When: config.HookOffline, Run: []string{"a"}, TimeoutS: 120}}
	}); got != 2*time.Minute {
		t.Errorf("one short hook: estimate = %v, want its timeout, 2m", got)
	}
	if got := est(func(c *config.Config) { two(c); c.Tunables.StepSeconds["hooks_offline"] = 40 }); got != 40*time.Second {
		t.Errorf("the user's own seed was not used: %v", got)
	}
	if got := est(func(*config.Config) {}); got != 0 {
		t.Errorf("no offline hook: estimate = %v, want none", got)
	}
}

func TestOfflineHookAnnouncesItselfAndShowsLife(t *testing.T) {
	old := hookHeartbeat
	hookHeartbeat = 5 * time.Millisecond
	defer func() { hookHeartbeat = old }()
	w := newOfflineWorld(t)
	w.onHook = func() *execx.Result { time.Sleep(80 * time.Millisecond); return nil }
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	w.mustContain("running offline hook(s): archive (allowed up to 30 min)", "offline hooks still running")
}

func TestFailedOfflineHookOutputEndIsLoggedButASuccessfulOneOnlyAtDebug(t *testing.T) {
	var log strings.Builder
	w := newOfflineWorld(t)
	w.logSink = &log
	w.onHook = func() *execx.Result { return &execx.Result{Code: 3, Output: "line one\nthe real reason"} }
	if err := w.run(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "hook output (end): archive") || !strings.Contains(log.String(), "the real reason") {
		t.Errorf("the end of a failed hook's output is not in the log:\n%s", log.String())
	}
	log.Reset()
	w2 := newOfflineWorld(t)
	w2.logSink = &log
	if err := w2.run(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(log.String(), "hook output (end)") {
		t.Errorf("a successful hook's output is in the info log:\n%s", log.String())
	}
}

// V12: a gateway the offline stage stopped stays stopped-by-us when the pause
// gate stops it again; its card line is kept.
func TestPauseGateAfterTheOfflineStopKeepsTheOfflineGatewayLine(t *testing.T) {
	w := newOfflineWorld(t)
	w.gw.probes = []hermes.GateResult{hermes.GateBlocked} // pre-flight: blocked; after the stop: ok
	var cards []ui.Card
	w.cards = &cards
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	row := findRow(cards, "Gateway")
	if row == nil || row.Value != "stopped for your offline hooks and the update, restarted after" {
		t.Errorf("Gateway row = %+v", row)
	}
}

func TestFailedPauseGateAfterTheOfflineStopStillCountsTheGatewayAsStopped(t *testing.T) {
	w := newOfflineWorld(t)
	w.gw.gate = hermes.GateBlocked // still blocked after the stop: the update does not run
	var run *Run
	w.onRun = func(r *Run) { run = r }
	_ = w.run()
	if !run.Facts.GateStopped {
		t.Error("GateStopped was overwritten by the failed pause gate")
	}
	if !w.procs.Alive(200) {
		t.Errorf("no gateway runs at the end\n%s", w.output())
	}
}

// V13: fewer gateways back than were stopped is a card row, never a failed
// update.
func TestFewerGatewaysBackThanStoppedIsARow(t *testing.T) {
	for name, startsBoth := range map[string]bool{"one back": false, "all back": true} {
		t.Run(name, func(t *testing.T) {
			w := newOfflineWorld(t)
			w.procs.Add(extraGateway(201))
			w.gw.onStop = func() { w.procs.Remove(200); w.procs.Remove(201) }
			w.gw.onStart = func() {
				w.procs.Add(gatewayProc())
				if startsBoth {
					w.procs.Add(extraGateway(201))
				}
			}
			var cards []ui.Card
			w.cards = &cards
			if err := w.run(); err != nil {
				t.Fatalf("err = %v\n%s", err, w.output())
			}
			row := findRow(cards, "Gateways")
			if startsBoth {
				if row != nil {
					t.Errorf("a row for a complete restart: %+v", row)
				}
				return
			}
			if row == nil || !strings.Contains(row.Value, "1 of the 2 gateway processes that were stopped run again") || row.Verdict == nil {
				t.Errorf("row = %+v\n%s", row, w.output())
			}
			w.mustContain("RESULT: OK")
		})
	}
}

// V14: up to date means no hook and no stop, on every route in; --force and
// repair go through the full update with the hook first; a gateway runs at
// the end of each.
func TestUpToDateRunDoesNotRunTheOfflineHookNorStopTheGateway(t *testing.T) {
	for _, flag := range []string{"unattended", "yes"} {
		t.Run(flag, func(t *testing.T) {
			w := newOfflineWorld(t)
			upToDate(w.harness)
			w.con.Keys = nil
			if err := w.run(flag); err != nil {
				t.Fatalf("err = %v\n%s", err, w.output())
			}
			if w.ran != 0 || w.gw.stops != 0 || w.updates != 0 {
				t.Errorf("ran=%d stops=%d updates=%d on an up-to-date Hermes", w.ran, w.gw.stops, w.updates)
			}
			if !w.procs.Alive(200) || !w.procs.Alive(100) {
				t.Error("something Safe Update must not touch was stopped")
			}
			w.mustContain("Hermes is up to date")
		})
	}
}

func TestForceRunsTheOfflineHookBeforeTheUpdate(t *testing.T) {
	w := newOfflineWorld(t)
	upToDate(w.harness)
	if err := w.run("unattended", "force"); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.ran != 1 || w.updatesAt != 0 || w.updates != 1 {
		t.Errorf("--force: ran=%d updatesAt=%d updates=%d", w.ran, w.updatesAt, w.updates)
	}
	if !w.procs.Alive(200) || w.gw.stops != 1 || w.gw.starts != 1 {
		t.Errorf("gateway alive=%v stops=%d starts=%d", w.procs.Alive(200), w.gw.stops, w.gw.starts)
	}
}

func TestRepairAndFinishPathsEndWithAGatewayRunning(t *testing.T) {
	t.Run("repair", func(t *testing.T) {
		w := newOfflineWorld(t)
		upToDate(w.harness)
		w.repair = true
		if err := w.run("unattended"); err != nil {
			t.Fatalf("err = %v\n%s", err, w.output())
		}
		if w.ran != 1 || !w.procs.Alive(200) || w.gw.stops != 1 || w.gw.starts != 1 {
			t.Errorf("ran=%d alive=%v stops=%d starts=%d\n%s", w.ran, w.procs.Alive(200), w.gw.stops, w.gw.starts, w.output())
		}
	})
	t.Run("finish", func(t *testing.T) {
		h := finishHarness(t)
		h.gw.onStop = func() { h.procs.Remove(200) }
		h.cfg.Hooks = []config.Hook{{Name: "archive", When: config.HookOffline, Run: []string{"archive.exe"}}}
		h.runner.On([]string{"archive.exe"}, execx.Result{Output: "ok"})
		h.con.Keys = []platform.Key{key('y')}
		if err := h.run(); err != nil {
			t.Fatalf("err = %v\n%s", err, h.output())
		}
		if !h.procs.Alive(200) || h.gw.stops != 1 || h.gw.starts != 1 {
			t.Errorf("alive=%v stops=%d starts=%d\n%s", h.procs.Alive(200), h.gw.stops, h.gw.starts, h.output())
		}
	})
}

// During the stable hold an update run ends before anything is closed: no
// hook, no stop.
func TestStableHoldRunDoesNotRunTheOfflineHook(t *testing.T) {
	h := holdHarness(t)
	h.cfg.Hooks = []config.Hook{{Name: "archive", When: config.HookOffline, Run: []string{"archive.exe"}}}
	ran := 0
	h.runner.OnFunc([]string{"archive.exe"}, func(execx.Cmd) execx.Result { ran++; return execx.Result{} })
	if err := h.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if ran != 0 || h.gw.stops != 0 || h.updates != 0 {
		t.Errorf("ran=%d stops=%d updates=%d during the hold", ran, h.gw.stops, h.updates)
	}
	h.mustContain("Waiting for stable")
}

// A copy takes minutes: a gateway that comes back meanwhile is seen by the
// look right before the hooks.
func TestOfflineHookIsSkippedWhenAHolderAppearsDuringTheCopy(t *testing.T) {
	h, sd, order := smallDBHarness(t)
	orig := sd.backupFn
	sd.backupFn = func(req statedb.BackupReq) (statedb.BackupResult, error) {
		h.procs.Add(extraGateway(201))
		return orig(req)
	}
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if slices.Contains(*order, "hook") {
		t.Errorf("the hook ran with a gateway back:\n%s", h.output())
	}
	h.mustContain("offline hooks skipped:", "still held by gateway (pid 201)")
}
