package update

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/cloudn8ive/hermes-safe-update/internal/apperr"
	"github.com/cloudn8ive/hermes-safe-update/internal/execx"
	"github.com/cloudn8ive/hermes-safe-update/internal/hermes"
	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
)

// Regression tests, one per fixed defect.

// versionsAround scripts `hermes --version`: before until `hermes update`
// ran, after from then on.
func (h *harness) versionsAround(before, after string) {
	h.runner.OnFunc([]string{tLauncher, "--version"}, func(execx.Cmd) execx.Result {
		v := before
		if h.updates > 0 {
			v = after
		}
		return execx.Result{Output: "Hermes Agent " + v + " (2026.10.14)\nInstall directory: X\nInstall method: git\n"}
	})
}

// H1 (a): a release that appears between pre-flight and `hermes update`
// stops the update; Hermes never installs it.
func TestFixH1TargetRecheckedRightBeforeUpdate(t *testing.T) {
	h := targetHarness(t, "v0.22.1", false)
	h.versionsAround("v0.22.0", "v0.22.2")
	calls := h.checkSequence(
		execx.Result{Output: fixture(t, "update-check-stable-available.txt")}, // pre-flight: v0.22.1 = the pin
		execx.Result{Output: checkAvail022_2})                                 // right before the update: v0.22.2
	h.stableUpdateStream(t)
	h.con.Keys = []platform.Key{key('y')}
	err := h.run()
	wantExit(t, err, apperr.PreflightStop)
	if h.updates != 0 {
		t.Fatalf("hermes update ran %d time(s) although v0.22.2 appeared\n%s", h.updates, h.output())
	}
	if *calls != 2 {
		t.Errorf("release checks %d, want 2 (pre-flight + right before the update)", *calls)
	}
	if h.gw.stops != 0 {
		t.Errorf("gateway stopped %d time(s) for an update that never ran", h.gw.stops)
	}
	h.mustContain("Target: v0.22.1 NOT REACHABLE (v0.22.2 appeared during the run)",
		"`hermes update` was not run and nothing was updated", "Nothing was updated")
	if strings.Contains(h.output(), "updated and verified") {
		t.Errorf("card claims an update:\n%s", h.output())
	}
}

// H1 (a), the check itself fails right before the update: no update either.
func TestFixH1TargetRecheckFailureStopsTheUpdate(t *testing.T) {
	h := targetHarness(t, "v0.22.1", false)
	h.versionsAround("v0.22.0", "v0.22.1")
	h.checkSequence(
		execx.Result{Output: fixture(t, "update-check-stable-available.txt")},
		execx.Result{Code: 1, Output: lsRemoteTimeout})
	h.stableUpdateStream(t)
	h.con.Keys = []platform.Key{key('y')}
	err := h.run()
	wantExit(t, err, apperr.PreflightStop)
	if h.updates != 0 {
		t.Fatalf("hermes update ran although the re-check failed")
	}
	h.mustContain("Target: v0.22.1 NOT REACHABLE (the release check right before the update failed (rc=1))")
}

// H1 (b): if Hermes still went newer (the window between the re-check and
// its own lookup), the card is red and the exit is not 0.
func TestFixH1InstalledNewerThanPinAfterUpdateIsNotSilent(t *testing.T) {
	h := targetHarness(t, "v0.22.1", false)
	h.versionsAround("v0.22.0", "v0.22.2")
	h.answer(execx.Result{Output: fixture(t, "update-check-stable-available.txt")}, stableCheckArgv...)
	h.stableUpdateStream(t)
	h.con.Keys = []platform.Key{key('y')}
	err := h.run()
	if apperr.ExitCode(err) == apperr.OK || !errors.Is(err, apperr.ErrUpdateProblem) {
		t.Fatalf("exit %d (err=%v), want a non-zero update problem\n%s", apperr.ExitCode(err), err, h.output())
	}
	h.mustContain("Hermes went to v0.22.2, newer than the pin v0.22.1; not silently accepted",
		"Hermes went newer than the pin v0.22.1")
	if strings.Contains(h.output(), "Hermes is updated and verified.") {
		t.Errorf("headline says updated and verified:\n%s", h.output())
	}
}

