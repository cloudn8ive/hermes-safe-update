package update

import (
	"strings"
	"testing"

	"github.com/cloudn8ive/hermes-safe-update/internal/apperr"
	"github.com/cloudn8ive/hermes-safe-update/internal/config"
	"github.com/cloudn8ive/hermes-safe-update/internal/execx"
	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
	"github.com/cloudn8ive/hermes-safe-update/internal/ui"
)

// Hermes counts the commits past a release with a time-limited git call. When
// that fails, `hermes --version` on a later build reads "v0.22.1" or
// "v0.22.1+?". Hermes' release check compares commits, so it decides.

const pinUncounted = pinned + "+?"

func TestPinIsNotInstalledWhenTheCheckSaysOtherwise(t *testing.T) {
	for _, installed := range []string{pinned, pinUncounted} {
		for _, c := range pinTriggers {
			for _, mode := range pinModes() {
				t.Run(installed+"/"+c.name+"/"+mode, func(t *testing.T) {
					h := c.harness(t, pinned, installed)
					wantExit(t, h.runPinMode(mode), apperr.PreflightStop)
					h.nothingClosed(t)
					h.wantTargetLine(t, lineNotOK)
					h.wantNoTargetText(t, lineOK)
				})
			}
		}
	}
}

func TestPinInstalledAndUpToDateIsOK(t *testing.T) {
	for _, installed := range []string{pinned, pinUncounted} {
		for _, older := range []string{config.OlderReleaseWait, config.OlderReleaseAsk} {
			for _, mode := range pinModes() {
				t.Run(installed+"/"+older+"/"+mode, func(t *testing.T) {
					h := pinTrigger{fixture: "uptodate", older: older}.harness(t, pinned, installed)
					wantExit(t, h.runPinMode(mode), apperr.OK)
					h.nothingClosed(t)
					h.wantTargetLine(t, lineOK)
					h.wantNoTargetText(t, "NOT REACHABLE")
				})
			}
		}
	}
}

// A repair of an up-to-date pin does not move HEAD; the pin is still installed.
func TestPinRepairWhenUpToDateIsConfirmed(t *testing.T) {
	h := pinTrigger{fixture: "uptodate", older: config.OlderReleaseWait}.harness(t, pinned, pinned)
	h.onUpdate(0, "→ Fetching updates\nUpdate complete!", false)
	h.repair = true
	h.con.Keys = []platform.Key{key('y'), key('y')}
	if err := h.run(); err != nil || h.updates != 1 {
		t.Fatalf("err=%v updates=%d\n%s", err, h.updates, h.output())
	}
	h.mustContain("Target: v0.22.1 confirmed after the update (installed v0.22.1)")
}

// With a newer release out only the version can name the installed release,
// unless Hermes says the checkout is at, or past, that newer release.
func TestPinWithANewerReleaseOut(t *testing.T) {
	for _, c := range []struct {
		fixture, installed string
		ok                 bool
	}{
		{"available", pinned, true},
		{"waits", pinned, true}, // also printed when Hermes could not compare
		{"uptodate", pinned, false},
		{"rollback", pinned, false},
		{"available", pinUncounted, false},
		{"available", pinned + "+3.gabcdef0", false},
	} {
		for _, mode := range pinModes() {
			t.Run(c.fixture+"/"+c.installed+"/"+mode, func(t *testing.T) {
				h := targetHarness(t, pinned, false)
				h.versionsAround(c.installed, "v0.22.2")
				out := fixture(t, "update-check-stable-"+c.fixture+".txt")
				out = strings.NewReplacer("v0.22.0", "v0.22.2", "v0.22.1", "v0.22.2").Replace(out)
				h.answer(execx.Result{Output: out}, stableCheckArgv...)
				err := h.runPinMode(mode)
				h.nothingClosed(t)
				if c.ok {
					wantExit(t, err, apperr.OK)
					h.wantTargetLine(t, "Target: v0.22.1 OK (installed; v0.22.2 available, not applied)")
					return
				}
				wantExit(t, err, apperr.PreflightStop)
				h.wantTargetLine(t, "Target: v0.22.1 NOT REACHABLE (Hermes would install v0.22.2, not v0.22.1)")
			})
		}
	}
}

// A preview channel names its build by the plain source version, but the build
// is another commit than the release.
func TestPinOnAnotherReleaseChannelIsNotReachable(t *testing.T) {
	for _, verdict := range []string{
		"→ Selected release available: pm-preview v0.22.1 (0123456789ab)\n  Run `hermes update` to install it.\n",
		"✓ Up to date with the latest release (pm-preview v0.22.1 (0123456789ab)).\n",
	} {
		for _, mode := range pinModes() {
			t.Run(verdict[:12]+"/"+mode, func(t *testing.T) {
				h := targetHarness(t, pinned, true)
				h.cfg.Update.Channel = config.ChannelFollow
				h.answer(execx.Result{Code: 2}, "update", "--install-id")
				h.answer(execx.Result{Output: "→ Update channel: pm-preview\n" + verdict}, "update", "--check")
				h.repo.relRef, h.repo.relSHA = "refs/tags/x", behindSHA
				h.holdReleaseContains()
				h.versionsAround("v0.22.0", "v0.22.1+57.gfeed123")
				h.stableUpdateStream(t)
				wantExit(t, h.runPinMode(mode), apperr.PreflightStop)
				h.nothingClosed(t)
				h.wantTargetLine(t, lineNotOK+"this run follows the pm-preview channel; a pin names a stable release)")
				h.wantNoTargetText(t, lineOK)
			})
		}
	}
}

