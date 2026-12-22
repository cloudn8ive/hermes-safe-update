package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/cloudn8ive/hermes-safe-update/internal/apperr"
	"github.com/cloudn8ive/hermes-safe-update/internal/config"
)

// options are the parsed command line. Owner after T1: I1b (other tasks
// request flag changes through their handoff).
type options struct {
	command string // run | repair | maintain | check | migrate-settings | backup-settings | revert-settings | list-backups | mirror setup|refresh|status | channel | channel set | version | help

	// global
	configPath     string
	yes            bool
	unattended     bool
	acceptUntested bool
	plain          bool
	logLevel       string

	// Python-compatible run flags (D18)
	check      bool
	delay      int
	noRelaunch bool
	force      bool
	noElevate  bool
	allowElev  bool   // run, check: go on although this process is elevated
	channel    string // run, check: follow | stable | main (beats update.channel)
	allowRoll  bool   // run, repair, check: update.older_release: ask for this run
	target     string // run, repair, check: pin this run to one release tag (beats update.target)

	// subcommand flags
	dryRun     bool   // migrate-settings
	origin     string // migrate-settings
	backupID   string // revert-settings
	mirrorPath string // mirror setup
	setTo      string // channel set: stable | main
	pause      bool   // hidden: mirror setup keeps its own window open
	appID      string // hidden: console-identity child mode (Windows, I1b)

	set map[string]bool // flags given explicitly
}

var subcommands = map[string]bool{
	"run": true, "repair": true, "maintain": true, "check": true, "migrate-settings": true, "backup-settings": true,
	"revert-settings": true, "list-backups": true, "mirror": true, "channel": true, "version": true, "help": true,
}

var mirrorActions = map[string]bool{"setup": true, "refresh": true, "status": true}

// settableChannels are the channels `channel set` offers (Hermes' desktop
// offers the same two); any other name Hermes knows is not offered here.
var settableChannels = map[string]bool{"stable": true, "main": true}

func usageError(format string, a ...any) error {
	return fmt.Errorf("%w: %s", apperr.ErrUsage, fmt.Sprintf(format, a...))
}

func newFlagSet(o *options) *flag.FlagSet {
	fs := flag.NewFlagSet("hermes-safe-update", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&o.configPath, "config", "", "")
	fs.BoolVar(&o.yes, "yes", false, "")
	fs.BoolVar(&o.unattended, "unattended", false, "")
	fs.BoolVar(&o.acceptUntested, "accept-untested", false, "")
	fs.BoolVar(&o.plain, "plain", false, "")
	fs.StringVar(&o.logLevel, "log-level", "", "")
	fs.BoolVar(&o.check, "check", false, "")
	fs.IntVar(&o.delay, "delay", 0, "")
	fs.BoolVar(&o.noRelaunch, "no-relaunch", false, "")
	fs.BoolVar(&o.force, "force", false, "")
	fs.BoolVar(&o.noElevate, "no-elevate", false, "")
	fs.BoolVar(&o.allowElev, "allow-elevated", false, "")
	fs.StringVar(&o.channel, "channel", "", "")
	fs.BoolVar(&o.allowRoll, "allow-rollback", false, "")
	fs.StringVar(&o.target, "target", "", "")
	fs.BoolVar(&o.dryRun, "dry-run", false, "")
	fs.StringVar(&o.origin, "origin", "", "")
	fs.StringVar(&o.backupID, "backup", "", "")
	fs.StringVar(&o.mirrorPath, "path", "", "")
	fs.StringVar(&o.appID, "appid", "", "")
	fs.BoolVar(&o.pause, "pause", false, "")
	var showVersion bool
	fs.BoolVar(&showVersion, "version", false, "")
	return fs
}

