package update

import (
	"testing"

	"github.com/cloudn8ive/hermes-safe-update/internal/hermes"
)

// A later plugin check whose `plugins list` failed (off == nil) keeps what an
// earlier check said was off, so the post-repair notice never counts a
// switched-off plugin as seen; a check that did answer replaces the set.
func TestNotePluginsCurrentKeepsOffWhenLaterCheckCannotTell(t *testing.T) {
	b := func(v bool) *bool { return &v }
	rows := []hermes.PluginRow{{Name: "google", Update: b(true)}, {Name: "holo", Update: b(false)}}
	r := &Run{}
	r.notePluginsCurrent(rows, map[string]bool{"google": true})
	r.notePluginsCurrent(rows, nil)
	if !r.pluginsOff["google"] || r.pluginsSeen["google"] {
		t.Fatalf("after a failed re-check: off=%v seen=%v, want off kept and not seen", r.pluginsOff, r.pluginsSeen)
	}
	r.notePluginsCurrent(rows, map[string]bool{})
	if r.pluginsOff["google"] {
		t.Fatalf("a check that answered must replace the off set: %v", r.pluginsOff)
	}
}
