package update

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/cloudn8ive/hermes-safe-update/internal/apperr"
	"github.com/cloudn8ive/hermes-safe-update/internal/config"
	"github.com/cloudn8ive/hermes-safe-update/internal/execx"
	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
	"github.com/cloudn8ive/hermes-safe-update/internal/timings"
)

// offlineWorld is a harness with one `offline` hook. The hook records what
// the world looked like while it ran.
type offlineWorld struct {
	*harness
	ran       int
	env       map[string]string
	desktops  int // desktop processes alive while the hook ran
	gateways  int // gateway processes alive while the hook ran
	updatesAt int // `hermes update` calls before the hook ran
	order     *[]string
	onHook    func() *execx.Result // when set and non-nil, the hook's answer
}

func newOfflineWorld(t *testing.T) *offlineWorld {
	t.Helper()
	h := newHarness(t)
	w := &offlineWorld{harness: h, order: &[]string{}}
	// the gateway really goes away when it is stopped
	h.gw.onStop = func() { h.procs.Remove(200) }
	h.cfg.Hooks = []config.Hook{{Name: "archive", When: config.HookOffline, Run: []string{"archive.exe"}}}
	h.runner.OnFunc([]string{"archive.exe"}, func(c execx.Cmd) execx.Result {
		w.ran++
		w.env = c.Env
		w.updatesAt = h.updates
		w.desktops, w.gateways = 0, 0
		all, _ := h.procs.List(context.Background())
		for _, p := range all {
			switch p.PID {
			case 100:
				w.desktops++
			case 200:
				w.gateways++
			}
		}
		*w.order = append(*w.order, "hook")
		if w.onHook != nil {
			if res := w.onHook(); res != nil {
				return *res
			}
		}
		return execx.Result{Output: "archived 12 sessions\nmoved and optimized"}
	})
	h.con.Keys = []platform.Key{key('y')}
	return w
}

func TestOfflineHookRunsWithHermesClosedGatewayStoppedBeforeTheUpdate(t *testing.T) {
	w := newOfflineWorld(t)
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.ran != 1 {
		t.Fatalf("the offline hook ran %d times\n%s", w.ran, w.output())
	}
	if w.desktops != 0 || w.gateways != 0 {
		t.Errorf("while the hook ran: desktop procs=%d gateway procs=%d, want none", w.desktops, w.gateways)
	}
	if w.updatesAt != 0 || w.updates != 1 {
		t.Errorf("hook ran after %d updates, total updates %d; want hook first", w.updatesAt, w.updates)
	}
	for k, want := range map[string]string{"HERMES_SAFE_UPDATE_STAGE": "offline", "HERMES_SAFE_UPDATE_RESULT": "unknown"} {
		if got := w.env[k]; got != want {
			t.Errorf("env %s = %q, want %q", k, got, want)
		}
	}
	// all five variables are always set (a path is empty when not absolute,
	// which the Windows-style test paths are not on Linux/macOS)
	for _, k := range []string{"HERMES_SAFE_UPDATE_HOME", "HERMES_SAFE_UPDATE_CHECKOUT", "HERMES_SAFE_UPDATE_PYTHON"} {
		if _, ok := w.env[k]; !ok {
			t.Errorf("env %s missing", k)
		}
	}
	if w.gw.stops != 1 || w.gw.starts != 1 {
		t.Errorf("gateway stops=%d starts=%d: it must be stopped once and brought back once", w.gw.stops, w.gw.starts)
	}
	if !w.procs.Alive(200) {
		t.Error("no gateway runs at the end of the run")
	}
	// the offline stop marks the gateway as stopped by Safe Update (mutant:
	// GateStopped not set): verify starts it as "stopped for the update", not
	// as a rescue of a gateway nobody stopped.
	w.mustContain("gateway start (it was stopped for the update): ok")
	if strings.Contains(w.output(), "Gateway rescue") {
		t.Errorf("a gateway this run stopped was reported as rescued:\n%s", w.output())
	}
	w.mustContain("stopping the gateway for the offline hooks", "moved and optimized", "RESULT: OK", "stopped for your offline hooks and the update, restarted after")
}

func TestOfflineHookWithoutAGatewayDoesNotStopOne(t *testing.T) {
	w := newOfflineWorld(t)
	w.procs.Remove(200)
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.ran != 1 || w.gw.stops != 0 {
		t.Errorf("ran=%d stops=%d", w.ran, w.gw.stops)
	}
}

func TestNoOfflineHookMeansNoGatewayStop(t *testing.T) {
	h := newHarness(t)
	h.con.Keys = []platform.Key{key('y')}
	if err := h.run(); err != nil {
		t.Fatal(err)
	}
	if h.gw.stops != 0 {
		t.Errorf("the gateway was stopped (%d) with no offline hook configured", h.gw.stops)
	}
	if strings.Contains(h.output(), "Offline hooks") {
		t.Error("an Offline hooks section was drawn with no offline hook")
	}
}

