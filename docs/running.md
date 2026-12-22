# What a run does, and repair

<sub>[README](../README.md) · [Install](install.md) · **What a run does** · [Channels and pinning](channels.md) · [Maintenance and hooks](maintenance.md) · [Plugins, skills, tools](extras.md) · [Desktop settings](settings-migration.md) · [Configuration](configuration.md) · [Platforms and limits](compatibility.md) · [Exit codes and FAQ](troubleshooting.md) · [Comparison](comparison.md)</sub>

What happens from start to finish, and what the tool does about an update that
was cut off. The same run stage by stage: [how-it-works.md](how-it-works.md).

**On this page**

- [On the screen](#on-the-screen)
  - [Demo](#demo)
- [What a run does](#what-a-run-does)
  - [Pre-flight stops, in short](#pre-flight-stops-in-short)
- [An update that did not finish, and repair](#an-update-that-did-not-finish-and-repair)
  - [Repair](#repair)

## On the screen

<img src="img/screen-tour.png" width="880" alt="The whole screen during a run, with five numbered parts: the first line with the tool name and version, the Check stage heading, its result rows, the question to press Y, and a footer with a progress bar at 14 percent, the elapsed time and the five stages.">

1. The tool and its version.
2. A stage, with its number and start time.
3. What the stage found, one row each. (This run was pinned, hence the `Target` row.)
4. A question, marked `?`. The run waits for your key.
5. The footer: progress, elapsed time, what is happening now, and the five stages.

The program's own output from its end-to-end tests; names and versions are made up.

The first line of every run, `--check` included, names the tool and its
version: `Hermes Safe Update · v0.1.2` (`Hermes Update Check · v0.1.2` for
`--check`), in a real console window and in plain text alike. The same
version is in `hermes-safe-update --version` and on the `start` line of
`safe-update.log`.

A normal run shows a progress footer in a real console window. In a pipe, a
scheduled task, or with `--plain` (also `TERM=dumb`,
`HERMES_SAFE_UPDATE_PLAIN=1`) it prints plain text instead. `NO_COLOR` keeps
the footer and only drops the colours.

When Hermes is up to date, an interactive run does not exit at once: at a
real console it offers `R` to repair for up to 10 minutes (any other key
ends it, exit 0), and, when you configured an `offline` hook or a session
database can be compacted, `M` for [maintenance only](maintenance.md#maintenance-without-an-update-maintain).
That offer is never made with `--unattended`, `--yes`,
`--force` or `--check`, or when output or keyboard is redirected.

### Demo

A 77-second narrated walk through a full update. GitHub starts videos muted: click the speaker icon for sound.

https://github.com/user-attachments/assets/d2798695-e279-455a-ae3e-eb5af340a5ae

The same video is in the repository as [`docs/demo.mp4`](demo.mp4). It replays
the program's own recorded screen output from its end-to-end
tests, sped up: nothing was installed or closed, and every name, path and
session id in it is made up.

## What a run does

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/flow-run-dark.png">
  <img src="img/flow-run-light.png" width="720" alt="Flow of a run. Install check, then read-only pre-flight checks; these can end with exit 5, exit 4, or exit 0 when there is no update. If Hermes is not running, there is nothing to close and no question. If it is, the run waits until sessions are idle and asks for Y; A, 30 busy minutes, no, or no answer in 10 minutes end with exit 3. Up to here nothing in Hermes has changed. Then it closes Hermes, runs your offline hooks, runs hermes update and verifies. If the new version is up, settings are carried over and post-update hooks run; if not, both are skipped. Either way Hermes is reopened if it was open. Exit 0 when verified, exit 1 when not.">
</picture>

The normal path. The steps below have the special cases: a pinned run, for
example, checks once more right before `hermes update` and can still stop there
([diagram](channels.md#pin-a-release)).

1. **Install check.** If this is not a managed source checkout (see
   [Supported installs](compatibility.md#supported-installs)),
   it says which updater to use and stops (exit 5).
2. **Pre-flight.** Everything here only reads, and a stop is exit 4 with
   nothing closed.

   On Windows it checks:

   - Is this an administrator terminal?

   - Is another update running (the update marker, and Hermes' checkout lock,
   which a killed update's leftover child can keep held)?

   - Can your account
   open the entries in Hermes' `tools\` folder (an elevated install leaves
   some it cannot)?

   Then: is there enough free disk (5 GB by default)? Is the
   checkout dirty?

   Then it asks whether an update
   exists.

   - On the main channel: a local mirror first if you set one up, then
   the GitHub API, then `hermes update --check --branch main`.

   - On a release
   channel (stable): Hermes' own `hermes update --check`, which names the
   release.

   It predicts whether Python or Node dependencies will be
   reinstalled, so the time estimate is closer.

   On Windows ARM64 with Python
   dependencies about to be rebuilt it also looks for the build tools Hermes
   will otherwise try to install (a warning by default).

   Which channel it
   uses is explained in [Update channel](channels.md#update-channel-stable-or-main). The
   new stops, their settings and how to fix each one are in
   [docs/how-it-works.md](how-it-works.md) and
   [docs/configuration.md](configuration.md#preflight).

   It also looks
   (read-only, never a stop) for an update that did not finish; see
   [below](#an-update-that-did-not-finish-and-repair).

   If Hermes is up to
   date and nothing is unfinished, an interactive run offers `R` to repair
   before it ends (see the same section).
3. **Look for running processes**: desktop app, gateway, backends, kernels. If
   there are none, the run skips step 4 and does not ask for a `Y`.
4. **Wait.** If anything is about to be stopped, it reads every profile's
   `state.db` (read-only) for sessions active in the last 3 minutes. While
   any are active it waits. You can press `A` to abort or `F` to go ahead
   anyway.

   Then it asks for a final `Y` (10 minutes, then it aborts;
   `--delay N` changes that).

   When the run is special the question says so:
   the last update did not finish, or this is a repair. After `R` at the
   repair offer there is no second `Y`.

   If you answer more than a minute after the
   prompt, it checks the sessions once more before closing: if a chat has
   become busy it goes back to waiting for idle and asks again.

   Whatever the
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
   process that has `state.db`, `state.db-wal` or `state.db-shm` open.

   If
   the process list cannot be read, the gateway cannot be stopped, or
   something holds the files, the hooks are **skipped** (one warning, an
   attention row per hook) and the update goes on.

   That check is not a
   guarantee: a `hermes chat`, a dashboard or a backup tool that Safe Update
   does not know is only found by its open files, which macOS and Linux
   cannot tell, so **a hook must do its own check** that nothing else holds
   the database (and must never pass `--force` to `hermes sessions optimize`,
   which refuses on its own while the store is held).

   Unless you set
   `statedb.backup: off`, Safe Update also makes a verified copy of every
   session database (any size) after Hermes is closed and the gateway is
   stopped, right before the hooks: the rollback point for what they change.
   A copy made earlier in the run (before the compaction question, or for
   the update) does not count, because it would lack everything written
   while the run waited and closed Hermes.

   After the hooks Safe Update looks
   again for a process or gateway that has the database open; one that
   appeared while a hook ran is an attention row (the hook ran with a holder
   present).

   They also run on a repair or when finishing an
   unfinished update, with or without `--unattended`, and never in `check`.

   For maintenance on an up-to-date Hermes without a `hermes update` use
   [`maintain`](maintenance.md#maintenance-without-an-update-maintain). See [Hooks](maintenance.md#hooks).
6. **Update.** It runs `hermes update --yes --keep-stash` with a hard time
   limit (90 minutes): with `--branch main` on the main channel, with
   `--channel stable` when `update.channel` is `stable`, and with no channel
   flag when it follows a release channel that Hermes chose (Hermes then
   applies its own). If Hermes' own gateway pause fails before changing
   anything, it stops the gateway and retries once.
7. **Verify.** If a gateway was running before the update, it must report
   the new commit and be running (it is started again if it is not, unless
   Hermes left it stopped on purpose).

   - If it is running but still on the
   old code, only that gateway is restarted (once, then checked again; other
   profiles' gateways are not touched, and the start runs even while they
   are up). If it does not come back, the `Stale gateway` row says so and the run
   ends with `RESULT: PROBLEM` (exit 1).

   - If none
   was running, none is required and none is started.

   Hermes' own
   desktop-build check must pass.

   Hermes' known false "fleet
   version" warning does not turn a good update into a failure. (Hermes
   v0.22 reports it as a follow-up with exit code 0; the summary then shows
   it as a "Not finished" row.)

   An exit code 1 that only means Hermes could
   not confirm its own relaunch of the gateway also counts as OK, but only
   when Safe Update sees that gateway running the new code and nothing else
   failed; the summary then shows a `Gateway check` row.

   If the update
   was interrupted before this step and a gateway that ran before is down,
   the end of the run starts it again, and so does this step, except after a
   hold by Hermes or a half-finished update (`Gateway rescue` row).

   After the update the
   `hermes` launcher is looked up again, because the update can replace it
   (`Launcher` row). Diagram and details: [docs/how-it-works.md](how-it-works.md#verification).
8. **Settings.** Back up and migrate the desktop settings if the address
   changed (see [Desktop settings](settings-migration.md)). Hermes is closed at this point.
9. **Hooks, only after a verified update:** your `post-update` hooks run
   while Hermes is still closed (not when Hermes itself held the build and
   nothing was updated; the `post-relaunch` hooks still run then, because
   Hermes was closed and reopened).
10. **Reopen** the desktop app if it was running (setting
    `desktop.relaunch`: `always` also reopens it when you had already closed
    it before starting the update, `never` leaves it closed; see
    [docs/configuration.md](configuration.md)), then run your
    `post-relaunch` hooks (only if the app was reopened). This happens after a
    failed verification too.
11. **Housekeeping, only after a verified update:** remove old dependency
    sets, refresh the cua-driver if the update asked for it. A failure in
    a hook or here is a warning; it never turns a verified update into a
    failed one.
12. Print a summary card and exit. The card has a `Channel` row (which
    channel the run used and why).

    After a verified update it also says,
    in one line each, if `main` moved while the update ran (`Newer`; on a
    release channel: if a newer release was published), and why the desktop
    app was not reopened (`Hermes app`).

    Rows that report what Safe Update
    did about the gateway or the launcher (`Gateway check`, `Stale gateway`,
    `Gateway rescue`, `Double launch`, `Launcher`) are notes; the check behind
    them is not: a gateway that is still not on the new code after the one
    restart makes the result `PROBLEM` (exit 1).

    A run that finishes an unfinished
    update or repairs says so in its headline ("Unfinished update finished and
    verified", "Repair finished and verified") and its `Version` row reads
    "unchanged; no new commits".

### Pre-flight stops, in short

(All exit 4, nothing closed. `check` shows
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
check unavailable"; the access walk finds nothing).

> [!NOTE]
> **What has run for real:** the lock test against byte-range
> locks held by other processes (a helper process, and Python's own
> `msvcrt.locking` when Python is on the PATH); the access test against a
> temporary folder with a deny-read permission, and read-only on a healthy
> Hermes install (nothing found); the elevation test only checks that its
> answer agrees with the token of the test process.
>
> **Not run for real:** an
> elevated `run`, entries left behind by a real elevated install, the lock
> test against a real running `hermes update`, the ARM64 lookup on an ARM64
> machine, the Scheduled Task fallback of the gateway start, and an exit-1
> update from an older Hermes; those paths are covered by automated tests with
> fakes and synthetic Hermes output only.

The stages in more detail: [docs/how-it-works.md](how-it-works.md).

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
  unfinished update.

  If an earlier attempt already failed, or if Safe Update's
  own log cannot be read (so it cannot tell), a run that asks nobody leaves it
  alone: it ends with exit 1 ("needs attention", so a scheduled task shows
  it) and a card "The last update did not finish, and it was not retried:
  nothing was changed" that names the reason and says how to finish it (run
  Safe Update from the Start menu or a terminal), not with "Hermes is up to
  date".

  It also writes a WARN line to the log, which stays at every
  `logging.level`.

  An attempt that got as far as `hermes update` counts as made: the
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

### Repair

<img src="img/screen-repair-offer.png" width="820" alt="Hermes is up to date. A question offers R to repair the install, says any other key ends the run, and that it ends by itself in 10 minutes. The footer says: waiting for your answer.">

The program's own output from its end-to-end tests; names and versions are made up.

When Hermes is up to date and nothing is unfinished, an
interactive run (output and keyboard both a console; not `--unattended`,
`--yes`, `--force` or `--check`) offers one window of 10 minutes: "Press R to
repair this install: Hermes closes and the update steps run again
(dependencies, builds, gateway restart) ... Any other key ends the run
without repairing".

The plugin, skill and tool questions
([Plugins, skills and tools](extras.md#plugins-skills-and-tools-extras)) come first, so the offer is the last thing asked (it can no longer be
followed by an update).

Only `R` goes on, and it replaces the final `Y`; the
wait for busy sessions, the checkout-lock look and the pre-flight stops still
apply, and the plugin settings are read again right before the repair's
`hermes update`, so a plugin you just updated is the baseline of the guard.

Any other key, Ctrl+C or the timeout ends the run as before: the "up to date"
card, exit 0.

The offer is skipped when the run already knows it would stop (low disk,
inside a Hermes chat, missing ARM64 build tools with `preflight.arm64_toolchain:
stop`: the run ends as "up to date", exit 0, and a line says why; in the default
`warn` mode the offer is made, the toolchain is not mentioned on a run that
repairs nothing, and the warning comes once after the `R`).

`hermes-safe-update repair` is the same without
waiting for the up-to-date screen: it goes ahead with no new commits, asks
the usual `Y` and takes `--yes` and `--unattended` like any run. `--force`
still runs without new commits too, with the ordinary wording.

> [!NOTE]
> Of all this, only the `repair` command has run against a real Hermes (once,
> pinned to the installed v1.0.8). The rest is covered by automated tests with
> fakes and has not run after a real crash.

---

Previous: [Install](install.md) · Next: [Channels and pinning](channels.md)