func wantPinNotConfirmed(t *testing.T, h *harness, err error, card ui.Card, row string) {
	t.Helper()
	wantExit(t, err, apperr.Failure)
	if h.updates != 1 {
		t.Fatalf("updates=%d\n%s", h.updates, h.output())
	}
	if card.OK == nil || *card.OK {
		t.Errorf("card OK = %v, want false", card.OK)
	}
	if got, ok := rowOf(card, "Target"); !ok || !strings.Contains(got.Value, row) {
		t.Errorf("Target row %q, want %q", got.Value, row)
	}
	h.wantNoTargetText(t, "confirmed after the update")
}

// Hermes may keep its build when `hermes update` runs. Whatever the version
// reads, that is not the pin.
func TestPinNotInstalledWhenHermesStaysOnItsBuild(t *testing.T) {
	for _, installed := range []string{pinned + "+3.gabcdef0", pinned, pinUncounted, "v0.23.0"} {
		for _, way := range []string{"holding, --allow-rollback", "waits, --force"} {
			t.Run(installed+"/"+way, func(t *testing.T) {
				c := pinTrigger{fixture: "holding", older: config.OlderReleaseAsk, setup: (*harness).releaseIsAncestor}
				opts := []string{}
				if strings.HasPrefix(way, "waits") {
					c.fixture = "waits"
					opts = append(opts, "force")
				}
				// not c.harness: its Hermes reads as the pin after an update
				h := targetHarness(t, pinned, false)
				h.versionsAround(installed, installed)
				out := strings.ReplaceAll(fixture(t, "update-check-stable-"+c.fixture+".txt"), "v0.22.0", pinned)
				h.answer(execx.Result{Output: out}, stableCheckArgv...)
				h.repo.relRef, h.repo.relSHA = "refs/tags/"+pinned, behindSHA
				if c.setup != nil {
					c.setup(h)
				}
				h.cfg.Update.OlderRelease = c.older
				h.cfg.Run.AllowRollback = true
				h.onUpdate(0, fixture(t, "update-apply-hold.txt"), false)
				h.con.Keys = []platform.Key{key('y'), key('y'), key('y')}
				cards := h.withCards()
				err := h.run(opts...)
				card := lastCard(t, cards)
				wantPinNotConfirmed(t, h, err, card, "Hermes stayed on the installed "+installed+"; the pin v0.22.1 was not installed")
				if !strings.Contains(card.Headline, "the pinned release v0.22.1 is not confirmed") {
					t.Errorf("headline %q", card.Headline)
				}
			})
		}
	}
}

func TestPinNotConfirmedWhenHermesInstalledCommitsPastIt(t *testing.T) {
	for _, c := range []struct{ after, row, headline string }{
		{pinned + "+57.gfeed123", "Hermes went to v0.22.1+57.gfeed123, newer than the pin v0.22.1", "Hermes went newer than the pin v0.22.1"},
		{pinUncounted, "Hermes could not count the commits past v0.22.1", "the pinned release v0.22.1 is not confirmed"},
	} {
		t.Run(c.after, func(t *testing.T) {
			h := targetHarness(t, pinned, false)
			h.versionsAround("v0.22.0", c.after)
			h.answer(execx.Result{Output: fixture(t, "update-check-stable-available.txt")}, stableCheckArgv...)
			h.stableUpdateStream(t)
			h.con.Keys = []platform.Key{key('y')}
			cards := h.withCards()
			err := h.run()
			card := lastCard(t, cards)
			wantPinNotConfirmed(t, h, err, card, c.row)
			if !strings.Contains(card.Headline, c.headline) {
				t.Errorf("headline %q, want %q", card.Headline, c.headline)
			}
		})
	}
}

// A failed update also says in the headline that the pin is not confirmed.
func TestPinFailedUpdateHeadlineNamesThePin(t *testing.T) {
	h := targetHarness(t, pinned, false)
	h.versionsAround("v0.22.0", "v0.22.0")
	h.answer(execx.Result{Output: fixture(t, "update-check-stable-available.txt")}, stableCheckArgv...)
	h.onUpdate(1, "→ Fetching updates\nboom", false)
	h.con.Keys = []platform.Key{key('y'), key('n')}
	cards := h.withCards()
	err := h.run()
	card := lastCard(t, cards)
	wantPinNotConfirmed(t, h, err, card, "installed v0.22.0 is below the pin v0.22.1")
	const want = "The update needs attention: see RESULT above. The pinned release v0.22.1 is not confirmed."
	if card.Headline != want {
		t.Errorf("headline %q, want %q", card.Headline, want)
	}
}
