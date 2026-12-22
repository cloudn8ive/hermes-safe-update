package update

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudn8ive/hermes-safe-update/internal/hermes"
)

// The "Newer tools" row says per tool
// whether Hermes pins it (read from the checkout's pm/lock.json).

const lockJSON = `{"schema": 1, "packages": {
 "cua-driver": {"version": "0.76.3", "artifacts": {}},
 "git": {"version": "2.56.1+1", "artifacts": {}},
 "npm": {"version": "12.2.2"},
 "pnpm": {"version": "12.15.0"},
 "ripgrep": {"version": "15.2.0"},
 "uv": {"version": "0.13.5"}
}}`

var sixNewer = []hermes.ToolUpdate{
	{Name: "cua-driver", From: "0.76.3", To: "0.81.1"},
	{Name: "git", From: "2.56.1+1", To: "2.56.1+2"},
	{Name: "npm", From: "12.2.2", To: "12.2.3"},
	{Name: "pnpm", From: "12.15.0", To: "12.30.1"},
	{Name: "ripgrep", From: "15.2.0", To: "15.3.0"},
	{Name: "uv", From: "0.13.5", To: "0.14.0"},
}

func toolsRun(t *testing.T, lock string) (*Run, *bytes.Buffer) {
	t.Helper()
	checkout := t.TempDir()
	if lock != "" {
		if err := os.MkdirAll(filepath.Join(checkout, "pm"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(checkout, "pm", "lock.json"), []byte(lock), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	r := &Run{}
	r.Log = slog.New(slog.NewTextHandler(io.MultiWriter(&buf), nil))
	r.Facts.Install.Checkout = checkout
	r.Facts.VersionBefore = "v1.0.8"
	return r, &buf
}

func TestNewerToolsAllPinned(t *testing.T) {
	r, log := toolsRun(t, lockJSON)
	got := r.newerToolsText(sixNewer, "→")
	want := "6 newer; pinned by Hermes 1.0.8 (they update with a Hermes release): cua-driver 0.76.3 → 0.81.1, git 2.56.1+1 → 2.56.1+2, npm 12.2.2 → 12.2.3, +3 more (see log)"
	if got != want {
		t.Errorf("row\n got %q\nwant %q", got, want)
	}
	for _, u := range sixNewer {
		if !strings.Contains(log.String(), "newer tool (pinned by Hermes at "+u.From+"): "+u.Name) {
			t.Errorf("log lacks %s", u.Name)
		}
	}
}

func TestNewerToolsMixed(t *testing.T) {
	r, log := toolsRun(t, lockJSON)
	ups := append([]hermes.ToolUpdate{
		{Name: "bun", From: "1.2.0", To: "1.3.0"},       // not in the lock
		{Name: "uv", From: "0.13.4", To: "0.14.0"},      // in the lock, not at its pin
		{Name: "just-a-tool", From: "1", To: "2"},       // not in the lock
		{Name: "ripgrep", From: "15.2.0", To: "15.3.0"}, // pinned
	}, sixNewer[0])
	got := r.newerToolsText(ups, "→")
	for _, want := range []string{
		"5 newer; ",
		"pinned by Hermes 1.0.8 (they update with a Hermes release): ripgrep 15.2.0 → 15.3.0, cua-driver 0.76.3 → 0.81.1",
		"; not pinned (can be updated now): bun 1.2.0 → 1.3.0, just-a-tool 1 → 2",
		"; not at Hermes' pin: uv 0.13.4 → 0.14.0",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("row lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "nothing to do") {
		t.Errorf("updatable tools called nothing to do: %s", got)
	}
	if !strings.Contains(log.String(), "Hermes pins 0.13.5, installed 0.13.4") {
		t.Errorf("log lacks the pin mismatch:\n%s", log)
	}
}

func TestNewerToolsNonePinned(t *testing.T) {
	r, _ := toolsRun(t, `{"packages": {"node": {"version": "26.15.1"}}}`)
	got := r.newerToolsText(sixNewer[:2], "→")
	want := "2 newer; not pinned (can be updated now): cua-driver 0.76.3 → 0.81.1, git 2.56.1+1 → 2.56.1+2"
	if got != want {
		t.Errorf("row\n got %q\nwant %q", got, want)
	}
}

func TestNewerToolsLockMissingOrUnreadableMakesNoClaim(t *testing.T) {
	for name, lock := range map[string]string{"missing": "", "not json": "{nope", "no packages": `{"schema": 1}`} {
		r, log := toolsRun(t, lock)
		got := r.newerToolsText(sixNewer, "→")
		if got != "6 newer: cua-driver 0.76.3 → 0.81.1, git 2.56.1+1 → 2.56.1+2, npm 12.2.2 → 12.2.3, pnpm 12.15.0 → 12.30.1, +2 more (see log)" {
			t.Errorf("%s: %q", name, got)
		}
		if strings.Contains(got, "pinned") || !strings.Contains(log.String(), "no pin claim") {
			t.Errorf("%s: a pin claim without a readable lock: %q", name, got)
		}
	}
}

func TestParseToolPinsShape(t *testing.T) {
	pins, err := hermes.ParseToolPins([]byte("\xef\xbb\xbf" + `{"packages": {"a": {"version": "1"}, "b": {"version": 2}, "c": {}}}`))
	if err != nil || len(pins) != 1 || pins["a"] != "1" {
		t.Errorf("pins %v err %v", pins, err)
	}
}