// parseArgs accepts flags before and after the subcommand.
func parseArgs(args []string) (options, error) {
	var o options
	fs := newFlagSet(&o)
	var pos []string
	rest := args
	for {
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				o.command = "help"
				return o, nil
			}
			return o, usageError("%v", err)
		}
		rest = fs.Args()
		if len(rest) == 0 {
			break
		}
		pos = append(pos, rest[0])
		rest = rest[1:]
	}
	o.set = map[string]bool{}
	fs.Visit(func(f *flag.Flag) { o.set[f.Name] = true })
	if o.set["version"] {
		o.command = "version"
		return o, nil
	}

	if len(pos) == 0 {
		o.command = "run"
	} else {
		o.command = pos[0]
		pos = pos[1:]
	}
	if !subcommands[o.command] {
		return o, usageError("unknown command %q (see --help)", o.command)
	}
	if o.command == "mirror" {
		if len(pos) == 0 || !mirrorActions[pos[0]] {
			return o, usageError("mirror needs one of: setup, refresh, status")
		}
		o.command += " " + pos[0]
		pos = pos[1:]
	}
	if o.command == "channel" && len(pos) > 0 {
		if pos[0] != "set" {
			return o, usageError("channel takes no argument, or: channel set stable|main (got %q)", pos[0])
		}
		if len(pos) < 2 {
			return o, usageError("channel set needs the channel: stable or main")
		}
		if !settableChannels[pos[1]] {
			return o, usageError("channel %q is not offered: channel set takes stable or main", pos[1])
		}
		o.command, o.setTo = "channel set", pos[1]
		pos = pos[2:]
	}
	if len(pos) > 0 {
		return o, usageError("unexpected argument %q", strings.Join(pos, " "))
	}
	if o.check {
		if o.command != "run" && o.command != "check" {
			return o, usageError("--check cannot be combined with %s", o.command)
		}
		o.command = "check"
	}
	if o.set["channel"] && o.command != "run" && o.command != "check" && o.command != "repair" {
		return o, usageError("--channel applies to run, repair and check only, not %s", o.command)
	}
	if o.set["allow-elevated"] && o.command != "run" && o.command != "check" && o.command != "repair" && o.command != "maintain" {
		return o, usageError("--allow-elevated applies to run, repair, maintain and check only, not %s", o.command)
	}
	if o.command == "maintain" && o.set["force"] {
		return o, usageError("--force does not apply to maintain (it never checks for an update, so there is nothing to force)")
	}
	if o.set["allow-rollback"] && o.command != "run" && o.command != "check" && o.command != "repair" {
		return o, usageError("--allow-rollback applies to run, repair and check only, not %s", o.command)
	}
	if o.set["target"] && o.command != "run" && o.command != "check" && o.command != "repair" {
		return o, usageError("--target applies to run, repair and check only, not %s", o.command)
	}
	if o.set["target"] && !config.TargetRe.MatchString(o.target) {
		return o, usageError("--target must be a release tag like v1.0.7 (got %q)", o.target)
	}
	if o.set["delay"] && o.delay <= 0 {
		return o, usageError("--delay must be greater than 0")
	}
	return o, nil
}

