package extras

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"go.yaml.in/yaml/v3"

	"github.com/cloudn8ive/hermes-safe-update/internal/hermes"
)

// manifestName is manifestNameIn for this home. Unused since 0.10.0; kept so
// the 0.10.0 binaries stay reproducible, remove it with the next code change.
//
//lint:ignore U1000 see above
func (s *Svc) manifestName(dir string) string { return manifestNameIn(s.d.Home, dir) }

// manifestNameIn: the name `hermes plugins list` shows for a plugin directory (plugin.yaml/.yml/.json `name`, else dir).
func manifestNameIn(home, dir string) string {
	base := filepath.Join(home, "plugins", dir)
	for _, f := range []string{"plugin.yaml", "plugin.yml"} {
		data, err := os.ReadFile(filepath.Join(base, f))
		if err != nil {
			continue
		}
		var m struct {
			Name any `yaml:"name"`
		}
		if yaml.Unmarshal(data, &m) == nil {
			if n, ok := m.Name.(string); ok && n != "" {
				return n
			}
		}
		return dir // a native manifest without a usable name: the directory name
	}
	if data, err := os.ReadFile(filepath.Join(base, "plugin.json")); err == nil {
		var m struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(data, &m) == nil && m.Name != "" {
			return m.Name
		}
	}
	return dir
}

// switchedOff asks Hermes which of the check's plugins are not enabled: `hermes
// plugins list --json` applies Hermes' own rule (aliases, legacy keys,
// default-on kinds, memory.provider) that config.yaml alone does not give.
// A plugin the list does not name counts as on. why != "" means the answer
// could not be had: nothing is off then (every plugin is offered).
func (s *Svc) switchedOff(ctx context.Context, rows []hermes.PluginRow) (off map[string]bool, why string) {
	return s.switchedOffIn(ctx, s.d.Home, nil, rows)
}

// profileSafeRe is Hermes' profile id (hermes_constants.PROFILE_ID_RE).
var profileSafeRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// SafeProfileName reports whether name can be passed to `hermes -p`.
func SafeProfileName(name string) bool { return profileSafeRe.MatchString(name) }

// ProfilePluginsOff asks Hermes which of the named plugins are not enabled in
// the profile: `hermes -p <profile> plugins list --json` (-p sets HERMES_HOME
// to <root>/profiles/<profile>, hermes_cli/profiles.py resolve_profile_env).
// why != "" means the answer could not be had (nothing is off then).
func (s *Svc) ProfilePluginsOff(ctx context.Context, profile string, names []string) (map[string]bool, string) {
	if !SafeProfileName(profile) {
		return nil, fmt.Sprintf("%q is not a profile name", profile)
	}
	var rows []hermes.PluginRow
	for _, n := range names {
		if !hermes.SafePluginName(n) {
			return nil, fmt.Sprintf("%q is not a plugin name", n)
		}
		rows = append(rows, hermes.PluginRow{Name: n})
	}
	home := filepath.Join(s.d.Home, "profiles", profile)
	if profile == "default" { // Hermes' name for the root profile (its plugins live in <root>/plugins)
		home = s.d.Home
	}
	return s.switchedOffIn(ctx, home, []string{"-p", profile}, rows)
}

func (s *Svc) switchedOffIn(ctx context.Context, home string, pre []string, rows []hermes.PluginRow) (off map[string]bool, why string) {
	argv := append(append([]string{}, pre...), hermes.PluginsListArgv...)
	res, err := s.hermes(ctx, PluginsTimeout, argv...)
	if w := failText(res, err); w != "" {
		return nil, w
	}
	if res.Code != 0 {
		return nil, fmt.Sprintf("hermes plugins list --json exit %d: %s", res.Code, tail(res.Output, 200))
	}
	list, perr := hermes.ParsePluginList(res.Output)
	if perr != nil {
		s.logf("WARN Hermes output changed: plugins list --json: %v", perr)
		return nil, "could not read Hermes' plugin list: " + perr.Error()
	}
	// off only when every row of that name says so (a name shown twice with
	// different answers is not known to be off).
	on, offN := map[string]bool{}, map[string]bool{}
	for _, l := range list {
		switch l.Status {
		case hermes.PluginStatusDisabled, hermes.PluginStatusNot:
			offN[l.Name] = true
		case hermes.PluginStatusEnabled:
			on[l.Name] = true
		default:
			s.logf("WARN Hermes output changed: plugins list --json: status %q of %s is unknown: counted as on", l.Status, l.Name)
			on[l.Name] = true
		}
	}
	off = map[string]bool{}
	for _, r := range rows {
		name := manifestNameIn(home, r.Name)
		switch {
		case offN[name] && !on[name]:
			off[r.Name] = true
		case !offN[name] && !on[name]:
			s.logf("extras: plugin %s (listed as %s) is not in `hermes plugins list`: counted as on", r.Name, name)
		}
	}
	return off, ""
}
