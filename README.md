<h1 align="center">
  <img src="docs/img/banner.png" width="880" alt="hermes-safe-update: updates Hermes Agent without cutting off work that is still running. A session is working, so it waits. When it is idle and you press Y, the update runs. Then Hermes is back.">
</h1>

<p align="center">
  <a href="https://github.com/cloudn8ive/hermes-safe-update/releases/latest"><img src="https://img.shields.io/github/v/release/cloudn8ive/hermes-safe-update?label=release" alt="Latest release"></a>
  <a href="https://github.com/cloudn8ive/hermes-safe-update/actions/workflows/ci.yml"><img src="https://github.com/cloudn8ive/hermes-safe-update/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI status"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/cloudn8ive/hermes-safe-update" alt="MIT license"></a>
</p>

<p align="center">
  <a href="#install">Install</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#what-a-run-does">What a run does</a> ·
  <a href="#documentation">Documentation</a> ·
  <a href="CHANGELOG.md">Changelog</a>
</p>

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
[Desktop settings](docs/settings-migration.md#your-desktop-settings-disappeared-after-updating)), and opens Hermes again.

It is one `.exe` with no installer and nothing to compile. It is not
affiliated with Nous Research (see [NOTICE](NOTICE)).

## See it in action

https://github.com/user-attachments/assets/b5d8bc18-94bf-46fe-9b4d-f7ddda0ba33d

The 29-second teaser. GitHub starts videos muted: click the speaker icon for sound.
For a full update from start to finish, watch the narrated
[77-second demo](docs/running.md#demo).

### What it looks like

It found a session that was still working, waited for it, and now asks before
closing anything:

<img src="docs/img/screen-wait.png" width="880" alt="Screen: one session was active, the tool waited for it, and now asks to press Y to continue or any other key to abort.">

<details>
<summary>The end of the run: verified, settings carried over, summary card</summary>
<br>

<img src="docs/img/screen-done.png" width="880" alt="Screen: the gateway runs the new code, the desktop build is verified, settings were migrated with a backup, and a summary card lists version, channel, time, cleanup and log.">

</details>

Both are the program's own output from its end-to-end tests; the names, paths and
versions are made up.

## What's new in 0.10.0

Pin a Hermes release, a GitHub token file, database maintenance while Hermes is
closed, and one retry when GitHub stalls. The full list is in the
[CHANGELOG](CHANGELOG.md).

<details>
<summary>Details, and what has run for real</summary>

- **Pin a release:** with `update.target: vX.Y.Z` or `--target vX.Y.Z` a run
  goes ahead only if that is the release Hermes would install. It cannot
  install an old tag. See [Pin a release](docs/channels.md#pin-a-release).
- **GitHub token file:** `github.token_file` gives Safe Update's own GitHub
  calls a token (after `GITHUB_TOKEN` and `GH_TOKEN`) and hands it to Hermes'
  `update --check` only. See [GitHub token](docs/channels.md#github-token-optional).
- **Pre-flight retry:** a release check that fails on a GitHub timeout or
  connect error is asked once more after 20 seconds. See
  [Pre-flight retry](docs/channels.md#pre-flight-release-check-retried-once).
- **Per-tool pin marking:** the "Newer tools" row says for each tool whether
  Hermes pins it. See [Plugins, skills and tools](docs/extras.md#plugins-skills-and-tools-extras).
- **`maintain` and `offline` hooks:** close Hermes and run your database
  maintenance without an update, by default with a verified copy of every
  session database first. See [Maintenance without an update](docs/maintenance.md#maintenance-without-an-update-maintain).
- Hermes' own answer decides whether a session database needs compaction;
  plugin, skill and gateway rows are more accurate; the run lock is sturdier
  (CHANGELOG, Changed and Fixed).
- **Config note:** a `safe-update.yaml` that uses `when: offline` is rejected
  by an older hermes-safe-update.
- **Run for real so far:** one pinned `repair` on Windows 10 with Hermes
  v1.0.8, and one release check that GitHub stalled and the retry recovered.
  Not yet: a version change with this release, the token file, `maintain` and
  `offline` hooks (see [Supported Hermes versions](docs/compatibility.md#supported-hermes-versions)).

</details>

## Why use this instead of `hermes update`

Plain `hermes update` is enough for many installs. Safe Update calls it and does
not replace any of it.

<details>
<summary>What Hermes v1.0.8 already does itself</summary>

- takes a snapshot of its small state files before it updates
- pauses and restarts its gateways
- holds a lock against two updates at once
- stashes your local edits
- has stable and main channels
- rolls the code back when the update breaks it
- finishes an unfinished update on the next launch
- applies plugin updates and switches off plugins that no longer fit
- finds a GitHub token itself (`GITHUB_TOKEN`, `GH_TOKEN`, `gh auth token`)
- retries its channel-archive reads and package downloads during a real update
- has `--check` and `--plan`

</details>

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

> [!IMPORTANT]
> **What it does not do:** it cannot roll the code back (Hermes does), it manages no
> fleet of agents (Hermes' `--plan` does), and it only works on a managed source
> checkout.

### Side by side

Hermes Agent v1.0.8, read on 2026-12-21, next to hermes-safe-update 0.10.0.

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
| Exit codes | 0, 1, 2 (refused install), 130. | 0 ok, 1 needs attention, 2 launcher not found, 3 cancelled before any change, 4 pre-flight stop, 5 not a source checkout, 6 settings command refused, 64 usage; with a summary card (see [Exit codes](docs/troubleshooting.md#exit-codes)). |

Hermes does better on code rollback, multi-agent fleets (`--plan`, per-agent
receipts) and on supporting more install types. The full comparison in 34 points, with
sources, what could not be verified and what has run for real:
[docs/comparison.md](docs/comparison.md).

## Platforms

| OS | Architectures | Status |
|---|---|---|
| Windows 10 | amd64 | unit-tested, and many real updates have run on it; of what is new in 0.10.0, one pinned `repair` and one retried release check |
| Windows 11 | amd64 | expected to work; not yet tested |
| Windows 10 / 11 | arm64 | builds; not run on arm64 hardware |
| macOS | arm64, amd64 | **untested, proceed at your own risk** |
| Linux | amd64, arm64 | **untested, proceed at your own risk** |

It updates a **managed source checkout** of Hermes only; packaged installs are
recognised and left alone. What exactly has run for real, the Hermes versions
covered and the known limitations: [docs/compatibility.md](docs/compatibility.md).

## Install

1. Download the file for your system from the Releases page:
   `hermes-safe-update-windows-amd64.exe` (most PCs) or
   `hermes-safe-update-windows-arm64.exe`, plus `SHA256SUMS`. `SHA256SUMS`
   also covers the optional shims in step 4.
2. Check the download. In PowerShell:
   ```powershell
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
   the same folder (see [Shims](docs/install.md#shims)).

> [!NOTE]
> The binaries are **not code-signed**. Windows SmartScreen may show "Windows
> protected your PC" the first time. Check the hash above, then choose "More
> info" and "Run anyway", or right-click the file, open Properties and tick
> "Unblock". Do not turn SmartScreen off for this.

**More:** [put it on PATH](docs/install.md#optional-put-it-on-path) |
[macOS and Linux](docs/install.md#macos-and-linux) |
[shortcuts](docs/install.md#shortcuts) |
[update the tool](docs/install.md#updating-the-tool) |
[uninstall](docs/install.md#uninstall)

### Shims

Small launcher scripts for a shortcut or a menu entry (`.cmd` on Windows; `.sh`,
`.command` and `.desktop` elsewhere). What they do and how to add a shortcut:
[docs/install.md](docs/install.md#shims).

## Quick start

Run it from a normal terminal or a shortcut, never from a terminal inside
the Hermes desktop app. An update closes that app, so the tool refuses to
start one from there (exit code 4). An administrator terminal is refused the
same way on Windows (`--allow-elevated` goes on anyway; see
[What a run does](docs/running.md#what-a-run-does)). `--check` is safe anywhere.

In PowerShell, from the install folder (no PATH needed):

```powershell
cd $env:LOCALAPPDATA\Programs\hermes-safe-update
.\hermes-safe-update.exe --check       # look only: leaves Hermes as it is (may fetch commits, like git fetch)
.\hermes-safe-update.exe               # update, asking before anything is closed
.\hermes-safe-update.exe --unattended  # for a scheduled task: never asks
.\hermes-safe-update.exe repair        # run the update steps again although Hermes is up to date (asks first)
.\hermes-safe-update.exe maintain      # no update: close Hermes, run your offline hooks, reopen (asks first)
.\hermes-safe-update.exe channel       # which Hermes update channel (stable or main) this install uses
```

<details>
<summary>The same on macOS and Linux (untested)</summary>

On macOS and Linux, in a terminal (the binary is on your `PATH`, see
[macOS and Linux](docs/install.md#macos-and-linux)):

```sh
hermes-safe-update --check             # look only; never asks the untested-platform question
hermes-safe-update                     # update; asks once that you accept the untested platform
hermes-safe-update --unattended --accept-untested   # for cron, launchd or systemd (see FAQ)
hermes-safe-update repair              # run the update steps again although Hermes is up to date; asks first, same untested question as the update
hermes-safe-update maintain            # no update: close Hermes, run your offline hooks, reopen; asks first, same untested question as the update
hermes-safe-update channel             # which Hermes update channel this install uses; never asks
```

</details>

Or double-click the shims (`hermes-update-check.cmd` is the `--check` run;
macOS and Linux have `.command` and `.sh` equivalents, see [Shims](docs/install.md#shims)). If
the folder is on PATH, drop the `.\` and the `.exe`:

```sh
hermes-safe-update --check
hermes-safe-update
```

### `--check`

`--check` runs the pre-flight checks and tells you whether an update is
available, what is running and which sessions are active. It never closes Hermes or changes
it. HEAD, the branch, the index and the working tree of the checkout stay
exactly as they are.

What it does write is like `git fetch`: it may refresh
the local mirror (if you set one up) and fetch the new commits and `v*` tags
into the checkout's git data, which makes the check accurate and the later
update faster. It also writes its own log and timing history.

<details>
<summary>What a check prints</summary>
<br>

<img src="docs/img/screen-check.png" width="880" alt="Result of a check: update available, Hermes was not touched. Rows for the channel, the release and its commit count, dependency changes, the estimated update time, what is running, active sessions, cleanup, and updates waiting for plugins, skills and tools.">

The program's own output from its end-to-end tests; names and versions are made up.

</details>

### `--unattended`

An unattended run still waits for idle sessions (up to 30 minutes by
default). If sessions are still busy after that, it ends with exit code 3
and nothing has been changed. An unattended run also finishes an update that
did not finish, without asking (once; see
[An update that did not finish, and repair](docs/running.md#an-update-that-did-not-finish-and-repair)).

## What a run does

1. Checks, without changing anything in Hermes: the install, another update
   running, free disk, and whether an update exists.
2. Waits until your sessions are idle, then asks for a final `Y`. (If nothing of
   Hermes is running, there is nothing to close and it goes on without asking.)
3. Closes the desktop app politely; force comes only after 30 seconds.
4. Runs `hermes update`.
5. Checks that the gateway runs the new code and the desktop build is good.
6. Carries your desktop settings over if needed, runs your hooks, reopens the
   app and prints a summary card.

If it stops before step 3, nothing was closed. Every step in detail:
[docs/running.md](docs/running.md#what-a-run-does).

## Safety rules

- **It never closes Hermes over running work.** A session database it cannot
  read counts as busy, never as idle.
- **While Hermes is running, nothing in it or its settings is changed before you
  confirm** (`Y`, or `R` at the repair offer; `--yes` and `--unattended` skip the
  question). If nothing of Hermes is running, starting the run is the
  confirmation: use `--check` to only look. (The tool
  may refresh its local mirror and fetch commits into the checkout from it,
  and it writes its own log and timing files.) An abort before that leaves
  Hermes running and no marker behind.
- **The update-in-progress marker is claimed only after Hermes has closed**, and
  released at the end only if this process owns it.
- **Closing is graceful first.** Force comes after a timeout, and the tool
  refuses to kill its own process, its parents, or any tree it runs in.
- **`hermes update` runs without `--gateway`**, and the checkout's `origin` is
  never rewritten. A run only reads Hermes' channel; the one command that
  changes it is the explicit `channel set`, and it asks Hermes to do it. Its environment is your own, except that `HERMES_HOME` is
  removed (for every command the tool starts, and it is not used to find the
  Hermes folder either, on any OS: use `paths.hermes_home`) and
  `PYTHONIOENCODING=utf-8`
  is added.
- **Safe Update opens `state.db` only read-only** (`mode=ro`). Its own copy (`statedb.backup`) is a new file under `backups\safe-update-statedb`, and the optional compaction is Hermes' own `hermes sessions optimize-storage`, which does write the database. Desktop settings are changed on
  a copy that is verified before it is swapped in, with a backup and
  automatic rollback.
- **A step whose result the tool cannot confirm does not count as success**: the
  update is verified against the gateway's reported commit, not against
  wording in Hermes' output. (The one exit code 1 that is accepted, Hermes'
  own unconfirmed gateway relaunch, needs Safe Update's own gateway check to
  pass on top of the wording.) Only the dependency cleanup warns when its
  output is not recognised ("Hermes output changed"). The update check,
  gate probe, verification and progress display do not warn about unexpected
  wording; they fall back to the slower path, show less detail, or report
  the result as unknown.
- **No telemetry.** The network is used only for the update check and the
  optional mirror. See [SECURITY.md](SECURITY.md).

## Exit codes

| Code | Meaning |
|---|---|
| 0 | done: updated and verified, already up to date, or waiting for a stable release |
| 1 | the update or maintenance ran but needs attention, or an unexpected error |
| 2 | no way to run Hermes was found |
| 3 | cancelled before anything changed (after Ctrl+C in `maintain`, a hook may have changed the database) |
| 4 | pre-flight stop, nothing closed (a pinned run stopped right before `hermes update` had closed Hermes and brings it back) |
| 5 | not a managed source checkout |
| 6 | settings command refused because the desktop app is running |
| 64 | bad command line or invalid configuration |

Every cause and what to do about it:
[docs/troubleshooting.md](docs/troubleshooting.md#exit-codes).

## Configuration

Everything is optional. Copy [safe-update.example.yaml](safe-update.example.yaml)
to `%LOCALAPPDATA%\hermes\safe-update.yaml` (macOS and Linux:
`~/.hermes/safe-update.yaml`), or pass `--config FILE`, and keep only the
keys you change. A misspelled key is an error that names the line, so a typo
never silently does nothing. Every key is explained in
[docs/configuration.md](docs/configuration.md).

## Documentation

| Page | What is in it |
|---|---|
| [Install options](docs/install.md) | PATH, macOS and Linux, building it yourself, shims and shortcuts, updating the tool, version numbers, uninstall |
| [What a run does, and repair](docs/running.md) | every step, the pre-flight stops, an update that did not finish, the repair offer |
| [Channels, pinning, GitHub token](docs/channels.md) | stable or main, waiting for stable, pin a release (also in scripts), the release-check retry, the token file |
| [Maintenance, hooks, big databases](docs/maintenance.md) | `maintain`, the run lock, your own hooks, session databases over 1 GiB |
| [Plugins, skills, tools, mirror](docs/extras.md) | what is checked besides Hermes, the optional local mirror |
| [Desktop settings](docs/settings-migration.md) | settings gone after an update, migrate, back up, revert |
| [Configuration](docs/configuration.md) | every key in `safe-update.yaml` |
| [Platforms, versions, limitations](docs/compatibility.md) | what has run for real, supported Hermes versions and installs, known limitations |
| [Exit codes, troubleshooting, FAQ](docs/troubleshooting.md) | what a code or message means and what to do, scheduling, the log |
| [Comparison](docs/comparison.md) | `hermes update` and this tool side by side, with sources |
| [How it works](docs/how-it-works.md) | the run stage by stage, for readers who want the internals |

## License

MIT, see [LICENSE](LICENSE). Licence texts for the bundled Go modules are in
[docs/third-party.md](docs/third-party.md). Hermes Agent is a separate project by Nous
Research, also MIT licensed. Not affiliated with or endorsed by Nous
Research. See [NOTICE](NOTICE).

This project is built with AI assistance. Every change is run and checked by
the maintainer; see [CONTRIBUTING.md](CONTRIBUTING.md) for the same rule for
contributions.

[Contributing](CONTRIBUTING.md) | [Security](SECURITY.md) | [Changelog](CHANGELOG.md) | [Design](docs/design.md)
