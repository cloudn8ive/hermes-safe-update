package hermes

import (
	"strings"
	"testing"
)

// The line Hermes v0.23.5 printed on 2026-12-01 when GitHub did not answer
// its stable-tag query in time (update_cmd_check.py, exit 1).
const channelTimeoutOut = "☤ Updating Hermes Agent...\n→ Update channel: stable\n" +
	"✗ Could not resolve the stable source channel: No published stable release could be verified: " +
	"Command '['git', '-c', 'windows.appendAtomically=false', 'ls-remote', '--tags', 'origin', 'refs/tags/v0.23.5', 'refs/tags/v0.23.5^{}']' " +
	"timed out after 60 seconds. No update was applied.\n  ✓ Refreshed Windows gateway launcher scripts\n"

// The shape of update_downgrade_guard.py downgrade_refusal followed by the
// marker of update_cmd.py _refuse_before_commit_point.
const downgradeRefusalOut = "→ Fetching updates\n" +
	"✗ Refusing to move this install to 0123456789ab: that release predates the gateway runtime these session stores now use. Downgrading is unsupported.\n" +
	"  C:\\h\\state.db has gateway runtime history.\n" +
	"  The older release could not delete or prune those sessions.\n" +
	"  To go back anyway: run `hermes gateway stop`, check out the older release with git, then put back each store's copy from before the upgrade:\n" +
	"    C:\\h: run `hermes` and enter `/snapshot restore 20261101`.\n" +
	"  Sessions created since the upgrade are not in that copy.\n" +
	"  Guide: https://example.invalid/docs\n" +
	"  No update was applied; your install is unchanged.\n"

// update_cmd_commit.py preflight_refusal for a target with a syntax error.
const syntaxRefusalOut = "✗ The update target has a syntax error in a critical file:\n" +
	"  hermes_cli/main.py\n" +
	"    File \"hermes_cli/main.py\", line 3\n" +
	"    SyntaxError: '(' was never closed\n" +
	"  No update was applied; your install is unchanged.\n"

func TestNotAppliedNote(t *testing.T) {
	rateLimit := "GitHub API rate limit reached (HTTP 403): anonymous requests are limited to 60 per hour " +
		"per IP address; setting GITHUB_TOKEN to a personal access token lifts the limit"
	for _, c := range []struct {
		name string
		rc   int
		out  string
		want []string // "" in want: the note must be empty
		not  []string
	}{
		{"channel timeout", 1, channelTimeoutOut,
			[]string{"could not confirm the stable release in time", "timed out after 60 s", "changed nothing", "run Safe Update again"}, nil},
		{"channel timeout, CRLF", 1, strings.ReplaceAll(channelTimeoutOut, "\n", "\r\n"),
			[]string{"timed out after 60 s"}, nil},
		{"channel error without a timeout", 1, "✗ Could not resolve the main source channel: [WinError 10060] connection failed. No update was applied.\n",
			[]string{"could not look up the main release ([WinError 10060] connection failed)", "if it keeps failing, the reason above says what Hermes needs"}, nil},
		{"error text ending in a full stop", 1, "✗ Could not resolve the stable source channel: git exited with status 128.. No update was applied.\n",
			[]string{"(git exited with status 128)"}, []string{"128.)"}},
		{"rate limit keeps the whole reason", 1, "✗ Could not resolve the stable source channel: " + rateLimit + ". No update was applied.\n",
			[]string{"lifts the limit)", "once the limit resets"}, []string{"keeps failing"}},
		{"downgrade refusal names the ✗ line, not the guide", 1, downgradeRefusalOut,
			[]string{"refused the update before changing anything: Refusing to move this install to 0123456789ab: that release predates the gateway runtime", "your install is unchanged"},
			[]string{"Guide:"}},
		{"syntax refusal names the file", 1, syntaxRefusalOut,
			[]string{"The update target has a syntax error in a critical file: hermes_cli/main.py; your install is unchanged"}, []string{"SyntaxError"}},
		{"refused, no ✗ line", 1, "  No update was applied; your install is unchanged.\n",
			[]string{"refused the update before changing anything (see the log for its reason); your install is unchanged"}, nil},
		{"other rc", 2, channelTimeoutOut, []string{""}, nil},
		{"rc 0", 0, channelTimeoutOut, []string{""}, nil},
		{"a failure that did change things", 1, "✗ npm install failed\n", []string{""}, nil},
		// update_cmd.py:1077/1085 run after the checkout was prepared (it may
		// have stashed or switched branch): not "changed nothing".
		{"merge ref not resolved is not named", 1, "✗ Could not resolve origin/main to a commit. No update was applied.\n", []string{""}, nil},
		{"pinned commit mismatch is not named", 1, "✗ origin/main resolves to 0123456789, not the selected channel commit abcdef0123. No update was applied.\n", []string{""}, nil},
		// an error text with a line break does not match: the run keeps the
		// plain "needs attention" headline (fails safe)
		{"error text over two lines is not named", 1, "✗ Could not resolve the stable source channel: first line\nsecond line. No update was applied.\n", []string{""}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := NotAppliedNote(c.rc, c.out)
			for _, w := range c.want {
				if w == "" {
					if got != "" {
						t.Errorf("note = %q, want none", got)
					}
					continue
				}
				if !strings.Contains(got, w) {
					t.Errorf("note %q lacks %q", got, w)
				}
			}
			for _, n := range c.not {
				if strings.Contains(got, n) {
					t.Errorf("note %q has %q", got, n)
				}
			}
		})
	}
}

func TestEvaluateUpdateNamesANotAppliedExit(t *testing.T) {
	r := EvaluateUpdate(VerifyInput{RC: 1, Output: channelTimeoutOut, Head: "abc", Gateway: GatewayState{CodeSHA: "abc"}, Alive: true})
	if r.OK || !r.NotApplied || !strings.Contains(r.Note, "changed nothing") || !strings.HasPrefix(r.Line, "RESULT: PROBLEM (update rc=1,") {
		t.Errorf("result = %+v", r)
	}
	r = EvaluateUpdate(VerifyInput{RC: 1, Output: "✗ npm install failed\n", Head: "abc", Gateway: GatewayState{CodeSHA: "abc"}, Alive: true})
	if r.NotApplied || r.Note != "" {
		t.Errorf("a plain failure got a not-applied note: %+v", r)
	}
	r = EvaluateUpdate(VerifyInput{RC: UpdateExitConcurrent, Output: "✗ Another Hermes update is already running (started 1m ago, process 1).", Head: "abc"})
	if r.NotApplied || !strings.Contains(r.Note, "another Hermes update is running") {
		t.Errorf("rc 2 keeps its own note: %+v", r)
	}
}
