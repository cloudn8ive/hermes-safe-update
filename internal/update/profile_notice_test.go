package update

import (
	"strings"
	"testing"

	"github.com/cloudn8ive/hermes-safe-update/internal/execx"
	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
)

// The notice names plugins in another profile: Hermes is asked (once, with
// -p) which of them are not enabled there; those are dropped from the row.
func TestCatalogNoticeOtherProfileDisabledPluginsAreDropped(t *testing.T) {
	cases := []struct {
		name     string
		profile  string
		list     execx.Result
		wantRow  bool // the "also lists ... in <profile>" text stays
		wantName string
		wantAsk  int
	}{
		{"all disabled", "work", execx.Result{Output: `[{"name":"other-demo","status":"disabled"}]`}, false, "", 1},
		{"still enabled", "work", execx.Result{Output: `[{"name":"other-demo","status":"enabled"}]`}, true, "other-demo", 1},
		{"hermes fails", "work", execx.Result{Code: 2, Output: "boom"}, true, "other-demo", 1},
		{"unsafe profile name is never passed", "wo rk;x", execx.Result{Output: `[]`}, true, "other-demo", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			notice := "  → 2 plugin update(s) from the new catalog in this profile: memory-demo, notes-demo\n" +
				"  → 1 plugin update(s) from the new catalog in " + c.profile + ": other-demo\n"
			h, _, cards := noticeHarness(t, notice)
			var log strings.Builder
			h.logSink = &log
			asked := 0
			h.runner.OnFunc([]string{tLauncher, "-p", c.profile, "plugins", "list", "--json"}, func(execx.Cmd) execx.Result {
				asked++
				return c.list
			})
			h.con.Keys = []platform.Key{key('y'), key('y'), key('y')}
			if err := h.run(); err != nil {
				t.Fatalf("run: %v\n%s", err, h.output())
			}
			if asked != c.wantAsk {
				t.Errorf("asked Hermes about the profile %d times, want %d: %v", asked, c.wantAsk, h.calls())
			}
			for _, call := range h.calls() {
				if strings.Contains(call, "wo rk") {
					t.Errorf("unsafe profile name reached a command: %s", call)
				}
			}
			row := wantRow(t, lastCard(t, cards), "Plugins")
			if got := strings.Contains(row.Value, "in "+c.profile+": other-demo"); got != c.wantRow {
				t.Errorf("row %q: other-profile text present=%v, want %v", row.Value, got, c.wantRow)
			}
			if !c.wantRow && strings.Contains(row.Value, "other-demo") {
				t.Errorf("row %q still names other-demo", row.Value)
			}
			if c.name == "hermes fails" && !strings.Contains(log.String(), "could not ask Hermes about profile work") {
				t.Errorf("the failure is not logged:\n%s", log.String())
			}
		})
	}
}
