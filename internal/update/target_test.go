package update

import (
	"strings"
	"testing"

	"github.com/cloudn8ive/hermes-safe-update/internal/apperr"
	"github.com/cloudn8ive/hermes-safe-update/internal/config"
	"github.com/cloudn8ive/hermes-safe-update/internal/execx"
	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
)

// update.target / --target. The harness
// Hermes is v0.22.0 (versionOnDisk); the stable fixture offers v0.22.1.

const (
	checkAvail022_2 = "→ Update channel: stable\n→ Selected release available: stable v0.22.2 (abcdef012345)\n  Run `hermes update` to install it.\n"
)

func targetHarness(t *testing.T, target string, flag bool) *harness {
	t.Helper()
	h := newHarness(t)
	h.cfg.Update.Channel = config.ChannelStable
	h.cfg.Update.Target = target
	h.cfg.Run.TargetFlag = flag
	h.hermesHelp(helpWithChannels)
	return h
}

// installed scripts `hermes --version` (the installed version the gate
// compares the pin with).
func (h *harness) installed(v string) {
	h.answer(execx.Result{Output: "Hermes Agent " + v + " (2026.10.14)\nInstall directory: X\nInstall method: git\n"}, "--version")
}

func (h *harness) wantTargetLine(t *testing.T, want string) {
	t.Helper()
	if !strings.Contains(h.output(), want) {
		t.Errorf("no %q line:\n%s", want, h.output())
	}
}

func TestTargetEqualsLatestProceeds(t *testing.T) {
	h := targetHarness(t, "v0.22.1", false)
	h.versionsAround("v0.22.0", "v0.22.1") // a pinned run needs the installed version
	h.answer(execx.Result{Output: fixture(t, "update-check-stable-available.txt")}, "update", "--check", "--channel", "stable")
	h.stableUpdateStream(t)
	h.con.Keys = []platform.Key{key('y')}
	if err := h.run(); err != nil {
		t.Fatalf("err=%v\n%s", err, h.output())
	}
	h.wantTargetLine(t, "Target: v0.22.1 OK (Hermes' stable release is v0.22.1)")
	h.mustContain("update.target in safe-update.yaml", "RESULT: OK")
	if h.updates != 1 {
		t.Errorf("updates=%d", h.updates)
	}
}

func TestTargetNewerStableExistsIsNotApplied(t *testing.T) {
	t.Run("pin not installed: refuse, exit 4", func(t *testing.T) {
		h := targetHarness(t, "v0.22.1", true)
		h.answer(execx.Result{Output: checkAvail022_2}, "update", "--check", "--channel", "stable")
		h.con.Keys = []platform.Key{key('y')}
		err := h.run()
		wantExit(t, err, apperr.PreflightStop)
		h.nothingClosed(t)
		h.mustContain("Pinned v0.22.1; v0.22.2 available, not applied", "Nothing was changed", "--target")
		h.wantTargetLine(t, "Target: v0.22.1 NOT REACHABLE (Hermes would install v0.22.2, not v0.22.1)")
	})
	t.Run("pin installed: nothing to do, exit 0", func(t *testing.T) {
		h := targetHarness(t, "v0.22.0", false)
		h.answer(execx.Result{Output: checkAvail022_2}, "update", "--check", "--channel", "stable")
		h.con.Keys = []platform.Key{key('y')}
		h.installed("v0.22.0")
		err := h.run()
		if apperr.ExitCode(err) != apperr.OK {
			t.Fatalf("exit %d (%v)\n%s", apperr.ExitCode(err), err, h.output())
		}
		h.nothingClosed(t)
		h.mustContain("Pinned v0.22.0; v0.22.2 available, not applied")
		h.wantTargetLine(t, "Target: v0.22.0 OK (installed; v0.22.2 available, not applied)")
	})
}

func TestTargetUnknownOrUnreachableRefuses(t *testing.T) {
	for name, c := range map[string]struct{ target, out, line string }{
		"unknown tag":  {"v9.9.9", fixture(t, "update-check-stable-available.txt"), "Target: v9.9.9 NOT REACHABLE (not a release Hermes offers; its newest is v0.22.1)"},
		"no version":   {"v0.22.1", "→ Update channel: stable\n→ Selected release available: stable (abcdef012345)\n", "Target: v0.22.1 NOT REACHABLE"},
		"check failed": {"v0.22.1", fixture(t, "update-check-stable-unresolved.txt"), "Target: v0.22.1 NOT REACHABLE (Hermes could not resolve the release it would install)"},
	} {
		t.Run(name, func(t *testing.T) {
			h := targetHarness(t, c.target, false)
			code := 0
			if name == "check failed" {
				code = 1
			}
			h.answer(execx.Result{Code: code, Output: c.out}, "update", "--check", "--channel", "stable")
			h.con.Keys = []platform.Key{key('y')}
			err := h.run()
			wantExit(t, err, apperr.PreflightStop)
			h.nothingClosed(t)
			h.wantTargetLine(t, c.line)
		})
	}
}

