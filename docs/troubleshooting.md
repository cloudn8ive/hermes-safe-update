# Exit codes, troubleshooting and FAQ

<sub>[README](../README.md) · [Install](install.md) · [What a run does](running.md) · [Channels and pinning](channels.md) · [Maintenance and hooks](maintenance.md) · [Plugins, skills, tools](extras.md) · [Desktop settings](settings-migration.md) · [Configuration](configuration.md) · [Platforms and limits](compatibility.md) · **Exit codes and FAQ** · [Comparison](comparison.md)</sub>

Look up an exit code or a message, or find an answer.

<details>
<summary><b>On this page</b> (24 sections)</summary>

- [Exit codes](#exit-codes)
  - [What exit 4 covers](#what-exit-4-covers)
  - [Other cases](#other-cases)
- [Troubleshooting](#troubleshooting)
  - [Exit 5, "not a source checkout"](#exit-5-not-a-source-checkout)
  - [Exit 2](#exit-2)
  - [Exit 4](#exit-4)
  - [Exit 4, "would move Hermes back" (only with `update.older_release: ask` or `--allow-rollback`)](#exit-4-would-move-hermes-back-only-with-updateolder_release-ask-or---allow-rollback)
  - ["Waiting for stable" although a release is out, in a shallow clone](#waiting-for-stable-although-a-release-is-out-in-a-shallow-clone)
  - [Exit 4, "update check failed", GitHub rate limits](#exit-4-update-check-failed-github-rate-limits)
  - [`Target: vX NOT REACHABLE (...)` (exit 4)](#target-vx-not-reachable--exit-4)
  - [Exit 3 after waiting](#exit-3-after-waiting)
  - [Exit 6](#exit-6)
  - ["Hermes output changed" warning](#hermes-output-changed-warning)
  - [Settings still missing after `migrate-settings`](#settings-still-missing-after-migrate-settings)
  - [Garbled symbols in the progress display](#garbled-symbols-in-the-progress-display)
  - [Hermes said "up to date" but something is still broken](#hermes-said-up-to-date-but-something-is-still-broken)
- [FAQ](#faq)
  - [Does it replace `hermes update`?](#does-it-replace-hermes-update)
  - [Where should I run it?](#where-should-i-run-it)
  - [Does it need Python?](#does-it-need-python)
  - [Where is the log?](#where-is-the-log)
  - [How long does it take?](#how-long-does-it-take)
  - [Can I schedule it?](#can-i-schedule-it)

</details>

## Exit codes

| Code | Meaning | What to do |
|---|---|---|
| 0 | done: updated and verified, check finished, already up to date,<br>• waiting for stable (the stable release does not contain your newer build yet; a pinned run only when the pin is installed),<br>• Hermes itself held the build ("Hermes did not update: it held this build"; nothing failed),<br>• or a pinned run whose pin is already installed while a newer release is out (`Pinned vX; vY available, not applied`) | Nothing. For the pin case, change or remove the pin when you want the newer release. |
| 1 | the update ran but needs attention, or an unexpected error;<br>• a gateway that is still not on the new code after Safe Update's one restart (`RESULT: PROBLEM`);<br>• a pinned run where Hermes still went newer than the pin ("Hermes went to vY, newer than the pin vX", red `Target` row);<br>• a pinned run whose update ran but whose installed version afterwards is below the pin, has commits past it or cannot be read, or where Hermes stayed on another build ("the pinned release vX is not confirmed");<br>• a run that asks nobody and left an unfinished update alone because an earlier attempt failed or Safe Update's own log could not be read (its card says "was not retried");<br>• `maintain`: an `offline` hook failed, timed out or was skipped, a process or gateway had `state.db` open while a hook ran, a compaction you asked for did not run, or the gateway did not come back | Read the RESULT line and the card rows marked for attention, then the log.<br>• Pin overshoot: Hermes is now on the newer release; Safe Update cannot install an older tag, so going back is by hand.<br>• Unfinished update: run Safe Update at a terminal or `repair`. |
| 2 | no way to run Hermes was found: the `hermes` launcher is missing and (for `run` and `check`) Hermes cannot be run through its managed Python either | Check `paths.hermes_home` and that `hermes` runs. |
| 3 | cancelled before anything changed (you, a declined question, a timeout, idle wait exceeded, the desktop app would not close, untested platform declined); also Ctrl+C during `maintain` once Hermes is closed (an offline hook may have changed the database; the text says so) | Run again when sessions are idle, or raise `tunables.idle_wait_max_s`. |
| 4 | pre-flight stop, nothing closed (details below) | Read the STOP line in the output or log. |
| 5 | not a managed source checkout: nothing changed | See [Supported installs](compatibility.md#supported-installs). |
| 6 | settings command refused because the desktop app is running | Close the desktop app, including its tray icon, and run it again. |
| 64 | bad command line or invalid configuration | The message names the option or the line of `safe-update.yaml`. |

### What exit 4 covers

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
| 4 | `update check failed` (STOP "could not check for updates (see above); nothing was changed"), after `update --check attempt 2 of 2 failed too` in the log | Hermes could not tell which release or commit is waiting. On a release channel a GitHub timeout or connect error was retried once after 20 seconds and failed again. Other failures are not retried. | Check the connection, wait and run again. For a rate limit (60 requests an hour without a token) set a token: [GitHub token](channels.md#github-token-optional). |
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

### Other cases

`mirror setup` has its own meaning for three codes: 1 is a download or
cron-job failure, 2 is no free space or no location for the mirror, 3 is
"declined". `mirror refresh` exits 0 or 1 and prints nothing (see
`logs\update-mirror.log`).

Ctrl+C while the tool is still waiting or asking for confirmation ends the
run with code 3.

(The one exception is the repair offer on the up-to-date
screen: Ctrl+C, like any key but `R` and like the timeout, ends it with code 0
and the "up to date" card.)

Ctrl+C while
`hermes update` is running reaches Hermes itself (it shares the
console). The run then ends with code 1, because something may already have
changed.

## Troubleshooting

### Exit 5, "not a source checkout"

Your Hermes is a packaged install, or
the home folder is not where the tool looks. Set `paths.hermes_home`.

### Exit 2

No way to run Hermes was found: the `hermes` launcher is
missing, and Hermes could not be run through its managed Python either. Windows: the launcher is expected in
`<hermes home>\bin`. macOS and Linux: in `<checkout>/.hermes/bin/hermes`,
`~/.local/bin/hermes` or `<hermes home>/bin/hermes`. Check
`paths.hermes_home`.

### Exit 4

Read the STOP line in the output or log: marker held by
another update, Hermes' checkout lock held (the message says by whom; wait
for that update, or end the leftover process it names), an administrator
terminal (open a normal one, or pass `--allow-elevated`), `tools\` entries
your account cannot open (run the printed `takeown` / `icacls` commands in
an administrator terminal, or set `preflight.acl_check: warn`), less than
`tunables.min_free_gb` free, the update check failed (offline?), or the
updater was started from inside a Hermes chat
(run it from a normal terminal or a shortcut; updating would stop the
process that runs it. `--check` works anywhere).

### Exit 4, "would move Hermes back" (only with `update.older_release: ask` or `--allow-rollback`)

Your checkout is newer than the latest
stable release. Nothing was changed. Run `hermes-safe-update channel` to see
the channel, `channel set main` to follow main, or run
`hermes-safe-update run` yourself and answer `Y` to go back on purpose. With
the default (`update.older_release: wait`) there is no stop: the run ends
with exit 0 and "Waiting for stable: ..." and Hermes stays as it is.

### "Waiting for stable" although a release is out, in a shallow clone

A
shallow clone cannot prove that a release contains your checkout, so by
default the run waits (exit 0) and says it could not confirm it (with
`update.older_release: ask` an attended run asks and an unattended run
stops, exit 4).

Fix: make the clone full with `git fetch --unshallow` in the
Hermes folder, or set `update.channel: main`.

The same wait happens when
GitHub could not compare the release (rate limit, offline) and the release
commit is not in the checkout yet; the next run tries again.

### Exit 4, "update check failed", GitHub rate limits

Without a token GitHub
allows 60 API requests an hour per IP address, and a shared office, VPN or
school address can use that up. Safe Update's own calls and Hermes' release
lookup both count against it. On a release channel a check that fails on a
GitHub timeout or connect error is retried once after 20 seconds; any other
failure, a rate-limit answer included, is not retried.

What to do: wait for
the limit to reset (the log gives the reset time for Safe Update's own calls),
or give it a token. Set `GITHUB_TOKEN` or `GH_TOKEN` in the environment, or
put only the token in a file and set `github.token_file` in
`safe-update.yaml` ([GitHub token](channels.md#github-token-optional)).

The log line
`token: none` means no token was found and calls go out anonymously;
`token: env GITHUB_TOKEN` or `token: file <path>` means one was used.

> [!IMPORTANT]
> Do not
> write the token into `safe-update.yaml` itself: an inline `github.token` key
> is rejected.

### `Target: vX NOT REACHABLE (...)` (exit 4)

The pin cannot be met by the
release Hermes would install. The cause is in the brackets; the table under
[Exit codes](#exit-codes) lists each one and what to do.

### Exit 3 after waiting

Sessions stayed busy for 30 minutes. Nothing was
changed. Try again when idle, or raise `tunables.idle_wait_max_s`.

### Exit 6

Close the Hermes desktop app, including any tray icon, and run
the settings command again.

### "Hermes output changed" warning

The dependency cleanup could not read
its helper's output. The update itself may still be fine. Please open an
issue with the log lines around the warning.

Other places that read Hermes output do not warn if the wording changed;
if a step shows "unknown" and you think it should not, say so in an issue.

### Settings still missing after `migrate-settings`

Run it with
`--dry-run` and read the first line (`from X to Y`). If the target is
wrong, pass `--origin http://127.0.0.1:PORT`. Go back with
`revert-settings`.

### Garbled symbols in the progress display

On Windows use Windows
Terminal; on macOS and Linux use a terminal with a UTF-8 locale and a font
that has the symbols. Or run with `--plain`, or change `theme.glyphs`.

### Hermes said "up to date" but something is still broken

If the last
update crashed, current Safe Update says so (a `last update` row) and
finishes it. If nothing is recorded, run `hermes-safe-update` at a console
and press `R` at the offer, or run `hermes-safe-update repair`. For a
desktop app that stays unverified, the summary row names `hermes desktop
--force-build`.

## FAQ

### Does it replace `hermes update`?

No, it runs it. It adds the waiting, the
verification and the settings handling around it.

### Where should I run it?

From a normal terminal, a shortcut or a scheduled
task, not from a terminal inside the Hermes desktop app, because it closes
that app.

### Does it need Python?

No. It uses Hermes' own managed Python for two
optional steps (the gateway pause probe and dependency cleanup). If that
Python is missing, those steps are skipped or reported as unknown; see the log.

### Where is the log?

`<hermes home>\logs\safe-update.log` (macOS and Linux:
`<hermes home>/logs/safe-update.log`, by default `~/.hermes/logs/`). Your home folder
appears as `~` and the local app-data folder as `%LOCALAPPDATA%`. Session
titles and ids never go into the log (the screen shows them; the log only
counts busy sessions), and neither does the mirror folder. Commit hashes,
versions and your hook names do appear. Read an excerpt before you paste it,
but it should hold no names or folders of yours.

### How long does it take?

The progress footer estimates from your last 5
matching runs, and from built-in numbers before there is any history. The
desktop build is the slow part, several minutes. With little history it says
"rough" (see [Known limitations](compatibility.md#known-limitations)).

### Can I schedule it?

Yes, it is meant for that: use `--unattended`. One
unattended update started by a Windows scheduled task has run and verified
(see [Platforms](compatibility.md#platforms)); nothing else has been tried as a scheduled job.

- Windows: `hermes-safe-update --unattended --no-elevate` (`--no-elevate`
  means it never shows an admin prompt; it has no effect elsewhere). Do not
  set the task to "Run with highest privileges": an elevated run stops with
  exit 4 before closing anything (unless you add `--allow-elevated`, which
  is not recommended: it leaves files your normal account cannot update).
- macOS and Linux (cron, a launchd agent or a systemd timer; all untested):
  run `hermes-safe-update --unattended --accept-untested`, with the full path
  to the binary because a scheduler has a short `PATH`.

  The first run records
  that you accept the untested platform in `safe-update.json`, so later jobs
  may drop `--accept-untested`; without it and without that record an
  unattended run stops with exit 3.

  On Linux a scheduler has no desktop
  session: the tool then does not reopen the desktop app (it says why) and
  the settings step ends with a warning that Electron needs a graphical
  session; the update itself is not affected.

  If the scheduler stops the job
  (a timeout, `systemctl stop`, a closed terminal), `SIGTERM`/`SIGHUP` end
  the run like Ctrl+C and the update marker is released.

  The Hermes cron job
  of `mirror setup` runs `mirror refresh`, which never asks the
  untested-platform question.
- A scheduled `--unattended` run never offers the repair. It does finish an
  update that did not finish (closing Hermes for it), once per unfinished
  update.

  A later run does not close Hermes for it again and exits 1, so the
  task shows "needs attention": it logs a WARN line and says
  "was not retried" when the earlier attempt stopped before `hermes update` or
  Safe Update's own log cannot be read, and reports what is true then (with no
  new commit: "up to date") when the earlier attempt got as far as `hermes
  update`. Read that attempt's own summary or log if it failed.

---

Previous: [Platforms and limits](compatibility.md) · Next: [Comparison](comparison.md)
