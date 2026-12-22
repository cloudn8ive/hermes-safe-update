package update

import (
	"strings"
	"testing"

	"github.com/cloudn8ive/hermes-safe-update/internal/apperr"
	"github.com/cloudn8ive/hermes-safe-update/internal/execx"
	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
)

// linesWith returns the output lines that contain sub, ignoring case.
func linesWith(out, sub string) []string {
	var found []string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(strings.ToLower(l), strings.ToLower(sub)) {
			found = append(found, strings.TrimSpace(l))
		}
	}
	return found
}

// The pin is stated once before the update, as the documented gate line, and
// the line says where the pin came from.
func TestTargetLineIsPrintedOnce(t *testing.T) {
	for _, c := range []struct {
		flag   bool
		origin string
	}{{true, "--target"}, {false, "update.target in safe-update.yaml"}} {
		h := targetHarness(t, "v0.22.1", c.flag)
		h.versionsAround("v0.22.0", "v0.22.1")
		h.answer(execx.Result{Output: fixture(t, "update-check-stable-available.txt")}, "update", "--check", "--channel", "stable")
		h.stableUpdateStream(t)
		h.con.Keys = []platform.Key{key('y')}
		if err := h.run(); err != nil {
			t.Fatalf("err=%v\n%s", err, h.output())
		}
		got := linesWith(h.output(), "target: v0.22.1 OK")
		want := "Target: v0.22.1 OK (Hermes' stable release is v0.22.1), set by " + c.origin
		if len(got) != 1 || !strings.HasSuffix(got[0], want) {
			t.Errorf("target lines %q, want one ending in %q", got, want)
		}
		atStart := 0
		for _, l := range strings.Split(h.output(), "\n") {
			if strings.HasPrefix(l, "Target: v0.22.1 OK (") {
				atStart++
			}
		}
		if atStart != 1 {
			t.Errorf("%d lines start with the gate prefix, want 1:\n%s", atStart, h.output())
		}
		// "Pinned vX: asking ..." was split into a label and a value on a
		// terminal; the sentence must not contain a label separator.
		asks := linesWith(h.output(), "once more which release")
		if len(asks) != 1 || strings.Contains(asks[0], "v0.22.1: ") {
			t.Errorf("re-check message %q", asks)
		}
	}
}

// The card's Target row does not repeat its own label.
func TestTargetStopCardDoesNotRepeatTheLabel(t *testing.T) {
	h := targetHarness(t, "v0.22.1", true)
	h.versionsAround("v0.22.0", "v0.22.2")
	h.checkSequence(
		execx.Result{Output: fixture(t, "update-check-stable-available.txt")},
		execx.Result{Output: checkAvail022_2})
	h.stableUpdateStream(t)
	h.con.Keys = []platform.Key{key('y')}
	cards := h.withCards()
	wantExit(t, h.run(), apperr.PreflightStop)
	row, ok := summaryRow(*cards, "Target")
	if !ok || !strings.HasPrefix(row.Value, "v0.22.1 NOT REACHABLE (") {
		t.Errorf("card Target row %q (found %v): it must not repeat its label", row.Value, ok)
	}
}
