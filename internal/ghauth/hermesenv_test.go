package ghauth

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// A token
// from github.token_file is also given to Hermes' own `update --check`
// (never to `hermes update`), as GITHUB_TOKEN in its
// environment. An env token is not (it reaches Hermes anyway), nor is a token
// GitHub rejected in this run.

const fixFake = "github_pat_" + "FIXROUND_fake_only_for_tests_0123"

func TestHermesEnvOnlyForAFileToken(t *testing.T) {
	file := filepath.Join(t.TempDir(), "tok.txt")
	if err := os.WriteFile(file, []byte(fixFake+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fromFile, _ := Resolve(Options{Getenv: env(nil), File: file, OthersCanRead: noOthers})
	c := NewClient(fromFile, nil)
	if !c.FromFile() {
		t.Fatalf("file token not seen as from file: %s", c.Source())
	}
	if got := c.HermesEnv(); len(got) != 1 || got["GITHUB_TOKEN"] != fixFake {
		t.Errorf("file token: HermesEnv has %d entries, want GITHUB_TOKEN only", len(got))
	}

	fromEnv, _ := Resolve(Options{Getenv: env(map[string]string{"GH_TOKEN": fixFake}), File: file, OthersCanRead: noOthers})
	if got := NewClient(fromEnv, nil).HermesEnv(); got != nil {
		t.Errorf("env token must not be added again (Hermes inherits it); got %d entries", len(got))
	}
	if got := NewClient(Token{}, nil).HermesEnv(); got != nil {
		t.Error("no token: HermesEnv must be nil")
	}
	var nilClient *Client
	if nilClient.HermesEnv() != nil || nilClient.FromFile() {
		t.Error("nil client: no env")
	}

	// GitHub rejects the token (401): it is no longer passed on.
	f := &fakeGitHub{accept: "something-else"}
	srv := httptest.NewServer(f)
	defer srv.Close()
	rej := NewClient(fromFile, func(string) {})
	_ = get(t, rej, srv.URL+"/repos/x/y")
	if got := rej.HermesEnv(); got != nil {
		t.Error("a rejected token must not be given to Hermes")
	}
}
