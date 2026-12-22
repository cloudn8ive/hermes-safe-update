# Platforms, Hermes versions and limitations

<sub>[README](../README.md) · [Install](install.md) · [What a run does](running.md) · [Channels and pinning](channels.md) · [Maintenance and hooks](maintenance.md) · [Plugins, skills, tools](extras.md) · [Desktop settings](settings-migration.md) · [Configuration](configuration.md) · **Platforms and limits** · [Exit codes and FAQ](troubleshooting.md) · [Comparison](comparison.md)</sub>

Where the tool runs, what has really been run and what only in tests, and what
it cannot do.

**On this page**

- [Platforms](#platforms)
  - [What has run on Windows 10](#what-has-run-on-windows-10)
  - [macOS and Linux](#macos-and-linux)
- [Supported Hermes versions](#supported-hermes-versions)
- [Supported installs](#supported-installs)
- [Known limitations](#known-limitations)

## Platforms

| OS | Architectures | Status |
|---|---|---|
| Windows 10 | amd64 | unit-tested, and [many real updates](#what-has-run-on-windows-10) |
| Windows 11 | amd64 | expected to work; not yet tested |
| Windows 10 / 11 | arm64 | builds; not run on arm64 hardware |
| macOS | arm64, amd64 | **untested, proceed at your own risk** |
| Linux | amd64, arm64 | **untested, proceed at your own risk** |

### What has run on Windows 10

- Many real interactive updates have run and verified on Windows 10 22H2 amd64 with v0.1.x to v0.5.0 release builds and v0.7.0 to v0.9.1 development builds (what ran for real with the current release, and which newer paths have only run against fakes and fixtures, is in its release notes), and one real unattended update (started by a scheduled task); the Start-menu and Ctrl+K launches were tried.
- The settings migration was run in a sandbox on a copy of a real desktop settings store and in an automated test on synthetic data, both with the real Electron.
- The first real update (v0.1.0 development build) failed at the settings step because that Hermes range removed renderer-server.ts; this was fixed (file:// detection, backup when detection fails).
- Since the fix, one real update has migrated a real settings store from the old `http://127.0.0.1` origin to `file://` (with a backup), and every later real update found nothing left to migrate. No other real migration scenario has been run.
- The Hermes versions those real runs used are not recorded in this repository (see
  [Supported Hermes versions](#supported-hermes-versions)).
- Of what is new in 0.10.0, one pinned `repair` and one retried release check have run for real; the token file, `maintain`, `offline` hooks and a pinned move to another version are tested with fakes only

### macOS and Linux

All targets compile (cross-compiled and vetted). The unit tests run in CI on
Windows, macOS and Linux on pushes to `main` and on pull requests
([ci.yml](../.github/workflows/ci.yml)), and the Linux test binaries were also
run once on a real Linux kernel (WSL2) during development.

> [!WARNING]
> Nobody has run a real Hermes
> update with it on macOS or Linux; on those systems the code paths are tested
> with fakes only.

There it prints a warning and, before a command that closes, updates or
writes something (`run`, `repair`, `mirror setup`, `channel set`, the settings commands), asks you to
confirm once. Your answer (Y, or `--accept-untested`) is remembered in
`safe-update.json`, so later runs, scheduled ones included, do not ask again;
`--unattended` needs `--accept-untested` the first time.

The look-only
commands (`--check`, `channel`, `list-backups`, `migrate-settings --dry-run`) and the
scheduled `mirror refresh` and `mirror status` never ask.

Reports from
testers are welcome.

## Supported Hermes versions

Safe Update needs a **managed source checkout** of Hermes (see
[Supported installs](#supported-installs)). It reads Hermes' own output, so the
wording Hermes prints matters. The wordings it recognises are listed in
`internal/hermes/contracts.go`, each with tests. That list was read from
Hermes 0.23.x sources; nothing in this repository says it was re-read against
1.0.x.

| Hermes | What the repository covers | Real-run status |
|---|---|---|
| 1.0.x (newest at the time of writing: v1.0.8) | Tests with a fake Hermes that use v1.0.7 and v1.0.8 as example version numbers (config and newer-tools tests). | Unit/contract tests with recorded Hermes output. One real run with the 0.10.0 release build: `--target v1.0.8 repair` on Windows 10 22H2 amd64 with Hermes v1.0.8 already installed (finished and verified, pin confirmed). A move from one Hermes version to another has not been run with 0.10.0. |
| 0.23.0 to 0.23.6 | The mirrored compaction probe is trusted for exactly these versions. | Fixture tests. One real update on Hermes 0.23.5 asked Hermes' own compaction check and got "no work" (CHANGELOG, Known limits). |
| newer than 0.23.6 (including 1.0.x) | Only Hermes' own answer to "does compaction help" counts. If Hermes gives none, the mirrored probe is not trusted and the compaction question is asked ("could not tell whether compaction helps"). | Fixture tests only for this compaction answer; the one real 1.0.x run is in the first row. |
| 0.22.x | The notes in these docs on per-profile gateway folding and Hermes' known false "fleet version" warning were written for 0.22. | Fixture tests only; no real run is recorded in this repository. |
| 0.21.6 and 0.21.7 | Release channels; these builds call an older release "available", so Safe Update asks git. | Fixture tests only; no real run is recorded in this repository. |
| older than 0.21.6 | No channels: always follows main. Compaction is never offered before 0.23. | Fixture tests only; no real run is recorded in this repository. |

"Fixture tests" are automated tests that feed Safe Update text copied or
adapted from Hermes' output, with a fake Hermes. They do not run a real
Hermes.

> [!NOTE]
> Tested with fakes only, until a real run says otherwise: a pinned move to
> another version (`update.target`, `--target`), the GitHub token (including
> handing the file token to `hermes update --check`), the retry of the second
> release check in a pinned run, `offline` hooks, `maintain`, the repair offer
> (`R`) and finishing an unfinished update.

## Supported installs

Only a **managed source checkout** is updated: `%LOCALAPPDATA%\hermes\hermes-agent`
on Windows, `~/.hermes/hermes-agent` on macOS and Linux (override with
`paths.hermes_home` / `paths.checkout`).

A packaged install (macOS `Hermes.app`, Windows MSIX, Docker, Nix) is
recognised and left alone. The tool prints which updater to use and exits
with code 5.

Anything else that has no checkout at that place (an AppImage,
a deb or rpm, a checkout in another folder) is not recognised by name: the
tool says it found no source checkout there and suggests updating Hermes the
way it was installed, or setting `paths.checkout`; it also exits with code 5
and changes nothing.

These detections are code plus unit tests on every
platform; what has been run for real is stated in the
[Platforms](#platforms) table.

## Known limitations

- `offline` hooks and `maintain` have run only against fakes and automated
  tests, never against a real Hermes.

  Nothing keeps Hermes' own launchers (the
  desktop app, a gateway supervisor that does not read the
  [run lock](maintenance.md#the-run-lock)) from starting a gateway while a hook runs; Safe
  Update only reports it afterwards.

  The open-file check of the session
  databases exists on Windows only; macOS and Linux rely on the process list.

  A hook's whole process tree is stopped on a timeout or Ctrl+C, but not if
  Safe Update itself is killed (no Job Object, on purpose: a hook cut off in the
  middle of a database rewrite is not safer than one that finishes; the next
  run starts nothing while it still has `state.db` open).

  Several gateways (one per
  profile) are counted after a restart and a shortfall is reported, but on
  macOS and Linux the others are not started for you.
- A pinned move to another version and the GitHub token file (including
  handing it to `hermes update --check`) have only been tested with
  fakes, never against a real Hermes. See [Supported Hermes
  versions](#supported-hermes-versions).
- Time estimates learn from your own past updates. The first few updates, and
  especially updates that change Node packages, can take longer than the
  estimate says. When the tool has fewer than 3 earlier runs like the current
  one, it adds "(rough: ...)" to the estimate.
- Hermes v0.22 folds several per-profile gateways into one on its first
  update. Safe Update verifies only the gateway of the main Hermes home
  (`gateway_state.json` in the root folder), not one per profile.
- An MSIX or Store build of the Hermes desktop app that runs next to a source
  checkout is not closed by Safe Update, so close it yourself before an update.
- Finishing an unfinished update and the repair offer (`R`) have not been
  run against a real Hermes or after a real crash; only automated tests with
  fakes cover them. They run the ordinary `hermes update`; whether that
  rebuilds a desktop app that was left half-packaged depends on Hermes (see
  [An update that did not
  finish](running.md#an-update-that-did-not-finish-and-repair)).
- The unfinished-update check reads the last 20 update records of Hermes and the
  last 512 KB of Safe Update's log (plus the end of the rotated log). An
  unfinished update that is older than that, or whose log has been cleared, is
  not seen.

---

Previous: [Configuration](configuration.md) · Next: [Exit codes and FAQ](troubleshooting.md)