func TestTargetOlderThanInstalledNeedsAllowRollback(t *testing.T) {
	// installed v0.22.1+5 (ahead of the release); Hermes offers v0.22.1 = the pin
	out := fixture(t, "update-check-stable-available.txt")
	t.Run("without the flag", func(t *testing.T) {
		h := targetHarness(t, "v0.22.1", false)
		h.answer(execx.Result{Output: out}, "update", "--check", "--channel", "stable")
		h.installed("v0.22.1+5.gabcdef0")
		h.con.Keys = []platform.Key{key('y')}
		err := h.run()
		wantExit(t, err, apperr.PreflightStop)
		h.nothingClosed(t)
		h.mustContain("older than the installed v0.22.1+5.gabcdef0", "--allow-rollback")
		h.wantTargetLine(t, "Target: v0.22.1 NOT REACHABLE (older than the installed")
	})
	t.Run("an older release number", func(t *testing.T) {
		h := targetHarness(t, "v0.22.1", false)
		h.answer(execx.Result{Output: out}, "update", "--check", "--channel", "stable")
		h.installed("v0.23.0")
		// Keys for every prompt: a broken pin guard must make
		// this test fail (the rollback is answered and runs), not hang.
		h.con.Keys = []platform.Key{key('y'), key('y'), key('y'), key('y')}
		err := h.run()
		wantExit(t, err, apperr.PreflightStop)
		h.nothingClosed(t)
		h.wantTargetLine(t, "Target: v0.22.1 NOT REACHABLE (older than the installed v0.23.0)")
	})
	t.Run("with --allow-rollback the gate lets the usual guard decide", func(t *testing.T) {
		h := targetHarness(t, "v0.22.1", false)
		h.mode = ModeCheck // look only: never reaches a prompt
		h.cfg.Run.AllowRollback = true
		h.cfg.Update.OlderRelease = config.OlderReleaseAsk
		h.answer(execx.Result{Output: out}, "update", "--check", "--channel", "stable")
		h.installed("v0.23.0")
		_ = h.run()
		h.wantTargetLine(t, "Target: v0.22.1 ROLLBACK ONLY")
	})
}

func TestTargetOnMainIsRefused(t *testing.T) {
	h := newHarness(t)
	h.cfg.Update.Channel = config.ChannelMain
	h.cfg.Update.Target = "v0.22.1"
	h.mainCheck = "Update available: 3 commits behind origin/main."
	h.con.Keys = []platform.Key{key('y')}
	err := h.run()
	wantExit(t, err, apperr.PreflightStop)
	h.nothingClosed(t)
	h.mustContain("needs a release channel", "Nothing was changed")
}

func TestTargetCheckModePrintsTheLine(t *testing.T) {
	h := targetHarness(t, "v0.22.0", true)
	h.mode = ModeCheck
	h.installed("v0.22.0")
	h.answer(execx.Result{Output: fixture(t, "update-check-stable-uptodate.txt")}, "update", "--check", "--channel", "stable")
	_ = h.run()
	h.wantTargetLine(t, "Target: v0.22.0 OK (Hermes' stable release is v0.22.0)")
	h.nothingClosed(t)
}

func TestParseRel(t *testing.T) {
	for s, want := range map[string]relVersion{
		"v1.0.7":              {n: [3]int{1, 0, 7}, ok: true},
		"Hermes Agent v1.0.8": {n: [3]int{1, 0, 8}, ok: true},
		"v0.22.0+38.g1f6c02c": {n: [3]int{0, 22, 0}, ahead: 38, ok: true},
		"1.0.10":              {n: [3]int{1, 0, 10}, ok: true},
		"v1.0.8+?":            {n: [3]int{1, 0, 8}, uncounted: true, ok: true},
		"":                    {},
	} {
		if got := parseRel(s); got != want {
			t.Errorf("%q: %+v want %+v", s, got, want)
		}
	}
	if cmpRel(parseRel("v1.0.10"), parseRel("v1.0.9")) != 1 {
		t.Error("1.0.10 must sort after 1.0.9")
	}
}
