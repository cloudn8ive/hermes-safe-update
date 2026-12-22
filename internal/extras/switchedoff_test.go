package extras

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cloudn8ive/hermes-safe-update/internal/execx"
)

const upRow = `{"name": %q, "class": "catalog", "current": "0123456789abcdef", "latest": "89abcdef01234567", "update_available": true, "needs_fixing": %s, "reason": ""}`

func checkJSON(rows ...string) string { return "[" + strings.Join(rows, ",") + "]" }

func up(name string) string {
	return strings.Replace(strings.Replace(upRow, "%q", `"`+name+`"`, 1), "%s", "null", 1)
}
func upFixing(name string) string {
	return strings.Replace(strings.Replace(upRow, "%q", `"`+name+`"`, 1), "%s", `"broken"`, 1)
}

// `hermes plugins list --json` (hermes_cli/plugins_cmd_listing.py cmd_list):
// name is the manifest name, status is Hermes' own verdict.
// quiet: no update waiting, so no reason to say anything about it.
func quiet(name string) string {
	return `{"name": "` + name + `", "class": "catalog", "current": "01", "latest": "01", "update_available": false, "needs_fixing": "broken", "reason": ""}`
}

func listJSON(pairs ...string) string {
	var rows []string
	for i := 0; i+1 < len(pairs); i += 2 {
		rows = append(rows, `{"name": "`+pairs[i]+`", "status": "`+pairs[i+1]+`", "version": "1", "description": "", "source": "user", "removed": null}`)
	}
	return "[" + strings.Join(rows, ",") + "]"
}

