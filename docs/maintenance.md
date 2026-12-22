# Maintenance, hooks and big databases

<sub>[README](../README.md) · [Install](install.md) · [What a run does](running.md) · [Channels and pinning](channels.md) · **Maintenance and hooks** · [Plugins, skills, tools](extras.md) · [Desktop settings](settings-migration.md) · [Configuration](configuration.md) · [Platforms and limits](compatibility.md) · [Exit codes and FAQ](troubleshooting.md) · [Comparison](comparison.md)</sub>

Work on Hermes' databases while it is closed, your own commands around an
update, and session databases over 1 GiB.

**On this page**

- [Maintenance without an update (`maintain`)](#maintenance-without-an-update-maintain)
  - [The run lock](#the-run-lock)
- [Hooks](#hooks)
- [Big session databases (state.db over 1 GiB)](#big-session-databases-statedb-over-1-gib)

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
   [What a run does](running.md#what-a-run-does) (gateway stopped, nothing holds the
   databases, a verified copy first). A hook sees `HERMES_SAFE_UPDATE_STAGE=offline`,
   `HERMES_SAFE_UPDATE_RESULT=unknown` and `HERMES_SAFE_UPDATE_MODE=maintain`.
7. The gateway(s) that ran before are started again and counted. On Windows
   `gateway start --all` brings back every profile's gateway; on macOS and
   Linux a plain `gateway start` brings back one, and the card says
   "N of the M gateway processes that were stopped run again; start the
   others, one per profile, with: `hermes -p <profile> gateway start`" (not run
   on a real Mac or Linux box).
8. Hermes is reopened as `desktop.relaunch` says (`auto`: if it was running;
   `always`: also if it was closed, only when the maintenance had no problem and
   not unattended; `never`; `--no-relaunch` beats all). The `post-update` and
   `post-relaunch` hooks do **not** run: they react to an update.
9. Its own card, "Maintenance done." or "Maintenance needs attention", with a
   row per hook (`name (offline)`), the gateway line and the time.

Exit code:

- **0** when every step did what it was for.

- **1** when an `offline`
hook failed, timed out or was skipped (a process still held `state.db`, no
verified copy could be made, the gateway could not be stopped), when a
process or gateway had `state.db` open while a hook ran (found by the look
after the hooks, also when the hook itself exited 0), when a
compaction you asked for did not run, or when the gateway did not come back:
the hooks are the whole job here, so unlike an update a problem is not just a
warning (a scheduled task shows it).

- Ctrl+C is exit 3 and does not claim that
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
  unfinished update.

  A hook of the killed maintenance may still be running
  (a hook has its own console): while a process you did not start has
  `state.db` open (seen only while no Hermes process runs), or the last update
  did not finish, nothing is started, the card says so, the lock stays, and
  the next run that finds nothing holding `state.db`, or the run that closes
  Hermes (at its end), puts it back. What already runs counts as paid.

  The
  lock of an update or repair that was killed is handled the same way, by any
  run that is not a `check`, an up-to-date one too (unless the last update is
  unfinished: then nothing is started on that tree until it is finished); the
  update marker and the unfinished-update logic take over the rest.

  A debt
  that stays unpayable for more than a week is given up with a warning.
- **A lock that cannot be used** (the folder is read-only, a dead lock cannot be
  deleted) stops the run with exit 4 before anything is closed; the message
  names the lock file and says to delete it if no run is going.

  A lock whose
  process is gone, whose pid is now a process your account cannot open
  (Windows) or a different process, or, for a lock with no `ct:` line, that
  was started before the last boot, is dead on its own; it is never waited on
  forever.

  A Safe Update run under another account (or as SYSTEM) cannot be
  opened by yours and is judged dead.
- **A script that restarts the gateway** (a watchdog, a scheduled task) should
  leave it alone while the lock's pid is alive, as it does for the update
  marker: Safe Update stops the gateway on purpose for the offline hooks,
  and a forced stop leaves `gateway_state.json` at `running`, which such a
  script reads as a crash.

  Read the first line of `.hermes-safe-update-run`
  as a pid (digits only, 1 to 4294967295; anything else, or a `ct:` line that
  is not a plain number, means a malformed lock: ignore the file); if that
  process is alive and can be opened, and, when the file has a `ct:` line, was
  created at that time (unix seconds, give or take 2 s), skip the restart; if
  it is gone, ignore the file.

  A lock without a `ct:` line that was started
  more than 2 s before the computer last booted is dead too (the boot rule
  applies only without `ct:`, which proves the process by itself).

  Hermes' own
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

```bat
schtasks /Create /TN "Hermes maintenance" /SC WEEKLY /D SUN /ST 03:30 ^
  /TR "\"%LOCALAPPDATA%\Programs\hermes-safe-update\hermes-safe-update.exe\" maintain --unattended --plain"
```

## Hooks

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/hooks-timeline-dark.png">
  <img src="img/hooks-timeline-light.png" width="720" alt="Timeline of the four hook points. pre-close runs while the app is open and the gateway runs. Then Hermes closes and the gateway stops: offline hooks run with both down. hermes update brings the gateway back on the new code. post-update runs with the app still closed and the gateway running. Then Hermes reopens and post-relaunch runs.">
</picture>

- `post-update` runs only after a verified update, `post-relaunch` only if the
  app was reopened.
- The gateway is stopped at this point only when there is offline work (an
  `offline` hook or a compaction). Otherwise it runs until `hermes update`
  pauses it.
- `maintain` runs only the `offline` hooks.

A hook is your own command, run at a fixed point: `pre-close`, `offline`,
`post-update` or `post-relaunch`.

It is an argument list, not shell text. It
gets six variables in its environment (stage, result, the Hermes home, the
checkout, Hermes' Python and the mode, `update` or `maintain`; exact meaning in
[docs/configuration.md](configuration.md#hooks)), and its last output
line appears on the summary card. A failing or slow hook is a warning only.

`offline` runs with Hermes closed *and* the gateway stopped, before
`hermes update`: use it for work on `state.db` that needs no process holding
the file. `post-update` is too late for that, because the gateway is back
by then.

Safe Update checks, before the hooks, what it can see holding the
databases (see step 5 of
[What a run does](running.md#what-a-run-does)) and skips the hooks when something does; it
cannot see every program (a `hermes chat`, a dashboard, a backup tool), so
the hook has to check for itself that nothing else has the database open.

An `offline` hook without `timeout_s` gets 30 minutes (the others 5): a
timeout kills the hook, VACUUM included, in the middle of its work.

The same
hooks run in [`maintain`](#maintenance-without-an-update-maintain) with
`HERMES_SAFE_UPDATE_MODE=maintain`. (`when: offline` needs this version of the
tool; an older `hermes-safe-update` refuses a config that has it.)

A ready-made `post-update` hook that keeps your edited bundled skills up to
date lives in [examples/hooks/bundled-skill-merge](../examples/hooks/bundled-skill-merge)
(Windows `.cmd` and macOS/Linux `.sh` wrappers; tested on Windows and, in
WSL2, on Linux; not on a Mac).

## Big session databases (state.db over 1 GiB)

`hermes update` leaves a `state.db` over 1 GiB out of its pre-update snapshot.
Safe Update shows the sizes in every run (`check` included), offers Hermes'
own `sessions optimize-storage` compaction on an attended run (Hermes 0.23 or
newer only; after Hermes is closed, with the gateway stopped, before the
update; it never fails the update), and keeps its own verified copy of any
database that is still over the limit, attended or not.

The compaction is
offered only for a database where Hermes has work to do (an older search-index
layout, an interrupted optimize, leftover tables); one already on the compact
layout is not asked about and the gateway is not stopped.

Whether Hermes has
work is decided by Hermes' own `fts_optimize_available()`, asked with Hermes'
own Python on a throwaway copy of Safe Update's verified copy (never the live
database), so a new Hermes release needs no change here; `check` makes no copy
and says the question is settled during the update.

Only when Hermes' own
check gives no answer does Safe Update fall back to a read-only mirror of that
function, which is trusted for Hermes 0.23.0 to 0.23.6.

| Setting | Default | Values |
|---|---|---|
| `statedb.compact` | `ask` | `ask`, `off` |
| `statedb.backup` | `on` | `on`, `off` |
| `statedb.min_free_gb` | `10` | GB that stay free after a copy or compaction |

Details: [docs/configuration.md](configuration.md#statedb).

---

Previous: [Channels and pinning](channels.md) · Next: [Plugins, skills, tools](extras.md)
