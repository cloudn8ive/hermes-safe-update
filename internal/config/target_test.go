package config

import (
	"errors"
	"strings"
	"testing"
)

func TestUpdateTargetYAMLFlagAndValidation(t *testing.T) {
	if Defaults().Update.Target != "" {
		t.Fatal("a pin by default")
	}
	y := writeFile(t, t.TempDir(), "safe-update.yaml", "update:\n  target: v1.0.7\n")
	cfg, err := Load(LoadOptions{YAMLPath: y, Getenv: noEnv})
	if err != nil || cfg.Update.Target != "v1.0.7" || cfg.Run.TargetFlag {
		t.Fatalf("yaml: %q flag=%v %v", cfg.Update.Target, cfg.Run.TargetFlag, err)
	}
	// the flag wins over the yaml
	flag := "v1.0.8"
	cfg, err = Load(LoadOptions{YAMLPath: y, Getenv: noEnv, Flags: Overrides{Target: &flag}})
	if err != nil || cfg.Update.Target != "v1.0.8" || !cfg.Run.TargetFlag {
		t.Fatalf("flag: %q flag=%v %v", cfg.Update.Target, cfg.Run.TargetFlag, err)
	}
	for _, bad := range []string{"1.0.7", "v1.0", "v1.0.7-rc1", "latest", "v01.0.7", "v1.0.7 ", "main", "2026.12.18"} {
		y := writeFile(t, t.TempDir(), "safe-update.yaml", "update:\n  target: \""+bad+"\"\n")
		_, err := Load(LoadOptions{YAMLPath: y, Getenv: noEnv})
		if err == nil || !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "safe-update.yaml:2: update.target: must be a release tag like v1.0.7") {
			t.Errorf("%q: %v", bad, err)
		}
		b := bad
		if _, err := Load(LoadOptions{Getenv: noEnv, Flags: Overrides{Target: &b}}); err == nil {
			t.Errorf("flag %q accepted", bad)
		}
	}
}

func TestAllowRollbackFlagIsRecorded(t *testing.T) {
	yes := true
	cfg, err := Load(LoadOptions{Getenv: noEnv, Flags: Overrides{AllowRollback: &yes}})
	if err != nil || !cfg.Run.AllowRollback {
		t.Fatalf("AllowRollback not recorded: %v", err)
	}
	// update.older_release: ask in the yaml is not the explicit flag
	y := writeFile(t, t.TempDir(), "safe-update.yaml", "update:\n  older_release: ask\n")
	cfg, err = Load(LoadOptions{YAMLPath: y, Getenv: noEnv})
	if err != nil || cfg.Run.AllowRollback {
		t.Fatalf("yaml ask counted as the flag: %v", err)
	}
}

func TestGitHubTokenFileKey(t *testing.T) {
	y := writeFile(t, t.TempDir(), "safe-update.yaml", "github:\n  token_file: 'D:\\secrets\\token.txt'\n")
	cfg, err := Load(LoadOptions{YAMLPath: y, Getenv: noEnv})
	if err != nil || cfg.GitHub.TokenFile != `D:\secrets\token.txt` {
		t.Fatalf("token_file: %q %v", cfg.GitHub.TokenFile, err)
	}
	if Defaults().GitHub.TokenFile != "" {
		t.Fatal("a token file by default")
	}
	y = writeFile(t, t.TempDir(), "safe-update.yaml", "github:\n  token: abc\n")
	if _, err := Load(LoadOptions{YAMLPath: y, Getenv: noEnv}); err == nil {
		t.Fatal("an inline github.token key was accepted (only a file is supported)")
	}
}
