package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudn8ive/hermes-safe-update/internal/config"
)

// A made-up token; no real token or token file is ever read by tests.
const fakeCLIToken = "github_pat_FAKE2222222222222222222222_testonlynotarealtoken2222222222222222"

func TestGitHubAuthLogsTheSourceNeverTheToken(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "gh-token.txt")
	if err := os.WriteFile(file, []byte(fakeCLIToken+"\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		env  map[string]string
		file string
		want string
		warn string
	}{
		{"env first", map[string]string{"GITHUB_TOKEN": fakeCLIToken}, file, "token: env GITHUB_TOKEN", ""},
		{"GH_TOKEN", map[string]string{"GH_TOKEN": fakeCLIToken}, "", "token: env GH_TOKEN", ""},
		{"file", nil, file, "token: file " + file, "can be read by other users"},
		{"relative file", nil, "gh-token.txt", "token: file " + file, ""},
		{"none", nil, "", "token: none", ""},
	}
	for _, c := range cases {
		var buf bytes.Buffer
		log := slog.New(slog.NewTextHandler(&buf, nil))
		env := &environment{getenv: func(k string) string { return c.env[k] }, apiBase: "http://127.0.0.1:9",
			othersCanRead: func(string) (bool, bool) { return c.warn != "", true }}
		cfg := &config.Config{File: config.Defaults()}
		cfg.GitHub.TokenFile = c.file
		cfg.Sources.YAML = filepath.Join(dir, "safe-update.yaml")
		a := env.gitHubAuth(cfg, dir, log)
		out := strings.ReplaceAll(buf.String(), `\\`, `\`) // slog's text handler escapes backslashes
		if !strings.Contains(out, c.want) {
			t.Errorf("%s: log lacks %q:\n%s", c.name, c.want, out)
		}
		if c.warn != "" && !strings.Contains(out, c.warn) {
			t.Errorf("%s: no permission warning:\n%s", c.name, out)
		}
		if a.Source() != strings.TrimPrefix(c.want, "token: ") {
			t.Errorf("%s: client source %q", c.name, a.Source())
		}
		if strings.Contains(out, fakeCLIToken) || strings.Contains(out, "FAKE2222") {
			t.Fatalf("%s: token in the log", c.name)
		}
	}
	// no API base (a test without a fake GitHub): no client, nothing read
	env := &environment{getenv: func(string) string { return fakeCLIToken }}
	if env.gitHubAuth(&config.Config{File: config.Defaults()}, dir, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))) != nil {
		t.Error("a client without an API base")
	}
}
