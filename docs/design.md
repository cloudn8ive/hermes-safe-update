# hermes-safe-update: design

Status: architecture of v0.1.0. The tool grew out of a set of personal
Python scripts and keeps their behaviour where it was sound; binding
decisions are numbered D1-D22 below. For a user-level
description see [how-it-works.md](how-it-works.md); for settings see
[settings-migration.md](settings-migration.md).

## 1. What the tool does

One static Go binary that updates a Hermes **managed source-checkout**
install without cutting off running work:

1. checks that an update exists and that it is safe to start,
2. waits until no session is busy (asks before stopping anything),
3. closes the desktop app gracefully (force only after a timeout),
   then, only if configured, runs the user's `offline` hooks with the gateway
   stopped and a checked-free `state.db` (between the optional compaction and
   the update),
4. runs `hermes update --yes --keep-stash` for the update channel in use (`--branch main` on main; D19),
5. verifies the result (a gateway that ran before runs the new code, desktop build verified; D21),
6. backs up and migrates the desktop's UI settings when the renderer origin
   changed,
7. runs the user's `post-update` hooks (Hermes still closed), reopens Hermes,
   runs the `post-relaunch` hooks, cleans up, prints a summary.

Everything personal (theme, numbers, start-tile restore, ...) is
configuration (`safe-update.yaml`) or a hook. The code is generic.

### 1.1 Which installs it handles (install kind)

| Install kind | Detected by (internal/hermes) | What the tool does |
|---|---|---|
| Managed source checkout (`%LOCALAPPDATA%\hermes\hermes-agent`, `~/.hermes/hermes-agent`) | `<home>/hermes-agent/.git` + launcher | updates it |
| macOS `Hermes.app` (DMG/ZIP) without a checkout | `/Applications/Hermes.app`, `~/Applications/Hermes.app` | steps aside: "use Check for Updates in the app"; exit 5 |
| Windows MSIX desktop without a checkout | MSIX package install location | steps aside: "updates come from the App Installer feed"; exit 5 |
| Anything else without a checkout (AppImage, deb, rpm, other layouts; these are not detected by name) | no `<home>/hermes-agent/.git` and no hint above matched | steps aside: "no Hermes source checkout found at \<folder>; update it the way it was installed, or set `paths.checkout`"; exit 5 |
| Docker | `/.dockerenv`, container cgroup | steps aside: "pull the new image"; exit 5 |
| Nix | `/nix/store` launcher | steps aside: "update through Nix"; exit 5 |

Stage 0 (`stepAside`) runs before anything else and changes nothing. A
checkout that also has a packaged app installed is still a checkout
(`hermes update` keeps the installed app current itself).

### 1.2 Platforms

