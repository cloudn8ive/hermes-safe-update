package update

import (
	"strings"
	"testing"

	"github.com/cloudn8ive/hermes-safe-update/internal/apperr"
	"github.com/cloudn8ive/hermes-safe-update/internal/config"
	"github.com/cloudn8ive/hermes-safe-update/internal/execx"
	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
)

// The contract of a pinned run: `Target: vX OK` with exit 0 means the pin is
// installed or this run installs it; a run that will not install it, on a
// Hermes that does not have it, says NOT REACHABLE and exits 4.

const (
	pinned    = "v0.22.1"
	belowPin  = "v0.22.0+3.gabcdef0"
	heldWhy   = "waiting for stable: v0.22.1 is not confirmed to contain the installed build"
	waitsWhy  = "Hermes keeps the installed v0.22.0+3.gabcdef0 until its next release, so this run would not install v0.22.1"
	lineOK    = "Target: v0.22.1 OK ("
	lineNotOK = "Target: v0.22.1 NOT REACHABLE ("
)

// pinTrigger is a release check on which Hermes, or the stable hold, keeps the
// installed build. The release is v0.22.1 (the pin).
type pinTrigger struct {
	name    string
	fixture string
	older   string // update.older_release
	setup   func(h *harness)
	why     string
}

var pinTriggers = []pinTrigger{
	{"available, release is older", "available", config.OlderReleaseWait, (*harness).holdReleaseIsOlder, heldWhy},
	{"available, release diverged", "available", config.OlderReleaseWait, (*harness).holdReleaseDiverged, heldWhy},
	{"available, not provable", "available", config.OlderReleaseWait, (*harness).holdShallowAndUnknown, heldWhy},
	{"rollback", "rollback", config.OlderReleaseWait, (*harness).releaseIsAncestor, heldWhy},
	{"holding", "holding", config.OlderReleaseWait, (*harness).releaseIsAncestor, heldWhy},
	{"waits, older_release wait", "waits", config.OlderReleaseWait, nil, waitsWhy},
	{"waits, older_release ask", "waits", config.OlderReleaseAsk, nil, waitsWhy},
}

// harness: a stable run whose Hermes answers c's check for the v0.22.1
// release; `hermes --version` says installed, and v0.22.1 once updated.
func (c pinTrigger) harness(t *testing.T, target, installed string) *harness {
	t.Helper()
	out := strings.ReplaceAll(fixture(t, "update-check-stable-"+c.fixture+".txt"), "v0.22.0", pinned)
	// not aheadHarness: its fixed `--version` answer would win over ours
	h := targetHarness(t, target, false)
	h.answer(execx.Result{Output: out}, stableCheckArgv...)
	h.stableUpdateStream(t)
	h.repo.relRef, h.repo.relSHA = "refs/tags/"+pinned, behindSHA
	h.cfg.Update.OlderRelease = c.older
	h.cfg.Tunables.ConfirmTimeoutS = 3
	h.versionsAround(installed, pinned)
	if c.setup != nil {
		c.setup(h)
	}
	return h
}

func pinModes() []string { return []string{"check", "unattended", "attended"} }

func (h *harness) runPinMode(mode string) error {
	h.con.Keys = []platform.Key{key('y'), key('y'), key('y')}
	switch mode {
	case "check":
		h.mode = ModeCheck
		return h.run()
	case "unattended":
		return h.run("unattended")
	}
	return h.run()
}

func (h *harness) wantNoTargetText(t *testing.T, sub string) {
	t.Helper()
	if strings.Contains(h.output(), sub) {
		t.Errorf("output has %q:\n%s", sub, h.output())
	}
}

func TestPinThisRunWillNotInstallIsNotReachable(t *testing.T) {
	for _, c := range pinTriggers {
		for _, mode := range pinModes() {
			t.Run(c.name+"/"+mode, func(t *testing.T) {
				h := c.harness(t, pinned, belowPin)
				wantExit(t, h.runPinMode(mode), apperr.PreflightStop)
				h.nothingClosed(t)
				h.wantTargetLine(t, lineNotOK+c.why)
				h.wantNoTargetText(t, lineOK)
			})
		}
	}
}

func TestPinReleaseContainsThisBuildIsOK(t *testing.T) {
	c := pinTrigger{fixture: "available", older: config.OlderReleaseWait, setup: (*harness).holdReleaseContains}
	for _, mode := range pinModes() {
		t.Run(mode, func(t *testing.T) {
			h := c.harness(t, pinned, belowPin)
			wantExit(t, h.runPinMode(mode), apperr.OK)
			h.wantTargetLine(t, lineOK+"Hermes' stable release is v0.22.1)")
			h.wantNoTargetText(t, "NOT REACHABLE")
			want := 1
			if mode == "check" {
				want = 0
			}
			if h.updates != want {
				t.Errorf("updates=%d, want %d", h.updates, want)
			}
		})
	}
}

