# hermes-safe-update

A small command-line program that updates [Hermes Agent](https://github.com/NousResearch/hermes-agent)
on your machine without cutting off work that is still running.

`hermes update` replaces the code under a running app, and the desktop app
has to be closed for that. Hermes pauses the gateways it owns, but it does not
wait for a session that no gateway owns (one running in the desktop app, for
example), so a task in the middle of running can be lost.
hermes-safe-update waits until your sessions are idle, closes the
desktop app politely, runs `hermes update`, checks that the new version
really came up, carries your desktop settings over to the address the app
uses now if an update moved them (a workaround for settings lost on a few
Hermes builds on 2026-10-01; see
[below](#your-desktop-settings-disappeared-after-updating)), and opens Hermes again.

It is one `.exe` with no installer and nothing to compile. It is not
affiliated with Nous Research (see [NOTICE](NOTICE)).

> **What's new in 0.10.0** (the full list is in the
> [CHANGELOG](CHANGELOG.md))
>
> - **Pin a release:** with `update.target: vX.Y.Z` or `--target vX.Y.Z` a run
>   goes ahead only if that is the release Hermes would install. It cannot
>   install an old tag. See [Pin a release](#pin-a-release).
> - **GitHub token file:** `github.token_file` gives Safe Update's own GitHub
>   calls a token (after `GITHUB_TOKEN` and `GH_TOKEN`) and hands it to Hermes'
>   `update --check` only. See [GitHub token](#github-token-optional).
> - **Pre-flight retry:** a release check that fails on a GitHub timeout or
>   connect error is asked once more after 20 seconds. See
>   [below](#pre-flight-release-check-retried-once).
> - **Per-tool pin marking:** the "Newer tools" row says for each tool whether
>   Hermes pins it. See [Plugins, skills and tools](#plugins-skills-and-tools-extras).
> - **`maintain` and `offline` hooks:** close Hermes and run your database
>   maintenance without an update, by default with a verified copy of every
>   session database first. See [Maintenance without an update](#maintenance-without-an-update-maintain).
> - Hermes' own answer decides whether a session database needs compaction;
>   plugin, skill and gateway rows are more accurate; the run lock is sturdier
>   (CHANGELOG, Changed and Fixed).
> - **Config note:** a `safe-update.yaml` that uses `when: offline` is rejected
>   by an older hermes-safe-update.
> - **Run for real so far:** one pinned `repair` on Windows 10 with Hermes
>   v1.0.8, and one release check that GitHub stalled and the retry recovered.
>   Not yet: a version change with this release, the token file, `maintain` and
>   `offline` hooks (see [Supported Hermes versions](#supported-hermes-versions)).

## Why use this instead of `hermes update`

Plain `hermes update` is enough for many installs. Hermes v1.0.8 already
takes a snapshot of its small state files before it updates, pauses and
restarts its gateways, holds a lock against two updates at once, stashes your
local edits, has stable and main channels, rolls the code back when the update
breaks it, finishes an unfinished update on the next launch, applies plugin
updates and switches off plugins that no longer fit, finds a GitHub token
itself (`GITHUB_TOKEN`, `GH_TOKEN`, `gh auth token`), retries its channel-archive
reads and package downloads during a real update, and has `--check` and
`--plan`. Safe Update
calls it and does not replace any of that.

What Safe Update adds around it:

- It **waits for idle sessions** (it reads every profile's `state.db`
  read-only) before it closes anything, and closes the desktop app politely
  first. It stops with nothing changed if sessions stay busy.
- It **refuses to start** in an administrator terminal (Windows), when Hermes'
  `tools\` folder has entries your account cannot open, with too little free
  disk, or from inside a Hermes chat.
- It keeps its **own verified copy of any session database over 1 GiB**
  (Hermes' quick snapshot skips those), and of every session database before
  `offline` hooks run, and can offer Hermes' own compaction.
- It can **pin a release** (`--target`) and **holds on stable** when your build
  is newer than the latest release, instead of moving back.
- It **checks that the new version really came up**, restarts a gateway that
  still runs old code (once; a gateway that stays on old code makes the run
  end with exit 1), and ends with a summary card and exit codes a scheduled
  task can use.
- It carries the **per-window desktop settings** (last route, scroll positions
  and the like) over after an update moved them (Hermes v1.0.8 already keeps
  its shared preferences, such as theme and sidebar, outside the per-address
  storage), runs your
  **hooks** and `maintain`, and can keep a **local mirror** of the repository.

What it does not do: it cannot roll the code back (Hermes does), it manages no
fleet of agents (Hermes' `--plan` does), and it only works on a managed source
checkout.

## How it differs from `hermes update`

Hermes column: Hermes Agent v1.0.8, read on 2026-12-21. Safe Update column:
this version (0.10.0), as the code and docs here describe it. The full 34-row
table, with sources and the rows that could not be verified, is in
[docs/comparison.md](docs/comparison.md).

| Capability | `hermes update` (v1.0.8) | hermes-safe-update |
|---|---|---|
| Busy sessions | Drains gateway-owned sessions without interrupting live work on a timer; its own wait is bounded, and `--force` stops gateways at once. Does not wait for sessions no gateway owns. | When a Hermes process is running, waits while any profile's `state.db` shows an open session active in the last 3 minutes (gives up after 30 minutes, then exit 3, nothing changed). An unreadable database counts as busy. |
| Desktop app | The CLI update does not close it. On Windows it refuses while the desktop backend holds the Python environment. | Asks the app to close, waits 30 seconds, then force-closes. Reopens it afterwards. |
| Session database over 1 GiB | The quick snapshot skips any file over 1 GiB; a full backup (`--backup`) includes it. | Shows the sizes of databases over 1 GiB, keeps its own verified copy of each (`statedb.backup`, needs 10 GB free); with `offline` hooks it copies every session database first. Offers Hermes' `sessions optimize-storage`. |
| Administrator terminal (Windows) | Not refused; repairs the home folder permissions afterwards. | Refuses (exit 4) unless `--allow-elevated`. Also stops on `tools\` entries your account cannot open. |
| Free disk | Checked in the Windows ZIP fallback; no general check found on the git path (not fully verified). | Stops below 5 GB free (`tunables.min_free_gb`). |
| Pin to a release | No `--target`. A release channel installs the newest release. | `update.target` / `--target`: proceeds only if Hermes would install exactly the pin, never newer. Cannot install an older tag. |
| Checkout newer than the stable release | Without a chosen channel it only moves forward. With stable chosen explicitly it moves back without asking. | Default `update.older_release: wait`: stays on your build (exit 0). `ask` asks first; unattended never moves back. |
| Gateway after the update | Compares each live gateway's code with the checkout, prints a stale one, exit 0. | Also restarts that one gateway once and checks again; a gateway still on old code ends the run with exit 1. Starts a gateway that was up before and is down. |
| Code rollback | Automatic when validation fails (`git reset --hard`); downgrade guard. | None. Going back is by hand. |
| Unfinished update | Finishes the owed steps on the next `hermes` launch or `hermes update`. | Detects it from Hermes' records, its own log and a marker; finishes it once when unattended; `repair` command. |
| Plugins | Applies catalog updates automatically (default); switches off plugins that no longer fit and retries. | Asks per plugin, leaves `--ref`-pinned plugins alone, compares plugin settings before and after, offers `hermes plugins enable`. |
| Desktop settings moved by an update | No address-to-address copy. Shared preferences (theme, sidebar, keybinds) live in a machine-level file, so they do not depend on the address; per-window state (last route, scroll, drafts) stays per address. | Backs up and copies the per-window keys to the address the app uses now; `revert-settings`. |
| Hooks and maintenance | No update-lifecycle hooks (Hermes' plugin and shell hooks exist, but none fire around `hermes update`). | `pre-close`, `offline`, `post-update`, `post-relaunch` hooks; `maintain` runs the offline hooks without an update. |
| GitHub token | `GITHUB_TOKEN`, `GH_TOKEN`, `gh auth token`, then anonymous. | `GITHUB_TOKEN`, `GH_TOKEN`, then `github.token_file`. It does not run `gh auth token`. |
| Network retry | A real update retries channel-archive reads and package downloads (up to 4 attempts). The stable release lookup and `--check` make one attempt. | Retries the pre-flight `hermes update --check` once after 20 seconds on a GitHub timeout or connect error, on a release channel only. It is the only retry on that path. |
| Exit codes | 0, 1, 2 (refused install), 130. | 0 ok, 1 needs attention, 2 launcher not found, 3 cancelled before any change, 4 pre-flight stop, 5 not a source checkout, 6 settings command refused, 64 usage; with a summary card (see [Exit codes](#exit-codes)). |

Hermes does better on code rollback, multi-agent fleets (`--plan`, per-agent
receipts) and on supporting more install types.

What has run for real: the interactive flow on Windows 10 amd64 (many updates),
one scheduled unattended update, one pinned `repair` and one release check
recovered by the retry. Tested with fakes only: a pinned move to another
version, the token file, the retry of the second check in a pinned run,
`offline` hooks, `maintain`, the repair offer (`R`), finishing an unfinished
update, and everything on macOS and Linux. The table
in [docs/comparison.md](docs/comparison.md#what-has-run-for-real) lists each
feature.

## Demo

https://github.com/user-attachments/assets/d2798695-e279-455a-ae3e-eb5af340a5ae

A 77-second narrated walk through a full update (press play above; the same
video is in the repository as [`docs/demo.mp4`](docs/demo.mp4)). It replays
the program's own recorded screen output from its end-to-end
tests, sped up: nothing was installed or closed, and every name, path and
session id in it is made up.

## Platforms

| OS | Architectures | Status |
|---|---|---|
| Windows 10 | amd64 | unit-tested. Many real interactive updates have run and verified on Windows 10 22H2 amd64 with v0.1.x to v0.5.0 release builds and v0.7.0 to v0.9.1 development builds (what ran for real with the current release, and which newer paths have only run against fakes and fixtures, is in its release notes), and one real unattended update (started by a scheduled task); the Start-menu and Ctrl+K launches were tried. The settings migration was run in a sandbox on a copy of a real desktop settings store and in an automated test on synthetic data, both with the real Electron. The first real update (v0.1.0 development build) failed at the settings step because that Hermes range removed renderer-server.ts; this was fixed (file:// detection, backup when detection fails). Since the fix, one real update has migrated a real settings store from the old `http://127.0.0.1` origin to `file://` (with a backup), and every later real update found nothing left to migrate. No other real migration scenario has been run. The Hermes versions those real runs used are not recorded in this repository (see [Supported Hermes versions](#supported-hermes-versions)). Of what is new in 0.10.0, one pinned `repair` and one retried release check have run for real; the token file, `maintain`, `offline` hooks and a pinned move to another version are tested with fakes only |
| Windows 11 | amd64 | expected to work; not yet tested |
| Windows 10 / 11 | arm64 | builds; not run on arm64 hardware |
| macOS | arm64, amd64 | **untested, proceed at your own risk** |
| Linux | amd64, arm64 | **untested, proceed at your own risk** |

All targets compile (cross-compiled and vetted). The unit tests run in CI on
Windows, macOS and Linux on pushes to `main` and on pull requests
([ci.yml](.github/workflows/ci.yml)), and the Linux test binaries were also
run once on a real Linux kernel (WSL2) during development. Nobody has run a real Hermes
update with it on macOS or Linux; on those systems the code paths are tested
with fakes only.
There it prints a warning and, before a command that closes, updates or
writes something (`run`, `repair`, `mirror setup`, `channel set`, the settings commands), asks you to
confirm once. Your answer (Y, or `--accept-untested`) is remembered in
`safe-update.json`, so later runs, scheduled ones included, do not ask again;
`--unattended` needs `--accept-untested` the first time. The look-only
commands (`--check`, `channel`, `list-backups`, `migrate-settings --dry-run`) and the
scheduled `mirror refresh` and `mirror status` never ask. Reports from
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
| 0.22.x | The notes in this README on per-profile gateway folding and Hermes' known false "fleet version" warning were written for 0.22. | Fixture tests only; no real run is recorded in this repository. |
| 0.21.6 and 0.21.7 | Release channels; these builds call an older release "available", so Safe Update asks git. | Fixture tests only; no real run is recorded in this repository. |
| older than 0.21.6 | No channels: always follows main. Compaction is never offered before 0.23. | Fixture tests only; no real run is recorded in this repository. |

"Fixture tests" are automated tests that feed Safe Update text copied or
adapted from Hermes' output, with a fake Hermes. They do not run a real
Hermes.

Tested with fakes only, until a real run says otherwise: a pinned move to
another version (`update.target`, `--target`), the GitHub token (including
handing the file token to `hermes update --check`), the retry of the second
release check in a pinned run, `offline` hooks, `maintain`, the repair offer
(`R`) and finishing an unfinished update.

## Your desktop settings disappeared after updating?

(Install the tool first: see [Install](#install). The command below is part of it.)

For about twelve hours on 2026-10-01 (Hermes `main` commits 587e673e2a to
03477e9ae2), the desktop app loaded its page from a tiny local web server at
`http://127.0.0.1:47891` instead of from a local file (`file://`). The desktop
app keeps its interface preferences (last route, scroll positions, which tool
panels are open and so on) in the web engine's local storage, and local
storage is kept separately for each address. On that build the app looked at
the new address, found nothing there, and started as if freshly installed.

Hermes reverted that change the same day
([#130852](https://github.com/NousResearch/hermes-agent/pull/130852); the
report, [#130635](https://github.com/NousResearch/hermes-agent/issues/130635),
was closed). The app loads from `file://` again and reads back the settings
saved before that build. Hermes' note on the closed report says that settings
changed while on that build do not carry over. hermes-safe-update offers a
workaround for that gap: after every verified update it copies the settings
from the address the previous build used to the one the app uses now. If you
never ran such a build, or changed nothing on it, there is nothing to copy and
the step is skipped. If you ran one and your recent settings are gone, close
the Hermes desktop app and run:

```
hermes-safe-update migrate-settings
```

It takes a backup first, works on a copy, checks the result, and only then
swaps it in. To see the plan without changing anything, add `--dry-run`. To
undo it:

```
hermes-safe-update list-backups
hermes-safe-update revert-settings
```

Merge rules and report format: [docs/settings-migration.md](docs/settings-migration.md).
`migrate-settings`, `backup-settings` and `revert-settings` refuse to run
while the desktop app is open (exit code 6). `list-backups` and
`migrate-settings --dry-run` do not.

## Install

1. Download the file for your system from the Releases page:
   `hermes-safe-update-windows-amd64.exe` (most PCs) or
   `hermes-safe-update-windows-arm64.exe`, plus `SHA256SUMS`. `SHA256SUMS`
   also covers the optional shims in step 4.
2. Check the download. In PowerShell:
   ```
   Get-FileHash .\hermes-safe-update-windows-amd64.exe -Algorithm SHA256
   ```
   `Get-FileHash` prints the hash in capitals; `SHA256SUMS` is lowercase, so
   compare ignoring case. Each line of `SHA256SUMS` reads `<hash>  <file name>`:
   compare the line with the name of the file you downloaded.
3. Rename it to `hermes-safe-update.exe` and put it in a folder of its own:
   `%LOCALAPPDATA%\Programs\hermes-safe-update\` (create it if needed). Not
   in `%LOCALAPPDATA%\hermes\bin`: that folder belongs to Hermes, and a Hermes
   reinstall or repair might clear it.
4. Optional: download `hermes-safe-update.cmd` and `hermes-update-check.cmd`
   from the Releases page (their hashes are in `SHA256SUMS`) and put them in
   the same folder (see [Shims](#shims)).

The binaries are **not code-signed**. Windows SmartScreen may show "Windows
protected your PC" the first time. Check the hash above, then choose "More
info" and "Run anyway", or right-click the file, open Properties and tick
"Unblock". Do not turn SmartScreen off for this.

### Optional: put it on PATH

You only need this if you want to type `hermes-safe-update` in any terminal.
The shims and the `.\hermes-safe-update.exe` form in Quick start work without it.

- By hand: Settings, search for "Edit environment variables for your
  account", select `Path`, Edit, New, paste
  `%LOCALAPPDATA%\Programs\hermes-safe-update`, OK.
- Or in PowerShell. This adds the folder to your user `Path` once, keeps
  what is already there and does not run twice over:
  ```
  $d="$env:LOCALAPPDATA\Programs\hermes-safe-update"; $k=[Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment',$true); $p=@($k.GetValue('Path','','DoNotExpandEnvironmentNames') -split ';' | ? {$_}); if (($p | % {$_.TrimEnd('\')}) -notcontains $d) { $k.SetValue('Path',(($p+$d) -join ';'),'ExpandString') }; $k.Close()
  ```
  Open a new terminal afterwards; open ones keep the old `Path`.

### macOS and Linux

These builds are **untested**. If you try one, please tell us how it went
through the [platform test report](../../issues/new?template=platform_test_report.yml);
success and failure reports both help.

1. Download `hermes-safe-update-<os>-<arch>` and `SHA256SUMS`, then check it:
   `sha256sum -c --ignore-missing SHA256SUMS` (macOS: `shasum -a 256 -c
   --ignore-missing SHA256SUMS`).
2. `chmod +x hermes-safe-update-<os>-<arch>`, then move it to a folder on your
   `PATH`, for example `~/.local/bin/hermes-safe-update`.
3. macOS blocks the first run of a downloaded, unsigned program. Clear the
   quarantine flag with `xattr -d com.apple.quarantine <file>` (or approve it
   in System Settings, Privacy & Security).
4. Before a command that closes or updates something it warns and asks you
   to confirm, once (see [Platforms](#platforms)).
5. Optional: download the shell shims `hermes-safe-update.sh` and
   `hermes-update-check.sh`, plus `hermes-safe-update.desktop` (Linux) or the
   two `.command` files (macOS), and put them in `~/.local/bin` next to the
   binary. They give you a menu entry or a Finder double-click (see
   [Shims](#shims)). `SHA256SUMS` covers them too.

To build it yourself you need Go 1.26 or newer:
`scripts/build-all.sh v0.1.0` (git-bash, macOS, Linux) or
`powershell -File scripts\build-all.ps1 -Version v0.1.0`. Output and
`SHA256SUMS` go to `dist/`. A version you pass is used exactly as given (that
is how releases are built, byte for byte the same everywhere). Without one,
or with `dev`, a local build gets a version worked out from the repository,
see [Which version am I running?](#which-version-am-i-running).

## Quick start

Run it from a normal terminal or a shortcut, never from a terminal inside
the Hermes desktop app. An update closes that app, so the tool refuses to
start one from there (exit code 4). An administrator terminal is refused the
same way on Windows (`--allow-elevated` goes on anyway; see
[What a run does](#what-a-run-does)). `--check` is safe anywhere.

In PowerShell, from the install folder (no PATH needed):

```
cd $env:LOCALAPPDATA\Programs\hermes-safe-update
.\hermes-safe-update.exe --check       # look only: leaves Hermes as it is (may fetch commits, like git fetch)
.\hermes-safe-update.exe               # update, asking before anything is closed
.\hermes-safe-update.exe --unattended  # for a scheduled task: never asks
.\hermes-safe-update.exe repair        # run the update steps again although Hermes is up to date (asks first)
.\hermes-safe-update.exe maintain      # no update: close Hermes, run your offline hooks, reopen (asks first)
.\hermes-safe-update.exe channel       # which Hermes update channel (stable or main) this install uses
```

On macOS and Linux, in a terminal (the binary is on your `PATH`, see
[macOS and Linux](#macos-and-linux)):

```
hermes-safe-update --check             # look only; never asks the untested-platform question
hermes-safe-update                     # update; asks once that you accept the untested platform
hermes-safe-update --unattended --accept-untested   # for cron, launchd or systemd (see FAQ)
hermes-safe-update repair              # run the update steps again although Hermes is up to date; asks first, same untested question as the update
hermes-safe-update maintain            # no update: close Hermes, run your offline hooks, reopen; asks first, same untested question as the update
hermes-safe-update channel             # which Hermes update channel this install uses; never asks
```

Or double-click the shims (`hermes-update-check.cmd` is the `--check` run;
macOS and Linux have `.command` and `.sh` equivalents, see [Shims](#shims)). If
the folder is on PATH, drop the `.\` and the `.exe`:

```
hermes-safe-update --check
hermes-safe-update
```

`--check` runs the pre-flight checks and tells you whether an update is
available, what is running and which sessions are active. It never closes Hermes or changes
it. HEAD, the branch, the index and the working tree of the checkout stay
exactly as they are. What it does write is like `git fetch`: it may refresh
the local mirror (if you set one up) and fetch the new commits and `v*` tags
into the checkout's git data, which makes the check accurate and the later
update faster. It also writes its own log and timing history.

The first line of every run, `--check` included, names the tool and its
version: `Hermes Safe Update · v0.1.2` (`Hermes Update Check · v0.1.2` for
`--check`), in a real console window and in plain text alike. The same
version is in `hermes-safe-update --version` and on the `start` line of
`safe-update.log`.

A normal run shows a progress footer in a real console window. In a pipe, a
scheduled task, or with `--plain` (also `TERM=dumb`,
`HERMES_SAFE_UPDATE_PLAIN=1`) it prints plain text instead. `NO_COLOR` keeps
the footer and only drops the colours.

An unattended run still waits for idle sessions (up to 30 minutes by
default). If sessions are still busy after that, it ends with exit code 3
and nothing has been changed. An unattended run also finishes an update that
did not finish, without asking (once; see
[An update that did not finish, and repair](#an-update-that-did-not-finish-and-repair)).

When Hermes is up to date, an interactive run does not exit at once: at a
real console it offers `R` to repair for up to 10 minutes (any other key
ends it, exit 0), and, when you configured an `offline` hook or a session
database can be compacted, `M` for [maintenance only](#maintenance-without-an-update-maintain).
That offer is never made with `--unattended`, `--yes`,
`--force` or `--check`, or when output or keyboard is redirected.

## What a run does

1. **Install check.** If this is not a managed source checkout (see below),
   it says which updater to use and stops (exit 5).
2. **Pre-flight.** Everything here only reads, and a stop is exit 4 with
   nothing closed. On Windows it checks: is this an administrator terminal?
   Is another update running (the update marker, and Hermes' checkout lock,
   which a killed update's leftover child can keep held)? Can your account
   open the entries in Hermes' `tools\` folder (an elevated install leaves
   some it cannot)? Then: is there enough free disk (5 GB by default)? Is the
   checkout dirty? Then it asks whether an update
   exists. On the main channel: a local mirror first if you set one up, then
   the GitHub API, then `hermes update --check --branch main`. On a release
   channel (stable): Hermes' own `hermes update --check`, which names the
   release. It predicts whether Python or Node dependencies will be
   reinstalled, so the time estimate is closer. On Windows ARM64 with Python
   dependencies about to be rebuilt it also looks for the build tools Hermes
   will otherwise try to install (a warning by default). Which channel it
   uses is explained in [Update channel](#update-channel-stable-or-main). The
   new stops, their settings and how to fix each one are in
   [docs/how-it-works.md](docs/how-it-works.md) and
   [docs/configuration.md](docs/configuration.md#preflight). It also looks
   (read-only, never a stop) for an update that did not finish; see
   [below](#an-update-that-did-not-finish-and-repair). If Hermes is up to
   date and nothing is unfinished, an interactive run offers `R` to repair
   before it ends (see the same section).
3. **Look for running processes**: desktop app, gateway, backends, kernels.
4. **Wait.** If anything is about to be stopped, it reads every profile's
   `state.db` (read-only) for sessions active in the last 3 minutes. While
   any are active it waits. You can press `A` to abort or `F` to go ahead
   anyway. Then it asks for a final `Y` (10 minutes, then it aborts;
   `--delay N` changes that). When the run is special the question says so:
   the last update did not finish, or this is a repair. After `R` at the
   repair offer there is no second `Y`. If you answer more than a minute after the
   prompt, it checks the sessions once more before closing: if a chat has
   become busy it goes back to waiting for idle and asks again. Whatever the
   mode (also after `F`, with `--yes` or `--unattended`, after a long wait
   for idle sessions), Hermes' checkout lock is looked at again right before
   closing when the last look is more than a minute old: if an update has
   started meanwhile (the lock is held) the run stops with exit 4, nothing
   closed.
5. **Close.** The desktop app gets a normal close request and 30 seconds to
   save its state. Only then is it force-closed, and the log says why it
   probably did not close (an open dialog, for example). Leftover backends
   and kernels are stopped.
   If you configured `offline` hooks, they run now, after the optional
   database compaction and before `hermes update`. Safe Update stops the
   gateway the way the compaction does and then **checks** that nothing it can
   see holds the session databases: no desktop app, backend, kernel or
   gateway process of this install, no live gateway pid in
   `gateway_state.json` that it does not recognise, and, on Windows, no other
   process that has `state.db`, `state.db-wal` or `state.db-shm` open. If
   the process list cannot be read, the gateway cannot be stopped, or
   something holds the files, the hooks are **skipped** (one warning, an
   attention row per hook) and the update goes on. That check is not a
   guarantee: a `hermes chat`, a dashboard or a backup tool that Safe Update
   does not know is only found by its open files, which macOS and Linux
   cannot tell, so **a hook must do its own check** that nothing else holds
   the database (and must never pass `--force` to `hermes sessions optimize`,
   which refuses on its own while the store is held). Unless you set
   `statedb.backup: off`, Safe Update also makes a verified copy of every
   session database (any size) after Hermes is closed and the gateway is
   stopped, right before the hooks: the rollback point for what they change.
   A copy made earlier in the run (before the compaction question, or for
   the update) does not count, because it would lack everything written
   while the run waited and closed Hermes. After the hooks Safe Update looks
   again for a process or gateway that has the database open; one that
   appeared while a hook ran is an attention row (the hook ran with a holder
   present). They also run on a repair or when finishing an
   unfinished update, with or without `--unattended`, and never in `check`.
   For maintenance on an up-to-date Hermes without a `hermes update` use
   [`maintain`](#maintenance-without-an-update-maintain). See [Hooks](#hooks).
6. **Update.** It runs `hermes update --yes --keep-stash` with a hard time
   limit (90 minutes): with `--branch main` on the main channel, with
   `--channel stable` when `update.channel` is `stable`, and with no channel
   flag when it follows a release channel that Hermes chose (Hermes then
   applies its own). If Hermes' own gateway pause fails before changing
   anything, it stops the gateway and retries once.
7. **Verify.** If a gateway was running before the update, it must report
   the new commit and be running (it is started again if it is not, unless
   Hermes left it stopped on purpose). If it is running but still on the
   old code, only that gateway is restarted (once, then checked again; other
   profiles' gateways are not touched, and the start runs even while they
   are up). If it does not come back, the `Stale gateway` row says so and the run
   ends with `RESULT: PROBLEM` (exit 1). If none
   was running, none is required and none is started. Hermes' own
   desktop-build check must pass. Hermes' known false "fleet
   version" warning does not turn a good update into a failure. (Hermes
   v0.22 reports it as a follow-up with exit code 0; the summary then shows
   it as a "Not finished" row.) An exit code 1 that only means Hermes could
   not confirm its own relaunch of the gateway also counts as OK, but only
   when Safe Update sees that gateway running the new code and nothing else
   failed; the summary then shows a `Gateway check` row. If the update
   was interrupted before this step and a gateway that ran before is down,
   the end of the run starts it again, and so does this step, except after a
   hold by Hermes or a half-finished update (`Gateway rescue` row). After the update the
   `hermes` launcher is looked up again, because the update can replace it
   (`Launcher` row). Details: [docs/how-it-works.md](docs/how-it-works.md#verification).
8. **Settings.** Back up and migrate the desktop settings if the address
   changed (see above). Hermes is closed at this point.
9. **Hooks, only after a verified update:** your `post-update` hooks run
   while Hermes is still closed (not when Hermes itself held the build and
   nothing was updated; the `post-relaunch` hooks still run then, because
   Hermes was closed and reopened).
10. **Reopen** the desktop app if it was running (setting
    `desktop.relaunch`: `always` also reopens it when you had already closed
    it before starting the update, `never` leaves it closed; see
    [docs/configuration.md](docs/configuration.md)), then run your
    `post-relaunch` hooks.
11. **Housekeeping, only after a verified update:** remove old dependency
    sets, refresh the cua-driver if the update asked for it. A failure in
    a hook or here is a warning; it never turns a verified update into a
    failed one.
12. Print a summary card and exit. The card has a `Channel` row (which
    channel the run used and why). After a verified update it also says,
    in one line each, if `main` moved while the update ran (`Newer`; on a
    release channel: if a newer release was published), and why the desktop
    app was not reopened (`Hermes app`). Rows that report what Safe Update
    did about the gateway or the launcher (`Gateway check`, `Stale gateway`,
    `Gateway rescue`, `Double launch`, `Launcher`) are notes; the check behind
    them is not: a gateway that is still not on the new code after the one
    restart makes the result `PROBLEM` (exit 1). A run that finishes an unfinished
    update or repairs says so in its headline ("Unfinished update finished and
    verified", "Repair finished and verified") and its `Version` row reads
    "unchanged; no new commits".

**Pre-flight stops, in short** (all exit 4, nothing closed. `check` shows
the same stops and also exits 4 on a held lock or a `tools\` entry you cannot
open; an administrator terminal is only a warning there):

- *Administrator terminal* (Windows): an elevated update leaves files in
  Hermes' `tools\` folder that your normal account cannot update later.
  Open a normal terminal, or pass `--allow-elevated`.
- *Checkout lock held*: Hermes locks its checkout for as long as an update
  runs, and a killed update's leftover child can keep it. The message names
  who holds it. Safe Update only tries the lock and never stops a process.
- *`tools\` entries your account cannot open*: the message prints the
  `takeown` / `icacls` commands that repair them, and names the way to go on
  anyway: `preflight.acl_check: "warn"` in `safe-update.yaml` (the update
  is then expected to fail on those entries). A refused entry is opened a
  second time after a moment, so a refusal that clears by itself does not
  stop the run. `preflight.acl_check` (`stop`, the default, `warn` or `off`).
- *Missing ARM64 build tools* (Windows ARM64): a warning unless
  `preflight.arm64_toolchain` is `stop`; `off` skips it.

The lock, elevation and access tests are Windows only; on macOS and Linux
they do nothing (the log says "checkout lock: not probed" and "elevation
check unavailable"; the access walk finds nothing). What has run for real: the lock test against byte-range
locks held by other processes (a helper process, and Python's own
`msvcrt.locking` when Python is on the PATH); the access test against a
temporary folder with a deny-read permission, and read-only on a healthy
Hermes install (nothing found); the elevation test only checks that its
answer agrees with the token of the test process. Not run for real: an
elevated `run`, entries left behind by a real elevated install, the lock
test against a real running `hermes update`, the ARM64 lookup on an ARM64
machine, the Scheduled Task fallback of the gateway start, and an exit-1
update from an older Hermes; those paths are covered by automated tests with
fakes and synthetic Hermes output only.

The stages in more detail: [docs/how-it-works.md](docs/how-it-works.md).

## An update that did not finish, and repair

A crash, a power loss or a killed terminal can stop `hermes update` halfway,
for example while the desktop app is being packaged. The next run then finds
no new commit and, before v0.5.0, said "up to date" and left it at that.
Now Safe Update looks first. It counts the last update as unfinished when any
one of these is true:

- Hermes' newest update record (`logs\update_receipts\update_*.json`, in the
  root Hermes home also when Safe Update works in a profile's home) says the
  update was still running although the process that ran it is gone, or says
  it was interrupted. A Hermes without these records gives no signal.
- Safe Update's own log shows an earlier run that got as far as `hermes
  update` and never wrote its final `done` line, and no update that ran to
  its end began after it (if you then ran `hermes update` by hand and it
  worked, nothing is owed).
- A leftover update marker names a process that is gone.

All of this is read-only. Anything it cannot read counts as "unknown" and
changes nothing. A `last update` row says what was found and when ("did not
finish (stopped during building the apps at yesterday 8:56 PM)"). Then:

- **No new commits:** the run goes on through the usual steps with the same
  `hermes update` command. As far as Hermes' code shows, that redoes what an
  update still owes (stash restore, dependencies, builds, gateway restart)
  without fetching. The final question says "The last update did not finish
  (...). Hermes will close to finish it ... Press Y to finish it now".
- **New commits:** a normal update, with one added sentence in the question.
- **`--unattended` or `--yes`:** finishes it without asking, once per
  unfinished update. If an earlier attempt already failed, or if Safe Update's
  own log cannot be read (so it cannot tell), a run that asks nobody leaves it
  alone: it ends with exit 1 ("needs attention", so a scheduled task shows
  it) and a card "The last update did not finish, and it was not retried:
  nothing was changed" that names the reason and says how to finish it (run
  Safe Update from the Start menu or a terminal), not with "Hermes is up to
  date". It also writes a WARN line to the log, which stays at every
  `logging.level`. An attempt that got as far as `hermes update` counts as made: the
  next run reports the then current state. An interactive run asks again and
  says the earlier attempt failed.
- **`--check`:** shows the `last update` row in the pre-flight (and `Last
  update` in the summary card) and closes nothing.

If the finishing run's `hermes update` fails, no gateway is started on the
tree the crash left, also when new commits were waiting; the summary says why
and names `hermes update`.

If the desktop app still does not verify after such a run, a `Desktop
rebuild` row names `hermes desktop --force-build`, Hermes' own full rebuild
(several minutes). Safe Update never runs it.

**Repair.** When Hermes is up to date and nothing is unfinished, an
interactive run (output and keyboard both a console; not `--unattended`,
`--yes`, `--force` or `--check`) offers one window of 10 minutes: "Press R to
repair this install: Hermes closes and the update steps run again
(dependencies, builds, gateway restart) ... Any other key ends the run
without repairing". The plugin, skill and tool questions of the next section
come first, so the offer is the last thing asked (it can no longer be
followed by an update). Only `R` goes on, and it replaces the final `Y`; the
wait for busy sessions, the checkout-lock look and the pre-flight stops still
apply, and the plugin settings are read again right before the repair's
`hermes update`, so a plugin you just updated is the baseline of the guard.
Any other key, Ctrl+C or the timeout ends the run as before: the "up to date"
card, exit 0. The offer is skipped when the run already knows it would stop (low disk,
inside a Hermes chat, missing ARM64 build tools with `preflight.arm64_toolchain:
stop`: the run ends as "up to date", exit 0, and a line says why; in the default
`warn` mode the offer is made, the toolchain is not mentioned on a run that
repairs nothing, and the warning comes once after the `R`).
`hermes-safe-update repair` is the same without
waiting for the up-to-date screen: it goes ahead with no new commits, asks
the usual `Y` and takes `--yes` and `--unattended` like any run. `--force`
still runs without new commits too, with the ordinary wording.

Of all this, only the `repair` command has run against a real Hermes (once,
pinned to the installed v1.0.8). The rest is covered by automated tests with
fakes and has not run after a real crash.

## Maintenance without an update (`maintain`)

`hermes-safe-update maintain` is for the work your `offline` hooks do (archive
old sessions, `hermes sessions optimize`) when there is nothing to update: it
costs a close and a reopen of Hermes, not a full `hermes update`. It also
works while Safe Update is waiting for a stable release (the stable hold), and
with `--unattended` for a scheduled task. `M` on the interactive "Hermes is up
to date" screen starts the same run (offered next to `R` when an `offline`
hook is configured or a session database can be compacted).

What it does, in order:

1. Install check and the read-only pre-flight checks (another update running,
   the checkout lock, administrator terminal, free disk are looked at as in
   an update). There is **no update check**, so no "up to date" verdict, no
   stable hold, no `--force`, no `--channel`. Started from inside a Hermes
   chat it stops (exit 4), as an update does.
2. Nothing to do (no `offline` hook, and no session database that can be
   compacted in this run, or you declined the compaction question): it says
   so and ends, exit 0, without closing Hermes. An unfinished update stops it
   instead (exit 4, "run `hermes-safe-update repair` first"): maintenance on
   a half-updated tree would restart the gateway on it.
3. The same wait for idle sessions and the same `Y` as an update (`--yes` and
   `--unattended` skip the `Y`, never the wait).
4. The compaction question, when a session database is over 1 GiB (attended
   only, as in an update); a Y compacts after Hermes is closed.
5. Close: the desktop app, leftover backends and kernels. **No update marker
   is written**, so a run that is killed here does not make the next run look
   like an unfinished update. The `pre-close` hooks do not run. Safe Update
   takes its own [run lock](#the-run-lock) here.
6. The compaction, then the `offline` hooks with the checks of step 5 of
   [What a run does](#what-a-run-does) (gateway stopped, nothing holds the
   databases, a verified copy first). A hook sees `HERMES_SAFE_UPDATE_STAGE=offline`,
   `HERMES_SAFE_UPDATE_RESULT=unknown` and `HERMES_SAFE_UPDATE_MODE=maintain`.
7. The gateway(s) that ran before are started again and counted. On Windows
   `gateway start --all` brings back every profile's gateway; on macOS and
   Linux a plain `gateway start` brings back one, and the card says
   "N of the M gateway processes that were stopped run again; start the
   others, one per profile, with: hermes -p <profile> gateway start" (not run
   on a real Mac or Linux box).
8. Hermes is reopened as `desktop.relaunch` says (`auto`: if it was running;
   `always`: also if it was closed, only when the maintenance had no problem and
   not unattended; `never`; `--no-relaunch` beats all). The `post-update` and
   `post-relaunch` hooks do **not** run: they react to an update.
9. Its own card, "Maintenance done." or "Maintenance needs attention", with a
   row per hook (`name (offline)`), the gateway line and the time.

Exit code: **0** when every step did what it was for. **1** when an `offline`
hook failed, timed out or was skipped (a process still held `state.db`, no
verified copy could be made, the gateway could not be stopped), when a
process or gateway had `state.db` open while a hook ran (found by the look
after the hooks, also when the hook itself exited 0), when a
compaction you asked for did not run, or when the gateway did not come back:
the hooks are the whole job here, so unlike an update a problem is not just a
warning (a scheduled task shows it). Ctrl+C is exit 3 and does not claim that
nothing changed: a hook may have been cut off part-way; Hermes and the gateway
are reopened and restarted.

### The run lock

Every run that closes Hermes (an update, a repair, `maintain`) holds its own
lock file, `.hermes-safe-update-run` in the Hermes home, from right before the
close until the desktop app and the gateway are back. It is not Hermes'
`.hermes-update-in-progress` marker (Hermes would treat a maintenance as an
update). It holds the pid and start time of the run, its kind (`run`,
`repair` or `maintain`), how many gateway processes it stopped and whether the
desktop app is to be reopened.

- **A second Safe Update run** (a scheduled `maintain` or update that starts
  while another runs) stops with exit 4: "another Safe Update run is in
  progress". It closes and stops nothing.
- **A killed `maintain`** (Task Scheduler's time limit, a crash, a closed
  console) leaves the lock behind with its process gone. The next run that is
  not a `check` starts the gateway(s) it had stopped and reopens the desktop
  app, tells you so, and removes the lock. It does not read this as an
  unfinished update. A hook of the killed maintenance may still be running
  (a hook has its own console): while a process you did not start has
  `state.db` open (seen only while no Hermes process runs), or the last update
  did not finish, nothing is started, the card says so, the lock stays, and
  the next run that finds nothing holding `state.db`, or the run that closes
  Hermes (at its end), puts it back. What already runs counts as paid. The
  lock of an update or repair that was killed is handled the same way, by any
  run that is not a `check`, an up-to-date one too (unless the last update is
  unfinished: then nothing is started on that tree until it is finished); the
  update marker and the unfinished-update logic take over the rest. A debt
  that stays unpayable for more than a week is given up with a warning.
- **A lock that cannot be used** (the folder is read-only, a dead lock cannot be
  deleted) stops the run with exit 4 before anything is closed; the message
  names the lock file and says to delete it if no run is going. A lock whose
  process is gone, whose pid is now a process your account cannot open
  (Windows) or a different process, or, for a lock with no `ct:` line, that
  was started before the last boot, is dead on its own; it is never waited on
  forever. A Safe Update run under another account (or as SYSTEM) cannot be
  opened by yours and is judged dead.
- **A script that restarts the gateway** (a watchdog, a scheduled task) should
  leave it alone while the lock's pid is alive, as it does for the update
  marker: Safe Update stops the gateway on purpose for the offline hooks,
  and a forced stop leaves `gateway_state.json` at `running`, which such a
  script reads as a crash. Read the first line of `.hermes-safe-update-run`
  as a pid (digits only, 1 to 4294967295; anything else, or a `ct:` line that
  is not a plain number, means a malformed lock: ignore the file); if that
  process is alive and can be opened, and, when the file has a `ct:` line, was
  created at that time (unix seconds, give or take 2 s), skip the restart; if
  it is gone, ignore the file. A lock without a `ct:` line that was started
  more than 2 s before the computer last booted is dead too (the boot rule
  applies only without `ct:`, which proves the process by itself). Hermes' own
  launchers (the desktop app, `hermes gateway ensure`) do not read the lock.
  The gateway watchdog does not check what holds `state.db` before it starts a
  gateway (Safe Update does, before a debt start).
- **What the lock cannot prevent** is caught after the fact: the offline hooks
  run one at a time and Safe Update looks at the processes and the database
  files again after each of them. A gateway or process that appeared while a
  hook ran is reported, and the hooks after it do not start (each gets a
  "skipped" row).
  Also a Windows scheduled task for the gateway that is set to restart on
  failure can bring a gateway back while a hook runs if its launcher script
  reports the forced stop as a failure; the check after the hook shows it.

Scheduled maintenance (Windows Task Scheduler; the gateway runs in the
background, so run it when you are not using Hermes):

```
schtasks /Create /TN "Hermes maintenance" /SC WEEKLY /D SUN /ST 03:30 ^
  /TR "\"%LOCALAPPDATA%\Programs\hermes-safe-update\hermes-safe-update.exe\" maintain --unattended --plain"
```

## Update channel (stable or main)

Hermes v0.21.6 and later update from one of two channels:

- **stable**: only published, tested releases. Fewer updates. If you never
  chose a channel in Hermes, a checkout that is already ahead of the latest
  release waits for the next one. If you picked stable yourself (or Safe
  Update's `stable` setting does it over a main record or a fork), Hermes'
  own update would move the checkout back to that release. Safe Update does
  not: by default it waits ("Waiting for stable") until a stable release
  includes your build; the stable hold above and the rollback guard below
  (`update.older_release: ask`) describe the two behaviours.
- **main**: every change the day it lands. The newest fixes, more risk.

Hermes keeps the choice per install: Settings → About in the desktop app, or
`hermes update --set-channel`. An install that was never set uses stable
(Hermes v0.21.7 and later) if the checkout comes from the official GitHub
repository and main if it comes from a fork or a mirror. A Hermes older than
v0.21.6 has no channels and always follows main.

**Safe Update follows Hermes' choice by default.** Before v0.3.0 it passed
`--branch main` on every run, which put a stable user on main without telling
them. Now `update.channel` in `safe-update.yaml` decides
([details](docs/configuration.md#update)):

| `update.channel` | What a run does |
|---|---|
| `follow` (default) | Reads Hermes' channel (offline, nothing written). On **main**, or on a Hermes without channels, the run is exactly as before: `--branch main`, the mirror and GitHub comparison. On **stable**, Hermes' own `hermes update --check` decides whether a release is waiting. |
| `stable` | Always the latest release (`--channel stable`). A Hermes without release channels stops in the pre-flight with the reason (exit 4), before anything is closed. |
| `main` | Always `--branch main`, whatever Hermes is set to. Works on every Hermes version. |

`--channel follow|stable|main` on `run` or `check` overrides it for one run.
If you use stable in Hermes, Safe Update now stays on stable. If you want
main whatever Hermes says, set `update.channel: main`.

**A build that is newer than the latest release.** On the stable channel,
Hermes moves a checkout *back* to the latest release, with no question, when
that release is older than the checkout (and a stable record is stored in
Hermes). Safe Update never does that by default (`update.older_release: wait`).
When the latest stable release is older than your build, diverged from it, or
cannot be proven to contain it (a shallow clone, git or GitHub not answering),
a run stays on your build and ends like an up-to-date one, exit 0, with
"Waiting for stable: this build (v0.22.4+230.g36f7966) is 230 commits newer
than stable v0.22.4; Safe Update stays on it until a stable release includes
it." When a stable release contains your build, the run updates to it as
usual. While it waits, Safe Update runs nothing that would pass the stable
update to Hermes: `repair`, `--force` and finishing an unfinished update are
refused (exit 4, nothing changed) and name the one-run way on main
(`--channel main`; this also updates Hermes to the newest main commits). To be asked before moving back to the older release
instead, set `update.older_release: ask` (or pass `--allow-rollback` for one
run). `hermes-safe-update channel` shows which of the two applies.

**Look and switch.** `hermes-safe-update channel` prints the channel Hermes
uses for this install, what `update.channel` is set to and what the next run
will do. It needs no network and never asks the untested-platform question.
`hermes-safe-update channel set stable` (or `main`) switches through Hermes'
own `hermes update --set-channel`; the desktop's Settings → About switch does
the same. Safe Update never edits Hermes' configuration itself, and a run
never changes the channel. A switch updates nothing by itself; the next
update uses the new channel. If `safe-update.yaml` forces a channel, the
command says that Safe Update keeps using it. Exit codes: 0 done (or already
set), 3 you answered no, 4 refused (a Hermes that cannot switch, Hermes
refused, or a question that cannot be asked), 64 for any other name than
`stable` or `main`.

**Rollback guard (`update.older_release: ask`, or `--allow-rollback` for one
run).** On stable, your checkout can be *newer* than the selected
release (for example after switching from main to stable). Updating would
then move Hermes **back** to that release, and Hermes does
not ask. By default Safe Update waits instead (see above); with `ask` it stops
before it closes anything: an attended run asks
for an explicit `Y` that names both versions (`--yes` does not skip this
question; any other key, or no answer, exits 4 with nothing changed). An
`--unattended` run never rolls back: exit 4, and the message names the
command to do it by hand. Safe Update does not rely on Hermes' wording for
this (Hermes v0.21.6 and v0.21.7 call an older release "available"): it asks
git whether the release commit is an ancestor of the checkout. If that commit
is not in the checkout, a full clone cannot have it as an ancestor and the
update goes forward; a shallow clone cannot prove that, so the run asks (or,
unattended, stops) with a message saying the move back cannot be ruled out.
`channel set stable` warns the same way, before it
writes anything; it runs a read-only release check first and asks for a `Y`
(`--yes` goes ahead; without a terminal it refuses). If that check cannot run
(offline), it says so and still asks.

### Pin a release

Set `update.target: v1.0.7` in `safe-update.yaml`, or pass `--target v1.0.7`
for one run (the flag wins). Hermes' own `hermes update` cannot install a
chosen tag: on a release channel it always installs the newest release. So a
pinned run goes on only when the release Hermes would install *is* the pin,
and otherwise stops before it closes anything (exit 4, nothing changed). It
never goes newer than the pin. If the pin is already installed and a newer
release is out, the run ends like an up-to-date one (exit 0) and the card says
`Pinned v1.0.7; v1.0.8 available, not applied`. A pin older than the
installed build is refused unless you also pass `--allow-rollback` (then the
rollback guard above asks; `--unattended` and `check` still refuse). An
unknown or not-yet-published tag is refused. A pin needs a release channel.

If Hermes waits for the next release, or Safe Update waits for stable because
the release is not confirmed to contain your build, and the pin is not
installed, the run would not install it: exit 4, nothing changed.

With `--plain`, with redirected output, and in the log, `check` and a pinned run
print a line a script can gate on:
`Target: v1.0.7 OK (Hermes' stable release is v1.0.7)`,
`Target: v1.0.7 NOT REACHABLE (<why>)`, or, for a pin older than the install
with `--allow-rollback`, `Target: v1.0.7 ROLLBACK ONLY (<why>)`. The line ends
with where the pin came from (`, set by --target` or
`, set by update.target in safe-update.yaml`), so gate on the exact prefix and
exit code 0 together: together they mean the pin is installed, or a run would
install it. A run that stops early (for example a held update marker, or a
Hermes without release channels) may print no `Target:` line, and a failed
re-check right before the update adds a second one, so always check the exit
code.

Because Hermes always installs the newest release, a pinned run asks Hermes
once more right before `hermes update`; a release that appeared during the
run (the wait for sessions can be long) stops the update there: exit 4,
`hermes update` not run, gateway and apps brought back. If GitHub stalls, this
check is retried once like the pre-flight one; if it still gives no answer, the
run stops the same way and the card says the pinned release could not be
confirmed (run it again). After the update the
installed version is compared with the pin, and a Hermes that still went
newer gives a red Target row and exit 1 (Safe Update cannot install a tag, so
going back is a manual step). If the version is below the pin or cannot be read
after the update, the card says the pin is not confirmed and the exit is 1. A pinned run needs the installed version
(`hermes --version`); if it cannot be read, the run is refused. All stops and
what to do about each: [Exit codes](#exit-codes).

One pinned run has been done against a real Hermes: a `repair` of v1.0.8 pinned
to v1.0.8. `check` refused a pin to v1.0.7 there, as intended. A pinned move to
another version has only been tested with fakes.

#### Pinning in a script or a scheduled task

Run the look-only check first, update only when the `Target:` line says `OK`
and the exit code is 0, then run the update with the same pin. All of Safe
Update's screen output goes to stderr, so capture both streams. (If the pin is
already installed and a newer release is out, the check line reads `OK
(installed; ... not applied)` and the update step then ends as up to date,
exit 0.)

Windows, `pin-update.cmd`:

```
@echo off
setlocal
set "HSU=%LOCALAPPDATA%\Programs\hermes-safe-update\hermes-safe-update.exe"
set "PIN=v1.0.7"
set "OUT=%TEMP%\hsu-check.txt"

"%HSU%" --check --target %PIN% --plain > "%OUT%" 2>&1
set "RC=%errorlevel%"
if not "%RC%"=="0" (type "%OUT%" & exit /b %RC%)
findstr /B /C:"Target: %PIN% OK" "%OUT%" >nul
if errorlevel 1 (type "%OUT%" & echo Pin %PIN% is not reachable; not updating. & exit /b 4)

"%HSU%" --target %PIN% --unattended --no-elevate --plain
exit /b %errorlevel%
```

macOS and Linux, `pin-update.sh` (give the unattended run `--accept-untested`
the first time; see the FAQ):

```
#!/usr/bin/env bash
PIN="v1.0.7"
OUT="$(mktemp)"; trap 'rm -f "$OUT"' EXIT

hermes-safe-update --check --target "$PIN" --plain >"$OUT" 2>&1
rc=$?
if [ "$rc" -ne 0 ] || ! awk -v p="Target: $PIN OK" 'index($0,p)==1{f=1} END{exit !f}' "$OUT"; then
  cat "$OUT" >&2
  echo "Pin $PIN is not reachable (exit $rc); not updating." >&2
  exit 4
fi
exec hermes-safe-update --target "$PIN" --unattended --plain
```

Both scripts exit with the tool's own code from the update step; see
[Exit codes](#exit-codes). Neither has been run against a real Hermes yet.

### Pre-flight release check retried once

On a release channel, Safe Update asks Hermes `hermes update --check` which
release it would install. When that fails because GitHub did not answer in
time or could not be reached (a `git ls-remote` timeout, "Failed to connect
to github.com", "Could not resolve host: github.com", "Connection to
api.github.com failed"), Safe Update waits 20 seconds and asks Hermes once
more before it stops with exit 4 ("update check failed"). Both attempts are in
the log. Any other failure, a GitHub rate-limit answer included, is not
retried. The check on the main channel is not retried either.

Hermes v1.0.8 retries its channel-archive reads and package downloads
during a real `hermes update` (up to 4 attempts). Its stable release lookup
and `hermes update --check` make a single attempt, so this retry is the only
one on that path. It has recovered one real GitHub timeout, in a `check`; the
same retry of the second check in a pinned run has only been tested with fakes.

### GitHub token (optional)

A token is never required. Without one, GitHub allows 60 API requests an hour
per IP address; a token raises that to 5,000. No scopes are needed for public
data.

Hermes v1.0.8 already finds a token for its own GitHub lookups (`GITHUB_TOKEN`,
`GH_TOKEN`, then `gh auth token`). Safe Update's own GitHub API calls (release
lookup, compare, main's tip, the mirror's calls) look for a token in this
order: the `GITHUB_TOKEN` environment variable, `GH_TOKEN`, then the file
named by `github.token_file` in `safe-update.yaml` (trimmed; an empty file, a
file larger than 4 KB or one with spaces inside is ignored with a log note;
the log warns once if other users of the PC can read it). It does not run
`gh auth token`. The file is the new part: it is for people who keep a token
in a file and not in the environment.

The log records the source (`token: env GITHUB_TOKEN`, `token: file <path>`,
`token: none`) and the HTTP status of a failed call (401/403, rate limit with
its reset time), never the token. A token GitHub rejects (401) gives one
warning and the run continues without it. A token from `github.token_file`
is also handed to Hermes' own `hermes update --check` (as `GITHUB_TOKEN` in
that command's environment only; never argv, hooks, other children or the
log). The log then says
``token: file <path> (also given to Hermes' own `update --check` as GITHUB_TOKEN; not to `hermes update`)``.
It is not given to `hermes update` itself: that command restarts
gateways, which would keep the token in their environment. Tokens set in your
environment pass through to `hermes update` and gateways as usual; the token
file never does. Without a token in your environment, `hermes update` looks up
its release with a token in Hermes' own `.env`, or `gh auth token`, else
anonymous, and can hit GitHub's 60 requests an hour. If so it exits with "No
update was applied": nothing changed, and Safe Update reports it. The token
file has only been tested with fakes.

## Safety rules

- It never closes Hermes over running work. A session database it cannot
  read counts as busy, never as idle.
- Nothing in Hermes or its settings is changed before you confirm (`Y`, or `R`
  at the repair offer). (The tool
  may refresh its local mirror and fetch commits into the checkout from it,
  and it writes its own log and timing files.) An abort before that leaves
  Hermes running and no marker behind.
- The update-in-progress marker is claimed only after Hermes has closed, and
  released at the end only if this process owns it.
- Closing is graceful first. Force comes after a timeout, and the tool
  refuses to kill its own process, its parents, or any tree it runs in.
- `hermes update` runs without `--gateway`, and the checkout's `origin` is
  never rewritten. A run only reads Hermes' channel; the one command that
  changes it is the explicit `channel set`, and it asks Hermes to do it. Its environment is your own, except that `HERMES_HOME` is
  removed (for every command the tool starts, and it is not used to find the
  Hermes folder either, on any OS: use `paths.hermes_home`) and
  `PYTHONIOENCODING=utf-8`
  is added.
- Safe Update opens `state.db` only read-only (`mode=ro`). Its own copy (`statedb.backup`) is a new file under `backups\safe-update-statedb`, and the optional compaction is Hermes' own `hermes sessions optimize-storage`, which does write the database. Desktop settings are changed on
  a copy that is verified before it is swapped in, with a backup and
  automatic rollback.
- A step whose result the tool cannot confirm does not count as success: the
  update is verified against the gateway's reported commit, not against
  wording in Hermes' output. (The one exit code 1 that is accepted, Hermes'
  own unconfirmed gateway relaunch, needs Safe Update's own gateway check to
  pass on top of the wording.) Only the dependency cleanup warns when its
  output is not recognised ("Hermes output changed"). The update check,
  gate probe, verification and progress display do not warn about unexpected
  wording; they fall back to the slower path, show less detail, or report
  the result as unknown.
- No telemetry. The network is used only for the update check and the
  optional mirror. See [SECURITY.md](SECURITY.md).

## Supported installs

Only a **managed source checkout** is updated: `%LOCALAPPDATA%\hermes\hermes-agent`
on Windows, `~/.hermes/hermes-agent` on macOS and Linux (override with
`paths.hermes_home` / `paths.checkout`).

A packaged install (macOS `Hermes.app`, Windows MSIX, Docker, Nix) is
recognised and left alone. The tool prints which updater to use and exits
with code 5. Anything else that has no checkout at that place (an AppImage,
a deb or rpm, a checkout in another folder) is not recognised by name: the
tool says it found no source checkout there and suggests updating Hermes the
way it was installed, or setting `paths.checkout`; it also exits with code 5
and changes nothing. These detections are code plus unit tests on every
platform; what has been run for real is stated in the
[Platforms](#platforms) table.

## Plugins, skills and tools (extras)

On the stable channel Hermes itself updates rarely, but things that do not
depend on the Hermes version keep moving. After the Hermes verdict of every
run (up to date, waiting for stable, `check`, and after a verified update)
Safe Update looks at them side by side, through Hermes' own check commands,
writing nothing itself and without touching Hermes' checkout (Hermes may
refresh its own caches while it answers):

- **Plugins**: catalog and git plugins with an update. An attended run asks
  for each plugin (y/N, default no; your memory provider is named and goes
  last) and then runs `hermes plugins update <name>`. Hermes applies that
  all or nothing, so the usual failure is "refused, nothing changed" (a plugin
  that adds dependencies or capabilities needs a terminal: run it yourself).
  Safe Update writes no file around it; afterwards it only checks that the
  plugin is still enabled and `memory.provider` unchanged, and says what to
  run if not. A plugin update cannot switch a plugin off; `hermes update` can
  (a dependency rebuild that no longer builds a plugin did once, and cleared
  `memory.provider`). So Safe Update reads the plugin settings before the
  Hermes update and compares them after it: if Hermes switched a plugin off,
  the card and a WARN say so, and an attended run asks once to put it back
  with Hermes' own `hermes plugins enable <name>` (then `hermes config set
  memory.provider <name>` if the provider was cleared). It never edits
  `config.yaml`. `--unattended`, `--yes` and `check` only report and name
  the commands. Nothing is applied when this run's Hermes was not verified.
- **Skills**: hub skills with an update, applied with `hermes skills update`
  after a Y.
- **Pinned plugins**: a plugin installed with `hermes plugins install <name>
  --ref <sha>` is never asked about or updated. Hermes' named `plugins update`
  would move it off the commit you chose, and the check does not say it is
  held, so Safe Update reads Hermes' install record (read-only) and shows
  `notes-demo pinned to 89abcdef (not updated; hermes plugins update notes-demo
  moves it off the pin)`. A plugin whose record cannot be read is skipped with
  a note, not updated. This includes a git-installed plugin that has no entry
  in the install record: its pin state is unknown, so Safe Update leaves it
  alone (more cautious than Hermes itself).
- **After a Hermes update** (v0.23.0 and later): Hermes ends `hermes update` with
  "N plugin update(s) from the new catalog". Safe Update hides those two lines
  and adds them to the Plugins row; the questions still come from its own
  check, so nothing is asked twice, and a name only Hermes listed is shown with
  the command. With `extras.plugins: off` the row carries the notice and the
  command. Hermes compares installed plugins with the catalog copy in its own
  checkout, which can pin an older commit than the live catalog; a name the
  plugin check in the same run found current against the live catalog is shown
  as "found it current ... nothing to do", not as an update to apply. After a
  repair (the check ran before the repair started) the note is added to the
  check's Plugins row.
- **Tools**: faults `hermes pm doctor` finds (for example `git: files changed
  since install`), with the fix named only where Hermes has a command for it;
  `check` also lists newer tool versions, per tool, from Hermes' `pm/lock.json`:
  a tool at Hermes' pin reads "pinned by Hermes <version> (they update with a
  Hermes release)", a tool Hermes does not pin reads "not pinned (can be
  updated now)", and a tool in the lock at another version reads "not at
  Hermes' pin". Without a readable lock file the row makes no pin claim. Tools
  are never updated here.
- **Stale stable**: on a release channel, a row when the latest stable
  release is older than `extras.stale_days` (14) or when security-looking
  commits are waiting on main, with the one-time way out
  (`hermes-safe-update --channel main`). Nothing happens by itself.

On an attended up-to-date run the order is: verdict, the read-only probes,
one question per plugin, the skills question, and only then the repair offer.
The rows (Plugins, Skills, Tools, ...) are shown once, in the end card; the
log keeps the stage line and the card line. A Hermes command that stops at a
`[y/N]` question nobody can answer (a capability consent, for example) is cut
after 60 seconds of silence and the row names the command to run in a
terminal (15 minutes stays the hard cap). Ctrl+C during a plugin or skills
step prints at once that the step is being finished and for how long at most.

| Setting | Default | Values |
|---|---|---|
| `extras.plugins` | `ask` | `ask`, `report`, `off` |
| `extras.skills` | `ask` | `ask`, `report`, `off` |
| `extras.tools` | `report` | `report`, `off` |
| `extras.stale_days` | `14` | days; `0` = no row |

Details: [docs/configuration.md](docs/configuration.md#extras).

## Big session databases (state.db over 1 GiB)

`hermes update` leaves a `state.db` over 1 GiB out of its pre-update snapshot.
Safe Update shows the sizes in every run (`check` included), offers Hermes'
own `sessions optimize-storage` compaction on an attended run (Hermes 0.23 or
newer only; after Hermes is closed, with the gateway stopped, before the
update; it never fails the update), and keeps its own verified copy of any
database that is still over the limit, attended or not. The compaction is
offered only for a database where Hermes has work to do (an older search-index
layout, an interrupted optimize, leftover tables); one already on the compact
layout is not asked about and the gateway is not stopped. Whether Hermes has
work is decided by Hermes' own `fts_optimize_available()`, asked with Hermes'
own Python on a throwaway copy of Safe Update's verified copy (never the live
database), so a new Hermes release needs no change here; `check` makes no copy
and says the question is settled during the update. Only when Hermes' own
check gives no answer does Safe Update fall back to a read-only mirror of that
function, which is trusted for Hermes 0.23.0 to 0.23.6.

| Setting | Default | Values |
|---|---|---|
| `statedb.compact` | `ask` | `ask`, `off` |
| `statedb.backup` | `on` | `on`, `off` |
| `statedb.min_free_gb` | `10` | GB that stay free after a copy or compaction |

Details: [docs/configuration.md](docs/configuration.md#statedb).

## Configuration

Everything is optional. Copy [safe-update.example.yaml](safe-update.example.yaml)
to `%LOCALAPPDATA%\hermes\safe-update.yaml` (macOS and Linux:
`~/.hermes/safe-update.yaml`), or pass `--config FILE`, and keep only the
keys you change. A misspelled key is an error that names the line, so a typo
never silently does nothing. Every key is explained in
[docs/configuration.md](docs/configuration.md).

## Hooks

A hook is your own command, run at a fixed point: `pre-close`, `offline`,
`post-update` or `post-relaunch`. It is an argument list, not shell text. It
gets six variables in its environment (stage, result, the Hermes home, the
checkout, Hermes' Python and the mode, `update` or `maintain`; exact meaning in
[docs/configuration.md](docs/configuration.md#hooks)), and its last output
line appears on the summary card. A failing or slow hook is a warning only.
`offline` runs with Hermes closed *and* the gateway stopped, before
`hermes update`: use it for work on `state.db` that needs no process holding
the file. `post-update` is too late for that, because the gateway is back
by then. Safe Update checks, before the hooks, what it can see holding the
databases (see step 5 above) and skips the hooks when something does; it
cannot see every program (a `hermes chat`, a dashboard, a backup tool), so
the hook has to check for itself that nothing else has the database open.
An `offline` hook without `timeout_s` gets 30 minutes (the others 5): a
timeout kills the hook, VACUUM included, in the middle of its work. The same
hooks run in [`maintain`](#maintenance-without-an-update-maintain) with
`HERMES_SAFE_UPDATE_MODE=maintain`. (`when: offline` needs this version of the
tool; an older `hermes-safe-update` refuses a config that has it.)
A ready-made `post-update` hook that keeps your edited bundled skills up to
date lives in [examples/hooks/bundled-skill-merge](examples/hooks/bundled-skill-merge)
(Windows `.cmd` and macOS/Linux `.sh` wrappers; tested on Windows and, in
WSL2, on Linux; not on a Mac).

## Local mirror (optional)

GitHub's git endpoint can be slow. `hermes-safe-update mirror setup` clones
the Hermes repository into a local bare copy (a download of the full
repository) and creates a Hermes cron job that refreshes it every 4 hours, so
new commits are copied from disk before Hermes is closed. If the mirror is
missing, the tool checks GitHub directly. If it is stale, it is refreshed from
GitHub first and then used; only if that refresh fails does the tool fall back
to GitHub. `mirror status` shows its state; `mirror setup --path DIR` picks
the location. After a run on a real console it may offer to set the mirror
up (never with `--unattended`); answer `N` to stop being asked.

## Settings backups

`backup-settings` makes a backup on demand and `list-backups` lists them.
Backups live in `<hermes home>\backups\settings-<UTC date-time>\` (macOS and
Linux: `<hermes home>/backups/settings-<UTC date-time>/`), and the
newest 3 are kept (`settings.backup_retention`). Merge rules and revert:
[docs/settings-migration.md](docs/settings-migration.md).

## Known limitations

- `offline` hooks and `maintain` have run only against fakes and automated
  tests, never against a real Hermes. Nothing keeps Hermes' own launchers (the
  desktop app, a gateway supervisor that does not read the
  [run lock](#the-run-lock)) from starting a gateway while a hook runs; Safe
  Update only reports it afterwards. The open-file check of the session
  databases exists on Windows only; macOS and Linux rely on the process list.
  A hook's whole process tree is stopped on a timeout or Ctrl+C, but not if
  Safe Update itself is killed (no Job Object, on purpose: a hook cut off in the
  middle of a database rewrite is not safer than one that finishes; the next
  run starts nothing while it still has `state.db` open). Several gateways (one per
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
  [above](#an-update-that-did-not-finish-and-repair)).
- The unfinished-update check reads the last 20 update records of Hermes and the
  last 512 KB of Safe Update's log (plus the end of the rotated log). An
  unfinished update that is older than that, or whose log has been cleared, is
  not seen.

## Exit codes

| Code | Meaning | What to do |
|---|---|---|
| 0 | done: updated and verified, check finished, already up to date, waiting for stable (the stable release does not contain your newer build yet; a pinned run only when the pin is installed), Hermes itself held the build ("Hermes did not update: it held this build"; nothing failed), or a pinned run whose pin is already installed while a newer release is out (`Pinned vX; vY available, not applied`) | Nothing. For the pin case, change or remove the pin when you want the newer release. |
| 1 | the update ran but needs attention, or an unexpected error; a gateway that is still not on the new code after Safe Update's one restart (`RESULT: PROBLEM`); a pinned run where Hermes still went newer than the pin ("Hermes went to vY, newer than the pin vX", red `Target` row); a pinned run whose update ran but whose installed version afterwards is below the pin, has commits past it or cannot be read, or where Hermes stayed on another build ("the pinned release vX is not confirmed"); a run that asks nobody and left an unfinished update alone because an earlier attempt failed or Safe Update's own log could not be read (its card says "was not retried"); `maintain`: an `offline` hook failed, timed out or was skipped, a process or gateway had `state.db` open while a hook ran, a compaction you asked for did not run, or the gateway did not come back | Read the RESULT line and the card rows marked for attention, then the log. Pin overshoot: Hermes is now on the newer release; Safe Update cannot install an older tag, so going back is by hand. Unfinished update: run Safe Update at a terminal or `repair`. |
| 2 | no way to run Hermes was found: the `hermes` launcher is missing and (for `run` and `check`) Hermes cannot be run through its managed Python either | Check `paths.hermes_home` and that `hermes` runs. |
| 3 | cancelled before anything changed (you, a declined question, a timeout, idle wait exceeded, the desktop app would not close, untested platform declined); also Ctrl+C during `maintain` once Hermes is closed (an offline hook may have changed the database; the text says so) | Run again when sessions are idle, or raise `tunables.idle_wait_max_s`. |
| 4 | pre-flight stop, nothing closed (details below) | Read the STOP line in the output or log. |
| 5 | not a managed source checkout: nothing changed | See [Supported installs](#supported-installs). |
| 6 | settings command refused because the desktop app is running | Close the desktop app, including its tray icon, and run it again. |
| 64 | bad command line or invalid configuration | The message names the option or the line of `safe-update.yaml`. |

Exit 4 covers: another update or Safe Update run in progress (its run lock) or
holding Hermes' checkout lock, `maintain` while the last update is unfinished,
an administrator terminal (`--allow-elevated` goes on), `tools\` entries your
account cannot open (`preflight.acl_check`), missing ARM64 build tools
(`preflight.arm64_toolchain: stop`), low disk, started from inside a Hermes
chat, `update.channel: stable` on a Hermes without release channels, an update
that would move Hermes back to an older release (`update.older_release: ask`
only: you answered no, or `--unattended`), `repair`, `--force` or finishing an
unfinished update while Safe Update waits for stable, `channel set` refused,
and the stops in the next table.

| Exit | What you see | Cause | What to do |
|---|---|---|---|
| 4 | `update check failed` (STOP "could not check for updates (see above); nothing was changed"), after `update --check attempt 2 of 2 failed too` in the log | Hermes could not tell which release or commit is waiting. On a release channel a GitHub timeout or connect error was retried once after 20 seconds and failed again. Other failures are not retried. | Check the connection, wait and run again. For a rate limit (60 requests an hour without a token) set a token: [GitHub token](#github-token-optional). |
| 4 | `Target: vX NOT REACHABLE (not a release Hermes offers; its newest is vY)` | The pin is an unknown tag or one not published yet. | Fix the tag or wait for the release. |
| 4 | `Target: vX NOT REACHABLE (Hermes would install vY, not vX)` | The pin is not installed and a newer release is out. Hermes cannot install an older release. | Update by hand with `hermes update`, or set the pin to vY. |
| 4 | `Target: vX NOT REACHABLE (older than the installed ...)` | The pin is older than the installed build. | Drop the pin, or pass `--allow-rollback` at a terminal (it asks first; unattended and `check` still refuse). |
| 4 | `Target: vX NOT REACHABLE (waiting for stable: vX is not confirmed to contain the installed build, so this run would not install it)` | The pin is not installed, and the release is older than your build, has diverged from it, or cannot be proven to contain it (`update.older_release: wait`). Other release channels show their own name. | Wait for a later release and move the pin, remove the pin, or pass `--allow-rollback` at a terminal to move back on purpose (it asks first). |
| 4 | `Target: vX NOT REACHABLE (Hermes keeps the installed vW until its next release, so this run would not install vX)` | Your build is newer than the latest release and Hermes only moves forward, also with `older_release: ask` or `--allow-rollback`. | Move the pin to the next release when it is out, or remove the pin. Hermes says the same when it could not compare the release with your build through GitHub: if you expected an update, check the connection or the rate limit and run again. |
| 4 | `Target: vX NOT REACHABLE (this run follows main, which has no releases)` | A pin needs a release channel. | Set `update.channel: stable`, or remove the pin. |
| 4 | `Target: vX NOT REACHABLE (this run follows the NAME channel; a pin names a stable release)` | The run follows a preview channel. Its builds carry a plain version number but are not that release. | Set `update.channel: stable`, or remove the pin. |
| 4 | `Target: vX NOT REACHABLE (installed version unknown; a pinned run needs it)`, `(Hermes did not name the release it would install)` or `(Hermes could not resolve the release it would install)` | The pin cannot be compared with the installed version or the offered release. | Run `hermes --version` and `hermes update --check`; fix what they report. |
| 4 | `Target: vX NOT REACHABLE (vY appeared during the run)` or `(the release check right before the update failed ...)` | The re-check right before `hermes update` found a newer release, or could not run. `hermes update` was not run and nothing was updated; Hermes was closed and is brought back. | Run again. If vY is out, vX is now unreachable (see above). |
| 1 | `Hermes went to vY, newer than the pin vX; not silently accepted` | The update ran and Hermes installed a release newer than the pin. | Hermes stays on vY. Go back by hand if you must. |
| 1 | `Hermes updated, but the pinned release vX is not confirmed: see the Target row.` | After the update the installed version is below the pin or has commits past it (`vX+3`, `vX+?`), Hermes stayed on another build, or neither `hermes --version` nor the update's own output gave the version. | Run `hermes --version` and `hermes update --check`, then run again. |
| 0 | `Pinned vX; vY available, not applied` | The pin is installed and a newer release exists. | Nothing, or move the pin. |

`mirror setup` has its own meaning for three codes: 1 is a download or
cron-job failure, 2 is no free space or no location for the mirror, 3 is
"declined". `mirror refresh` exits 0 or 1 and prints nothing (see
`logs\update-mirror.log`).

Ctrl+C while the tool is still waiting or asking for confirmation ends the
run with code 3. (The one exception is the repair offer on the up-to-date
screen: Ctrl+C, like any key but `R` and like the timeout, ends it with code 0
and the "up to date" card.) Ctrl+C while
`hermes update` is running reaches Hermes itself (it shares the
console). The run then ends with code 1, because something may already have
changed.

## Shims

A shim is a small launcher script for a shortcut or menu entry. It finds the
tool, sets the window title, passes all arguments through, prints the exit
code and log location, and waits for a key so the window stays open. It
exits with code 2 if it cannot find the tool. Each OS has its own pair; the
look-only one (`hermes-update-check`) is the same run with `--check`. The
tool itself never creates or changes shortcuts, Start menu entries or menu
entries; you add them as below.

**Windows.** `scripts\hermes-safe-update.cmd` runs `hermes-safe-update.exe`
(found next to the shim, else in `%LOCALAPPDATA%\Programs\hermes-safe-update`,
else on PATH). `scripts\hermes-update-check.cmd` adds `--check`.

**macOS and Linux.** `scripts/hermes-safe-update.sh` runs the
`hermes-safe-update` binary (found next to the shim, else in `~/.local/bin`,
else on PATH); `scripts/hermes-update-check.sh` adds `--check`. Like the
`.cmd` shim it clears `HERMES_HOME`, so it always updates the default
install. Set `HERMES_SAFE_UPDATE_NO_PAUSE=1` to skip the final "Press Enter".
From a terminal you can run the binary directly instead. Tested so far: the
`.sh` and `.command` shims run in automated tests on Linux (dash, and bash in
POSIX mode, which is what macOS uses for `sh`), and the `.desktop` entry
passes `desktop-file-validate`. Neither has been tried in a real Linux
desktop session or on a Mac yet.

### Shortcuts

**Windows.** Desktop shortcut:

1. Right-click the desktop, New, Shortcut.
2. Target: `%LOCALAPPDATA%\Programs\hermes-safe-update\hermes-safe-update.cmd`
   (or `hermes-update-check.cmd` for the look-only check). Next, name it, Finish.

Start menu entry: do the same, but save the shortcut in
`%APPDATA%\Microsoft\Windows\Start Menu\Programs` (paste that into Explorer's
address bar), or move the finished shortcut there.

Or in PowerShell, one shortcut per shim:

```
$t="$env:LOCALAPPDATA\Programs\hermes-safe-update\hermes-safe-update.cmd"; $l=(New-Object -ComObject WScript.Shell).CreateShortcut("$env:APPDATA\Microsoft\Windows\Start Menu\Programs\Safe Hermes update.lnk"); $l.TargetPath=$t; $l.WorkingDirectory=Split-Path $t; $l.Save()
```

A shim passes its arguments through, so a second shortcut for
[maintenance](#maintenance-without-an-update-maintain) is the same shim with
`maintain` as the shortcut's arguments (`$l.Arguments="maintain"` in the line
above, or the shortcut's Target field: `...\hermes-safe-update.cmd maintain`).
On macOS and Linux run `hermes-safe-update.sh maintain`, or edit a copy of the
`Exec=` line of the `.desktop` entry. The tool never creates them itself.

**Linux.** `scripts/hermes-safe-update.desktop` is an application menu entry
("Hermes Safe Update", with "Hermes Update Check (look only)" as its
right-click action). It opens a terminal and runs the two `.sh` shims from
`~/.local/bin`; if you keep them elsewhere, edit the two `Exec=` lines.

```
cp hermes-safe-update.desktop ~/.local/share/applications/
```

It is this tool's own entry; Hermes' entry (`com.nousresearch.hermes.desktop`)
belongs to Hermes and is left alone.

**macOS.** There is no Start menu to add to. Double-click
`hermes-safe-update.command` (or `hermes-update-check.command`) in Finder;
it opens Terminal and runs the shim next to it, so keep the `.command` and
`.sh` files together. Make the `.command` files runnable once and clear the
download flag:

```
cd ~/.local/bin
chmod +x hermes-safe-update.command hermes-update-check.command
xattr -d com.apple.quarantine hermes-safe-update.command hermes-update-check.command
```

Drag a `.command` file to the Dock (right part, next to the Trash) for a
one-click launcher.

## Updating the tool

1. Close the tool if it is running. Do not replace it during an update.
2. Download the new release and check its hash as in [Install](#install).
3. Replace `hermes-safe-update.exe` (and the two shims, if you use them) in
   the install folder. On macOS and Linux replace the binary in
   `~/.local/bin` (and the shims, if you use them), run `chmod +x` on it again,
   and on macOS clear the quarantine flag again (see [macOS and
   Linux](#macos-and-linux)).

Your config, the machine state and the settings backups stay as they are.

## Which version am I running?

Look at the first line of any run, run `hermes-safe-update --version`, or
read the `start` line of `safe-update.log` (`version=...`). A release prints
just its version, for example `v0.1.2`. A binary built from a checkout
between releases prints where it comes from:

| It prints | It means |
| --- | --- |
| `v0.1.2` | the release itself |
| `v0.1.2+25.3a8a2c7` | 25 commits after v0.1.2, built at commit `3a8a2c7` |
| `v0.1.2+25.3a8a2c7.dirty` | the same, with uncommitted changes to tracked files |
| `dev+3a8a2c7` | a plain `go build` in a checkout (Go stamps the commit; `.dirty` is added for local changes) |
| `dev` | no version information at all (a source archive built without the scripts) |

The `+25` counts commits since the tag `v0.1.2` if the repository has it,
otherwise since the commit that added the `## [0.1.2]` section to
`CHANGELOG.md`. `scripts/build-all.sh` and `scripts/build-all.ps1` work this
out with `scripts/dev-version.sh` and `scripts/dev-version.ps1`.

## Uninstall

Uninstalling does not touch Hermes or its settings.

1. Delete the install folder `%LOCALAPPDATA%\Programs\hermes-safe-update`
   (or wherever you put the exe and shims), and any shortcuts you made. If you
   added it to PATH, remove that entry too. On macOS and Linux delete the
   binary and the shims from `~/.local/bin`, any Dock item, and on Linux
   `~/.local/share/applications/hermes-safe-update.desktop`.
2. If you ran `mirror setup`, remove its refresh job and folder:
   - `hermes cron list` shows the job, named "Hermes update mirror refresh"
     (or the `mirror.job_name` you set). Remove it with `hermes cron remove <id>`.
   - Run `hermes-safe-update mirror status` first to see the mirror folder,
     then delete it. It holds a full copy of the Hermes repository.
   - Delete `<hermes home>\scripts\hermes_safe_update_mirror.py`, the small
     script the cron job ran.
3. Optional leftovers, all in `<hermes home>` (`%LOCALAPPDATA%\hermes`; on
   macOS and Linux `~/.hermes`). Hermes does not use any of them:
   - `safe-update.yaml`, your config, if you made one
   - `safe-update.json`, the tool's machine state (mirror location and so on)
   - `logs\safe-update.log`, `logs\safe-update-timings.json`,
     `logs\update-mirror.log` (if it exists)
   - `cache\update-mirror-state.json` and `cache\update-mirror.lock`
   - `backups\settings-*`, the desktop settings backups. Keep them if you
     might want to go back to an old state; they are plain copies and safe to
     delete.

## FAQ

**Does it replace `hermes update`?** No, it runs it. It adds the waiting, the
verification and the settings handling around it.

**Where should I run it?** From a normal terminal, a shortcut or a scheduled
task, not from a terminal inside the Hermes desktop app, because it closes
that app.

**Does it need Python?** No. It uses Hermes' own managed Python for two
optional steps (the gateway pause probe and dependency cleanup). If that
Python is missing, those steps are skipped or reported as unknown; see the log.

**Where is the log?** `<hermes home>\logs\safe-update.log` (macOS and Linux:
`<hermes home>/logs/safe-update.log`, by default `~/.hermes/logs/`). Your home folder
appears as `~` and the local app-data folder as `%LOCALAPPDATA%`. Session
titles and ids never go into the log (the screen shows them; the log only
counts busy sessions), and neither does the mirror folder. Commit hashes,
versions and your hook names do appear. Read an excerpt before you paste it,
but it should hold no names or folders of yours.

**How long does it take?** The progress footer estimates from your last 5
matching runs, and from built-in numbers before there is any history. The
desktop build is the slow part, several minutes. With little history it says
"rough" (see Known limitations).

**Can I schedule it?** Yes, it is meant for that: use `--unattended`. One
unattended update started by a Windows scheduled task has run and verified
(see [Platforms](#platforms)); nothing else has been tried as a scheduled job.

- Windows: `hermes-safe-update --unattended --no-elevate` (`--no-elevate`
  means it never shows an admin prompt; it has no effect elsewhere). Do not
  set the task to "Run with highest privileges": an elevated run stops with
  exit 4 before closing anything (unless you add `--allow-elevated`, which
  is not recommended: it leaves files your normal account cannot update).
- macOS and Linux (cron, a launchd agent or a systemd timer; all untested):
  run `hermes-safe-update --unattended --accept-untested`, with the full path
  to the binary because a scheduler has a short `PATH`. The first run records
  that you accept the untested platform in `safe-update.json`, so later jobs
  may drop `--accept-untested`; without it and without that record an
  unattended run stops with exit 3. On Linux a scheduler has no desktop
  session: the tool then does not reopen the desktop app (it says why) and
  the settings step ends with a warning that Electron needs a graphical
  session; the update itself is not affected. If the scheduler stops the job
  (a timeout, `systemctl stop`, a closed terminal), `SIGTERM`/`SIGHUP` end
  the run like Ctrl+C and the update marker is released. The Hermes cron job
  of `mirror setup` runs `mirror refresh`, which never asks the
  untested-platform question.
- A scheduled `--unattended` run never offers the repair. It does finish an
  update that did not finish (closing Hermes for it), once per unfinished
  update. A later run does not close Hermes for it again and exits 1, so the
  task shows "needs attention": it logs a WARN line and says
  "was not retried" when the earlier attempt stopped before `hermes update` or
  Safe Update's own log cannot be read, and reports what is true then (with no
  new commit: "up to date") when the earlier attempt got as far as `hermes
  update`. Read that attempt's own summary or log if it failed.

## Troubleshooting

- **Exit 5, "not a source checkout".** Your Hermes is a packaged install, or
  the home folder is not where the tool looks. Set `paths.hermes_home`.
- **Exit 2.** No way to run Hermes was found: the `hermes` launcher is
  missing, and Hermes could not be run through its managed Python either. Windows: the launcher is expected in
  `<hermes home>\bin`. macOS and Linux: in `<checkout>/.hermes/bin/hermes`,
  `~/.local/bin/hermes` or `<hermes home>/bin/hermes`. Check
  `paths.hermes_home`.
- **Exit 4.** Read the STOP line in the output or log: marker held by
  another update, Hermes' checkout lock held (the message says by whom; wait
  for that update, or end the leftover process it names), an administrator
  terminal (open a normal one, or pass `--allow-elevated`), `tools\` entries
  your account cannot open (run the printed `takeown` / `icacls` commands in
  an administrator terminal, or set `preflight.acl_check: warn`), less than
  `tunables.min_free_gb` free, the update check failed (offline?), or the
  updater was started from inside a Hermes chat
  (run it from a normal terminal or a shortcut; updating would stop the
  process that runs it. `--check` works anywhere).
- **Exit 4, "would move Hermes back" (only with `update.older_release: ask` or
  `--allow-rollback`).** Your checkout is newer than the latest
  stable release. Nothing was changed. Run `hermes-safe-update channel` to see
  the channel, `channel set main` to follow main, or run
  `hermes-safe-update run` yourself and answer `Y` to go back on purpose. With
  the default (`update.older_release: wait`) there is no stop: the run ends
  with exit 0 and "Waiting for stable: ..." and Hermes stays as it is.
- **"Waiting for stable" although a release is out, in a shallow clone.** A
  shallow clone cannot prove that a release contains your checkout, so by
  default the run waits (exit 0) and says it could not confirm it (with
  `update.older_release: ask` an attended run asks and an unattended run
  stops, exit 4). Fix: make the clone full with `git fetch --unshallow` in the
  Hermes folder, or set `update.channel: main`. The same wait happens when
  GitHub could not compare the release (rate limit, offline) and the release
  commit is not in the checkout yet; the next run tries again.
- **Exit 4, "update check failed", GitHub rate limits.** Without a token GitHub
  allows 60 API requests an hour per IP address, and a shared office, VPN or
  school address can use that up. Safe Update's own calls and Hermes' release
  lookup both count against it. On a release channel a check that fails on a
  GitHub timeout or connect error is retried once after 20 seconds; any other
  failure, a rate-limit answer included, is not retried. What to do: wait for
  the limit to reset (the log gives the reset time for Safe Update's own calls),
  or give it a token. Set `GITHUB_TOKEN` or `GH_TOKEN` in the environment, or
  put only the token in a file and set `github.token_file` in
  `safe-update.yaml` ([GitHub token](#github-token-optional)). The log line
  `token: none` means no token was found and calls go out anonymously;
  `token: env GITHUB_TOKEN` or `token: file <path>` means one was used. Do not
  write the token into `safe-update.yaml` itself: an inline `github.token` key
  is rejected.
- **`Target: vX NOT REACHABLE (...)` (exit 4).** The pin cannot be met by the
  release Hermes would install. The cause is in the brackets; the table under
  [Exit codes](#exit-codes) lists each one and what to do.
- **Exit 3 after waiting.** Sessions stayed busy for 30 minutes. Nothing was
  changed. Try again when idle, or raise `tunables.idle_wait_max_s`.
- **Exit 6.** Close the Hermes desktop app, including any tray icon, and run
  the settings command again.
- **"Hermes output changed" warning.** The dependency cleanup could not read
  its helper's output. The update itself may still be fine. Please open an
  issue with the log lines around the warning.
  Other places that read Hermes output do not warn if the wording changed;
  if a step shows "unknown" and you think it should not, say so in an issue.
- **Settings still missing after `migrate-settings`.** Run it with
  `--dry-run` and read the first line (`from X to Y`). If the target is
  wrong, pass `--origin http://127.0.0.1:PORT`. Go back with
  `revert-settings`.
- **Garbled symbols in the progress display.** On Windows use Windows
  Terminal; on macOS and Linux use a terminal with a UTF-8 locale and a font
  that has the symbols. Or run with `--plain`, or change `theme.glyphs`.
- **Hermes said "up to date" but something is still broken.** If the last
  update crashed, current Safe Update says so (a `last update` row) and
  finishes it. If nothing is recorded, run `hermes-safe-update` at a console
  and press `R` at the offer, or run `hermes-safe-update repair`. For a
  desktop app that stays unverified, the summary row names `hermes desktop
  --force-build`.

## License

MIT, see [LICENSE](LICENSE). Licence texts for the bundled Go modules are in
[docs/third-party.md](docs/third-party.md). Hermes Agent is a separate project by Nous
Research, also MIT licensed. Not affiliated with or endorsed by Nous
Research. See [NOTICE](NOTICE).

This project is built with AI assistance. Every change is run and checked by
the maintainer; see [CONTRIBUTING.md](CONTRIBUTING.md) for the same rule for
contributions.

[Contributing](CONTRIBUTING.md) | [Security](SECURITY.md) | [Changelog](CHANGELOG.md) | [Design](docs/design.md)
