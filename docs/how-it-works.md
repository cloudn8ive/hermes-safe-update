# How it works

This is the user-level description of one `hermes-safe-update` run. The
package layout, decisions and file formats are in [design.md](design.md).

A run is a list of stages. A stage either continues or stops the run with
an exit code. `--check` runs only the look-only stages: it never closes,
stops, updates or reopens anything, and never moves HEAD or touches the index
or working tree of the checkout. Like `git fetch`, it may refresh the local
mirror and fetch new commits and `v*` tags into the checkout's git data
(stage 2), and it writes its own log and timing history.

| # | Stage | What happens | Can stop the run |
|---|---|---|---|
| 0 | install check | Is this a managed source checkout with a `hermes` launcher? Packaged installs get advice instead. If there is no working launcher, `run` and `check` try to run Hermes through its managed Python (see "The launcher" below). | exit 5; exit 2 when no way to run Hermes is found (no launcher, and the managed Python route fails too) |
| 1 | local | Running elevated (administrator)? Is another update's marker held by a live process? Does a process hold Hermes' checkout lock (an update running, or a child a killed update left behind)? Can your account open Hermes' `tools\` entries (an elevated install leaves some it cannot)? Free disk at least `min_free_gb`? Dirty checkout (information only)? Current commit. Did the last update finish (a `last update` row; see "An update that did not finish" below)? All of these only read; see "Pre-flight stops" below and `preflight` in configuration.md. | exit 4 |
| 2 | remote | Which channel (see below), then: is there an update? On main: local mirror, then GitHub API, then `hermes update --check --branch main`. On a release channel: Hermes' own `hermes update --check` (the release it names; a checkout already newer than the release waits for the next one only if stable is Hermes' unchosen default, otherwise the update would move it back, so Safe Update waits for stable by default and the rollback guard asks only with `update.older_release: ask`). Predicts Python and Node dependency reinstalls (against the release commit on a release channel). On Windows ARM64 (Hermes' managed Python is the `win32-arm64` one), when Python dependencies are expected to change (or cannot be told), it also looks for the ARM64 C++ tools and `clang.exe` the way Hermes does (also when the run goes on without new commits), and warns (or stops, `preflight.arm64_toolchain: stop`) if they are missing. Before the repair offer it only looks: with `stop` and the tools missing no repair is offered; the warning of `warn` mode comes after the `R`. | up to date and nothing unfinished: exit 0 (an interactive run first offers `R` to repair; an unfinished update is finished instead of ending here). Check failed, release not resolvable, a stable request on a Hermes without channels, an update that would move Hermes back to an older release (only with `update.older_release: ask`: the rollback guard, which asks first when attended; by default the run waits for stable and exits 0), `repair`, `--force` or finishing an unfinished update while waiting for stable (refused), or missing ARM64 build tools with `arm64_toolchain: stop` on a run that goes ahead: exit 4 |
| 3 | procs | Classify running processes: desktop, gateway, backend, kernel. On Windows, probe whether Hermes' own gateway pause would work. | |
| 4 | wait | If anything will be stopped: sessions busy in the last `idle_window_s` (default 180 s) make it wait. Attended: `A` aborts, `F` goes on. Unattended: waits up to `idle_wait_max_s`. Then the `Y` confirmation (skipped by `--yes` and `--unattended`; it waits `confirm_timeout_s`, default 600 s, and if the answer comes more than a minute after the prompt the busy-session check runs once more and a busy chat sends the run back to waiting for idle). Right before the close stage, in every mode (also after `F`, with `--yes`, `--unattended`, after a long idle wait), the checkout lock is probed again when the last probe is more than a minute old; a lock now held ends the run with exit 4 before anything closes. On a release channel the checkout's commit is read once more at the same point: if it is not the commit the pre-flight saw (the stable hold and the rollback guard decided from that one), the run stops with exit 4 before anything closes. | exit 3 (exit 4 for a held lock or a changed checkout) |
| 5 | close | `pre-close` hooks, graceful close with `graceful_close_s` to finish, force only after that, stop leftover backends and kernels, then claim the update-in-progress marker. | exit 3 if the app will not exit |
| 5b | offline hooks | Only when an `offline` hook is configured, after the optional database compaction and before `hermes update` (also repair and finish runs, unattended too, never in `check`): stop the gateway (the compaction's stop, not repeated), then **check** what it can see holding the session databases (an unreadable process list, a desktop, backend, kernel or gateway process, a live gateway pid it does not recognise, and on Windows any process with `state.db`, `-wal` or `-shm` open), make a verified copy of every database when `statedb.backup` is on, look once more, and only then run the hooks. Anything found, or a copy that cannot be made, skips the hooks with one warning and an attention row per hook. A hook must still check for itself: Safe Update cannot see every program. | warning only; Ctrl+C ends the run before the update (text: stopped part-way, may have changed the database) |
| 6 | update | `hermes update --yes --keep-stash` plus `--branch main` (main), `--channel stable` (`update.channel: stable`) or nothing (a release channel Hermes chose), capped at `update_timeout_s`. Progress follows Hermes' own output lines. When it ends, the `hermes` launcher is looked up again (the update can replace it). | |
| 7 | verify | If a gateway ran before the update: its `code_sha` equals the checkout commit and it is alive (started if it is down, restarted once if it runs the old code; see Verification). No gateway before: none required, none started. `desktop_update_verify` passes. | result "problem": exit 1 |
| 8 | settings | Back up and copy desktop settings to the origin the app uses now if it changed (workaround for settings lost when the renderer moved; see settings-migration.md). | warning only |
| 9 | hooks | `post-update` hooks (verified only), while Hermes is still closed. | warning only |
| 10 | relaunch | Reopen the desktop app as `desktop.relaunch` says: `auto` if it was running, `always` also if it was already closed (verified, attended runs), `never` not at all; `--no-relaunch` beats all three. Then run the `post-relaunch` hooks. | warning only |
| 11 | cleanup | Remove old dependency sets (Windows, verified updates only). | warning only |
| 12 | cua | Refresh cua-driver if the update deferred it (verified updates only). | warning only |
| 13 | summary | Summary card, timing history saved, optional mirror offer. The `Version` row counts the commits really installed (git on the old and new HEAD). After a verified update, a quick best-effort look (API, then `git ls-remote`, a few seconds) adds a `Newer` row if `main` moved meanwhile; a `Channel` row names the channel and why; on a release channel the `Newer` row reports a newer published release, never main moving; an app that was not reopened gets a `Hermes app` row. Rows about the gateway and the launcher (`Gateway check`, `Stale gateway`, `Gateway rescue`, `Double launch`, `Launcher`; see Verification) are notes and never change the result. | exit 0 verified, 1 problem |

## Maintenance without an update (`maintain`)

`maintain` (or `M` on the up-to-date screen) is a second list of stages for the
work of the `offline` hooks when nothing needs updating: install check, local
pre-flight, process listing, the wait and the `Y` of an update, the compaction
question, close (no pre-close hooks, **no update marker**), compaction, the
offline hooks with their holder check and copy (stage 5b), then a stage of its
own that starts the gateway(s) that ran before and counts them, the relaunch
as `desktop.relaunch` says, and its own card. There is no remote check (so no
stable hold and no "up to date"), no `hermes update`, verify, settings,
`post-update`, `post-relaunch`, cleanup or cua stage. Nothing to maintain
(no `offline` hook, no compactable database) ends before anything is closed.
Exit 1 when an offline hook failed, timed out or was skipped, a compaction you
asked for did not run, or the gateway did not come back; Ctrl+C is exit 3.
Its timing records are kept apart from update records (`kind: maintain`).

## Which channel a run uses

Hermes updates from `stable` (the latest published release) or `main` (every
commit). `update.channel` in `safe-update.yaml` (`follow`, `stable` or `main`;
`--channel` for one run) decides what Safe Update does about it:

1. `main`: `--branch main`, as Safe Update always did before channels. It
   works on every Hermes version.
2. `stable`: `--channel stable`. A Hermes that does not list `--channel` in
   `hermes update --help` stops the run in the pre-flight (exit 4) before
   anything is closed.
3. `follow` (the default): read Hermes' own choice, offline and read-only. The
   install id comes from `hermes update --install-id`, the record from
   `update.installs.<id>.channel` in the Hermes home's `config.yaml`; with no
   record Hermes uses stable for a checkout whose `origin` is the official
   GitHub repository and main otherwise. Main (or a Hermes without channels)
   behaves exactly like mode `main`. Any other channel passes no channel flag
   and Hermes' `--check` is the judge. If the offline read fails, the bare
   `hermes update --check` names the channel on its first line.

A run never writes Hermes' channel setting. Only `hermes-safe-update channel
set stable|main` does, and it asks Hermes to (`hermes update --set-channel`).

On a release channel the stage 2 verdicts are Hermes': an available release
proceeds; "up to date" and "no newer release ... waits for the next release"
end the run with exit 0 (nothing to do, unless an update that did not finish is found, which is finished; an interactive run offers `R` to repair first); `Could not resolve the stable source
channel` (GitHub unreachable) is a pre-flight stop with Hermes' reason; text
that matches nothing is a warning and a stop, never a silent success.

### Stable hold (the default) and the rollback guard

On the stable channel, with `update.older_release: wait` (the default), Safe
Update never moves Hermes back. Stage 2 works out how the release Hermes named
stands against the installed commit (Hermes' "newer than the selected release",
then git: `merge-base --is-ancestor` both ways, with a shallow clone counting as
no proof; when the release commit is not in the checkout, GitHub's compare of
`HEAD...tag`). Only a release that contains the installed commit is updated to.
An older, diverged or unproven release ends the run like an up-to-date one:
exit 0, a card "Waiting for stable: this build (...) is N commits newer than
stable vX; Safe Update stays on it until a stable release includes it.", nothing
closed or changed, also for `--unattended` and `check`, and no repair offer.
`repair`, `--force` and finishing an unfinished update are refused with exit 4
while it waits, because they would run `hermes update` for the stable channel
and Hermes moves back with no question; the message names `--channel main` for
one run and says that this also updates Hermes to the newest main commits. `update.older_release: ask` (or `--allow-rollback` for one run) restores
the guard below.

### Rollback guard (`update.older_release: ask`)

If Hermes says the checkout is newer than the selected release, or git does
(`git merge-base --is-ancestor <release> HEAD`; Hermes v0.21.6 and v0.21.7
call an older release "available"), updating would move it back to that
release, and Hermes does not ask first. The git test runs in stage 2, before
anything is closed. A release commit that is not in the checkout is a forward
update in a full clone; in a shallow clone a move back cannot be ruled out. Safe Update
stops before it closes anything. Attended, it asks for an explicit `Y` naming
both versions (`--yes` does not skip it; any other key or a timeout is exit
4). `--unattended` never rolls back: exit 4, and the message names the
command to do it by hand (`hermes-safe-update run`, attended, or `hermes
update`). `--force` does not skip it, and a release check that fails or times
out stops the run (exit 4) with or without `--force`.

## An update that did not finish

A crash can stop `hermes update` halfway. In the pre-flight a run asks, read-only
and never as a stop, whether the last update finished: Hermes' newest update
record (in the root Hermes home), Safe Update's own log, a leftover update
marker. One yes is enough; an update that you finished by hand with `hermes
update` afterwards does not count. It is shown as a `last update` row in the
pre-flight (`Last update` in the summary of `--check`). With no new commits the
run then does not end "up to date": it goes through close, update and verify
and the 10-minute question names the unfinished update. `--unattended` and
`--yes` finish it once; a run that asks nobody and may not retry ends with a
card "The last update did not finish, and it was not retried" (exit 1, with a WARN line in the log). When
Hermes is up to date and nothing is unfinished, an interactive run offers `R` to
repair. Details: [An update that did not finish, and
repair](running.md#an-update-that-did-not-finish-and-repair), and design.md 3.2.

## Nothing changes before the point of no return

Stages 0 to 4 change nothing in Hermes or its settings. (Stage 2 may fetch
commits into the checkout from the local mirror, after refreshing the mirror
from GitHub if it is stale; the tool also writes its log, timing history and
cache files.) The first action that affects Hermes is stage 5, after
you have confirmed (or an unattended run has waited out the busy sessions).
Cancelling before that leaves Hermes running, no marker, and says "Nothing
was changed" on the card (exit 3).

## What "busy" means

A session counts as busy if, in any profile's `state.db`, it has not ended,
it had activity within the idle window, and it is not a cron session. The
database is opened read-only. If it cannot be read (locked, unknown schema,
corrupt) the tool treats that as busy and says so; it never guesses idle.

## Closing the desktop app

The app gets a normal close request, which lets it save its state. If it is
still open after `graceful_close_s`, the log explains why it probably is
(for example a "still working" confirmation dialog), and only then is it
force-closed. Leftover backend and kernel processes of this Hermes home are
stopped afterwards. Hermes' gateway is not touched here; Hermes' own update
pauses and resumes it.

## The gateway pause problem

On some builds `hermes update` on Windows maps every running gateway to a
profile first and aborts, before changing anything, when it cannot. The tool
detects this read-only in stage 3. If it is blocked, or if the real update
dies there, it stops the gateway, runs the update again (once), and starts
the gateway afterwards. If it cannot stop the gateway it aborts without
having changed anything and restarts what it stopped.

## Verification

A run is a success only when:

1. the gateway reports the checkout's new commit and is alive (only if a
   gateway was running before the update), and
2. Hermes' desktop-build check passes with no output.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/flow-verify-dark.png">
  <img src="img/flow-verify-light.png" width="720" alt="How the result is decided. If a gateway ran before the update, it must be on the new code within 2 minutes. If it is not, it is restarted once, or started if it is down (not if Hermes stopped it on purpose), and looked at again. Then Hermes' own check of the desktop build runs. If hermes update ended with exit 0 and both checks are good, the result is OK, exit 0. Anything else is RESULT PROBLEM, exit 1.">
</picture>

Two known harmless exit-1 cases of `hermes update` still count as OK; see below.

### When `hermes update` holds the build

Hermes can hold on its own at apply time (v0.22.7, v0.23.0): when the channel's
release predates the gateway runtime your sessions use, it prints "This build is
newer than the \<channel> release ...: ... nothing to update to yet" and "Holding
at this build until a newer \<channel> release ships", finishes its "already up
to date" steps on the same code, and exits 0. If that wording is in the output,
the exit code is 0 and HEAD did not move, the run is reported as "Hermes did not
update: it held this build (...)": no Version row, a `Hermes held` row, exit 0
(not a problem, and not an update). The checks above still run, because Hermes
did its dependency and gateway steps; settings, cleanup, the cua refresh, the
plugin guard and the extras run as usual and Hermes is reopened. `post-update`
hooks do not run (nothing was updated); `post-relaunch` hooks do, because Hermes was closed and reopened. If HEAD moved
anyway, or the exit code was not 0, or "Update complete!" is there too, the
output of the update decides and the hold wording is only logged (a WARN when
HEAD moved). In a repair or an unfinished-update run the headline stays
"Repair finished and verified" and the `Hermes held` row is added.

`hermes update` should exit 0. Two exit-1 cases still count as OK, each only
when both checks above pass:

- Hermes sometimes exits 1 with "Fleet version check returned no rows" even
  though the update is fine. The tool reports OK and notes it. On Hermes
  v0.22 that line is a follow-up with exit code 0 and shows as a "Not
  finished" row instead.
- **Hermes could not confirm its own gateway relaunch** (hermes-agent
  #123971). The updater exits 1 after "Update complete!" because its own
  check of the relaunched gateway failed, though the gateway may be fine.
  Safe Update accepts that exit only when a gateway was running before, the
  exit code is exactly 1, "Update complete!" is in the output, every failure
  line (a line with `✗`, the last line of a Python traceback, or a line that
  starts with `Error:`, `ERROR:`, `error:`, `fatal:` or `FATAL:`) is one of
  the three known wordings ("Windows gateway relaunch after update was not
  verified alive", "Windows gateway restart could not be verified", "Windows
  gateway recovery failed:"), and Safe Update's own look at the gateway finds
  it alive on the new commit. One unexplained failure line, or a missing
  "Update complete!", and it stays a problem. The summary shows an amber
  `Gateway check` row with the Hermes line. According to Hermes' current
  source this error is now an owed follow-up with exit 0, so the exit-1 case
  needs an updater that is older than the code it installs. That behaviour of
  an older Hermes has not been seen by this tool; the rule rests on the issue
  report and is tested with synthetic Hermes output.

Anything else is reported as a problem, with the log path.

**A gateway that is up but on the old code.** If the gateway is alive after
the update but its `code_sha` is still the old commit (Hermes never moved it,
or its relaunch was not seen), Safe Update stops and starts it once and waits
for it to report the new commit. The `Stale gateway` row says what happened.
If the gateway is still not on the new code after that one restart, the run
ends with `RESULT: PROBLEM` (exit 1).
Only that gateway is stopped, with a plain `hermes gateway stop` and, if it
is still there after 20 seconds, a kill of that one process; never
`gateway stop --all`, which on macOS and Linux would stop the gateways of
every profile. The start is a plain `hermes gateway start`, never `--all`
(which sweeps every profile's gateway first), and it runs even when another
profile's gateway is alive; it counts only when a new gateway process appears.
If none does, the row says Safe Update stopped the gateway but could not start
it again, the log says so, and the run ends as a problem. It does not do this
when Hermes' own hold line is in the output (below), or when the checkout moved
without "Update complete!" (a half-finished update).
It never changes `Verified` by itself: only a gateway that then reports the
new commit makes the check pass.

**A gateway that is down.** At the verify step a gateway that ran before and
is not running is started with `hermes gateway start`. It counts as failed when the command exits non-zero or prints
Hermes' own "Gateway start via ... FAILED" line. Only then, and only if
Hermes printed a recovery hint naming a registered Scheduled Task
(`schtasks /Run /TN <name>`), Safe Update runs that task once and waits up to
a minute for a gateway process. The name is never assumed. When Safe Update,
and not Hermes, brought a gateway back that it had not stopped itself, a
`Gateway rescue` row says so, how (the task name if the task was used) and
for how long it was down.

**When the end of the run starts a gateway.** If the update is interrupted
or aborted after Hermes was closed and the verify step never ran (Ctrl+C
during `hermes update`, for example), a gateway that ran before and is down
now is started in the last step of the run. It is not started when:

- Hermes printed "Paused gateway(s) left stopped: ..." (it deliberately left
  the gateways it paused stopped, because the checkout is not whole; its next
  `hermes` command restarts them). The row reads "not started" and gives
  Hermes' reason. This hold is honoured at the verify step as well.
- the update stopped partway after the code changed (HEAD differs from the
  pre-flight commit and there is no "Update complete!"; if the commit cannot
  be read this counts as moved): a gateway started now could boot on a
  half-updated tree. The row says to run `hermes update` again.

A failure before HEAD moved does not block the start: the old code is whole.
The verify step, the last step and the restart of a stale gateway apply both
checks; the verify step applies the second only after an update that did not
finish (non-zero exit and no "Update complete!"), so a clean exit always
starts a down gateway. That includes the start of a gateway Safe Update
stopped itself (a pause gate it could not map): after a half-finished update
it is not started either, and the row says so.
These rows are notes. They never change `Verified` or the exit code, and a
start that fails adds a warning with the command to run by hand.

**Double launch.** If `hermes update` prints both "Restarting manual gateway
profile(s)" and "Restarting Windows gateway profile(s)" with a profile in
both, the `Double launch` row notes that Hermes relaunched that profile twice
(hermes-agent #126821). Different profiles in the two lines are normal and
give no row.

Hermes v0.22 folds several per-profile gateways into one on its first update;
only the main Hermes home's `gateway_state.json` is verified. A Hermes desktop
app from the MSIX or Store package running next to a source checkout is not
closed by Safe Update.

The gateway start, restart and Scheduled Task paths have run in automated
tests with fakes and synthetic Hermes output, not against a real Task
Scheduler or a real stuck gateway.

## The launcher

The update can replace or delete the `hermes` launcher (`bin\hermes.exe`),
and the gateway start, the desktop-build check, the version read and the
cua-driver refresh all run through it. Every `hermes ...` command of one run
goes through one shared route. After `hermes update` ends, if the launcher is
still there nothing changes. Otherwise Safe Update looks for it again: a
launcher that moved is followed, and when none works Hermes is run through
its managed Python with the command Hermes itself prints (`<python> -I -c
<bootstrap>`, from `hermes_cli/_launchers.py --print-runtime-command`). Safe
Update accepts that command only if it has the documented shape and its
Python lies under the Hermes home. The same route is used from the start for
an install with no launcher (a note says so). A `Launcher` row says when the
launcher changed, or that none worked (the checks that need Hermes could not
run). Only `run` and `check` do this; the other commands still exit 2 when
the launcher is missing. The printed command and `--version` were checked
read-only against a real current install; a launcher replaced in the middle
of a real update has not been seen, only simulated.

## Pre-flight stops

All of these run before the close stage, only read, and end the run with exit
4 and "Nothing was changed". Stage 1 checks them in this order: elevation,
update marker, checkout lock, `tools\` access, free disk. The elevation, lock
and access tests are Windows only: on macOS and Linux they do nothing (the log
says "checkout lock: not probed" or "elevation check unavailable", and the
access walk finds nothing); the marker and the disk check run everywhere. `check` runs them too and exits 4 on a held
lock or an unreadable `tools\` entry; only elevation is a warning there.

- **Elevation.** `run` stops when this process holds the full (elevated)
  half of a split UAC token, also with `--yes` or `--unattended`. An
  administrator with UAC off, or a standard user, is not elevated here.
  `--allow-elevated` goes on (the run notes it). `check` only warns. If the
  token cannot be read, the run goes on.
- **Checkout lock.** Hermes holds a byte-range lock on its checkout lock file
  for the whole `hermes update` process tree. Safe Update tries the same
  range without waiting and gives it back at once; a missing file is free and
  the file is never created. If it is held, the message says who: the live
  owner with pid, program (when known) and age; or, when the owner from the holder record
  has exited, the processes it started that still run (at most 5, a hint, not
  proof) with the `taskkill` remedy; or that the holder cannot be told. A lock
  file that exists but cannot be opened also stops. A probe that cannot be
  asked is not a stop.
- **`tools\` access.** Safe Update opens `tools\`, its entries and the
  first-level children of folder entries with your own token (cap: 400 opens
  or 2 seconds), plus a few other folders the update writes to. An entry
  under `tools\` that cannot be opened for reading stops the run by default
  (`preflight.acl_check`), is opened a second time after about 400 ms first
  (a refusal that clears, such as a file being deleted, is not reported), and
  prints the `takeown` / `icacls` repair commands for up to the first 5
  entries, then names `preflight.acl_check: "warn"` as the way to go on. If
  the cap (400 opens or 2 seconds) ends the walk early, an info line says how
  many opens it made. Ctrl+C ends the whole run (exit 3, nothing closed). Other refusals are warnings. A symlink or
  junction, a missing path or a sharing violation is never a finding. It is a
  shallow test: damage deep inside `node_modules` is not seen.
- **ARM64 build tools** (stage 2). When Hermes' managed Python is the
  `win32-arm64` build, an update is coming and Python dependencies will be
  rebuilt (or Safe Update cannot tell), it repeats Hermes' lookups for the
  Visual Studio ARM64 C++ tools (`vswhere`) and `clang.exe`. If either is
  missing it warns, or with `preflight.arm64_toolchain: stop` stops, because
  Hermes would start the Visual Studio Build Tools installer after Hermes was
  closed. If `vswhere` fails, nothing is reported. Safe Update installs
  nothing.

The elevated stop was tested only with a fake (it has not been run from an
elevated terminal), the ARM64 lookup only with synthetic folders (no ARM64 machine),
and the lock test only against locks held by other test processes.

## After the update

Settings migration and the `post-update` hooks run before the desktop app is
reopened (the app must be closed to change its storage). Cleanup, cua-driver
and the `post-update` hooks run only for a verified update, and each is wrapped: a failure adds a warning and never
changes the result. The update-in-progress marker is released in all cases,
but only if this process still owns it.

## Files it reads and writes

Under the Hermes home unless noted:

| Path | Who owns it | What the tool does |
|---|---|---|
| `safe-update.yaml` | you | reads |
| `safe-update.json` | the tool | machine state (mirror location, "never offer"); atomic writes |
| `logs/safe-update.log` | the tool | appends; rotated at `logging.max_size_mb` |
| `logs/safe-update-timings.json` | the tool | time history for estimates; atomic writes |
| `.hermes-update-in-progress` | shared with Hermes | claims after close, refreshes every 120 s, releases |
| `backups/settings-*` | the tool | settings backups |
| `backups/settings-migrations.json` | the tool | migration marker (which origins were migrated) |
| `cache/safe-update-settings/` | the tool | work dir for settings migration |
| `.hsu-*` folders inside the desktop data folder | the tool | temporary work copies for the verified swap; removed afterwards |
| `cache/safe-update-gc.py` | the tool | embedded dependency-cleanup helper, written then run with Hermes' Python |
| `cache/safe-update-trash/` | the tool | locked files of removed dependency sets are renamed into it |
| `cache/update-mirror.lock`, `logs/update-mirror.log` | the tool | mirror refresh lock and log |
| `scripts/hermes_safe_update_mirror.py` | the tool | small shim run by the Hermes cron job (`mirror setup` only) |
| `installs/<install>/environments/<old generation>` (old dependency sets) | Hermes | **deleted** by dependency cleanup, see below |
| `state.db`, `profiles/*/state.db` | Hermes | read-only |
| `cache/scratch/safe-update-fts-*` | the tool | throwaway copy of Safe Update's own `state.db` copy for Hermes' own compaction check; deleted right after (also on failure or timeout) |
| `gateway_state.json` | Hermes | read-only |
| `config.yaml` | Hermes | read-only: only the channel record `update.installs.<id>.channel`. Never written by a run; `channel set` asks Hermes to write it |
| `hermes-agent/.git/config` | Hermes/git | read-only: whether `origin` is the official GitHub repository (Hermes' default channel) |
| the desktop `Local Storage` folder | Hermes | read for plans; written only by the verified swap |

Dependency cleanup (stage 11, Windows only, verified updates only) **deletes**
old dependency generations under the Hermes home. Locked files are renamed
into `cache/safe-update-trash` instead. `mirror setup` clones the Hermes
repository (a full download) into the mirror folder and creates a Hermes cron
job that runs the shim above.

## Time estimates

The footer shows elapsed time, a bar and "about N min left". Estimates are
the mean of your last 5 matching runs per step (matching means same mirror,
source and dependency conditions where recorded). Before there is history it
uses the seed numbers from `tunables.step_seconds`. The bar never moves
backwards. Estimates are a guide, not a promise.

Time estimates learn from your own past updates. The first few updates, and
especially updates that change Node packages, can take longer than the
estimate says. When the tool has fewer than 3 earlier runs like the current
one, it adds "(rough: ...)" to the estimate. The same qualifier
appears on the pre-flight "Update time" row and the confirm prompt; the
footer shows "(rough)".

## Output modes

A real console gets a footer, colours and a taskbar progress indicator.
`NO_COLOR` keeps the footer and drops only the colours. A pipe, a
non-console, `--plain`, `HERMES_SAFE_UPDATE_PLAIN` or `TERM=dumb` gets plain
lines. No decision in
the update depends on which one is used.