func TestOfflineHookGatewayStopFailureSkipsWithARowAndTheUpdateGoesOn(t *testing.T) {
	w := newOfflineWorld(t)
	w.gw.stopErr = errors.New("stuck")
	// the gateway is back by the time `hermes update` starts: the failed stop
	// is undone at once, not by a later rescue (mutant: no restart after a
	// failed stop)
	aliveAtUpdate := false
	orig := w.update
	w.update = func(n int) execx.Result { aliveAtUpdate = w.procs.Alive(200); return orig(n) }
	if err := w.run(); err != nil {
		t.Fatalf("a failed stop must not fail the update: %v\n%s", err, w.output())
	}
	if w.ran != 0 {
		t.Error("the hook ran although the gateway could not be stopped")
	}
	if w.updates != 1 || w.gw.starts != 1 {
		t.Errorf("updates=%d starts=%d: the update goes on and the gateway is started again, once", w.updates, w.gw.starts)
	}
	if !aliveAtUpdate {
		t.Error("the gateway was not running again when `hermes update` started")
	}
	if !w.procs.Alive(200) {
		t.Error("no gateway runs at the end")
	}
	// one warning, not two (V9)
	if n := strings.Count(w.output(), "offline hooks skipped"); n != 1 {
		t.Errorf("%d warnings about the skip, want 1\n%s", n, w.output())
	}
	w.mustContain("offline hooks skipped: they need state.db free, and the gateway could not be stopped (stuck)",
		"archive (offline)", "skipped: the gateway could not be stopped (stuck)", "RESULT: OK")
}

func TestOfflineHookIsSkippedWhenTheCompactionAlreadyFailedToStopTheGateway(t *testing.T) {
	h, _ := sdHarness(t, v0231)
	h.gw.stopErr = errors.New("stuck")
	h.gw.onStop = func() { h.procs.Remove(200) }
	h.cfg.Hooks = []config.Hook{{Name: "archive", When: config.HookOffline, Run: []string{"archive.exe"}}}
	ran := 0
	h.runner.OnFunc([]string{"archive.exe"}, func(execx.Cmd) execx.Result { ran++; return execx.Result{Output: "x"} })
	h.con.Keys = []platform.Key{key('y'), key('y')}
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if ran != 0 || h.gw.stops != 1 {
		t.Errorf("hook ran=%d, gateway stops=%d: one failed stop is enough, the hooks do not retry it", ran, h.gw.stops)
	}
	h.mustContain("the gateway could not be stopped earlier in this run")
}

func TestOfflineHookFailureAndTimeoutAreWarningsOnly(t *testing.T) {
	for name, res := range map[string]execx.Result{
		"exit 3":  {Code: 3, Output: "disk full"},
		"timeout": {Code: execx.CodeTimeout, TimedOut: true, Output: "partial"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.gw.onStop = func() { h.procs.Remove(200) }
			h.cfg.Hooks = []config.Hook{
				{Name: "archive", When: config.HookOffline, Run: []string{"archive.exe"}, TimeoutS: 7},
				{Name: "second", When: config.HookOffline, Run: []string{"second.exe"}},
			}
			h.runner.OnFunc([]string{"archive.exe"}, func(c execx.Cmd) execx.Result {
				if c.Timeout.Seconds() != 7 {
					t.Errorf("timeout = %v, want the hook's timeout_s", c.Timeout)
				}
				return res
			})
			h.runner.On([]string{"second.exe"}, execx.Result{Output: "second ok"})
			h.con.Keys = []platform.Key{key('y')}
			if err := h.run(); err != nil {
				t.Fatalf("a failing offline hook must not fail the run: %v\n%s", err, h.output())
			}
			if h.updates != 1 {
				t.Errorf("updates = %d, the update must go on", h.updates)
			}
			want := "hook archive failed (exit 3)"
			if res.TimedOut {
				want = "hook archive timed out"
			}
			h.mustContain(want, "second ok", "RESULT: OK", "Hermes is updated and verified.")
		})
	}
}

func TestOfflineHookNeverRunsInACheck(t *testing.T) {
	w := newOfflineWorld(t)
	w.mode = ModeCheck
	if err := w.run(); err != nil {
		t.Fatal(err)
	}
	if w.ran != 0 || w.gw.stops != 0 {
		t.Errorf("a check ran the offline hook (%d) or stopped the gateway (%d)", w.ran, w.gw.stops)
	}
	for _, s := range Flow(ModeCheck) {
		if s.Key == "hooks_offline" {
			t.Error("the check flow has the offline stage")
		}
	}
}

func TestOfflineHookRunsUnattendedToo(t *testing.T) {
	w := newOfflineWorld(t)
	w.con.Keys = nil
	if err := w.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.ran != 1 || w.updatesAt != 0 {
		t.Errorf("ran=%d updatesAt=%d", w.ran, w.updatesAt)
	}
}

func TestOfflineHookRunsOnTheRepairPath(t *testing.T) {
	w := newOfflineWorld(t)
	upToDate(w.harness)
	w.repair = true
	if err := w.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.ran != 1 || w.updatesAt != 0 || w.updates != 1 {
		t.Errorf("repair: ran=%d updatesAt=%d updates=%d\n%s", w.ran, w.updatesAt, w.updates, w.output())
	}
}