// H1 (b), happy path: the pin is confirmed after the update.
func TestFixH1PinConfirmedAfterUpdate(t *testing.T) {
	h := targetHarness(t, "v0.22.1", false)
	h.versionsAround("v0.22.0", "v0.22.1")
	h.answer(execx.Result{Output: fixture(t, "update-check-stable-available.txt")}, stableCheckArgv...)
	h.stableUpdateStream(t)
	h.con.Keys = []platform.Key{key('y')}
	if err := h.run(); err != nil {
		t.Fatalf("err=%v\n%s", err, h.output())
	}
	h.mustContain("Target: v0.22.1 is still the release Hermes would install",
		"Target: v0.22.1 confirmed after the update (installed v0.22.1)", "RESULT: OK")
	if h.updates != 1 {
		t.Errorf("updates=%d", h.updates)
	}
}

// The file token
// reaches exactly Hermes' `update --check`, in its environment only (never
// argv, output or the log). `hermes update` itself never gets it.
func TestFixM1FileTokenReachesOnlyHermesUpdateCheck(t *testing.T) {
	const fake = "github_pat_" + "FIXROUND_fake_only_for_tests_4567"
	h := targetHarness(t, "", false)
	var logBuf strings.Builder
	h.logSink = &logBuf
	h.answer(execx.Result{Output: fixture(t, "update-check-stable-available.txt")}, stableCheckArgv...)
	h.answer(execx.Result{Output: versionOnDisk}, "--version")
	h.stableUpdateStream(t)
	h.con.Keys = []platform.Key{key('y')}
	h.onRun = func(r *Run) {
		r.HermesEnv = func() map[string]string { return map[string]string{"GITHUB_TOKEN": fake} }
	}
	if err := h.run(); err != nil {
		t.Fatalf("err=%v\n%s", err, h.output())
	}
	checks, updates := 0, 0
	for _, c := range h.runner.Calls() {
		got := c.Env["GITHUB_TOKEN"] == fake
		args := strings.Join(c.Argv[1:], " ")
		isCheck := strings.HasPrefix(args, "update --check")
		isUpdate := strings.HasPrefix(args, "update --yes")
		switch {
		case isCheck && !got:
			t.Errorf("no token for %q", args)
		case !isCheck && got:
			t.Errorf("token given to %q", strings.Join(c.Argv, " "))
		case isCheck:
			checks++
		case isUpdate:
			updates++
		}
		if (isCheck || isUpdate) && c.Env["PYTHONIOENCODING"] != "utf-8" {
			t.Errorf("%q lost PYTHONIOENCODING", args)
		}
		for _, a := range c.Argv {
			if strings.Contains(a, fake) {
				t.Errorf("token in argv of %q", args)
			}
		}
	}
	if checks == 0 || updates != 1 {
		t.Errorf("checks with token %d, updates without the file token %d", checks, updates)
	}
	if strings.Contains(h.output(), fake) || strings.Contains(logBuf.String(), fake) {
		t.Error("the token reached the output or the log")
	}
	// utf8Env itself is shared: it must not have been changed in place.
	if _, ok := utf8Env["GITHUB_TOKEN"]; ok {
		t.Error("utf8Env was modified")
	}
}

// L1: a pinned run whose installed version cannot be read refuses.
func TestFixL1PinnedRunRefusesWhenInstalledVersionUnknown(t *testing.T) {
	h := targetHarness(t, "v0.22.1", false)
	h.answer(execx.Result{Output: fixture(t, "update-check-stable-available.txt")}, stableCheckArgv...)
	h.con.Keys = []platform.Key{key('y')}
	err := h.run()
	wantExit(t, err, apperr.PreflightStop)
	h.nothingClosed(t)
	h.wantTargetLine(t, "Target: v0.22.1 NOT REACHABLE (installed version unknown; a pinned run needs it)")
}

