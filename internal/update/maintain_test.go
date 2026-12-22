package update

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cloudn8ive/hermes-safe-update/internal/apperr"
	"github.com/cloudn8ive/hermes-safe-update/internal/config"
	"github.com/cloudn8ive/hermes-safe-update/internal/execx"
	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
	"github.com/cloudn8ive/hermes-safe-update/internal/ui"
)

// The maintain flow: close Hermes, offline hooks, reopen, no update.

// maintainWorld is an offline-hook world run as `maintain`.
func maintainWorld(t *testing.T) *offlineWorld {
	t.Helper()
	w := newOfflineWorld(t)
	w.mode = ModeMaintain
	return w
}

// noUpdateCalls: `hermes update` (any form) never ran.
func (h *harness) noUpdateCalls() bool {
	for _, c := range h.runner.Calls() {
		if len(c.Argv) > 1 && c.Argv[1] == "update" {
			return false
		}
	}
	return true
}

func TestMaintainRunsTheOfflineHookOnAnUpToDateHermesWithoutUpdating(t *testing.T) {
	w := maintainWorld(t)
	upToDate(w.harness) // the remote check would say "nothing to update"; maintain never asks
	var cards []ui.Card
	w.cards = &cards
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.ran != 1 || w.updates != 0 || !w.noUpdateCalls() {
		t.Errorf("hook ran %d times, updates=%d, update calls: %v", w.ran, w.updates, w.runner.Calls())
	}
	if w.desktops != 0 || w.gateways != 0 {
		t.Errorf("while the hook ran: desktop procs=%d gateway procs=%d, want none", w.desktops, w.gateways)
	}
	for k, want := range map[string]string{"HERMES_SAFE_UPDATE_STAGE": "offline", "HERMES_SAFE_UPDATE_RESULT": "unknown", "HERMES_SAFE_UPDATE_MODE": "maintain"} {
		if w.env[k] != want {
			t.Errorf("env %s = %q, want %q", k, w.env[k], want)
		}
	}
	if w.gw.stops != 1 || w.gw.starts != 1 || !w.procs.Alive(200) {
		t.Errorf("gateway stops=%d starts=%d alive=%v: stopped once, back once, running at the end", w.gw.stops, w.gw.starts, w.procs.Alive(200))
	}
	calls := w.app.Calls()
	if len(calls) < 2 || calls[0] != "close 100" || calls[len(calls)-1] != "launch "+tDesktop {
		t.Errorf("app calls = %v, want close then relaunch", calls)
	}
	if w.marker.claims != 0 {
		t.Errorf("the update marker was claimed %d times: nothing is being updated", w.marker.claims)
	}
	// the stage that brings the gateway back says so (mutant: no restore stage)
	w.mustContain("Maintenance done.", "stopped for maintenance, restarted", "archive (offline)", "moved and optimized")
	if len(cards) != 1 || cards[0].OK == nil || !*cards[0].OK {
		t.Errorf("cards = %+v", cards)
	}
	if strings.Contains(w.output(), "updated and verified") || strings.Contains(w.output(), "hermes update") {
		t.Errorf("a maintenance card must not talk about an update:\n%s", w.output())
	}
}