func TestOfflineHookRunsOnTheFinishPath(t *testing.T) {
	h := finishHarness(t)
	h.gw.onStop = func() { h.procs.Remove(200) }
	h.cfg.Hooks = []config.Hook{{Name: "archive", When: config.HookOffline, Run: []string{"archive.exe"}}}
	ran, before := 0, -1
	h.runner.OnFunc([]string{"archive.exe"}, func(execx.Cmd) execx.Result { ran++; before = h.updates; return execx.Result{Output: "ok"} })
	h.con.Keys = []platform.Key{key('y')}
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if ran != 1 || before != 0 || h.updates != 1 {
		t.Errorf("finish: ran=%d updatesAt=%d updates=%d\n%s", ran, before, h.updates, h.output())
	}
}

// After the compaction, so the verified copy that precedes every database
// change is the rollback point for the hook's change as well; and the one
// gateway stop serves both.
func TestOfflineHookRunsAfterTheCompactionAndSharesItsGatewayStop(t *testing.T) {
	h, sd := sdHarness(t, v0231)
	h.compactOK(sd)
	h.gw.onStop = func() { h.procs.Remove(200) }
	h.cfg.Hooks = []config.Hook{{Name: "archive", When: config.HookOffline, Run: []string{"archive.exe"}}}
	h.runner.OnFunc([]string{"archive.exe"}, func(execx.Cmd) execx.Result { return execx.Result{Output: "archived"} })
	h.con.Keys = []platform.Key{key('y'), key('y')}
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	var order []string
	for _, c := range h.runner.Calls() {
		switch {
		case len(c.Argv) > 0 && c.Argv[0] == "archive.exe":
			order = append(order, "hook")
		case slices.Contains(c.Argv, "optimize-storage") && slices.Contains(c.Argv, "--yes"):
			order = append(order, "compact")
		case len(c.Argv) > 1 && c.Argv[1] == "update" && slices.Contains(c.Argv, "--yes"):
			order = append(order, "update")
		}
	}
	if got := strings.Join(order, ","); !strings.HasPrefix(got, "compact,compact,hook,update") {
		t.Errorf("order = %s, want the compactions, then the hook, then the update", got)
	}
	if h.gw.stops != 1 {
		t.Errorf("gateway stops = %d, want one for both", h.gw.stops)
	}
	if len(sd.backedUp()) == 0 {
		t.Error("no verified copy was made before the compaction")
	}
}

func TestCtrlCDuringAnOfflineHookStopsBeforeTheUpdateAndReopensHermes(t *testing.T) {
	w := newOfflineWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	w.ctx = ctx
	w.onHook = func() *execx.Result {
		cancel()
		return &execx.Result{Code: execx.CodeNotFound, Output: "context canceled"}
	}
	err := w.run()
	if !errors.Is(err, apperr.ErrCancelled) {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.updates != 0 {
		t.Errorf("the update ran after Ctrl+C: %d", w.updates)
	}
	calls := w.app.Calls()
	if len(calls) < 2 || calls[len(calls)-1] != "launch "+tDesktop {
		t.Errorf("Hermes was not reopened: %v", calls)
	}
	if w.gw.starts < 1 {
		t.Errorf("the gateway was not started again: starts = %d", w.gw.starts)
	}
	if strings.Contains(w.output(), "hook archive failed") {
		t.Errorf("Ctrl+C was reported as a hook failure:\n%s", w.output())
	}
	// V8: the report must not claim nothing changed, and says what Ctrl+C cut off
	if strings.Contains(err.Error(), "nothing was changed") {
		t.Errorf("error text claims nothing was changed: %v", err)
	}
	w.mustContain("STOP", "Ctrl+C during the offline hook archive; it was stopped part-way and may have changed the database. The update was not run; Hermes will be reopened.",
		"archive (offline)", "interrupted (stopped part-way")
	if !w.procs.Alive(200) {
		t.Error("no gateway runs after Ctrl+C")
	}
}

func TestOfflineHookStageIsInTheFlowBetweenTheCompactionAndTheUpdate(t *testing.T) {
	idx := map[string]int{}
	for i, s := range Flow(ModeUpdate) {
		idx[s.Key] = i
	}
	if !(idx["close"] < idx["statedb"] && idx["statedb"] < idx["hooks_offline"] && idx["hooks_offline"] < idx["gateway_stop"]) {
		t.Errorf("flow order: %v", idx)
	}
}

func TestOfflineHookHasItsOwnProgressStep(t *testing.T) {
	// the progress screen shows the stage by this step's label
	for _, s := range timings.UpdateSteps(nil) {
		if s.Key == "hooks_offline" {
			if s.Label == "" || s.Group != "Close Hermes" {
				t.Errorf("step = %+v", s)
			}
			return
		}
	}
	t.Error("hooks_offline is not in timings.UpdateSteps")
}
