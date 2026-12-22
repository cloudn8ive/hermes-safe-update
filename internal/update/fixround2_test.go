package update

import (
	"os"
	"strings"
	"testing"

	"github.com/cloudn8ive/hermes-safe-update/internal/execx"
	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
	"github.com/cloudn8ive/hermes-safe-update/internal/ui"
)

// Regression tests for the GitHub token handed to Hermes and for the pin
// check after an update.

// envHas reports whether a child environment list carries name (any case,
// as Windows matches names) and with which value.
func envHas(env []string, name string) (string, bool) {
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if strings.EqualFold(k, name) {
			return v, true
		}
	}
	return "", false
}

// `hermes update --yes` inherits the GitHub tokens of Safe Update's own
// environment unchanged, as a direct `hermes update` would, and never gets the
// github.token_file token. Hermes' `update --check` gets the file token.
func TestHermesUpdateInheritsEnvTokensNeverTheFileToken(t *testing.T) {
	const (
		fileTok = "github_pat_" + "FIXR2_file_fake_only_for_tests_8812"
		envTok  = "github_pat_" + "FIXR2_parent_env_fake_only_for_tests_8813"
		ghTok   = "gho_" + "FIXR2_parent_gh_fake_only_for_tests_8814"
	)
	for _, tc := range []struct {
		name            string
		file, parentEnv bool
	}{
		{"file token, clean parent env", true, false},
		{"parent env tokens", false, true},
		{"file token and parent env tokens", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, n := range []string{"GITHUB_TOKEN", "GH_TOKEN", "gh_token"} {
				t.Setenv(n, "") // restored after the test
				os.Unsetenv(n)
			}
			want := map[string]string{}
			if tc.parentEnv {
				t.Setenv("GITHUB_TOKEN", envTok)
				t.Setenv("gh_token", ghTok) // another case of the name
				want = map[string]string{"GITHUB_TOKEN": envTok, "GH_TOKEN": ghTok}
			}
			h := targetHarness(t, "", false)
			var logBuf strings.Builder
			h.logSink = &logBuf
			h.answer(execx.Result{Output: fixture(t, "update-check-stable-available.txt")}, stableCheckArgv...)
			h.answer(execx.Result{Output: versionOnDisk}, "--version")
			h.stableUpdateStream(t)
			h.con.Keys = []platform.Key{key('y')}
			if tc.file {
				h.onRun = func(r *Run) {
					r.HermesEnv = func() map[string]string { return map[string]string{"GITHUB_TOKEN": fileTok} }
				}
			}
			if err := h.run(); err != nil {
				t.Fatalf("err=%v\n%s", err, h.output())
			}
			checks, updates := 0, 0
			for _, c := range h.runner.Calls() {
				args := strings.Join(c.Argv[1:], " ")
				child := execx.Environ(c.Env) // what a real child would get
				switch {
				case strings.HasPrefix(args, "update --yes"):
					updates++
					for _, n := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
						got, ok := envHas(child, n)
						if w, wanted := want[n]; got != w || ok != wanted {
							t.Errorf("`hermes %s`: %s present=%t (%d chars), want present=%t (%d chars)", args, n, ok, len(got), wanted, len(w))
						}
					}
					if strings.Contains(strings.Join(append(child, c.Argv...), "\n"), fileTok) {
						t.Errorf("the file token reaches `hermes %s`", args)
					}
					if c.Env["PYTHONIOENCODING"] != "utf-8" {
						t.Errorf("%q lost PYTHONIOENCODING", args)
					}
				case strings.HasPrefix(args, "update --check"):
					checks++
					if v, _ := envHas(child, "GITHUB_TOKEN"); tc.file && v != fileTok {
						t.Errorf("`hermes %s` does not get the file token", args)
					}
				}
			}
			if updates != 1 || checks == 0 {
				t.Errorf("updates %d, checks %d", updates, checks)
			}
			for _, s := range []string{fileTok, envTok, ghTok} {
				if strings.Contains(h.output(), s) || strings.Contains(logBuf.String(), s) {
					t.Error("a token reached the output or the log")
				}
			}
		})
	}
}

// After a failed update Hermes is still below the pin. That is not
// "confirmed": the log warns and the card has an attention Target row.
func TestFixNew2BelowPinAfterFailedUpdateIsNotConfirmed(t *testing.T) {
	h := targetHarness(t, "v0.22.1", false)
	h.versionsAround("v0.22.0", "v0.22.0")
	h.answer(execx.Result{Output: fixture(t, "update-check-stable-available.txt")}, stableCheckArgv...)
	h.onUpdate(1, "→ Fetching updates\nerror: the update failed", false)
	h.con.Keys = []platform.Key{key('y')}
	cards := &[]ui.Card{}
	h.cards = cards
	var logBuf strings.Builder
	h.logSink = &logBuf
	_ = h.run()
	if h.updates != 1 {
		t.Fatalf("updates=%d, want 1 (a failed one)\n%s", h.updates, h.output())
	}
	if strings.Contains(h.output()+logBuf.String(), "confirmed after the update") {
		t.Errorf("a version below the pin is logged as confirmed:\n%s", logBuf.String())
	}
	const want = "installed v0.22.0 is below the pin v0.22.1; the pin was not reached"
	c := lastCard(t, cards)
	row, ok := rowOf(c, "Target")
	if !ok || !strings.Contains(row.Value, want) {
		t.Fatalf("no Target row %q: %+v", want, c.Rows)
	}
	if row.Verdict == nil || *row.Verdict != ui.VerdictAttention {
		t.Errorf("Target row verdict %v, want attention", row.Verdict)
	}
	if !strings.Contains(logBuf.String(), want) {
		t.Errorf("log lacks the warning %q", want)
	}
}
