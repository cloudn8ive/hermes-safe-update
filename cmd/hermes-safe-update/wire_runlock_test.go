package main

import (
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/cloudn8ive/hermes-safe-update/internal/config"
	"github.com/cloudn8ive/hermes-safe-update/internal/execx"
	"github.com/cloudn8ive/hermes-safe-update/internal/hermes"
	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
	"github.com/cloudn8ive/hermes-safe-update/internal/update"
)

// The run lock judges a lock that was started before the last boot dead; it
// can only do that if the wiring hands it the boot time (and the creation-time
// lookup), and a test with a virtual clock can replace both.
func TestWireGivesTheRunLockTheBootTime(t *testing.T) {
	boot := time.Date(2026, 9, 1, 8, 0, 0, 0, time.UTC)
	env := &environment{
		platform: platform.NewFake(),
		getenv:   func(string) string { return "" },
		runner:   &execx.Fake{},
		boot:     func() (time.Time, bool) { return boot, true },
		created:  func(int) (time.Time, bool) { return time.Time{}, false },
	}
	var d update.Deps
	home := t.TempDir()
	wireInstall(&config.Config{}, env, slog.New(slog.NewTextHandler(io.Discard, nil)), &hermes.LauncherRoute{})(
		hermes.Install{Home: home, Checkout: filepath.Join(home, "hermes-agent")}, &d)
	l, ok := d.RunLock.(*hermes.RunLock)
	if !ok || l == nil {
		t.Fatalf("RunLock = %T", d.RunLock)
	}
	if l.Boot == nil || l.Created == nil {
		t.Fatalf("the run lock was wired without a boot time (%v) or a creation-time lookup (%v)", l.Boot != nil, l.Created != nil)
	}
	if got, ok := l.Boot(); !ok || !got.Equal(boot) {
		t.Errorf("boot = %v, %v; want the environment's %v", got, ok, boot)
	}
	// and without an injected one it is the real lookup
	if (&environment{}).systemBoot() == nil {
		t.Error("no default boot lookup")
	}
}

// Where creation times cannot be read (macOS, Linux) the run lock is wired
// without a creation-time lookup: "unreadable" would judge every live run
// dead there. Where they can, the real lookup is wired; a test's injected one
// always wins. Both capabilities are exercised on every OS.
func TestTheRunLockIsWiredWithACreationTimeLookupOnlyWhereItCanRead(t *testing.T) {
	env := &environment{}
	if got := env.runLockCreatedWhere(false); got != nil {
		t.Error("a creation-time lookup was wired where creation times are not readable")
	}
	if got := env.runLockCreatedWhere(true); got == nil {
		t.Error("no creation-time lookup was wired where creation times are readable")
	}
	injected := &environment{created: func(int) (time.Time, bool) { return time.Time{}, false }}
	if got := injected.runLockCreatedWhere(false); got == nil {
		t.Error("an injected lookup was dropped")
	}
	// the real answer follows the platform's own capability
	if (env.runLockCreated() != nil) != platform.CreateTimeReadable {
		t.Errorf("runLockCreated() = %v with CreateTimeReadable = %v", env.runLockCreated() != nil, platform.CreateTimeReadable)
	}
}