| OS / arch | Release binary | Status |
|---|---|---|
| windows/amd64 (Windows 10) | yes | unit-tested; one real unattended update (started by a scheduled task) ran and verified on Windows 10 22H2 amd64, and the Start-menu and Ctrl+K launches were tried. The settings migration was run in a sandbox on a copy of a real desktop settings store and in an automated test on synthetic data, both with the real Electron. On the real update the settings step failed, because that Hermes range removed renderer-server.ts; this was fixed afterwards (file:// detection, backup when detection fails) and covered by unit tests and a read-only dry run, and one real settings migration (`http://127.0.0.1` to `file://`) has run since the fix; see compatibility.md |
| windows/amd64 (Windows 11) | yes | expected to work; not yet tested |
| windows/arm64 | yes | builds; not run on arm64 hardware |
| darwin/arm64, darwin/amd64 | yes | **untested**: cross-compiled and vetted; unit tests run in CI on macOS on pushes to `main` and on pull requests; no real Hermes update has been run on a Mac |
| linux/amd64, linux/arm64 | yes | **untested**: same as darwin; unit tests run in CI on Linux (also with the race detector) and as Linux test binaries on a real kernel (WSL2) in an audit; no real Hermes update has been run on Linux, and Linux desktop packaging is disabled upstream, AppImage paths are unverified |

The matrix is the set of OS/arch pairs Hermes itself runs on (Tier 1 plus
Intel macOS, which upstream builds). On macOS and Linux the tool prints a
warning and asks for confirmation once per machine: a Y (or
`--accept-untested`) is remembered in `safe-update.json` (`accepted_untested`,
per OS), so later runs, scheduled ones included, do not ask again. Without a
remembered answer, `--unattended` needs `--accept-untested` once (otherwise
exit 3). Only commands that close, update or write ask: `run`, `mirror setup`,
`channel set` and the settings commands that change something (`migrate-settings`,
`backup-settings`, `revert-settings`). `check`, `channel`, `list-backups`,
`migrate-settings --dry-run`, `mirror refresh` (run by the Hermes cron job,
which cannot pass the flag), `mirror status`, `version` and `--help` never
ask: they close and update nothing. (`check` may `git fetch` into the
checkout's git data and refresh the mirror; HEAD and the working tree stay as
they are.)

## 2. Package layout

```
cmd/hermes-safe-update/   CLI parsing, wiring, exit codes
internal/apperr/          sentinel errors -> exit-code table
internal/config/          YAML + machine JSON + env + flags
internal/fsx/             atomic write, rename retry (D6)
internal/execx/           the only way to run children
internal/logx/            slog handler, path redaction, rotation
internal/timings/         steps, history file, estimator
internal/platform/        OS interfaces, stubs, fakes; per-OS backends
                          (*_windows.go, *_darwin.go, *_linux.go, *_unix.go)
internal/hermes/          install, sessions, gateway, contracts
internal/update/          the flow, hooks runner, summary
internal/ui/              VT renderer + plain renderer
internal/mirror/          optional local git mirror
internal/gc/              dependency-generation cleanup
internal/cua/             cua-driver refresh / logon task
internal/settings/        settings backup/migrate/revert + JS
internal/testutil/        golden files, fake clock
scripts/                  build-all.sh (canonical) + build-all.ps1; dev-version.sh|ps1 (version of a local build)
```

Dependency direction (no cycles): `config`, `fsx`, `apperr`, `logx`,
`execx`, `platform`, `timings` are leaves or near-leaves; `hermes`,
`mirror`, `gc`, `cua`, `settings`, `ui` depend on them; `update` depends on
all of those through interfaces; `cmd` wires concrete implementations.
Business logic never checks `runtime.GOOS`: it receives a
`*platform.Platform` (and `platform.NewFake()` in tests).

Third-party modules: `go.yaml.in/yaml/v3` (config). Also used: `golang.org/x/sys` (Windows APIs),
`golang.org/x/term` (POSIX raw keys), `modernc.org/sqlite` (pure-Go,
read-only `state.db`). New dependencies need a strong reason.

## 3. The flow

`internal/update` runs a list of `Stage{Key, Run, Skip}`. A stage returns
nil to continue or an `apperr` sentinel to stop. The footer advances on the
stage key (`timings.UpdateSteps`); inside the update stage, lines of
`hermes update` output advance it through `hermes.UpdateTriggers`.

| # | Stage key | Group | What | Stops with |
|---|---|---|---|---|
| 0 | stepAside | - | install kind != checkout -> advice | `ErrNotCheckout` (5) |
| 0 | - | - | no launcher and (for `run`/`check`) no launcher-free route either: with `Locator.AllowDirect` the install is located with `LauncherPrefix` (D22) | `ErrLauncherMissing` (2) |
| 1 | local | Check | in this order, all read-only (D20): elevated token (`checkElevation`: `run` stops unless `--allow-elevated`, `check` warns); marker held by a live pid (v1 or v2: a recorded creation time must match, a live `delegate:` pid counts); Hermes' checkout lock held (`checkCheckoutLock`, `hermes.CheckoutLock` over `platform.LockProbe`); did the last update finish (`findUnfinished`, 3.2: a `last update` row, never a stop; it runs after the marker and lock stops on purpose, see 3.2); `tools\` entries the token cannot open (`checkACL`, `hermes.ACLChecker` over `platform.Access`; `preflight.acl_check`); free disk >= `min_free_gb`; dirty checkout (info); HEAD | `ErrPreflightStop` (4, D1) |
| 2 | remote | Check | main: mirror -> GitHub API -> `hermes update --check --branch main`; npm/pydeps prediction against `origin/main`. Release channel: Hermes' own `--check` is the verdict; for an available release the target is the release commit, never main: `Mirror.SeedRelease` puts the tag into the checkout (mirror refreshed first if it lacks the tag), then git (`ResolveRelease`: the tag if local and at the commit Hermes named, else the commit by its 12-digit prefix, ambiguity = unknown) or `compare/<HEAD>...<tag>` gives the commit count and the npm/pydeps change; nothing resolvable = unknown, never a guess. Last, `checkARM64For` (D20): `win32-arm64` managed Python + update coming (new commits, or a run that goes on without them, finishing or repair: the dependency step runs whatever the commit check said) + pydeps true or unknown -> `hermes.ARM64Tools` (PATH, `Program Files\LLVM\bin`, VS LLVM dirs, vswhere); `preflight.arm64_toolchain`; decided once per run when the run goes ahead; the R question only looks (a side-effect-free probe, kept for the run): `stop` mode with the tools missing makes no R offer ("A repair is not offered: ...", exit 0), `warn` mode prints nothing until the R is pressed | up to date and nothing unfinished: exit 0 (an interactive run first offers R, 3.2); check failed: 4; ARM64 tools missing with `arm64_toolchain: stop` on a run that goes ahead (new commits, finishing, `repair`, or R): 4; with nothing to do the tools are not a stop (the R offer is withheld instead) |
| 3 | procs | Check | process classes (desktop/gateway/backend/kernel); Windows pause-gate probe | - |
| 4 | wait | Close Hermes | if anything will be stopped (D2): busy sessions -> A/F prompt (attended) or wait (unattended, real elapsed time, D3) up to `idle_wait_max_s` (`waitForIdle`); then Y confirm unless `--yes`/`--unattended`, `confirm_timeout_s` (600). A Y that came more than `confirmRecheckAfter` (60 s) after the prompt, and not after F, re-reads the busy sessions (`busySessions`; unreadable = busy); busy -> back to `waitForIdle` with a fresh idle budget, then the prompt again. Last, in every mode (F, `--yes`, `--unattended` included): `recheckLockBeforeClose` probes the checkout lock again when `Run.lockProbedAt` is more than `lockRecheckAfter` (60 s) old; held -> exit 4, nothing closed; then, on a release channel, `recheckHeadBeforeClose` reads HEAD again and a HEAD that is not `Facts.HeadFull` (or cannot be read) is exit 4, nothing closed (S1: the hold and the rollback guard decided from the pre-flight HEAD) | `ErrCancelled` (3) |
| 5 | close | Close Hermes | pre-close hooks; graceful close; force after `graceful_close_s` with blocker diagnosis; leftover backends/kernels; **claim the marker only now** (Hermes' format v2 with our creation time where it is readable in Hermes' clock, i.e. Windows; else v1) | `ErrCancelled` (3) if the app will not exit |
| 5b | hooks_offline | Close Hermes | skipped unless an `offline` hook is configured (`noOfflineHooks`); after the optional `statedb` compaction, before `hermes update`: `stopGatewayForOffline` (the strict form of `stopGatewayFor`, shared with the compaction: an unreadable process list, or a live `gateway_state.json` pid that is not a classified gateway, is "not stopped"; `Facts.GateStopFailed` stops a second attempt; `Facts.GatewaysStopped` counts what was stopped), then `offlineHolders` (classified desktop/backend/kernel/gateway, an unclassified live state pid, a process-list error = held, and where `platform.Access` can say (Windows) a sharing violation on `state.db`, `-wal`, `-shm`), then `copyBeforeOfflineHooks` (`statedb.backup` on: a verified copy of every database that has none made after the close and the gateway stop (`CopyResult.AfterClose`, set by `dbQuiet`: `Facts.Closed` and `Facts.GateDown`); a copy made before the close does not count; a failed copy skips the hooks), `offlineHolders` again, then `runHooks(offline, "unknown", each)` with a start line and a heartbeat (`hookHeartbeat`). The hooks run **one at a time**: `ExecHooks.Run` calls `each` after every hook (exit 0 too, not only after a timeout or Ctrl+C), the stage answers with `holdersNow`, and a holder found stops the loop: the hooks after it do not start and each gets a "skipped" attention row (`skipRemainingOfflineHooks`). The holder itself is an attention row ("the hook ran with a holder present") plus `Facts.OfflineProblems` (exit 1 in maintain, a warning row in an update); `Facts.GatewayMidHook` when a gateway is among them. `holdersNow` looks at the classified processes (a classified process is a holder at once), at the pid in `gateway_state.json` (`stateGatewayPID`: not when the record says `stopped`/`startup_failed`, not when the process was created after the record's `updated_at`), and at the files (a finding with no Hermes process behind it is probed `dbProbeTries` = 3 times, 1 s apart, before it counts). Anything found = one warning (`skipOfflineHooks`) + an attention row per hook (key `name (offline)`) + `Facts.OfflineProblems`; Ctrl+C = `apperr.StoppedPartWay` (an `ErrCancelled`, exit 3, text without "nothing was changed"; the `finally` steps reopen Hermes and restart the gateway); same flow for repair/finish and for `maintain`, not in `check` | WARN only in an update; `ErrCancelled` on Ctrl+C |
| 6 | gateway_stop .. restart | Update, Build, Finish | `hermes update` (no `--gateway`), timeout `update_timeout_s`, gate retry once. `Facts.UpdateStarted` is set when it starts; the time of the "Stopping Windows gateway" line is kept (`GW.TStop`). When it ends, `reresolveLauncher` (D22) | - |
| 7 | verify | Finish | gateway `code_sha` == HEAD and alive, only if a gateway ran before the update (pre-flight process list or a live pid in `gateway_state.json`; none before = not required, not started); alive on a different `code_sha` -> `restartStale` once; not alive -> start, unless `gatewayStartAllowed` says no (D21); `desktop_update_verify` (D17); known false fleet warning; tolerated relaunch exit (D21) | sets `Facts.Verified`; never flipped later |
| 8 | settings | Finish | if verified and `auto_migrate`: backup -> migrate (Hermes is closed now) | WARN only |
| 9 | hooks | Finish | post-update hooks (verified only), Hermes still closed | WARN only |
| 10 | relaunch | Finish | `desktop.relaunch`: `auto` = if the desktop was running; `always` = also if it was closed at the start, but only verified and not `--unattended`; `never` = no; never with `--no-relaunch`. Then post-relaunch hooks (whatever the result) | WARN only |
| 11 | cleanup | Finish | dependency-generation GC (verified only; Windows) | WARN only |
| 12 | cua | Finish | cua-driver refresh when the update deferred it (verified only) | WARN only |
| 12b | extras | Finish | v0.7.0 `internal/extras`, `update/extras.go`: plugins (`hermes plugins check-updates --json`), hub skills (`hermes skills check`), `pm doctor` faults, check-only `pm update --check`, the stale-stable row; read-only probes side by side with time limits, one row each (`Facts.ExtraRows`). v0.8.1: plugins whose install record (`plugins/.install-metadata.json`, `hermes.PinStore`) says `--ref` or cannot be read are never offered (`PluginsResult.Held`, re-read in `UpdatePlugin`); the v0.23.0 catalog notice of `hermes update` (`Facts.CatalogNotices`, parsed in `readApplyOutput`, lines hidden by `outputFilter`) is folded into the Plugins row (`noticeText`; `noticeFallback` when the probe does not run). Runs after the relaunch and cleanup of a verified update (never in the closed window); in the check flow after `cua_status`; a run that ends early (up to date, waiting for stable, the unfinished card of `engine.go`) runs it once before its card (`runExtras`, `Run.extrasDone`). Apply (`extras.plugins`/`skills` = `ask`): only attended (console, no `--unattended`/`--yes`, no Hermes chat env or chat ancestor) and only on a verified Hermes (`applyBlock`), Y only, one question per plugin (the memory provider named, last), `hermes plugins update <name>` (no `--force`), then a read-only check (exit code, still enabled, `memory.provider` unchanged); no file is written. The plugin guard (12a, `update/pluginguard.go`) watches the Hermes update itself. Never `pm update`/`repair`/`install`; never touches the checkout | WARN only |
| 12a | plugin_guard | Finish | the pre-flight reads `plugins.enabled`, `plugins.disabled`, `memory.provider` (`Facts.PluginsBefore`); after any run that ran `hermes update` (also an interrupted one, report only, from `finally`) `extras.Compare` finds plugins newly in `plugins.disabled` (Hermes leaves them in `plugins.enabled`, so leaving enabled is not the signal) and a cleared/changed provider; enable runs with stdin closed and a timeout and is verified by re-reading config, not by wording. Hit: WARN + `Plugins` row; attended and verified: one Y-only question, then `hermes plugins enable <n>` and, only if that worked and the provider was cleared from that plugin, `hermes config set memory.provider <old>`. Otherwise the commands are printed. Never edits `config.yaml` | WARN only |
| 13 | summary | - | card, timings saved (also in plain mode, D5), mirror offer. v0.8.1: when `hermes update` printed its own hold (`hermes.ParseApplyHold`), exited 0 and HEAD did not move (`Facts.HermesHeld`, set in `readApplyOutput`), the headline is "Hermes did not update: it held this build (...)", there is no Version row, a `Hermes held` row is added, the exit code is 0; verify/settings/cleanup/cua/guard/extras still run (Hermes ran its up-to-date tail), post-update hooks are skipped (`heldNoUpdate`), post-relaunch hooks run; the "Holding" line may be replaced by Hermes' unrestored-stash notice, then the "This build is newer" line alone is the hold and the Hermes held row names the stash; the re-check in `UpdatePlugin` returns `StatusPinned` (not a refusal); in a repair/finish run (`Again`) the headline stays and only the row is added. The Version row counts HEAD_before..HEAD_after with git only when the new HEAD descends from the old one (a rewind says `moved back N commits`; diverged histories get no number); fallback: the `Found N new commit(s)` contract, then (main only) the forecast. The `Channel` row (after Version, also in the check card) names the channel and why: the update output's `Update channel:` line, else the check's, else the plan (`--channel`, `update.channel in safe-update.yaml`, `set in Hermes`, `Hermes default`); the Source row describes the mirror as of the check (the seed reports `Refreshed`/`Current`); after a verified update `Mirror.NewerThan` (GitHub API compare, else `git ls-remote` plus a read-only `merge-base --is-ancestor`; 4+5 s limits, 6 s overall) may add a `Newer` row (on a release channel `Mirror.NewerRelease` instead: GitHub `releases/latest`, strict `vX.Y.Z`, not a draft or prerelease, then `compare/<HEAD>...<tag>` status `ahead` = "release vX was published while this ran"; main moving is never reported there): any failure omits it and it never changes `Verified` or the exit code; `Hermes app` says why the app was not reopened. `gatewayRows` and `launcherRow` add the rows `Gateway check`, `Stale gateway`, `Gateway rescue`, `Double launch` and `Launcher` (Attention verdict; D21, D22) | exit 0 verified / 1 problem |

### 3.0 The maintain flow (`ModeMaintain`)

`Flow(ModeMaintain)` (stages.go, maintain.go) is the second stage list, for
the offline hooks on a Hermes that needs no update. `hermes-safe-update
maintain` starts it; on the attended up-to-date screen `M` (offered next to
`R` when `offlineHooksConfigured` or a database can be compacted) sets
`Run.toMaintain` and `Mode`, and `Execute` swaps the rest of the list from the
`procs` stage on (`Estimator.SetKind(KindMaintain)`; the same step list as an
update with the update-only steps expected to skip, so the footer and the
"about N min" work unchanged).

| Stage | Differs from the update |
|---|---|
| `stepAside`, `local`, `procs` | no `remote` (no check, no stable hold, no `--force`); the inside-a-chat stop applies; no ACL check, no channel probe, no plugin snapshot; a low-disk reading is a row, not a stop (the copy and the compaction check `statedb.min_free_gb` themselves) |
| `wait` (`stageMaintainWait`) | "nothing to maintain" (no offline hook and no compactable database) ends the run here with `errNothingToMaintain` (exit 0, before anything closes); the same after the compaction question when it was declined (or the index is already compact) and no offline hook is configured (`stageStateDBPre`); else the update's wait and `Y`, with maintenance wording; the M answer was the confirmation (`Facts.Confirmed`) |
| `statedb_pre`, `statedb` | as an update, minus the copies "for the update" (a declined question copies nothing; only the compaction row, not the "too big for Hermes' pre-update snapshot" rows) |
| `close` (`stageCloseMaintain`) | no pre-close hooks, no `logFinishingAttempt`, **no update marker** (`closeHermes(forUpdate=false)`): a killed maintain run leaves no unfinished update behind. Every closing run (update, repair, maintain) claims the **run lock** right before the close (see 3.0.1) |
| `hooks_offline` | as stage 5b; hooks see `HERMES_SAFE_UPDATE_MODE=maintain` |
| `restart` (`stageGatewayRestore`) | `ensureGatewayRunning`, then `waitGatewayUp` (`tunables.verify_wait_s`), the running gateways are counted against `Facts.GatewaysStopped` (the shortfall is a problem here, a row in an update; Windows `start --all` serves every profile, a POSIX `gateway start` one) |
| `relaunch` | as `desktop.relaunch` says; "verified" for `always` means no maintenance problem (`relaunchOK`); no post-relaunch hooks |
| `summary` (`stageMaintainSummary`) | own card ("Maintenance done." / "Maintenance needs attention"); `ErrMaintenanceProblem` (exit 1) when `maintainProblems()` is not empty: an offline hook skipped, failed, timed out or interrupted, a compaction that was asked for and did not run, a gateway that did not come back |

No verify, settings, post-update hooks, cleanup, cua, plugin guard or extras.
`local` stops a maintain run with exit 4 while an update is unfinished
(`Facts.Previous`): the gateway would be restarted on a half-updated tree.
Ctrl+C after the close: `Execute`'s `finally` reopens and restarts as usual and
draws `maintainInterruptedCard` (exit 3). Timing records have `kind:
maintain` so update estimates do not learn from them.

### 3.0.1 The run lock (`.hermes-safe-update-run`)

Safe Update's own file in the Hermes home (`hermes.RunLock`, `update.RunLock`;
runlock.go). Not the Hermes update marker: Hermes treats that as "an update
owns this install" (its gateway `ensure`, the desktop relaunch, `venv_sync`
and the updaters wait or refuse), its body is a contract shared with other
tools (no room for a kind), and a dead marker is read as an unfinished update,
which a killed maintenance is not.

