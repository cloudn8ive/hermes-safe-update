package update

import (
	"strings"
	"testing"
	"time"

	"github.com/cloudn8ive/hermes-safe-update/internal/apperr"
	"github.com/cloudn8ive/hermes-safe-update/internal/config"
	"github.com/cloudn8ive/hermes-safe-update/internal/execx"
	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
)

// One retry of the pre-flight release check
// when Hermes' query to GitHub timed out or could not connect.

const lsRemoteTimeout = "→ Update channel: stable\n" +
	"✗ Could not resolve the stable source channel: No published stable release could be verified: " +
	"Command '['git', '-c', 'windows.appendAtomically=false', 'ls-remote', '--tags', 'origin', 'refs/tags/v0.22.1', 'refs/tags/v0.22.1^{}']' " +
	"timed out after 60 seconds. No update was applied.\n"

const connectFailed = "→ Update channel: stable\n" +
	"✗ Could not resolve the stable source channel: git ls-remote failed: fatal: unable to access " +
	"'https://github.com/NousResearch/hermes-agent.git/': Failed to connect to github.com port 443 after 21040 ms: Could not connect to server. No update was applied.\n"

var stableCheckArgv = []string{"update", "--check", "--channel", "stable"}

// sequence answers the stable check with results[0], results[1], ... (the
// last one repeats).
func (h *harness) checkSequence(results ...execx.Result) *int {
	n := 0
	h.runner.OnFunc(append([]string{tLauncher}, stableCheckArgv...), func(execx.Cmd) execx.Result {
		i := n
		if i >= len(results) {
			i = len(results) - 1
		}
		n++
		return results[i]
	})
	return &n
}

func TestReleaseCheckRetriesOnceAfterGitHubTimeoutThenProceeds(t *testing.T) {
	for name, first := range map[string]string{"ls-remote timeout": lsRemoteTimeout, "connect failed": connectFailed} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.cfg.Update.Channel = config.ChannelStable
			h.hermesHelp(helpWithChannels)
			calls := h.checkSequence(execx.Result{Code: 1, Output: first},
				execx.Result{Output: fixture(t, "update-check-stable-available.txt")})
			h.stableUpdateStream(t)
			h.con.Keys = []platform.Key{key('y')}
			if err := h.run(); err != nil {
				t.Fatalf("err=%v\n%s", err, h.output())
			}
			if *calls != 2 {
				t.Errorf("checks run %d, want 2", *calls)
			}
			if h.slept < releaseCheckRetryWait {
				t.Errorf("slept %v, want at least the retry pause %v", h.slept, releaseCheckRetryWait)
			}
			h.mustContain("attempt 1 of 2 failed", "asking Hermes again in", "attempt 2 of 2 succeeded", "release v0.22.1 available", "RESULT: OK")
			if h.updates != 1 {
				t.Errorf("updates=%d, want 1", h.updates)
			}
		})
	}
}

func TestReleaseCheckGitHubTimeoutTwiceStopsExit4(t *testing.T) {
	h := newHarness(t)
	h.cfg.Update.Channel = config.ChannelStable
	h.hermesHelp(helpWithChannels)
	calls := h.checkSequence(execx.Result{Code: 1, Output: lsRemoteTimeout})
	h.con.Keys = []platform.Key{key('y')}
	err := h.run()
	wantExit(t, err, apperr.PreflightStop)
	h.nothingClosed(t)
	if *calls != 2 {
		t.Errorf("checks run %d, want exactly 2 (one retry)", *calls)
	}
	h.mustContain("attempt 1 of 2 failed", "attempt 2 of 2 failed too", "could not resolve the stable release", "Nothing was changed")
}

func TestReleaseCheckOtherFailureIsNotRetried(t *testing.T) {
	cases := map[string]execx.Result{
		"rate limit": {Code: 1, Output: "→ Update channel: stable\n✗ Could not resolve the stable source channel: GitHub API rate limit exceeded for 203.0.113.9. No update was applied.\n"},
		"crash":      {Code: 1, Output: "Traceback (most recent call last):\n  File \"x.py\", line 1\nValueError: bad\n"},
		"own timeout": {Code: execx.CodeTimeout, TimedOut: true,
			Output: "Command '['git', 'ls-remote', 'origin']' timed out after 60 seconds\ntimed out after 5m0s"},
	}
	for name, res := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.cfg.Update.Channel = config.ChannelStable
			h.hermesHelp(helpWithChannels)
			calls := h.checkSequence(res, execx.Result{Output: fixture(t, "update-check-stable-available.txt")})
			h.con.Keys = []platform.Key{key('y')}
			err := h.run()
			wantExit(t, err, apperr.PreflightStop)
			h.nothingClosed(t)
			if *calls != 1 {
				t.Errorf("checks run %d, want 1 (no retry)", *calls)
			}
			if strings.Contains(h.output(), "attempt 1 of 2") {
				t.Errorf("a non-network failure was retried:\n%s", h.output())
			}
		})
	}
}

func TestReleaseCheckRetryWaitIsBrief(t *testing.T) {
	if releaseCheckRetryWait < 15*time.Second || releaseCheckRetryWait > 30*time.Second {
		t.Errorf("retry pause %v, want 15-30 s", releaseCheckRetryWait)
	}
}
