package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/cloudn8ive/hermes-safe-update/internal/apperr"
)

// The maintain command: parsing, help, and the whole thing through the real
// wiring.

func TestParseMaintain(t *testing.T) {
	for _, args := range [][]string{
		{"maintain"},
		{"maintain", "--unattended"},
		{"--unattended", "maintain"},
		{"maintain", "--yes", "--no-relaunch", "--plain", "--delay", "30"},
		{"maintain", "--allow-elevated"},
	} {
		o, err := parseArgs(args)
		if err != nil || o.command != "maintain" {
			t.Errorf("parseArgs(%v) = %q, %v", args, o.command, err)
		}
	}
}

func TestParseMaintainRefusesFlagsThatMeanNothingThere(t *testing.T) {
	for args, want := range map[string]string{
		"maintain --force":          "--force does not apply to maintain",
		"maintain --check":          "--check cannot be combined with maintain",
		"maintain --channel stable": "--channel applies to run, repair and check only",
		"maintain --allow-rollback": "--allow-rollback applies to run, repair and check only",
		"maintain now":              "unexpected argument",
	} {
		_, err := parseArgs(strings.Fields(args))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("parseArgs(%q) = %v, want %q", args, err, want)
		}
	}
}

func TestHelpDocumentsMaintainAndItsExitCode(t *testing.T) {
	for _, want := range []string{"maintain  ", "offline hooks", "update marker", "maintain: an offline hook failed, timed out or was skipped"} {
		if !strings.Contains(helpText, want) {
			t.Errorf("help lacks %q", want)
		}
	}
}

const maintainYAML = `mirror:
  offer: false
hooks:
  - name: "archive"
    when: "offline"
    run: ["hermes-tiles.exe", "--archive"]
`

// Through the real wiring: the hook runs once, with Hermes closed, in maintain
// mode, `hermes update` is never asked, and the run ends 0.
func TestE2EMaintainRunsTheOfflineHookAndNeverUpdates(t *testing.T) {
	w := newWorld(t)
	w.yaml = maintainYAML
	w.con.script(conStep{key: 'y'})
	w.cli("--plain", "maintain")
	w.wantCode(apperr.OK)
	byStage := w.hookEnvByStage()
	env := byStage["offline"]
	if len(w.hookEnv) != 1 || env == nil {
		t.Fatalf("hooks that ran: %v", w.hookEnv)
	}
	if env["HERMES_SAFE_UPDATE_MODE"] != "maintain" || env["HERMES_SAFE_UPDATE_RESULT"] != "unknown" {
		t.Errorf("hook env = %v", env)
	}
	if w.ran(w.launcher, "update") {
		t.Errorf("hermes update was asked for: %v", w.Calls())
	}
	w.wantScreen("Maintenance done.", "archive (offline)", "Start tile restored")
	w.noScreen("updated and verified", "Checking for updates")
}

func TestE2EMaintainHookTimeoutIsExitOne(t *testing.T) {
	w := newWorld(t)
	w.yaml = maintainYAML
	w.hookTimeout = true
	w.con.script(conStep{key: 'y'})
	w.cli("--plain", "maintain")
	w.wantCode(apperr.Failure)
	w.wantScreen("Maintenance needs attention", "timed out")
}

func TestE2EMaintainUnattendedNeedsNoKey(t *testing.T) {
	w := newWorld(t)
	w.yaml = maintainYAML
	w.cli("--plain", "--unattended", "maintain")
	w.wantCode(apperr.OK)
	if len(w.hookEnv) != 1 {
		t.Errorf("hooks that ran: %v", w.hookEnv)
	}
}

func TestE2EMaintainWithNothingToMaintainClosesNothing(t *testing.T) {
	w := newWorld(t)
	w.yaml = "mirror:\n  offer: false\n"
	w.cli("--plain", "--unattended", "maintain")
	w.wantCode(apperr.OK)
	w.wantScreen("Nothing to maintain")
	if len(w.hookEnv) != 0 || w.ran(w.launcher, "update") {
		t.Errorf("something ran: hooks %v calls %v", w.hookEnv, w.Calls())
	}
}

func TestE2EMaintainForceIsAUsageError(t *testing.T) {
	w := newWorld(t)
	w.yaml = maintainYAML
	w.cli("--plain", "maintain", "--force")
	w.wantCode(apperr.Usage)
}

// Through the real wiring: the run lock exists while the hook runs (Safe
// Update's own pid, kind maintain) and is gone when the run ends.
func TestE2EMaintainHoldsItsRunLockOnlyWhileItRuns(t *testing.T) {
	w := newWorld(t)
	w.yaml = maintainYAML
	w.con.script(conStep{key: 'y'})
	w.cli("--plain", "maintain")
	w.wantCode(apperr.OK)
	if len(w.hookLocks) != 1 || !strings.Contains(w.hookLocks[0], "kind:maintain\n") || !strings.HasPrefix(w.hookLocks[0], strconv.Itoa(os.Getpid())+"\n") {
		t.Errorf("run lock seen by the hook: %q", w.hookLocks)
	}
	if _, err := os.Stat(filepath.Join(w.home, ".hermes-safe-update-run")); !os.IsNotExist(err) {
		t.Errorf("run lock left behind: %v", err)
	}
}