Body (plain lines): `<pid>`, `<started unix>`, `ct:<creation time, 3
decimals>` (when readable), `kind:run|repair|maintain`, `gateways:<n>`,
`desktop:0|1`, and `debtsince:<unix>` while it carries a debt (the age of the
oldest debt, kept across claims; the watchdog ignores it). Claimed by `claimRunLock` at the start of `closeHermes`, in both
modes (kind from `runKind`); `gateways` is written before each gateway stop
(`lockGateways`, and it only grows); released last in `finally`
(`releaseRunLock`, after the relaunch and the gateway restart).

*Parsing* (`parseRunLock`, the same rules as `gateway_watchdog.py`; both test
suites read `internal/hermes/testdata/runlock_vectors.json`): the first line is
a pid of ASCII digits, 1..4294967295, else the lock is malformed and dead; a
`ct:` line is digits with at most one dot, else the lock is malformed and dead
(no NaN, Inf, sign, exponent, hex, underscore); other lines are lenient.

*Claiming is atomic and fails closed* (`RunLock.Claim`): the body is written to
a temporary file in the same folder and hard-linked to the lock name, which
fails if the name exists, so the lock is never visible empty and two runs
cannot both create it (a file system without hard links falls back to
`O_EXCL`; the next rule covers its empty moment). A dead lock is replaced by
renaming it to a unique name (only one racer's rename finds it), reading the
renamed file back and comparing it with what was judged dead; if another run
replaced the lock in between, the renamed file is that run's live lock and is
linked back. A claim that fails for any other reason, or a dead lock that
cannot be moved away, is `ErrRunLockUnusable`: the run stops with exit 4
before it closes anything, and the text names the lock file and says to delete
it if no run is going.

*Staleness* (`RunLock.judge`, `State`): live means the pid is alive, **and**
(only where creation times are readable, `platform.CreateTimeReadable`, which
is Windows; elsewhere `RunLock.Created` is nil and this step is skipped) its
creation time can be read: a run under this user's account, elevated or not
(`--allow-elevated` exists), can be opened, so a pid that cannot be opened is
another account's or a service's process (for instance one that took over a
reused pid), not that run. What stays undetected is a Safe Update run under
another account or as SYSTEM, which would be judged dead. **And** the creation
time matches `ct:` within 2 s when there is one, **and**, only for a lock with
no `ct:` line, `started` is not older than the last boot (`platform.BootTime`,
the kernel's boot time, cut to whole seconds in Go and in the watchdog;
unknown = not used). A lock with a `ct:` line is not judged by the boot time:
a matching creation time already proves the same process, and the kernel's
boot time moves with a forward clock step while `started` does not. A lock file
that is empty or cannot be read counts as held while it is under 5 s old
(a modification time in the future counts as old) and as dead after; a
malformed body is dead at once. A lock is never live forever.

*What a dead run owed is never thrown away unpaid.* `stageLocal`
(`checkRunLock`, `recoverRunLock`): a live lock stops every run, check
included, with exit 4. A dead lock of kind `maintain` is not fed to
`findUnfinished` (it is a different file from the marker): the run says an
earlier maintenance was stopped part-way and, in `restoreAfterDeadMaintain`,
subtracts what already runs (a running gateway is no gateway debt, a running
desktop app no desktop debt), and for what is left asks the holder check
(`debtStartBlocked`): the killed run's hook has its own console and no Job
Object ties it to Safe Update, so it may still be writing `state.db`; while an
unknown process has the database open, or the process list cannot be read,
nothing is started. The check looks at unknown holders only while no Hermes
process (desktop, backend, kernel, gateway) runs: such a process explains open
files, and the check cannot tell its own hold from a hook's (an unknown holder
next to a running Hermes process is not seen; Restart Manager would name the
holders and is not used). Then it starts the gateway when `gateways > 0` and
none runs (not when `Facts.Previous` is set), reopens the desktop when
`desktop:1` and `desktop.relaunch` allows and no desktop runs (not when
`Facts.Previous` is set; a reopen that fails stays owed), and adds an "Earlier
maintenance" row. This is `restoreDeadRunDebt`, and it runs for a dead lock of
**any** kind in every run that is not a check, before the run knows whether it
will close Hermes, so an up-to-date run repays too. `GW.NotStarted` is saved and cleared around the restore, so
a refusal there does not become this run's own. Whatever was not put back stays
**owed** (`Run.owedGateways`, `Run.owedDesktop`): the dead lock is left in
place, and this run's own claim (right before it closes Hermes) replaces it,
carries `gateways`/`desktop` over into the new lock (`Claim` returns the
replaced info) and makes them this run's debt (`adoptDeadLock`:
`Facts.GatewayBefore`, `Facts.DesktopWas`), so its own end-of-run steps put
them back. If the pre-flight dealt with the lock, `adoptDeadLock` takes over what it left
owed, not the replaced lock's own numbers (a part-paid lock still says all of
it); a lock that appeared after the pre-flight is taken over minus what runs.
Every gateway start while a gateway is owed (`gatewayStartAllowed`: verify,
rescue, restore) and the reopen of an owed desktop app (`relaunch`) check the
holders again first, **except** a gateway this run stopped itself
(`Facts.GatewaysStopped > 0`: it ran when the run began) and once a holder
check of this run came back clean (`holdersClean`: the killed hook is not
writing). A debt cannot strand a gateway the run stopped. If the debt is still
unpaid when the run ends (`debtLeft`), the run does not release its lock: the
file, with its dead pid, carries the debt to the next run. A dead `run` or
`repair` lock is handled the same way; with an unfinished update (`Previous`)
nothing is started on that tree and the debt stays until the update is
finished. A lock that owes nothing is removed. A debt that is more than a week
old (`debtsince:`, else `started`) and still cannot be paid (no gateway
installed, no way to open the desktop app) is given up with a warning.
`Claim` that fails after it took a dead lock away hands its debt back to the
lock that is there now (or writes the dead lock back); `takeDead` judges a
moved file again when it was not read at judgement time and puts back
anything that is not dead or cannot be read; `Release` retries sharing
violations and clears the debt of a lock it cannot delete; a claim deletes
leftover `<lock>.*.tmp` and `<lock>.dead.*` files older than an hour. A `check` only says so. Hermes'
own launchers do not read the lock; an external watchdog should (maintenance.md, "The
run lock"), and `holdersNow` after every hook is the check for what gets
through.

*No Job Object.* Hooks and the compaction child are not put in a Windows Job
Object with `KILL_ON_JOB_CLOSE`. A hook is the user's own code and may be in
the middle of a transaction or a file swap on `state.db`; killing it when Safe
Update dies (End task, console close, a Task Scheduler stop) is not clearly
safer than letting it finish, and what makes the leftover hook harmful is a
gateway started on top of it. The holder check before a debt start narrows
that, and does not close it: it is not run when a killed maintenance owed
nothing (no gateway ran, so the lock is removed without a wait), and an unknown
holder next to a running Hermes process is not seen (see the restore above). Nested jobs are allowed from Windows 8, but the runner is
cross-platform and the Windows-only path cannot be exercised here. Kept as a
limit in the README.

Closing on Linux (stage 5) is one `SIGTERM` to the Electron main process (never
a `--type=` helper, never twice), then the `graceful_close_s` wait, then
`SIGKILL` of the tree, and the tool confirms the process is gone before it
touches any data folder. Upstream source: Electron's SIGTERM handler runs
`Browser::Quit()`, the same path as `app.quit()` (Hermes' `main.ts` has no
SIGTERM handler of its own; its `before-quit` and `will-quit` handlers do the
teardown). Checked on a real Linux kernel (WSL2 Debian, Xvfb) with a synthetic
Electron 40.10.2 app that writes Local Storage every 100 ms: 3 of 3 runs
exited 0 after `before-quit`/`will-quit`/`quit` with every write on disk;
`SIGTERM` to all processes, helpers included, crashed the main process 3 of 3.
Not run with Hermes' own app or on a real Linux desktop. Still needed there:
start Hermes desktop, open a chat, change a UI preference, run
`hermes-safe-update --check` first, then an update with `--no-relaunch`, and
confirm in `logs/safe-update.log` that the app exited inside
`graceful_close_s` without "forcing", and that the preference survived.
Open question, not tested: under WSLg Hermes starts its Electron through a
launcher parent (`entry.ts`) that forwards `SIGTERM` to its child, and both
are "desktop" processes, so the child may get two `SIGTERM`s.

`finally` (always, once the marker is claimed): stop the marker refresher,
release the marker if it is ours, relaunch if due, restart a gateway the
tool stopped on every abort path; if it did not stop the gateway itself,
`rescueGateway` (D21).

`check` runs stepAside, local, remote, procs, sessions, gc_preview,
cua_status, summary. It never stops, closes, updates or relaunches anything,
and never moves HEAD or the branch, or touches the index or the working tree
of the checkout (`TestCheckLeavesHeadIndexAndWorkingTreeAlone` pins this
against a sandbox with real git). What it does write:

| Where | What | Why |
|---|---|---|
| local mirror (bare repo, if set up) | `git fetch --prune --no-tags` from GitHub; `cache/` state file and `logs/update-mirror.log` under HOME | `Seed` refreshes a mirror that is behind or that GitHub's API cannot confirm |
| checkout `.git` | objects, `refs/remotes/origin/main`, `refs/tags/v*`, `FETCH_HEAD`, reflog of the remote ref; `.promisor` markers on partial clones (git 2.53 workaround) | `Seed` fetches from the mirror (`url.<mirror>.insteadOf`, one-shot `-c`, never saved), exactly what `git fetch` would write; also what `hermes update --check` does on the fallback path |
| `logs/safe-update.log`, `logs/safe-update-timings.json` | one run's lines; one history record | normal logging (also in plain mode, D5) |
| `safe-update.json` | only if the user answers "never" to the mirror offer | the offer is shown on a real console only |

The checkout's git calls use `--no-optional-locks`, so `git status` does not
refresh the index's stat cache on disk.

### 3.1 Data flow

```
flags ─┐
env ───┼─> config.Load ─> *config.Config ─┐
yaml ──┤   (defaults < yaml < json < env < flags)
json ──┘                                   │
platform.New() ───────────────────────────┤
execx.New() ──────────────────────────────┼─> update.Deps ─> update.Execute(Flow(mode))
hermes.{Locator,Sessions,Gateway,Repo,...}─┤        │
mirror / gc / cua / settings services ─────┘        ├─> ui.Renderer (VT or plain)
                                                    ├─> slog -> logs/safe-update.log (redacted)
                                                    └─> timings history, machine state (atomic)
```

### 3.2 An update that did not finish, and repair (v0.5.0)

Hermes' own `hermes update` with no new commit still owes work
(`_finish_already_up_to_date` -> `_complete_source_update`, `update_cmd.py`
~1730 / ~779 -> `run_completion` -> `source_completion.py`): stash restore,
the dependency sync of the completion child, launchers, the product builds
(TUI, web, and the desktop app only when its install stamp does not name HEAD
or an input changed: `source_build.py` ~208, `main_desktop.py`
`_packaged_desktop_current_for_head`), post-update maintenance and the fleet
restart. It does not fetch or pull. So Safe Update finishes an update by
running the same `hermes update` argv; it adds no rebuild step.

- **Detection** (pre-flight, read-only, never fatal; an unreadable signal is
  "unknown", logged, and changes nothing). Any one signal is enough, all are
  kept: (a) Hermes' newest update receipt: the newest by start time of the
  last 20 `update_*.json` files in `logs/update_receipts/` of the ROOT Hermes
  home (`hermes.RootHome`: Hermes writes the run files there whatever profile
  it runs in, so a profile home `<root>/profiles/<name>` reads its root's
  folder; names in `hermes/contracts.go`, `hermes.ReceiptReader`). `latest.json` is not used
  unless no such file exists: Hermes' plugin manager overwrites it with its
  `pm_*` sync and plugin-check receipts every time Hermes starts. Outcome
  `running` whose owner (pid and creation time, Hermes' `_owner_alive`) is
  gone, or `interrupted`; a live owner is an update running now, which the
  marker/lock checks handle; no receipt dir = older Hermes, no signal. (b)
  Safe Update's own log tail (512 KB, plus the end of `safe-update.log.1` when
  the current file holds no earlier run): the newest earlier run that logged
  `== Running: hermes update` and has no `==== done`; a run that only reached
  the pre-flight, finished, or is alive does not count (`readLog`). A run is
  alive only while a process with its pid exists AND was created no later than
  its `started` line; this process's own pid is never an earlier run; a
  creation time that cannot be read proves nothing (the run counts as gone).
  Overlapping Safe Update processes (a `check` beside an update) interleave
  their lines in one file; the worst case is a missed signal, never an
  invented one. (c) a stale marker. A receipt older than a later run of Safe
  Update that reached `hermes update` is not counted (that run has run over
  it). The own-log signal is dropped when a receipt of an update that ran to
  its end (success or partial; a failed update is unfinished work itself and
  does not count) began after that run got to `hermes update`: the user
  finished it by hand, as Hermes tells them to
  (`ReceiptReader.NewestFinished`; a stale marker still counts). The pre-flight
  order matters: the marker and lock stops run before `findUnfinished`, which
  counts a log run whose process creation time is unknown as gone, so an
  update that is still running has already stopped the run by then. One structured line `previous update did not finish` (signals, at,
  stage) is logged. Both signals word the stage with the same plain step names
  (a receipt only knows "the builds", not which build); each known step has its
  own phrase (`stepPhrases`, "pulling the new code"), not its label.
- **Flow**: no new commits + unfinished = no "up to date" ending; the run goes
  on through close/update/verify and the close prompt names it. New commits +
  unfinished = a normal run and one added sentence. `--unattended`/`--yes`
  finish without asking, but only once per unfinished update: a run that
  closes Hermes to finish it logs `finishing the previous update` with the
  update's keys (receipt id / log run start), and a later run that finds the
  same keys already tried does not go on unasked (an interactive run still
  asks, and says the earlier attempt failed). If the own log cannot be read, whether an earlier run already tried is
  unknown and a run that asks nobody does not go on (it fails toward not
  closing Hermes). A run that asks nobody and does not go on, because an
  earlier attempt failed or the log is unreadable, ends with a card "The last
  update did not finish, and it was not retried: nothing was changed", naming
  the reason (`Not retried` row), logged with WARN (it must survive
  `logging.level` warn and error) and ending exit 1 (`apperr.ErrNotRetried`:
  nothing failed in the run, but the work is still owed, so a scheduled task
  shows "needs attention"), not "Hermes is up to date". Once a run reached `hermes update`, the supersede rule retires the
  signal, so the run after that says plain "up to date". A run with an
  unfinished update (with or without new commits) whose `hermes update` fails
  counts as torn: HEAD may not move, so it proves nothing, and no gateway is
  started on the tree the crash left (`gatewayStartAllowed`: `Previous != nil`;
  a plain repair has no `Previous`, and keeps the rule "HEAD unchanged = old code
  whole"). `check` shows the `last update` pre-flight row and the `Last
  update` summary row (pre-flight rows are lower case, summary-card rows are
  capitalised) and closes nothing. When the desktop app does not verify
  after a finishing or repair run, one summary row names `hermes desktop
  --force-build` (never run).
- **Repair**: `hermes-safe-update repair` goes ahead without new commits (the
  normal Y prompt, repair wording). On the up-to-date screen of an interactive
  `run` (not `--unattended`, `--yes`, `--force`, `check`; stdout and stdin must
  both be a console; not when the run already knows it would stop: low disk, inside a Hermes chat
  by environment or by process ancestor, or missing ARM64 build tools with
  `arm64_toolchain: stop`, which is decided first) one
  `confirm_timeout_s` window offers R, after the extras questions (plugins,
  skills; v0.8.0: nothing is asked after the offer, whose other keys now "end
  the run without repairing"); R continues as if confirmed (no second
  Y; busy-session wait, lock re-check and pre-flight stops still apply), any
  other key or the timeout exits 0 with today's card.
  Worst case with nobody there: the first extras question waits one
  `confirm_timeout_s` (default 600 s); the other extras questions are skipped
  (the Plugins/Skills row says why), then the repair offer waits one more, so
  at most 2 x `confirm_timeout_s` (20 min by default), not one per plugin.
- **Accepting a no-commit run**: HEAD unchanged is correct (the Version row
  says so, no "0 commits installed"); the steps that cannot happen (`fetch`,
  `pull`, `finalize`, `restart` in `noCommitSkips`) are skipped in the
  estimate and the footer; the history record says `commits: 0` and does not
  teach the update steps (`timings.noNewCommits`, pre-flight steps still
  learn). The seconds spent answering a question are taken out of the running
  step (`Estimator.ExcuseWaits`, driven by the renderers' `Waiting`).

## 4. Files

| Path (under the Hermes home unless noted) | Owner | Format |
|---|---|---|
| `safe-update.yaml` | user | strict YAML; see `safe-update.example.yaml` |
| `safe-update.json` | tool | machine state (`mirror{path,set_up}`, `mirror_offer`); unknown fields preserved; atomic |
| `logs/safe-update.log` | tool | slog text, redacted, rotated at `logging.max_size_mb` |
| `logs/safe-update-timings.json` | tool | JSON history, atomic, retention 40+40 |
| `.hermes-update-in-progress` | shared with Hermes | `<pid>\n<epoch>\n`, refreshed every 120 s |
| `backups/settings-<stamp>/` | tool | Local Storage copy + UI json + `manifest.json`; newest 3 kept |
| `state.db`, `profiles/*/state.db` | Hermes | read-only SQLite (`mode=ro`, busy timeout); unreadable = busy |
| `backups/safe-update-statedb/<profile>-<stamp>.db` | tool | verified `VACUUM INTO` copy of a `state.db` over 1 GiB; Hermes' code never opens it: `statedb.HermesOptimizeCheck` copies it to `cache/scratch/safe-update-fts-*` and asks Hermes' own `fts_optimize_available()` there (Hermes' Python, empty temp `HERMES_HOME`, 120 s, tree kill), then deletes the throwaway; any failure falls back to the mirrored probe (`hermes.ProbeVerified`) |
| `gateway_state.json` | Hermes | read: `code_sha`, `pid` |
| `config.yaml` | Hermes | read-only: `update.installs.<id>.channel` (D19); never written by a run |
| `hermes-agent/.git/hermes-update.lock` | Hermes | probed with a non-blocking try-lock that is given back at once (D20); never created, never written |

Missing and broken files:

- `safe-update.yaml` at the default location may be absent (= defaults). A
  path given with `--config` must exist: a missing file is a config error
  naming the path (exit 64), so a typo never silently drops the user's hooks,
  theme or tunables. Bad YAML, unknown keys and invalid values are exit 64
  with `file:line`.
- `safe-update.json` is tool-owned state, so it never blocks a command
  (a corrupt file is treated as empty state). Missing = empty state. Unreadable
  or corrupt = `config.Config.MachineErr` is set, a warning goes to stderr and
  the log, and the run continues with empty state. `SaveMachineState` never
  overwrites a corrupt file: it first renames it to
  `safe-update.json.corrupt-<UTC stamp>`, then writes the new state
  atomically. A valid file is replaced in place.

## 5. Errors and exit codes

Errors are wrapped with `%w`; callers use `errors.Is/As`. One function,
`apperr.ExitCode`, maps them (only `cmd` calls `os.Exit`).

| Code | Meaning | What to do |
|---|---|---|
| 0 | done: update verified, check finished, already up to date, waiting for stable (a pinned run only when its pin is installed), Hermes itself held the build (nothing failed), or a pinned run whose pin is already installed while a newer release is out (`Pinned vX; vY available, not applied`; `internal/update/target.go`, `targetGate`) | Nothing; for the pin case move or drop the pin |
| 1 | the update ran but needs attention (RESULT PROBLEM), a run that asks nobody and left an unfinished update alone (card: "was not retried", 3.2), Hermes went to a release newer than the pin (`ErrUpdateProblem`, "Hermes went to vY, newer than the pin vX", red Target row; stages.go summary), the installed version after a pinned update is below the pin, has commits past it or is unreadable, or Hermes stayed on another build ("the pinned release vX is not confirmed"), or an unexpected error. A `hermes update` exit 1 that is only Hermes' own unconfirmed gateway relaunch is OK, not 1 (D21). `maintain`: an offline hook failed, timed out or was skipped, a compaction that was asked for did not run, or the gateway did not come back (`ErrMaintenanceProblem`; the hooks are the whole job there, so unlike an update they are not warn-only) | Read RESULT and the card; for a pin overshoot Hermes stays on the newer release (Safe Update cannot install a tag) |
| 2 | no way to run Hermes was found: no launcher, and (`run`, `check`) Hermes cannot be run through its managed Python either (D22) | Check `paths.hermes_home` and the launcher |
| 3 | cancelled before anything changed (user, timeout, idle wait exceeded, app would not exit, untested platform declined, Ctrl+C); also Ctrl+C that cut off an offline hook (`apperr.StoppedPartWay`: the text says the database may have changed) | Run again when idle |
| 4 | pre-flight stop (`ErrPreflightStop`): another update holds the marker or Hermes' checkout lock, running elevated (`--allow-elevated` overrides), `tools\` entries the account cannot open (`preflight.acl_check`), missing ARM64 build tools (`preflight.arm64_toolchain: stop`), low disk, update check failed (D1), including a release check that failed twice (a GitHub timeout or connect error is retried once after 20 s; any other failure is not); `update.channel: stable` on a Hermes without channels, or a release check that cannot resolve or read (D19); the rollback guard said no (D19, `older_release: ask`), or `repair`, `--force` or an unfinished update while waiting for stable; `channel set` refused or failed; `update.target` / `--target` cannot be met (`Target: vX NOT REACHABLE`: unknown or unpublished tag, Hermes would install another release, the pin not installed while Hermes waits for the next release or the wait for stable keeps the installed build, pin older than the install without `--allow-rollback`, main or a preview channel, installed version unreadable, or the re-check right before `hermes update` found a newer release or failed: then `hermes update` is not run and Hermes is brought back) | Read the STOP line; the README's exit-code table lists each pin and retry stop with its fix |
| 5 | not a managed source checkout: nothing changed, advice printed | Update Hermes the way it was installed, or set `paths.checkout` |
| 6 | settings command refused because the desktop app is running | Close the app and run it again |
| 64 | bad command line or invalid configuration | The message names the option or the line |

Rules: post-update steps (settings, hooks, relaunch, GC, cua) can only add
WARN rows; they never change a verified result. Unrecognised Hermes output
is a WARN "Hermes output changed: ..." (D14), never silent success.

## 6. Logging

- `log/slog` text handler to `logs/safe-update.log`; level from
  `logging.level` / `--log-level`.
- Every message and string attribute passes through `logx.Redactor`: the
  user's home becomes `~`, the local app data dir `%LOCALAPPDATA%`
  (case-insensitive, either separator, only at a path boundary). Logs are
  meant to be pasted into bug reports.
- Never log localStorage values, tokens, environment dumps, session ids or
  session titles, or the mirror folder; log counts, sizes, key names. Busy
  sessions appear on the screen with id and title, in the log only as
  `session <n> (busy, last activity <N>s ago)`. The mirror folder appears on
  the screen (summary card, offer prompt) and in the log as `<mirror folder>`
  or not at all.
- Each child process: argv (redacted), exit code, duration. Each
  destructive step: before and after.

## 7. Console

- Renderer is chosen once: VT renderer when stdout is a real console, VT
  enabling succeeded, not `--plain`, not `HERMES_SAFE_UPDATE_PLAIN`, not
  `TERM=dumb`; `NO_COLOR` keeps the layout but drops colour. Otherwise the
  plain renderer. No logic depends on the choice.
- Prompts read single keys; only listed keys count (D3); Ctrl+C read as a
  key aborts. `--unattended` never prompts.
- Taskbar progress (Windows ITaskbarList3 or OSC 9;4 in Windows Terminal)
  via `platform.Progress`; no-op elsewhere.
- Dates in fixed English (D12); `math.RoundToEven` wherever a value is rounded
  (D11).

## 8. Decisions

Binding decisions:

- D1 pre-flight STOP exits 4. D2 confirm whenever anything gets stopped.
  D3 real elapsed time for the idle wait; prompts accept only listed keys.
  D4 one git resolver: bundled git first, then PATH. D5 plain mode records
  timings. D6 atomic state writes with sharing-violation retry. D7 no
  managed Python = degrade (gate unknown, GC skip, verify WARN), never
  require system Python. D8 settings key lists are `*` globs per profile.
  D9 target origin from `DEFAULT_PORT` in `renderer-server.ts` (or `file://`
  when the build has no such file and `main.ts` loads the renderer from
  disk), `--origin` overrides, a live fallback-port origin wins and is
  reported; if the origin cannot be detected the settings stage still takes
  a backup and names the exact `migrate-settings --origin <url>` command. D10 plain
  prefs old-wins on the first migration after an origin change, new-wins
  later. D11 `RoundToEven`. D12 English dates. D13 estimates = mean of the
  last 5. D14 all scraped wording in `internal/hermes/contracts.go`. D15
  native process snapshots. D16 elevation only behind `--unattended` /
  `--no-elevate` guards, quoted argv (this is about the tool asking Windows for
  an administrator prompt; running Safe Update itself elevated is D20). D17 `desktop_update_verify` rc 0 +
  empty output = verified. D18 every flag of the earlier scripts is kept.
  D19 update channels (Hermes v0.21.6+: `stable` = the latest published
  release, `main` = every commit; `--branch` beats `--channel` beats the
  per-install record beats Hermes' default): `update.channel` is `follow`
  (default), `stable` or `main`, `--channel` beats the file. `main` is the
  argv of v0.2.0 byte for byte (`update --yes --keep-stash --branch main`,
  check `update --check --branch main`) and works on every Hermes. `stable`
  adds `--channel stable` and needs `--channel` in `hermes update --help`
  (probe: UTF-8, 45 s, run beside the install-id read; when the help cannot
  be read the checkout's `hermes_cli/update_channel.py` plus a quoted
  `"--channel"` in `hermes_cli/subcommands/update.py` answer; neither =
  no capabilities, and only then a Hermes counts as one from before
  channels), else a pre-flight
  stop (exit 4). `follow` reads Hermes' channel offline and read-only: the id
  from `hermes update --install-id` (if that fails, the one `installs` record
  whose `path` is the checkout), then `update.installs.<id>.channel` in
  the root `config.yaml`; no record = stable for an official GitHub `origin`
  in `.git/config`, else main. Follow resolving to main behaves exactly as
  `main` (so a misread costs at worst v0.2.0 behaviour, never an unasked
  rollback); any other channel passes no channel flag and Hermes' `--check`
  is the only judge (no mirror, no GitHub comparison, no prediction against
  main); an unreadable record asks the bare `update --check` and takes the
  channel from its first line; a Hermes without channels gets the main argv.
  A checkout newer than the selected release is a rollback: stop before
  anything closes, attended asks for an explicit `Y` naming both versions
  (`--yes` does not skip it), unattended exits 4 naming the manual command,
  because Hermes' CLI does not ask under `--yes`. Hermes before v0.22.0 words
  an older release "available", so the rollback is decided by git as well
  (`merge-base --is-ancestor <release> HEAD`; a release not in a full clone
  is forward, in a shallow clone it is unproven and asks / stops), and a
  release check that fails or times out stops with or without `--force`. Safe Update never writes
  Hermes' config and never passes `--set-channel` in a run; the explicit
  `channel set stable|main` command is the only exception and goes through
  `hermes update --set-channel` (never an edit of `config.yaml`), after a
  read-only `update --check --channel stable` that warns about a rollback
  (`Y` needed attended; `--yes` goes ahead; unattended or without a
  terminal it refuses; a check that cannot run still needs the `Y`). A
  stable channel is not a timing-pool dimension. Stable hold (v0.6.0,
  `update.older_release: wait`, the default; `ask` = the rollback guard above;
  `--allow-rollback` = `ask` for one run): Hermes with a stored stable record
  rolls a newer checkout back with no prompt, and Safe Update's `repair`,
  `--force`, finishing an unfinished update and a normal run all pass that
  argv, so on the stable channel Safe Update runs `hermes update` only when the
  release is proven to contain the installed commit (`internal/update/hold.go`:
  Hermes' "newer than the selected release" = newer; else git
  `merge-base --is-ancestor` both ways, "neither" counting only in a full clone;
  else GitHub's `HEAD...tag` compare, `ahead`/`identical` = contains, `behind` =
  newer, `diverged`; no proof = unproven). Newer, diverged and unproven all
  end the run as an up-to-date one (`errUpToDate`, exit 0, green card "Waiting
  for stable: ...", also unattended and `check`, no R offer, no amber);
  `repair`, `--force` and an unfinished update while waiting stop with exit 4
  (they would pass the stable argv; the text names `--channel main` and says
  that this also updates Hermes to the newest main commits). Hermes'
  own "waits for the next release" and "up to date with the release" verdicts
  are unchanged when Safe Update read no stored stable record, and main never
  waits. With a stored record (`SourceRecord`) and one of those verdicts, a run
  that could still run `hermes update` (finish, `repair`, `--force`, the R
  offer) first goes through the same relation check (`holdBeforeUpdatePaths`):
  Hermes only words "waits for the next release" without a record
  (`update_channel.py` `rides_default_channel`, `source_releases.py` `ahead`),
  so with one the verdict is not trusted to mean that nothing moves. The `Newer` row was already channel
  aware (on a release channel it looks for a newer release, never for main
  commits). `channel` prints an `Older release` line on the stable channel.
- D20 pre-flight stops (v0.4.0). Each answers "will this update fail or be
  refused?" with a read-only probe, and every one runs before the close stage
  (exit 4, `ErrPreflightStop`, nothing closed). The probes are
  `platform.LockProbe`, `platform.Elevation` and `platform.Access`
  (Windows backends, `Stub` on macOS and Linux = unknown = never a stop; fakes
  in tests). Checkout lock (`hermes.CheckoutLock`): the file is
  `<git common dir>/hermes-update.lock` (`.hermes-update.lock` in the install
  root with no `.git`), the probe a non-blocking exclusive try-lock of the byte
  range Hermes uses (offset 1 MiB, 17 bytes: owner byte + 16 lease bytes),
  released at once, never creating the file; a missing file is free, one that
  cannot be opened counts as held (as in Hermes), a probe error is unknown.
  The holder record (first bytes of the file) gives the owner pid; a live
  owner with the recorded creation time is named, a dead owner gets a list
  of its live descendants created since the record (at most 5, a hint) and
  the `taskkill` remedy. Nothing is stopped. Elevation: `TokenElevationType`
  == Full only (a standard user or UAC off is not elevated, there is no
  normal session to protect); `run` stops, also with `--yes` and
  `--unattended`; `--allow-elevated` (run, check) overrides; `check` warns.
  Access probe (`hermes.ACLChecker`): the open is the test (never ACL
  parsing or "owner is Administrators"); `tools\` and its entries
  read+modify, first-level children of folder entries read only, plus a few
  other folders; at most 400 opens and 2 s; a read refusal under `tools\` is
  a Stop finding, everything else a Warn; links, missing paths and sharing
  violations are never findings. `preflight.acl_check` is `stop|warn|off`,
  default **stop**; repair block (`takeown`, `icacls`) for the first 5
  findings. ARM64 (`hermes.ARM64Tools`): runs only when the managed Python
  folder is `win32-arm64` (Hermes picks that by the machine, not by this
  binary), an update is coming and pydeps is true or unknown; any vswhere
  error is unknown, never missing; `preflight.arm64_toolchain` is
  `warn|stop|off`, default **warn**. The Y confirmation waits 600 s by
  default (was 30), counts down in minutes from 120 s on, and re-checks busy
  sessions and the checkout lock after an answer that came more than 60 s
  after the prompt (stage 4; a lock now held is an exit 4 before the close).
  The access probe opens a refused `tools\` entry once more after 400 ms
  (one shared pause) before it is a Stop, takes the run's context (Ctrl+C
  ends the walk between opens) and reports an early end (cap or budget) as an
  info line.
  Contract: file names, the byte range and the tool locations are pinned in
  `internal/hermes/contracts.go` with synthetic fixtures.
- D21 truthful verify (v0.4.0). Nothing below flips `Facts.Verified` except
  `hermes.EvaluateUpdate`. Tolerated relaunch exit (#123971,
  `ToleratedRelaunchExit`): rc exactly 1, a gateway ran before,
  "Update complete!" present, at least one line carries one of the three
  `RelaunchUnverifiedMarkers`, and every failure line (a `✗` line, or the
  exception line of a traceback) carries one too; plus Safe Update's own
  gateway check (alive, `code_sha` == HEAD) and the desktop verify. The guard
  set is deliberately tight: one unexplained failure line, or no "Update
  complete!", keeps the PROBLEM. A line that starts with `Error:`, `ERROR:`,
  `error:`, `fatal:` or `FATAL:` counts as a failure line too. Hermes v0.21.6
  and later (checked in v0.21.6, v0.22.0 and current main) turn this failure
  into an owed follow-up with exit 0, so the case needs an updater older than
  the code it installs; that was not observed: the old wording was read in the v2026.9.x
  tags (it contains the markers), but no run of an old updater was seen, so
  the rule is built from the issue report, that wording and synthetic output.
  Stale gateway (`restartStale`): alive and `code_sha` is not HEAD -> one
  stop+start and one more wait, under `gatewayStartAllowed(torn=true)`. The stop
  is `Gateway.StopStale(pid)`: a plain `gateway stop`, a bounded wait, then a
  kill of that pid only; never `gateway stop --all` (on macOS and Linux that
  stops every profile's gateway and the start brings back one). The start is
  `Gateway.StartAfterStale(pid)`: a plain `gateway start` (never `--all`, which
  runs `kill_gateway_processes(all_profiles=True)` first in `_cmd_start`; the
  plain verb only checks and starts this profile's gateway, on Windows
  `gateway_windows.start()` too), without the "some gateway exists" shortcut
  of `Start`; it succeeds only when a gateway process that was not there
  before appears. A failure sets `StaleStartErr` (row, warning, no wait).
  Rescue (`rescueGateway`, in `finally`): a gateway ran before, the run
  closed things (`Facts.Closed`), verify never ran (`VerifyLine == ""`),
  Safe Update did not stop the gateway itself, no gateway process and a dead
  pid in `gateway_state.json` -> start it. `gatewayStartAllowed` says no when
  Hermes printed "Paused gateway(s) left stopped" (`ParseGatewayHeld`: it
  holds the paused gateways on purpose and restarts them with its next
  command), and, with `torn`, when HEAD differs from the pre-flight HEAD
  without "Update complete!" (a half-written tree; unknown HEAD counts as
  moved). Only after `hermes update` started (`UpdateStarted`). The verify
  step applies the hold, and the torn check after an update that did not
  finish (`UpdateRC != 0` and no "Update complete!"), so it agrees with the
  abort paths; a clean exit is never torn. The same check guards the start at
  the top of the verify stage for a gateway Safe Update stopped itself
  (`GateStopped`). `Gateway.Start`
  falls back to `Autostart.RunTask` (`schtasks /Run /TN <name>`) only after a
  failed `gateway start` (`GatewayStartFailed`: rc != 0 or Hermes' "Gateway
  start via … FAILED"), only for the task name in Hermes' own printed
  recovery hint, and only if that task is registered
  (`TaskExecutable`); then it waits up to 60 s for a gateway pid. The
  double-relaunch note compares the profiles of the two "Restarting …
  gateway profile(s)" lines. All rows are informational. There are no
  configuration keys for any of this (no `gateway.rescue` and the like): the
  defaults are the only behaviour, because each case is either Hermes' hold or
  a half-written tree (do not start) or an unambiguous failure of the
  documented outcome (start). Not built: `update.launcher_mode`
  (hermes-agent #135766, option A). Unverified: the `schtasks /Run` fallback
  against a real Task Scheduler, E1 against an older Hermes, and E2 and the
  rescue on macOS and Linux (they use the same code).
- D22 launcher route (v0.4.0). `hermes.LauncherRoute` is one object shared
  by every runner that runs `hermes ...` in a run (`update.Deps.Route`; the
  command wiring wraps the runners with `Route.Wrap`): a command whose
  program is the wired launcher path is rewritten to the route's prefix. It is
  set (a) at the start when the install was located without a launcher
  (`Install.LauncherPrefix`, only with `RealLocator.AllowDirect`, which only
  the run/check flow sets), and (b) after `hermes update` by
  `reresolveLauncher` when the launcher no longer exists: the locator is asked
  again (`LauncherResolver.ResolveLauncher`), a moved launcher becomes
  `[new launcher]`, and when none works the prefix is `<managed python> -I -c
  <bootstrap>` from Hermes' own `_launchers.py --print-runtime-command`
  (`DirectPrefix`; accepted only in the documented shape, python under the
  Hermes home). Nothing found = a `Launcher` row, not a new exit code; exit 2
  stays for "neither a launcher nor the direct route works" at the start of
  `run`/`check`, and for every other command. Checked read-only against a
  real current install (probe and `--version`); a launcher replaced during a
  real update has not been seen.

## 9. Package notes

Short notes on how individual packages work.

### 9.1 mirror, gc, cua

- mirror: location is machine state (`safe-update.json` `mirror.path`); a path
  counts only if `HEAD`, `objects/`, `refs/` exist. `Seed` copies main and
  `v*` tags from the mirror into the checkout using `-c
  url.<mirror>.insteadOf=<origin>` on its own git calls only. The checkout's
  origin and the environment of `hermes update` are never touched. One writer
  at a time via `cache/update-mirror.lock` (O_EXCL; stale after 30 min or a
  dead pid). `mirror refresh` (cron) prints nothing and exits 0 (ok, nothing to
  do, another refresh running) or 1 (fetch failed; reason in
  `logs/update-mirror.log`). Hermes runs cron scripts with Python or bash, so
  `Setup` writes a tiny `scripts/hermes_safe_update_mirror.py` shim that
  starts `<this exe> mirror refresh` with no console window. An existing job
  that points at the same shim is recognised and reused.
- gc: embedded `script/safe_update_gc.py`, written to `cache/safe-update-gc.py`
  and run with the managed Python `-I`. It calls Hermes' own collectors; only
  the delete step changes (locked files are renamed into
  `cache/safe-update-trash`). No managed Python = `Skipped` (D7).
- cua: acts only when the update output holds `hermes.CuaDeferred`. The
  elevated step is one PowerShell script passed as `-EncodedCommand`; every
  path is a single-quoted literal with quotes doubled. Never with
  `--unattended`/`--no-elevate`.

### 9.2 ui and estimator

- `ui.New(cfg, platform, w, getenv)` picks the renderer once: VT when stdout
  is a real console, `EnableVT` succeeded and neither `--plain`,
  `HERMES_SAFE_UPDATE_PLAIN` nor `TERM=dumb` is set; `NO_COLOR` keeps the VT
  layout and drops every colour parameter (bold stays). Otherwise `Plain`.
  Both drive the same `timings.Estimator`, so timings are recorded in plain
  mode too (D5). `WithEstimator(fn)` on either renderer lets the update flow
  call `SetConditions`/`ExpectSkip` under the renderer's lock.
- VT footer: always five lines (blank, rule, bar, step, stages), rewritten in
  place once a second by a ticker (and on every state change). The rows to go
  up are computed from the drawn line lengths at the current width, so a
  maximise/restore does not leave copies behind. Text is cut to width, never
  wrapped; prompts are wrapped by the renderer.
- Everything visual comes from `config.Theme` (colours, glyphs, hues, margin,
  label/status width, bar band, gradient). Glyph defaults are the Consolas
  set; a test fails if any rune outside the theme glyphs, group icons and
  ASCII is emitted by the renderer itself. Upstream glyphs in `hermes update`
  output are re-marked for display (`✓`→`√`, `⚠`→`!`, ...).
- Dates and clocks are fixed English without leading zeros (D12); rounding
  uses `math.RoundToEven` (D11).
- Estimator: mean of the last `estimate_window` matching runs (D13); condition
  pools same/fast/unknown/all; class factors; `k_t` overrun; monotonic bar.
  Go step list defaults sum to 607 s; `PlannedTotal("close")` = 528 s, 464 s with pydeps expected-skip.

### 9.3 settings

- `settings.New(Deps)` returns the `Service`. Deps: `hermes.Install` (Home,
  Checkout, UserData, Electron), `config.Settings`, `platform.Procs` +
  `Paths.DesktopProcessMarkers()` (running check via `hermes.Classify`),
  optional `execx.Runner`, Hermes versions for the manifest, a clock.
- The migrator (`migrator/main.js`, embedded) only reads and writes
  localStorage through Chromium on Hermes' bundled Electron: `dump` (values
  of the named origins) and `write` (set keys, flush, re-read, compare). All
  merge decisions are made in Go (`BuildPlan`). Values travel through files
  in a private work dir that is deleted after each run, never through argv
  or logs; reports list key names only. An inherited `ELECTRON_RUN_AS_NODE`
  (even empty) is handled by the script relaunching itself without it.
- Origins: a read-only scan of the LevelDB files for `META:`/`_` key
  prefixes proposes candidates and their recency; a `dump` of a copy
  confirms them and counts keys. Target (D9): `settings.origin`/`--origin`,
  else `DEFAULT_PORT` from `renderer-server.ts`, unless a different
  `127.0.0.1` origin in the store is newer (fallback port). Builds without
  `renderer-server.ts` whose `main.ts` loads the renderer with
  `pathToFileURL(resolveRendererIndex...)` (and does not import
  `renderer-server`) target `file://`; no fallback-port rule applies there.
  An unrecognised layout is an error, never a guess. Source = the most
  recently used other origin with keys.
- Merge (D8, D10): one-side keys copied; `keep_new` keys keep the new value;
  `union` keys merge objects / `[id, value]` pair lists (new wins per entry;
  not such JSON = plain rule); plain prefs old-wins on the first migration
  for a `source -> target` pair, new-wins after it. The pair is recorded in
  `<backup dir>/settings-migrations.json` (never pruned; corrupt = error)
  with a sha256 of the source origin's content: when the source still
  hashes the same, a later run writes nothing (removals in the target
  stay removed); a changed source gets the later-run rules.
- Source choice: most recently used non-target origin with keys; on a
  recency tie (one compacted .ldb) a previous migration target wins, then
  http over file://.
- Migrate: refuse while the desktop runs (exit 6) -> plan on a read copy;
  nothing to write (no source / source unchanged / already migrated) =
  `Changed=false` with NO backup -> backup -> copy the backup's store next
  to the live one (same volume) -> plan -> Electron `write` on the copy ->
  fresh-process `dump` must re-plan to zero writes -> check Hermes is still
  closed -> swap by two renames -> fresh-process dump of the live store must
  re-plan to zero -> else rename the original back. `Plan` (dry run) works
  on a copy and is allowed while Hermes runs.
- Backup: `Local Storage` (minus LevelDB's `LOCK`) + top-level `*.json` of
  userData, copied into a hidden temp dir then renamed to
  `settings-<UTC yyyymmdd-hhmmss>[-N]`; `manifest.json` = sha256 per file,
  key counts per origin (when Electron is available), reason, the Hermes
  version before and after (`hermes_before` / `hermes_after`; both the
  current version for a stand-alone `backup-settings` / `migrate-settings`); a
  copy of the migration marker. Retention `settings.backup_retention`
  (default 3); only `settings-*` dirs with a manifest are counted or pruned.
- Revert: refuse while the desktop runs; verify every hash of the backup;
  stage its store next to the live one and verify again; take a "before
  revert" backup; swap; restore the UI json files; verify the live hashes
  (rollback on mismatch); restore the marker to its backed-up state.
- Tests: fakes for the store and processes; failure injection asserts the
  live userData is byte-identical. `go test -tags electron ./internal/settings`
  runs the real bundled Electron on a synthetic userData in `t.TempDir()`
  (`HSU_ELECTRON` overrides the Electron path).

### 9.4 update, Windows platform, cmd

- `update.NewRun(Deps)` + `update.Execute(ctx, run, update.Flow(mode))`.
  `Deps.Wire` builds the install-dependent services (gateway, repo, verifier,
  marker, gc, cua, mirror, settings, hooks) once `stepAside` has located the
  install; tests pre-wire `Deps` with fakes instead. The flow changes the
  estimator only through the renderer's `WithEstimator` (the renderer's
  ticker reads it), never directly.
- `finally` (always): stop the marker refresher, release the marker if
  claimed, relaunch the desktop if it was closed and is not back yet,
  restart a gateway the tool stopped (`ensureGatewayRunning`) or, when it did
  not stop it, rescue one that is down (`rescueGateway`, D21), show the cancel
  card when nothing was changed, save timings (plain mode too, D5). Ctrl+C during `hermes update`
  reaches the child through the shared console; the tool never cancels it
  (only `update_timeout_s` kills it) and the run ends with exit 1, since
  things may already have changed.
- Hooks (`update.ExecHooks`): argv only, timeout (default 300 s) + WaitDelay
  via execx, a timeout stops the hook's whole process tree
  (`execx.Cmd.KillTree` -> `Procs.KillTree`, as for `hermes update`),
  working dir = the hook's `dir` or the Hermes home, env
  `HERMES_SAFE_UPDATE_STAGE` / `_RESULT` / `_HOME` (Hermes root, not a
  profile) / `_CHECKOUT` / `_PYTHON` (Hermes' managed Python) / `_MODE`
  (`update` or `maintain`), built by
  `Run.hookEnv` for every hook point. All six are always present; an
  unknown or non-absolute path is `""`. `_PYTHON` is asked for through
  `Deps.ManagedPython` (`hermes.ManagedPython`, a fresh glob) when the hook
  runs, because `hermes update` replaces the versioned interpreter folder:
  post-update and post-relaunch hooks get the post-update Python, pre-close
  the old one; `Install.Python` from pre-flight is only the fallback when
  nothing is wired (tests). `HERMES_HOME` stays stripped from the child
  environment (3cb0b70); `_HOME` is its replacement for hooks. The names are
  a public contract: variables are only added, never renamed or removed. The last
  non-blank output line is the summary row; non-zero exit or timeout = WARN.
  `pre-close` runs at the start of the close stage (result `unknown`),
  `post-update` after a verified update only, with Hermes still closed
  (stage 9, before the relaunch), `post-relaunch` right after a successful
  relaunch, whatever the result. `offline` (stage 5b) has its own checks and
  rules (3, stage 5b; `config.DefaultOfflineHookTimeoutS` = 1800 s where the
  other points get `DefaultHookTimeoutS` = 300 s, via `config.DefaultTimeoutFor`)
  and is the only point a `maintain` run uses.
- Timings history (`timings.LoadHistory/SaveHistory`): JSON with
  indent 1; a malformed record is skipped, a corrupt file is replaced on
  save; full updates (a `desktop` or `verify` step) and everything else are
  kept 40 + 40, original order.
- macOS/Linux backends: `~/.hermes` (+ `HERMES_DATA_DIR_SUFFIX`); like on
  Windows `HERMES_HOME` is ignored, because the tool removes it from every
  child's environment and the launcher shims clear it (one behaviour on
  all OS; `paths.hermes_home` is the way to point elsewhere).
- macOS/Linux process classification: a backend started through the entry
  script (`<path>/hermes serve`, directly or as the script of a python under
  the install) is recognised. Known gap, left on purpose: a venv python
  whose `/proc/<pid>/exe` resolves to a base interpreter outside the home
  and checkout (for example `/usr/bin/python3.12`) is not claimed as a
  gateway, kernel or backend. Matching on `argv[0]` instead would let a
  forged command line pass for the install, and not claiming only means
  fewer processes are stopped. Hermes' managed Python under `tools/python-*`
  is not affected.
- Windows backends: `%LOCALAPPDATA%\hermes` (+ `HERMES_DATA_DIR_SUFFIX`;
  `HERMES_HOME` is ignored) with the known-folder API and
  `%USERPROFILE%\AppData\Local` as fallbacks; Toolhelp snapshot +
  `NtQueryInformationProcess(ProcessCommandLineInformation)` for command
  lines (no WMI, D15); `KillTree` walks the snapshot (children created after
  their parent only, pid reuse) and refuses this tool's own pid, its
  ancestors and any tree it runs in. `RequestClose` posts `WM_CLOSE` to the
  pid's own top-level windows only; `Launch` = `explorer.exe <exe>` (exe must
  exist: explorer shows a modal dialog otherwise). Keys via
  `ReadConsoleInput` (Ctrl+C is a key, arrows are `Other`). Progress: OSC
  9;4 when `WT_SESSION` is set, else `ITaskbarList3` on a locked COM thread,
  no-op off-console. Icon + AppUserModelID: the console re-execs itself with
  the hidden `--appid <hwnd>` flag (§6.3). Logon tasks: `schtasks /Query /XML`
  (UTF-16 handled); `RunElevated` = `ShellExecuteEx` "runas" with
  `windows.EscapeArg` quoting.
- `cmd`: `run`/`check` = the flow; `channel` (offline; exempt from the
  untested-platform question) and `channel set stable|main` (`channel_cmd.go`:
  `hermes.ProbeCaps`, `ResolveChannel`, `CheckStable`, `SetChannel`; Hermes'
  exit 2 and text are shown with exit 4); `mirror setup|refresh|status`;
  `migrate-settings [--dry-run] [--origin]`, `backup-settings`,
  `revert-settings [--backup ID]`, `list-backups`. `mirror refresh` is
  silent (cron) and never prompts. `safe-update.json` is read from the home
  that `paths.hermes_home` names. `scripts/hermes-safe-update.cmd` and
  `hermes-update-check.cmd` keep the names of the earlier scripts' shims: exe next to the
  shim, else `%LOCALAPPDATA%\Programs\hermes-safe-update`, else `where
  hermes-safe-update.exe` (PATH). The macOS/Linux counterparts
  `scripts/hermes-safe-update.sh` and `hermes-update-check.sh` look next to
  the shim, then `~/.local/bin`, then PATH; `hermes-safe-update.desktop`
  (Linux menu entry) and the two `.command` files (macOS Finder) launch
  them through `sh`, so only the launched file needs the exec bit. The tool
  never creates or edits shortcuts or menu entries on any OS.


## 12. Extras (v0.7.0)

Why: on the stable channel Hermes itself updates rarely, while catalog plugins,
hub skills and the bundled tools drift independently of its version.

Decisions:

- **JSON, not scraping, for plugins.** `hermes plugins check-updates --json`
  is structured (`internal/hermes/contracts.go` still owns the field names and
  the refusal wording). The skills table, `pm doctor` and `pm update --check`
  are scraped there, with fixtures `testdata/contracts/extras-*`. A reword
  shows as "could not read Hermes' answer" in a row, never as "up to date".
- **Order.** Probes and questions come after the Hermes verdict and, for an
  update, after the relaunch and cleanup: Hermes' window stays as short as
  before. A plugin update rebuilds the plugin's Python environment and Hermes
  reloads plugins with the gateway running (the 25 Oct `plugins enable` did),
  so applying does not need Hermes closed. A run inside a Hermes chat never
  asks (the rebuild runs under that process).
- **Eviction guard around the Hermes update, nothing around a plugin update.**
  Read from the Hermes source (v0.22.5): only `hermes update`, its follow-ups
  and install repair call the dependency manager with
  `evict_incompatible_plugins=True`. `hermes plugins update` stages and builds
  the new tree and publishes it only on success; the live plugin is untouched
  on failure and it never evicts. So the 22 Oct eviction happens inside the
  Hermes update. Safe Update snapshots `plugins.enabled`/`plugins.disabled`/
  `memory.provider` in the pre-flight and compares after the update; putting
  a plugin back goes through Hermes' own commands (`plugins enable`, `config
  set`), which fail atomically. An earlier design that copied the plugin
  folder, the install record and `config.yaml` and restored them was removed:
  it rested on a wrong model of Hermes and could itself leave the tree, the
  record and the environment disagreeing.
- **Apply gate.** Plugins and skills are changed only when this run's Hermes
  state is known good: after a verified update, or a clean up-to-date verdict
  (no earlier unfinished update, enough disk). The repair offer of an attended
  up-to-date screen is shown on every such run and answering no is not a
  sign of trouble. The apply steps get their own context (never finally's five
  minutes) and are not cut by Ctrl+C; every `hermes` child gets a tree kill.
- **`pm update --check` is check-only.** It needs the network, takes about
  a minute and sometimes hits GitHub 504s; every normal run would pay that.
  `pm doctor` (about 30 s, local) runs everywhere.
- **Digest mismatch**: Hermes records a digest, not a file list, so the stray
  files cannot be named; the advice says what is known.
- **Stale stable** reads git only (release date, `rev-list`, subjects in
  `tag..main`): the mirror's main if configured, else the checkout's
  `origin/main` as of its last fetch. No new network call.