// L2: the three states of the target line are distinct words: none is a
// substring of another, so a prefix gate cannot match the wrong one.
func TestFixL2TargetLineStatesAreDistinct(t *testing.T) {
	states := []string{targetOK, targetNotReachable, targetRollbackOnly}
	for _, a := range states {
		for _, b := range states {
			if a != b && strings.Contains(strings.ToLower(b), strings.ToLower(a)) {
				t.Errorf("%q is part of %q", a, b)
			}
		}
	}
	h := targetHarness(t, "v0.22.1", false)
	h.mode = ModeCheck
	h.cfg.Run.AllowRollback = true
	h.answer(execx.Result{Output: fixture(t, "update-check-stable-available.txt")}, stableCheckArgv...)
	h.installed("v0.23.0")
	_ = h.run()
	h.wantTargetLine(t, "Target: v0.22.1 ROLLBACK ONLY (older than the installed v0.23.0")
	if strings.Contains(h.output(), "Target: v0.22.1 OK") {
		t.Errorf("an older pin reads OK in check:\n%s", h.output())
	}
}

// L3: Ctrl-C during the retry pause ends the check; it is not asked again.
func TestFixL3CtrlCDuringRetryPauseAsksNoMore(t *testing.T) {
	h := targetHarness(t, "", false)
	calls := h.checkSequence(execx.Result{Code: 1, Output: lsRemoteTimeout},
		execx.Result{Output: fixture(t, "update-check-stable-available.txt")})
	h.stableUpdateStream(t)
	h.con.Keys = []platform.Key{key('y')}
	h.onRun = func(r *Run) {
		r.Sleep = func(context.Context, time.Duration) error { return context.Canceled }
	}
	err := h.run()
	if apperr.ExitCode(err) == apperr.OK {
		t.Fatalf("exit 0 after Ctrl-C in the retry pause\n%s", h.output())
	}
	if *calls != 1 {
		t.Errorf("checks %d, want 1: the retry ran despite Ctrl-C", *calls)
	}
	h.nothingClosed(t)
}

// L9: after an update the pins are named with the version after it, and
// the worst-case row stays bounded however many tools there are.
func TestFixL9NewerToolsVersionAfterUpdateAndRowLength(t *testing.T) {
	r, _ := toolsRun(t, lockJSON)
	r.Facts.Versions = [2]string{"v1.0.7", "v1.0.8"}
	r.Facts.VersionBefore = "v1.0.7"
	r.Facts.Verified = true
	got := r.newerToolsText(sixNewer[:1], "→")
	if !strings.Contains(got, "pinned by Hermes 1.0.8 ") {
		t.Errorf("row names the version before the update: %s", got)
	}

	small := toolsRowFor(t, 4)
	big := toolsRowFor(t, 40)
	for _, g := range []string{"pinned by Hermes", "not pinned", "not at Hermes' pin", "+"} {
		if !strings.Contains(big, g) {
			t.Fatalf("worst-case row lacks %q: %s", g, big)
		}
	}
	if d := utf8.RuneCountInString(big) - utf8.RuneCountInString(small); d > 6 {
		t.Errorf("row grows with the number of tools (+%d runes from 4 to 40 per group):\n%s", d, big)
	}
	if n := utf8.RuneCountInString(big); n > 450 {
		t.Errorf("worst-case row is %d runes, want <= 450:\n%s", n, big)
	}
}

// toolsRowFor builds the Newer tools row for n tools in each of the three
// groups (pinned, not at the pin, not pinned), all with long names.
func toolsRowFor(t *testing.T, n int) string {
	t.Helper()
	var ups []hermes.ToolUpdate
	lock := `{"packages": {`
	for i := 0; i < n; i++ {
		sfx := string(rune('a'+i%26)) + strings.Repeat("x", i/26)
		p, o, f := "pin-tool-"+sfx, "off-tool-"+sfx, "new-tool-"+sfx
		ups = append(ups,
			hermes.ToolUpdate{Name: p, From: "10.20.30", To: "10.20.31"},
			hermes.ToolUpdate{Name: o, From: "10.20.29", To: "10.20.31"},
			hermes.ToolUpdate{Name: f, From: "10.20.30", To: "10.20.31"})
		if i > 0 {
			lock += ","
		}
		lock += `"` + p + `": {"version": "10.20.30"}, "` + o + `": {"version": "10.20.30"}`
	}
	lock += "}}"
	r, _ := toolsRun(t, lock)
	return r.newerToolsText(ups, "→")
}
