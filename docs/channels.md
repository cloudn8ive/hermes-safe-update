# Update channels, pinning and the GitHub token

<sub>[README](../README.md) · [Install](install.md) · [What a run does](running.md) · **Channels and pinning** · [Maintenance and hooks](maintenance.md) · [Plugins, skills, tools](extras.md) · [Desktop settings](settings-migration.md) · [Configuration](configuration.md) · [Platforms and limits](compatibility.md) · [Exit codes and FAQ](troubleshooting.md) · [Comparison](comparison.md)</sub>

Which Hermes release a run installs, how to pin one, and how the tool talks to
GitHub. Every key: [configuration.md](configuration.md#update).

**On this page**

- [Update channel (stable or main)](#update-channel-stable-or-main)
  - [A build that is newer than the latest release](#a-build-that-is-newer-than-the-latest-release)
  - [Look and switch](#look-and-switch)
  - [Rollback guard](#rollback-guard)
  - [Pin a release](#pin-a-release)
  - [Pre-flight release check retried once](#pre-flight-release-check-retried-once)
  - [GitHub token (optional)](#github-token-optional)

## Update channel (stable or main)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/flow-channel-dark.png">
  <img src="img/flow-channel-light.png" width="720" alt="Which release a run installs. Safe Update's channel setting decides: main means the newest commit on main, stable means the latest release, and follow, the default, uses the channel Hermes has for this install. On stable the latest release is compared with your build: if it contains your build the run updates to it; if it is your build the run is up to date; if it is older or that is unclear, the run waits for stable and your build stays.">
</picture>

With the default settings. A [pinned run](#pin-a-release) goes on only if the
release is exactly the pin.

Hermes v0.21.6 and later update from one of two channels:

- **stable**: only published, tested releases. Fewer updates. If you never
  chose a channel in Hermes, a checkout that is already ahead of the latest
  release waits for the next one. If you picked stable yourself (or Safe
  Update's `stable` setting does it over a main record or a fork), Hermes'
  own update would move the checkout back to that release. Safe Update does
  not: by default it waits ("Waiting for stable") until a stable release
  includes your build; the stable hold and the rollback guard, both below,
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
([details](configuration.md#update)):

| `update.channel` | What a run does |
|---|---|
| `follow` (default) | Reads Hermes' channel (offline, nothing written). On **main**, or on a Hermes without channels, the run is exactly as before: `--branch main`, the mirror and GitHub comparison. On **stable**, Hermes' own `hermes update --check` decides whether a release is waiting. |
| `stable` | Always the latest release (`--channel stable`). A Hermes without release channels stops in the pre-flight with the reason (exit 4), before anything is closed. |
| `main` | Always `--branch main`, whatever Hermes is set to. Works on every Hermes version. |

`--channel follow|stable|main` on `run` or `check` overrides it for one run.
If you use stable in Hermes, Safe Update now stays on stable. If you want
main whatever Hermes says, set `update.channel: main`.

### A build that is newer than the latest release

On the stable channel,
Hermes moves a checkout *back* to the latest release, with no question, when
that release is older than the checkout (and a stable record is stored in
Hermes). Safe Update never does that by default (`update.older_release: wait`).

When the latest stable release is older than your build, diverged from it, or
cannot be proven to contain it (a shallow clone, git or GitHub not answering),
a run stays on your build and ends like an up-to-date one, exit 0, with
"Waiting for stable: this build (v0.22.4+230.g36f7966) is 230 commits newer
than stable v0.22.4; Safe Update stays on it until a stable release includes
it."

When a stable release contains your build, the run updates to it as
usual.

While it waits, Safe Update runs nothing that would pass the stable
update to Hermes: `repair`, `--force` and finishing an unfinished update are
refused (exit 4, nothing changed) and name the one-run way on main
(`--channel main`; this also updates Hermes to the newest main commits).

To be asked before moving back to the older release
instead, set `update.older_release: ask` (or pass `--allow-rollback` for one
run). `hermes-safe-update channel` shows which of the two applies.

### Look and switch

`hermes-safe-update channel` prints the channel Hermes
uses for this install, what `update.channel` is set to and what the next run
will do. It needs no network and never asks the untested-platform question.

`hermes-safe-update channel set stable` (or `main`) switches through Hermes'
own `hermes update --set-channel`; the desktop's Settings → About switch does
the same. Safe Update never edits Hermes' configuration itself, and a run
never changes the channel. A switch updates nothing by itself; the next
update uses the new channel. If `safe-update.yaml` forces a channel, the
command says that Safe Update keeps using it.

Exit codes: 0 done (or already
set), 3 you answered no, 4 refused (a Hermes that cannot switch, Hermes
refused, or a question that cannot be asked), 64 for any other name than
`stable` or `main`.

### Rollback guard

(`update.older_release: ask`, or `--allow-rollback` for one run.) On stable, your checkout can be *newer* than the selected
release (for example after switching from main to stable). Updating would
then move Hermes **back** to that release, and Hermes does
not ask.

By default Safe Update waits instead (see above); with `ask` it stops
before it closes anything:

- an attended run asks
for an explicit `Y` that names both versions (`--yes` does not skip this
question; any other key, or no answer, exits 4 with nothing changed).

- An
`--unattended` run never rolls back: exit 4, and the message names the
command to do it by hand.

Safe Update does not rely on Hermes' wording for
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
never goes newer than the pin.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/flow-pin-dark.png">
  <img src="img/flow-pin-light.png" width="720" alt="What a pinned run does. Without the stable channel: exit 4. If the pin is not the newest release Hermes offers: exit 0 when the pin is already installed, otherwise exit 4. If the pin is the newest release and already installed: exit 0, up to date. If it is older than your build: exit 4 unless allow-rollback is given. If the release is held back for now: exit 4, nothing changed. Otherwise it waits for idle sessions, asks for Y and closes Hermes, then asks Hermes once more; if the pin is no longer the newest release, or there is no answer, exit 4 and Hermes is brought back. After hermes update the installed version must be exactly the pin, otherwise exit 1.">
</picture>

An update on its own; `repair`, `--force` and finishing an unfinished update run
`hermes update` even when the pin is installed.

- If the pin is already installed and a newer
release is out, the run ends like an up-to-date one (exit 0) and the card says
`Pinned v1.0.7; v1.0.8 available, not applied`.

- A pin older than the
installed build is refused unless you also pass `--allow-rollback` (then the
rollback guard above asks; `--unattended` and `check` still refuse).

- An
unknown or not-yet-published tag is refused.

- A pin needs a release channel.

If Hermes waits for the next release, or Safe Update waits for stable because
the release is not confirmed to contain your build, and the pin is not
installed, the run would not install it: exit 4, nothing changed.

With `--plain`, with redirected output, and in the log, `check` and a pinned run
print a line a script can gate on:

- `Target: v1.0.7 OK (Hermes' stable release is v1.0.7)`,

- `Target: v1.0.7 NOT REACHABLE (<why>)`, or, for a pin older than the install
with `--allow-rollback`, `Target: v1.0.7 ROLLBACK ONLY (<why>)`.

The line ends
with where the pin came from (`, set by --target` or
`, set by update.target in safe-update.yaml`), so gate on the exact prefix and
exit code 0 together: together they mean the pin is installed, or a run would
install it.

A run that stops early (for example a held update marker, or a
Hermes without release channels) may print no `Target:` line, and a failed
re-check right before the update adds a second one, so always check the exit
code.

Because Hermes always installs the newest release, a pinned run asks Hermes
once more right before `hermes update`; a release that appeared during the
run (the wait for sessions can be long) stops the update there: exit 4,
`hermes update` not run, gateway and apps brought back.

If GitHub stalls, this
check is retried once like the pre-flight one; if it still gives no answer, the
run stops the same way and the card says the pinned release could not be
confirmed (run it again).

After the update the
installed version is compared with the pin, and a Hermes that still went
newer gives a red Target row and exit 1 (Safe Update cannot install a tag, so
going back is a manual step). If the version is below the pin or cannot be read
after the update, the card says the pin is not confirmed and the exit is 1.

A pinned run needs the installed version
(`hermes --version`); if it cannot be read, the run is refused. All stops and
what to do about each: [Exit codes](troubleshooting.md#exit-codes).

> [!NOTE]
> One pinned run has been done against a real Hermes: a `repair` of v1.0.8 pinned
> to v1.0.8. `check` refused a pin to v1.0.7 there, as intended. A pinned move to
> another version has only been tested with fakes.

#### Pinning in a script or a scheduled task

Run the look-only check first, update only when the `Target:` line says `OK`
and the exit code is 0, then run the update with the same pin. All of Safe
Update's screen output goes to stderr, so capture both streams. (If the pin is
already installed and a newer release is out, the check line reads `OK
(installed; ... not applied)` and the update step then ends as up to date,
exit 0.)

Windows, `pin-update.cmd`:

```bat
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
the first time; see the [FAQ](troubleshooting.md#faq)):

```bash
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
[Exit codes](troubleshooting.md#exit-codes). Neither has been run against a real Hermes yet.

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
one on that path.

> [!NOTE]
> It has recovered one real GitHub timeout, in a `check`; the
> same retry of the second check in a pinned run has only been tested with fakes.

### GitHub token (optional)

A token is never required. Without one, GitHub allows 60 API requests an hour
per IP address; a token raises that to 5,000. No scopes are needed for public
data.

Hermes v1.0.8 already finds a token for its own GitHub lookups (`GITHUB_TOKEN`,
`GH_TOKEN`, then `gh auth token`). Safe Update's own GitHub API calls (release
lookup, compare, main's tip, the mirror's calls) look for a token in this
order:

- the `GITHUB_TOKEN` environment variable,

- `GH_TOKEN`,

- then the file
named by `github.token_file` in `safe-update.yaml` (trimmed; an empty file, a
file larger than 4 KB or one with spaces inside is ignored with a log note;
the log warns once if other users of the PC can read it).

It does not run
`gh auth token`. The file is the new part: it is for people who keep a token
in a file and not in the environment.

The log records the source (`token: env GITHUB_TOKEN`, `token: file <path>`,
`token: none`) and the HTTP status of a failed call (401/403, rate limit with
its reset time), never the token.

A token GitHub rejects (401) gives one
warning and the run continues without it.

A token from `github.token_file`
is also handed to Hermes' own `hermes update --check` (as `GITHUB_TOKEN` in
that command's environment only; never argv, hooks, other children or the
log). The log then says
``token: file <path> (also given to Hermes' own `update --check` as GITHUB_TOKEN; not to `hermes update`)``.

It is not given to `hermes update` itself: that command restarts
gateways, which would keep the token in their environment. Tokens set in your
environment pass through to `hermes update` and gateways as usual; the token
file never does.

Without a token in your environment, `hermes update` looks up
its release with a token in Hermes' own `.env`, or `gh auth token`, else
anonymous, and can hit GitHub's 60 requests an hour. If so it exits with "No
update was applied": nothing changed, and Safe Update reports it.

> [!NOTE]
> The token
> file has only been tested with fakes.

---

Previous: [What a run does](running.md) · Next: [Maintenance and hooks](maintenance.md)