func probeWith(t *testing.T, check string, list *execx.Result, dirs map[string]string) (PluginsResult, string) {
	t.Helper()
	home := t.TempDir()
	for dir, manifest := range dirs {
		if err := os.MkdirAll(filepath.Join(home, "plugins", dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if manifest != "" {
			if err := os.WriteFile(filepath.Join(home, "plugins", dir, "plugin.yaml"), []byte(manifest), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	var names []string
	for d := range dirs {
		names = append(names, d)
	}
	writeRecord(t, home, installRecordCatalog(names...))
	f := &execx.Fake{}
	f.On(argv("plugins", "check-updates", "--json"), execx.Result{Output: check})
	if list != nil {
		f.On(argv("plugins", "list", "--json"), *list)
	}
	var logs bytes.Buffer
	s := New(Deps{Runner: f, Launcher: launcher, Home: home, Wait: func(time.Duration) {}, Log: slog.New(slog.NewTextHandler(&logs, nil))})
	return *s.Probe(context.Background(), Options{Plugins: true}).Plugins, logs.String()
}

func TestProbeTakesPluginStateFromHermes(t *testing.T) {
	// dirs: memory-demo (on), google (disabled), never-enabled (not enabled);
	// aliased: the directory name differs from the manifest name Hermes lists;
	// mp-user: a user model provider, on without a plugins.enabled entry
	// (Hermes' _default_on); ghost: not in Hermes' list at all.
	dirs := map[string]string{
		"memory-demo": "name: memory-demo\n", "google": "", "never-enabled": "name: never-enabled\n",
		"aliased-dir": "name: aliased-name\n", "mp-user": "name: mp-user\nkind: model-provider\n", "ghost": "name: ghost\n",
		"fixing-off": "name: fixing-off\n", "quiet-off": "name: quiet-off\n",
	}
	check := checkJSON(up("memory-demo"), up("google"), up("never-enabled"), up("aliased-dir"), up("mp-user"), up("ghost"), upFixing("fixing-off"), quiet("quiet-off"))
	list := execx.Result{Output: "notice before the JSON\n" + listJSON("memory-demo", "enabled", "google", "disabled", "never-enabled", "not enabled",
		"aliased-name", "disabled", "mp-user", "enabled", "fixing-off", "not enabled", "quiet-off", "disabled")}
	p, logs := probeWith(t, check, &list, dirs)
	var upN, off []string
	for _, r := range p.Updatable() {
		upN = append(upN, r.Name)
	}
	for _, r := range p.Disabled() {
		off = append(off, r.Name)
	}
	if got := strings.Join(upN, ","); got != "memory-demo,mp-user,ghost" {
		t.Errorf("updatable = %s (a plugin Hermes lists as on, or does not list, is offered)", got)
	}
	if got := strings.Join(off, ","); got != "google,never-enabled,aliased-dir,fixing-off" {
		t.Errorf("disabled = %s", got)
	}
	if !p.Off["fixing-off"] || !p.Off["quiet-off"] {
		t.Errorf("Off = %v: an off plugin whose update is not wanted (needs fixing) must be in Off too", p.Off)
	}
	if len(p.Other()) != 0 || len(p.Held()) != 0 {
		t.Errorf("a switched-off plugin leaked into other=%v held=%v", p.Other(), p.Held())
	}
	if p.OffWhy != "" {
		t.Errorf("OffWhy = %q", p.OffWhy)
	}
	for _, n := range []string{"google", "never-enabled", "aliased-dir", "fixing-off"} {
		if c := strings.Count(logs, "plugin "+n+" is switched off"); c != 1 {
			t.Errorf("%s: %d log lines about being switched off, want exactly 1\n%s", n, c, logs)
		}
	}
	if !strings.Contains(logs, "plugin ghost (listed as ghost) is not in `hermes plugins list`: counted as on") {
		t.Errorf("no log line for the plugin Hermes does not list\n%s", logs)
	}
	if strings.Count(logs, "switched off") != 4 {
		t.Errorf("one line per skipped plugin expected\n%s", logs)
	}
}

func TestProbeOffersEverythingWhenHermesCannotSayWhatIsOff(t *testing.T) {
	dirs := map[string]string{"google": "name: google\n", "memory-demo": "name: memory-demo\n"}
	check := checkJSON(up("google"), up("memory-demo"))
	for name, list := range map[string]*execx.Result{
		"no --json":    {Code: 2, Output: "unrecognized arguments: --json"},
		"not JSON":     {Output: "a table, not JSON"},
		"changed rows": {Output: `[{"name": "google"}]`},
		"timeout":      {Code: execx.CodeTimeout, TimedOut: true, Output: "timed out"},
	} {
		t.Run(name, func(t *testing.T) {
			p, logs := probeWith(t, check, list, dirs)
			if len(p.Updatable()) != 2 || len(p.Disabled()) != 0 || p.Off != nil || p.OffWhy == "" {
				t.Errorf("updatable=%d disabled=%d off=%v why=%q", len(p.Updatable()), len(p.Disabled()), p.Off, p.OffWhy)
			}
			if !strings.Contains(logs, "on/off state unknown") {
				t.Errorf("the log does not say why\n%s", logs)
			}
		})
	}
}

func TestSkillsOutcomeFromHermesOwnLines(t *testing.T) {
	const edited = "Skipping: b \u2014 you have local edits (update would overwrite them).\n"
	for _, c := range []struct {
		name  string
		res   execx.Result
		ok    bool
		kept  []string
		seen  bool
		upd   []string
		known bool
	}{
		{"mixed", execx.Result{Output: edited + "Updating: a\nUpdated 1 skill(s).\n1 skill(s) kept your local edits: b.\n"}, true, []string{"b"}, true, []string{"a"}, true},
		{"count disagrees", execx.Result{Output: edited + "Updating: a\nUpdating: c\nUpdated 1 skill(s).\n1 skill(s) kept your local edits: b.\n"}, true, []string{"b"}, true, nil, false},
		{"marker, no names", execx.Result{Output: "2 skill(s) kept your local edits (see above)\n"}, true, nil, true, nil, true},
		{"failure keeps the names", execx.Result{Code: 1, Output: edited + "Updating: a\nNot updated: a (see the messages above).\n1 skill(s) kept your local edits: b.\n"}, false, []string{"b"}, true, nil, false},
		{"plain update", execx.Result{Output: "Updating: a\nUpdated 1 skill(s).\n"}, true, nil, false, []string{"a"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &execx.Fake{}
			f.On(argv("skills", "update"), c.res)
			o := newSvc(f).UpdateSkills(context.Background())
			if o.OK != c.ok || strings.Join(o.Kept, ",") != strings.Join(c.kept, ",") || o.KeptSeen != c.seen ||
				strings.Join(o.Updated, ",") != strings.Join(c.upd, ",") || (c.ok && o.UpdatedKnown != c.known) {
				t.Errorf("outcome = %+v", o)
			}
		})
	}
}