func TestMaintainDoesNotAskForTheUpdateConfirmationButForItsOwn(t *testing.T) {
	w := maintainWorld(t)
	w.con.Keys = nil
	w.cfg.Tunables.ConfirmTimeoutS = 1 // nobody answers: the question ends the run
	err := w.run()                     // attended, no key: the Y question times out
	if !errors.Is(err, apperr.ErrCancelled) {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	w.mustContain("Hermes will close for maintenance:", "Nothing is updated")
	if w.ran != 0 || len(w.app.Calls()) != 0 {
		t.Errorf("something was closed without the Y: ran=%d calls=%v", w.ran, w.app.Calls())
	}
}

func TestMaintainWorksUnattended(t *testing.T) {
	w := maintainWorld(t)
	w.con.Keys = nil
	if err := w.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.ran != 1 || w.updates != 0 || !w.procs.Alive(200) {
		t.Errorf("ran=%d updates=%d gateway alive=%v", w.ran, w.updates, w.procs.Alive(200))
	}
}

func TestMaintainRunsDuringTheStableHold(t *testing.T) {
	h := holdHarness(t)
	h.mode = ModeMaintain
	h.gw.onStop = func() { h.procs.Remove(200) }
	ran := 0
	h.cfg.Hooks = []config.Hook{{Name: "archive", When: config.HookOffline, Run: []string{"archive.exe"}}}
	h.runner.OnFunc([]string{"archive.exe"}, func(execx.Cmd) execx.Result { ran++; return execx.Result{Output: "ok"} })
	if err := h.run("unattended"); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if ran != 1 || h.updates != 0 || !h.procs.Alive(200) {
		t.Errorf("ran=%d updates=%d alive=%v\n%s", ran, h.updates, h.procs.Alive(200), h.output())
	}
	if strings.Contains(h.output(), "Waiting for stable") {
		t.Errorf("maintain went through the stable hold:\n%s", h.output())
	}
}

func TestMaintainWithNothingToMaintainClosesNothing(t *testing.T) {
	h := newHarness(t)
	h.mode = ModeMaintain
	h.con.Keys = []platform.Key{key('y')}
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if len(h.app.Calls()) != 0 || h.gw.stops != 0 || h.updates != 0 {
		t.Errorf("app calls=%v stops=%d updates=%d", h.app.Calls(), h.gw.stops, h.updates)
	}
	h.mustContain("nothing to maintain", "Nothing to maintain; Hermes was left running")
}

func TestMaintainHookFailureIsExitOne(t *testing.T) {
	for name, res := range map[string]execx.Result{
		"exit 3":  {Code: 3, Output: "disk full"},
		"timeout": {Code: execx.CodeTimeout, TimedOut: true},
	} {
		t.Run(name, func(t *testing.T) {
			w := maintainWorld(t)
			w.onHook = func() *execx.Result { return &res }
			err := w.run()
			if !errors.Is(err, apperr.ErrMaintenanceProblem) || apperr.ExitCode(err) != apperr.Failure {
				t.Fatalf("err = %v (exit %d)\n%s", err, apperr.ExitCode(err), w.output())
			}
			w.mustContain("Maintenance needs attention", "archive (offline)")
			if !w.procs.Alive(200) || w.updates != 0 {
				t.Errorf("a failed hook must still give the gateway back: alive=%v updates=%d", w.procs.Alive(200), w.updates)
			}
		})
	}
}

// Every way the stop can fail open: the hook is skipped and the exit is 1.
func TestMaintainSkippedHookIsExitOne(t *testing.T) {
	cases := map[string]func(w *offlineWorld){
		"gateway stuck": func(w *offlineWorld) { w.gw.stopErr = errors.New("stuck") },
		"gateway respawned": func(w *offlineWorld) {
			w.gw.onStop = func() { w.procs.Remove(200); w.procs.Add(extraGateway(201)) }
		},
		"process list unreadable": func(w *offlineWorld) {
			var run *Run
			w.onRun = func(r *Run) { run = r }
			w.plat.Procs = listWhenClosed{Procs: w.procs, fail: func() bool { return run != nil && run.Facts.Closed }}
		},
		"file in use": func(w *offlineWorld) {
			w.plat.Access.(*platform.FakeAccess).Set(platform.AccessModify, stateDBPath()+"-shm", platform.AccessResult{Busy: true})
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			w := maintainWorld(t)
			setup(w)
			err := w.run()
			if w.ran != 0 {
				t.Error("the hook ran")
			}
			if !errors.Is(err, apperr.ErrMaintenanceProblem) {
				t.Fatalf("err = %v, want a maintenance problem (exit 1)\n%s", err, w.output())
			}
			w.mustContain("offline hooks skipped", "Maintenance needs attention")
			if w.updates != 0 {
				t.Errorf("updates = %d", w.updates)
			}
		})
	}
}

