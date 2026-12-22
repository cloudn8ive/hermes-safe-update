package update

import (
	"strings"
	"testing"

	"github.com/cloudn8ive/hermes-safe-update/internal/apperr"
	"github.com/cloudn8ive/hermes-safe-update/internal/execx"
	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
)

// The pin's re-check right before `hermes update` gets the same single retry
// as the pre-flight check when GitHub stalls.
func TestTargetRecheckRetriesOnceAfterGitHubStall(t *testing.T) {
	for name, stall := range map[string]string{"ls-remote timeout": lsRemoteTimeout, "connect failed": connectFailed} {
		t.Run(name, func(t *testing.T) {
			h := targetHarness(t, "v0.22.1", true)
			h.versionsAround("v0.22.0", "v0.22.1")
			ok := execx.Result{Output: fixture(t, "update-check-stable-available.txt")}
			calls := h.checkSequence(ok, execx.Result{Code: 1, Output: stall}, ok)
			h.stableUpdateStream(t)
			h.con.Keys = []platform.Key{key('y')}
			if err := h.run(); err != nil {
				t.Fatalf("err=%v\n%s", err, h.output())
			}
			if *calls != 3 || h.updates != 1 {
				t.Errorf("checks=%d updates=%d, want 3 and 1", *calls, h.updates)
			}
			if h.slept < releaseCheckRetryWait {
				t.Errorf("slept %v, want at least the retry pause %v", h.slept, releaseCheckRetryWait)
			}
			h.mustContain("attempt 1 of 2 failed", "attempt 2 of 2 succeeded",
				"Target: v0.22.1 is still the release Hermes would install",
				"Target: v0.22.1 confirmed after the update")
		})
	}
}

// A release that appeared meanwhile is still caught by the retried check.
func TestTargetRecheckRetryStillSeesANewerRelease(t *testing.T) {
	h := targetHarness(t, "v0.22.1", true)
	h.versionsAround("v0.22.0", "v0.22.2")
	h.checkSequence(execx.Result{Output: fixture(t, "update-check-stable-available.txt")},
		execx.Result{Code: 1, Output: lsRemoteTimeout}, execx.Result{Output: checkAvail022_2})
	h.stableUpdateStream(t)
	h.con.Keys = []platform.Key{key('y')}
	wantExit(t, h.run(), apperr.PreflightStop)
	if h.updates != 0 {
		t.Errorf("updates=%d, want 0", h.updates)
	}
	h.mustContain("v0.22.2 appeared during the run",
		"Nothing was updated: the pinned release v0.22.1 is no longer the one Hermes would install")
	if strings.Contains(h.output(), "could not be confirmed") {
		t.Errorf("a check that answered is reported as failed:\n%s", h.output())
	}
}

// A re-check that gives no answer says nothing about the pin: the output of
// the failed check is shown and logged, and neither the card nor the error
// claims that the release changed.
func TestTargetRecheckWithoutAnAnswerIsReportedAsUnconfirmed(t *testing.T) {
	const other = "→ Update channel: stable\n✗ Could not resolve the stable source channel: some other reason 4711.\n"
	for _, c := range []struct {
		name   string
		res    execx.Result
		checks int
		output string
	}{
		{"GitHub stalls twice", execx.Result{Code: 1, Output: lsRemoteTimeout}, 3, "timed out after 60 seconds"},
		{"another failure", execx.Result{Code: 1, Output: other}, 2, "some other reason 4711"},
		{"own timeout", execx.Result{Code: -1, TimedOut: true, Output: "→ Update channel: stable\npartial 4712\n"}, 2, "partial 4712"},
		{"failed but names the pin", execx.Result{Code: 1, Output: fixture(t, "update-check-stable-available.txt")}, 2, "v0.22.1"},
		{"no release named", execx.Result{Output: "something unknown 4713\n"}, 2, "something unknown 4713"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := targetHarness(t, "v0.22.1", true)
			var logBuf strings.Builder
			h.logSink = &logBuf
			h.versionsAround("v0.22.0", "v0.22.1")
			calls := h.checkSequence(execx.Result{Output: fixture(t, "update-check-stable-available.txt")}, c.res)
			h.stableUpdateStream(t)
			h.con.Keys = []platform.Key{key('y')}
			err := h.run()
			wantExit(t, err, apperr.PreflightStop)
			if *calls != c.checks || h.updates != 0 {
				t.Errorf("checks=%d updates=%d, want %d and 0", *calls, h.updates, c.checks)
			}
			h.mustContain("Target: v0.22.1 NOT REACHABLE (",
				"Nothing was updated: the pinned release v0.22.1 could not be confirmed")
			for _, l := range strings.Split(logBuf.String(), "\n") {
				if strings.Contains(l, "update --check (rc=") && strings.Contains(l, c.output) {
					goto logged
				}
			}
			t.Errorf("the failed check's output %q is not in the log:\n%s", c.output, logBuf.String())
		logged:
			if s := h.output() + err.Error(); strings.Contains(s, "no longer the one") || strings.Contains(err.Error(), "not reachable") {
				t.Errorf("claims the release changed: err=%v\n%s", err, h.output())
			}
		})
	}
}

// After a repair the advice is the repair, not a plain run (which would only
// say that Hermes is up to date).
func TestTargetRecheckWithoutAnAnswerAdvisesTheRepairAgain(t *testing.T) {
	h := targetHarness(t, "v0.22.0", true)
	h.repair = true
	h.versionsAround("v0.22.0", "v0.22.0")
	h.checkSequence(execx.Result{Output: fixture(t, "update-check-stable-uptodate.txt")}, execx.Result{Code: 1, Output: lsRemoteTimeout})
	h.stableUpdateStream(t)
	h.con.Keys = []platform.Key{key('y')}
	wantExit(t, h.run(), apperr.PreflightStop)
	h.mustContain("could not be confirmed", "Run the repair again.")
	if h.updates != 0 {
		t.Errorf("updates=%d, want 0", h.updates)
	}
}
