package hermes

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// Tool pins (the "Newer tools" row).
//
// Hermes pins its bundled tools (git, node, npm, uv, ripgrep, ...) in
// <checkout>/pm/lock.json, read-only here:
//
//	{ "schema": ..., "packages": { "<name>": { "version": "<ver>", "artifacts": {...} } } }
//
// A tool whose installed version equals the pin changes only when a Hermes
// release raises the pin. A tool that is not in the lock file is not pinned
// by Hermes at all.

// ToolPinsPath is the lock file of a Hermes checkout.
func ToolPinsPath(checkout string) string {
	return filepath.Join(checkout, "pm", "lock.json")
}

// ErrNoToolPins: the lock file is missing, unreadable or not in the known
// shape. Callers then make no claim about pins.
var ErrNoToolPins = errors.New("Hermes' tool lock file (pm/lock.json) is missing or unreadable") //lint:ignore ST1005 Hermes is a name

// ReadToolPins returns tool name -> pinned version from the checkout's
// pm/lock.json.
func ReadToolPins(checkout string) (map[string]string, error) {
	if checkout == "" {
		return nil, ErrNoToolPins
	}
	b, err := os.ReadFile(ToolPinsPath(checkout))
	if err != nil {
		return nil, ErrNoToolPins
	}
	return ParseToolPins(b)
}

// ParseToolPins parses the bytes of pm/lock.json (a UTF-8 BOM is tolerated).
// A package without a text "version" is left out; a file without a
// "packages" object is an error.
func ParseToolPins(b []byte) (map[string]string, error) {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	var doc struct {
		Packages map[string]json.RawMessage `json:"packages"`
	}
	if json.Unmarshal(b, &doc) != nil || doc.Packages == nil {
		return nil, ErrNoToolPins
	}
	pins := make(map[string]string, len(doc.Packages))
	for name, raw := range doc.Packages {
		var p struct {
			Version json.RawMessage `json:"version"`
		}
		if json.Unmarshal(raw, &p) != nil {
			continue
		}
		var v string
		if json.Unmarshal(p.Version, &v) == nil && v != "" {
			pins[name] = v
		}
	}
	return pins, nil
}