func TestMaintainCtrlCInTheHookRestoresGatewayAndDesktopAndSaysSo(t *testing.T) {
	w := maintainWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	w.ctx = ctx
	w.onHook = func() *execx.Result {
		cancel()
		return &execx.Result{Code: execx.CodeNotFound, Output: "context canceled"}
	}
	var cards []ui.Card
	w.cards = &cards
	err := w.run()
	if !errors.Is(err, apperr.ErrCancelled) || apperr.ExitCode(err) != apperr.Cancelled {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if strings.Contains(err.Error(), "nothing was changed") {
		t.Errorf("error text claims nothing was changed: %v", err)
	}
	w.mustContain("Ctrl+C during the offline hook archive;", "The rest of the maintenance was not run; Hermes will be reopened.", "Maintenance was interrupted")
	calls := w.app.Calls()
	if len(calls) < 2 || calls[len(calls)-1] != "launch "+tDesktop {
		t.Errorf("Hermes was not reopened: %v", calls)
	}
	if !w.procs.Alive(200) {
		t.Error("the gateway was not restarted after Ctrl+C")
	}
	if w.updates != 0 || w.marker.claims != 0 {
		t.Errorf("updates=%d marker claims=%d", w.updates, w.marker.claims)
	}
	if len(cards) != 1 || cards[0].OK == nil || *cards[0].OK {
		t.Errorf("cards = %+v", cards)
	}
}

func TestMaintainWithTheGatewayNotRunningStartsNone(t *testing.T) {
	w := maintainWorld(t)
	w.procs.Remove(200)
	w.gw.state.PID = 0
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.ran != 1 || w.gw.stops != 0 || w.gw.starts != 0 {
		t.Errorf("ran=%d stops=%d starts=%d: a gateway that did not run is left alone", w.ran, w.gw.stops, w.gw.starts)
	}
}

func TestMaintainAllRunningGatewaysComeBackAndAreCounted(t *testing.T) {
	for name, both := range map[string]bool{"one of two back": false, "both back": true} {
		t.Run(name, func(t *testing.T) {
			w := maintainWorld(t)
			w.procs.Add(extraGateway(201))
			w.gw.onStop = func() { w.procs.Remove(200); w.procs.Remove(201) }
			w.gw.onStart = func() {
				w.procs.Add(gatewayProc())
				if both {
					w.procs.Add(extraGateway(201))
				}
			}
			err := w.run()
			if both {
				if err != nil {
					t.Fatalf("err = %v\n%s", err, w.output())
				}
				return
			}
			if !errors.Is(err, apperr.ErrMaintenanceProblem) {
				t.Fatalf("err = %v, want exit 1 for a gateway that is still down\n%s", err, w.output())
			}
			w.mustContain("1 of the 2 gateway processes that were stopped run again", "hermes -p <profile> gateway start")
		})
	}
}

func TestMaintainGatewayThatDoesNotComeBackIsExitOne(t *testing.T) {
	w := maintainWorld(t)
	w.gw.onStart = func() {} // `gateway start` works, but nothing appears
	err := w.run()
	if !errors.Is(err, apperr.ErrMaintenanceProblem) {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	w.mustContain("did not come back", "start it with: hermes gateway start")
}

func TestMaintainReopensTheDesktopAsDesktopRelaunchSays(t *testing.T) {
	for _, c := range []struct {
		name, mode   string
		desktopWas   bool
		unattended   bool
		wantRelaunch bool
	}{
		{"auto, was open", config.RelaunchAuto, true, false, true},
		{"auto, was closed", config.RelaunchAuto, false, false, false},
		{"always, was closed, attended", config.RelaunchAlways, false, false, true},
		{"always, was closed, unattended", config.RelaunchAlways, false, true, false},
		{"never", config.RelaunchNever, true, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := maintainWorld(t)
			w.cfg.Desktop.Relaunch = c.mode
			if !c.desktopWas {
				w.procs.Remove(100)
			}
			var flags []string
			if c.unattended {
				flags = append(flags, "unattended")
				w.con.Keys = nil
			}
			if err := w.run(flags...); err != nil {
				t.Fatalf("err = %v\n%s", err, w.output())
			}
			launched := slices.Contains(w.app.Calls(), "launch "+tDesktop)
			if launched != c.wantRelaunch {
				t.Errorf("relaunched = %v, want %v (calls %v)", launched, c.wantRelaunch, w.app.Calls())
			}
		})
	}
}

func TestMaintainRunsNoPostRelaunchHookAndNoPreCloseHook(t *testing.T) {
	w := maintainWorld(t)
	var ran []string
	for _, p := range []config.HookWhen{config.HookPreClose, config.HookPostUpdate, config.HookPostRelaunch} {
		name := string(p) + ".exe"
		w.cfg.Hooks = append(w.cfg.Hooks, config.Hook{Name: string(p), When: p, Run: []string{name}})
		w.runner.OnFunc([]string{name}, func(execx.Cmd) execx.Result { ran = append(ran, name); return execx.Result{} })
	}
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if len(ran) != 0 || w.ran != 1 {
		t.Errorf("hooks of other points ran: %v (offline ran %d)", ran, w.ran)
	}
}

// The compaction question and the compaction run as in an update, with the
// offline hooks after them and no update.
func TestMaintainCompactsWhenAskedAndTheOfflineHookFollows(t *testing.T) {
	h, sd := sdHarness(t, v0231)
	h.mode = ModeMaintain
	h.compactOK(sd)
	var order []string
	h.cfg.Hooks = []config.Hook{{Name: "archive", When: config.HookOffline, Run: []string{"archive.exe"}}}
	h.runner.OnFunc([]string{"archive.exe"}, func(execx.Cmd) execx.Result { order = append(order, "hook"); return execx.Result{Output: "archived"} })
	h.con.Keys = []platform.Key{key('y'), key('y')} // the maintenance, the compaction
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if len(h.optimizeCalls()) != 2 || h.updates != 0 || !h.noUpdateCalls() {
		t.Errorf("optimize calls = %s, updates = %d", joined(h.optimizeCalls()), h.updates)
	}
	if h.gw.stops != 1 || h.gw.starts != 1 || !h.procs.Alive(200) {
		t.Errorf("gateway stops=%d starts=%d alive=%v: one stop serves both", h.gw.stops, h.gw.starts, h.procs.Alive(200))
	}
	if len(order) != 1 {
		t.Errorf("hook ran %d times", len(order))
	}
	h.mustContain("db compaction", "Maintenance done.")
	if strings.Contains(h.output(), "pre-update snapshot") {
		t.Errorf("an update-only row on a maintenance card:\n%s", h.output())
	}
}

func TestMaintainWithOnlyACompactionDeclinedChangesNothing(t *testing.T) {
	h, sd := sdHarness(t, v0231)
	h.mode = ModeMaintain
	h.compactOK(sd)
	h.con.Keys = []platform.Key{key('y'), key('n')}
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if len(h.optimizeCalls()) != 0 || len(sd.backups) > len(sd.earlyBackedUp()) {
		t.Errorf("optimize calls %d, backups %d (early %d): a declined compaction must not copy for an update that does not exist", len(h.optimizeCalls()), len(sd.backups), len(sd.earlyBackedUp()))
	}
	// Nothing is left to do after the N: Hermes is not closed for nothing, its
	// chats stay (mutant: no errNothingToMaintain after the question).
	if calls := h.app.Calls(); len(calls) != 0 {
		t.Errorf("app calls = %v: the desktop was closed for a run with nothing to do", calls)
	}
	if h.gw.stops != 0 {
		t.Errorf("the gateway was stopped %d times for nothing", h.gw.stops)
	}
	h.mustContain("Nothing to maintain; Hermes was left running", "the compaction was declined")
}

// The attended up-to-date screen offers M next to R when there is something
// to maintain; M switches this run to the maintain flow.
func TestUpToDateScreenOffersMaintenanceAndMStartsIt(t *testing.T) {
	w := newOfflineWorld(t)
	upToDate(w.harness)
	w.con.Terminal = true
	w.con.Keys = []platform.Key{key('m')} // the answer is the confirmation
	var cards []ui.Card
	w.cards = &cards
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	w.mustContain("Hermes is up to date. Press R to repair this install", "Press M for maintenance only: Hermes closes, your offline hooks run, then Hermes reopens (no update)",
		"Maintenance only:", "Maintenance done.", "stopped for maintenance, restarted")
	if w.ran != 1 || w.updates != 0 || w.marker.claims != 0 {
		t.Errorf("ran=%d updates=%d marker=%d", w.ran, w.updates, w.marker.claims)
	}
	if !w.procs.Alive(200) || !slices.Contains(w.app.Calls(), "launch "+tDesktop) {
		t.Errorf("gateway alive=%v app=%v", w.procs.Alive(200), w.app.Calls())
	}
	if w.env["HERMES_SAFE_UPDATE_MODE"] != "maintain" {
		t.Errorf("MODE = %q", w.env["HERMES_SAFE_UPDATE_MODE"])
	}
}

func TestUpToDateScreenWithoutAnythingToMaintainOffersOnlyRepair(t *testing.T) {
	h := newHarness(t)
	upToDate(h)
	h.con.Terminal = true
	h.con.Keys = []platform.Key{key('x')}
	if err := h.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, h.output())
	}
	if strings.Contains(h.output(), "maintenance") {
		t.Errorf("maintenance offered with no offline hook and no big database:\n%s", h.output())
	}
	h.mustContain("Press R to repair this install", "Any other key ends the run without repairing")
}