const helpText = `hermes-safe-update %s: update a Hermes source-checkout install safely.

Usage:
  hermes-safe-update [flags] [command]

Commands:
  run (default)        check, wait for idle sessions, close Hermes, update,
                       verify, migrate desktop settings, reopen Hermes. When the
                       last update did not finish, it is finished even with no
                       new commits; when Hermes is up to date, an interactive
                       run offers R to repair, and M for maintenance only
                       when an offline hook is configured or a session database
                       can be compacted
  repair               run the update steps again although no new commits are
                       waiting (dependencies, builds, gateway restart), with the
                       usual Y question; the same as pressing R on the
                       up-to-date screen. When the last update did not finish
                       it is finished first (with the finish wording); with new
                       commits this is an ordinary update
  check                look-only pre-flight: closes and updates nothing, but may
                       fetch commits into the git data, like git fetch (same
                       as --check)
  maintain             maintenance without an update: wait for idle sessions,
                       close Hermes, ask about the session-database compaction
                       (attended, as in an update), run your offline hooks
                       (hooks: when: offline) with the gateway stopped and
                       nothing holding state.db, restart the gateway(s) that
                       ran, reopen Hermes. No update check (works on a current
                       Hermes and during the stable hold), no hermes update, no
                       update marker. Works with --unattended (no question;
                       for a scheduled task). Holds its own run lock (a second
                       Safe Update run stops until it is done). Does not run
                       while an unfinished update is waiting (run repair
                       first). Ends without closing Hermes when there is
                       nothing to do. Exit 1 when an offline hook failed or
                       was skipped (a process still held state.db, no verified
                       copy), a process or a gateway had state.db open while a
                       hook ran, or the gateway did not come back
  migrate-settings     back up, then migrate desktop settings to the current
                       origin (--dry-run shows the plan, --origin URL overrides)
  backup-settings      back up the desktop settings now
  revert-settings      restore a settings backup (--backup ID, default newest)
  list-backups         list settings backups
  mirror setup|refresh|status
                       optional local git mirror that speeds up updates
                       (setup: --path DIR)
  channel              show which Hermes update channel this install uses and what
                       Safe Update does with it (no network); update.channel in
                       safe-update.yaml decides whether Safe Update follows Hermes
  channel set stable|main
                       switch the channel through Hermes' own
                       "hermes update --set-channel"; asks first when the next
                       update would move Hermes back to an older release
                       (--yes skips the question). Updates nothing by itself
  version              print the version

Flags:
  --config FILE        safe-update.yaml to use (default: <hermes home>/safe-update.yaml)
  --yes                skip the final "Press Y" confirmation (never skips the
                       busy-session check; for channel set: confirm a switch
                       that would move Hermes back to an older release). Like
                       --unattended it finishes an unfinished update once
  --unattended         never ask; wait for idle sessions (max 30 min), then go.
                       Finishes an update that did not finish, once: a later
                       run that finds it again leaves it alone and says so
  --accept-untested    macOS/Linux: accept the untested-platform warning; remembered
                       in safe-update.json, so it is asked (or passed) only once
  --plain              plain text output (also HERMES_SAFE_UPDATE_PLAIN=1 or
                       TERM=dumb; NO_COLOR keeps the layout and only drops the
                       colours)
  --log-level LEVEL    debug | info | warn | error
  --check              same as the check command
  --delay N            seconds the final confirmation waits (default 600)
  --no-relaunch        do not reopen the desktop app afterwards
  --force              run even when no update is available (repair does the same
                       with the repair wording)
  --no-elevate         Windows only: never show a UAC prompt (log the admin command
                       instead); no effect on macOS/Linux
  --allow-elevated     Windows only: run, repair, maintain, check: go on although this terminal is
                       elevated (administrator). Without it, run stops before
                       closing anything: an elevated update leaves files in
                       Hermes' tools folder that a normal account cannot update
  --channel CHANNEL    run, repair, check: which Hermes update channel to follow for this
                       run: follow (default; whatever Hermes uses for this
                       install), stable (latest release) or main (every commit);
                       beats update.channel in safe-update.yaml
  --allow-rollback     run, repair, check: update.older_release: ask for this run. On
                       the stable channel Safe Update by default stays on a build
                       that is newer than the latest release (it never moves Hermes
                       back); with this flag it offers the move back, as before.
                       With --target / update.target it also allows a pin that is
                       older than the installed release (asked first; an
                       unattended run and check still refuse)
  --target vX.Y.Z      run, repair, check: update to exactly this Hermes release
                       or change nothing (beats update.target). Never goes
                       newer; a target older than the install is refused
                       unless --allow-rollback. With --plain, redirected or in
                       the log, check and a pinned run print
                       "Target: vX.Y.Z OK|NOT REACHABLE|ROLLBACK ONLY (...), set by ..."

Exit codes:
  0  done (updated and verified, check finished, or already up to date)
  1  the update needs attention (also: a pinned release not confirmed after
     the update), or an unexpected error; also a run that asks
     nobody and left an unfinished update alone because an earlier run already
     tried it or Safe Update's own log could not be read (its card says so);
     maintain: an offline hook failed, timed out or was skipped, or the gateway
     did not come back
  2  no way to run Hermes was found (no hermes launcher, and for run and check
     no managed Python route either)
  3  cancelled (Ctrl+C, a declined question or no key before the timeout):
     before anything changed Hermes is left running; after Hermes was closed
     the run puts everything back first and its card says what may have changed
  4  pre-flight stop (another update or Safe Update run in progress, or holding
     the checkout lock; maintain: the last update did not finish,
     low disk, update check failed, running elevated, tools folder entries
     your account cannot open, missing ARM64 build tools when
     preflight.arm64_toolchain is stop, a run that would roll Hermes back, a
     pinned release this run would not install;
     channel set: refused or failed)
  5  not a source-checkout install (packaged app, MSIX, Docker, Nix): use the
     in-app updater or your package manager
  6  refused because the Hermes desktop app is running (settings commands)
  64 bad command line or invalid configuration

Windows is the tested platform. macOS and Linux builds are untested.
Launcher shims (README, Shims): .cmd on Windows; .sh with a .desktop entry
(Linux) or a .command file (macOS).
`