// Without a pin the same checks end as they always did: exit 0, no line.
func TestNoPinIsUnchanged(t *testing.T) {
	for _, c := range pinTriggers {
		for _, mode := range pinModes() {
			t.Run(c.name+"/"+mode, func(t *testing.T) {
				h := c.harness(t, "", belowPin)
				if mode == "attended" {
					// any key but R ends the repair offer of an up-to-date run
					h.con.Keys = []platform.Key{key('x')}
					wantExit(t, h.run(), apperr.OK)
				} else {
					wantExit(t, h.runPinMode(mode), apperr.OK)
				}
				h.nothingClosed(t)
				h.wantNoTargetText(t, "Target:")
			})
		}
	}
}

// --force, repair and finishing an unfinished update are left to the usual
// flow: under the hold they are refused with the hold's own words; on "waits
// for the next release" they run `hermes update` as before.
func TestPinLeavesForceRepairAndUnfinishedRunsAlone(t *testing.T) {
	ways := []struct {
		name, refusal string
		run           func(h *harness) error
	}{
		{"force", "--force is not available while Safe Update waits for stable", func(h *harness) error { return h.run("force") }},
		{"repair", "Repair is not available while Safe Update waits for stable", func(h *harness) error { h.repair = true; return h.run() }},
		{"unfinished", "it cannot be finished while Safe Update waits for stable", func(h *harness) error {
			h.receipts = &fakeReceipts{prev: receiptDied()}
			return h.run()
		}},
	}
	for _, w := range ways {
		for _, c := range pinTriggers {
			t.Run(w.name+"/"+c.name, func(t *testing.T) {
				h := c.harness(t, pinned, belowPin)
				h.con.Keys = []platform.Key{key('y'), key('y'), key('y')}
				err := w.run(h)
				h.wantTargetLine(t, lineOK)
				h.wantNoTargetText(t, "NOT REACHABLE")
				if c.fixture == "waits" {
					// the fake update installs the pin, so this is a success
					if err != nil || h.updates != 1 {
						t.Errorf("err=%v updates=%d\n%s", err, h.updates, h.output())
					}
					return
				}
				wantExit(t, err, apperr.PreflightStop)
				h.nothingClosed(t)
				h.mustContain(w.refusal)
			})
		}
	}
}

// check only looks: an unfinished update does not make the pin reachable.
func TestPinCheckWithUnfinishedUpdateIsNotReachable(t *testing.T) {
	for _, c := range pinTriggers {
		t.Run(c.name, func(t *testing.T) {
			h := c.harness(t, pinned, belowPin)
			h.receipts = &fakeReceipts{prev: receiptDied()}
			h.mode = ModeCheck
			wantExit(t, h.run(), apperr.PreflightStop)
			h.wantTargetLine(t, lineNotOK+c.why)
		})
	}
}

// --allow-rollback cannot move a checkout that waits for the next release, so
// a pin older than the install is not "rollback only" there.
func TestPinOlderThanInstalledOnWaitsIsNotReachable(t *testing.T) {
	c := pinTrigger{fixture: "waits", older: config.OlderReleaseAsk}
	for _, mode := range pinModes() {
		t.Run(mode, func(t *testing.T) {
			h := c.harness(t, pinned, "v0.23.0")
			h.cfg.Run.AllowRollback = true
			wantExit(t, h.runPinMode(mode), apperr.PreflightStop)
			h.nothingClosed(t)
			h.wantTargetLine(t, lineNotOK+"Hermes keeps the installed v0.23.0")
			h.wantNoTargetText(t, "ROLLBACK ONLY")
		})
	}
}

// After the update the pin must be the installed version, else exit 1 and a
// card that does not claim success.
func TestPinNotConfirmedAfterUpdateIsAProblem(t *testing.T) {
	for _, c := range []struct{ name, after, row string }{
		{"below the pin", "Hermes Agent v0.22.0 (2026.10.14)\n", "installed v0.22.0 is below the pin v0.22.1; the pin was not reached"},
		{"version unreadable", "no version here\n", "the installed version after the update could not be read"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := targetHarness(t, pinned, false)
			h.runner.OnFunc([]string{tLauncher, "--version"}, func(execx.Cmd) execx.Result {
				if h.updates > 0 {
					return execx.Result{Output: c.after}
				}
				return execx.Result{Output: "Hermes Agent v0.22.0 (2026.10.14)\n"}
			})
			h.answer(execx.Result{Output: fixture(t, "update-check-stable-available.txt")}, stableCheckArgv...)
			h.onUpdate(0, "→ Fetching updates\nInstalling Python dependencies…\nUpdate complete!", true)
			h.con.Keys = []platform.Key{key('y')}
			cards := h.withCards()
			var logBuf strings.Builder
			h.logSink = &logBuf
			err := h.run()
			wantExit(t, err, apperr.Failure)
			if h.updates != 1 {
				t.Fatalf("updates=%d\n%s", h.updates, h.output())
			}
			card := lastCard(t, cards)
			if card.OK == nil || *card.OK {
				t.Errorf("card OK = %v, want false", card.OK)
			}
			const want = "Hermes updated, but the pinned release v0.22.1 is not confirmed: see the Target row."
			if card.Headline != want {
				t.Errorf("headline %q, want %q", card.Headline, want)
			}
			if row, ok := rowOf(card, "Target"); !ok || !strings.Contains(row.Value, c.row) {
				t.Errorf("Target row %q, want %q", row.Value, c.row)
			}
			h.wantNoTargetText(t, "updated and verified")
		})
	}
}