func TestUpToDateScreenAnyOtherKeyStillEndsTheRunWithMaintenanceOffered(t *testing.T) {
	w := newOfflineWorld(t)
	upToDate(w.harness)
	w.con.Terminal = true
	w.con.Keys = []platform.Key{key('x')}
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if w.ran != 0 || len(w.app.Calls()) != 0 || w.gw.stops != 0 {
		t.Errorf("a key that is neither R nor M did something: ran=%d app=%v stops=%d", w.ran, w.app.Calls(), w.gw.stops)
	}
}

func TestMaintainStopsInsideAHermesChat(t *testing.T) {
	w := maintainWorld(t)
	w.harness.env = map[string]string{"HERMES_SESSION_ID": "s1"}
	err := w.run()
	if !errors.Is(err, apperr.ErrPreflightStop) {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	if len(w.app.Calls()) != 0 || w.ran != 0 {
		t.Errorf("something ran inside a chat: %v", w.app.Calls())
	}
}

func TestMaintainFlowHasNoUpdateStages(t *testing.T) {
	var keys []string
	for _, s := range Flow(ModeMaintain) {
		keys = append(keys, s.Key)
	}
	for _, bad := range []string{"remote", "gateway_stop", "verify", "settings", "hooks", "cleanup", "cua", "extras", "plugin_guard"} {
		if slices.Contains(keys, bad) {
			t.Errorf("the maintain flow has the %s stage: %v", bad, keys)
		}
	}
	for _, need := range []string{"close", "hooks_offline", "restart", "relaunch", "summary"} {
		if !slices.Contains(keys, need) {
			t.Errorf("the maintain flow lacks %s: %v", need, keys)
		}
	}
}

func TestMaintainKeepsItsTimingsApartFromUpdates(t *testing.T) {
	w := maintainWorld(t)
	if err := w.run(); err != nil {
		t.Fatalf("err = %v\n%s", err, w.output())
	}
	r := NewRun(Deps{Config: w.cfg, Mode: ModeMaintain})
	if r.Est.Kind != "maintain" {
		t.Errorf("estimator kind = %q", r.Est.Kind)
	}
}

// stateDBPath is the state.db the fake world's holder check looks at (no
// database service wired: the home's own).
func stateDBPath() string { return filepath.Join(tHome, "state.db") }
