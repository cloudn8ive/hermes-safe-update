# `hermes update` (Hermes v1.0.8) compared with hermes-safe-update 0.10.0

<sub>[README](../README.md) · [Install](install.md) · [What a run does](running.md) · [Channels and pinning](channels.md) · [Maintenance and hooks](maintenance.md) · [Plugins, skills, tools](extras.md) · [Desktop settings](settings-migration.md) · [Configuration](configuration.md) · [Platforms and limits](compatibility.md) · [Exit codes and FAQ](troubleshooting.md) · **Comparison**</sub>

The short version comes first, then the full comparison with its sources.

"README" and "SU README" in the full comparison and its sources mean the README of
0.10.0. Most of its sections now live in the other pages of this folder.

**On this page**

- [Short version](#short-version)
- [The full comparison](#the-full-comparison)
- [Point by point](#point-by-point)
- [What has run for real](#what-has-run-for-real)
- [Where Hermes v1.0.8 already matches (or covers) Safe Update](#where-hermes-v108-already-matches-or-covers-safe-update)
- [Rows marked UNVERIFIED](#rows-marked-unverified)

## Short version

Hermes column: Hermes Agent v1.0.8, read on 2026-12-21. Safe Update column:
this version (0.10.0), as the code and docs here describe it. The full
comparison in 34 points, with sources and what could not be verified, is
[below](#point-by-point).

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
| Exit codes | 0, 1, 2 (refused install), 130. | 0 ok, 1 needs attention, 2 launcher not found, 3 cancelled before any change, 4 pre-flight stop, 5 not a source checkout, 6 settings command refused, 64 usage; with a summary card (see [Exit codes](troubleshooting.md#exit-codes)). |

Hermes does better on code rollback, multi-agent fleets (`--plan`, per-agent
receipts) and on supporting more install types.

> [!NOTE]
> What has run for real: the interactive flow on Windows 10 amd64 (many updates),
> one scheduled unattended update, one pinned `repair` and one release check
> recovered by the retry.

Tested with fakes only: a pinned move to another
version, the token file, the retry of the second check in a pinned run,
`offline` hooks, `maintain`, the repair offer (`R`), finishing an unfinished
update, and everything on macOS and Linux. The table
[What has run for real](#what-has-run-for-real) lists each
feature.

## The full comparison

**What was compared, and when**

- Hermes column: Hermes Agent **v1.0.8** (git tag `v1.0.8`, commit `a6a705983d77`, committed 2026-12-19, release published 2026-12-20), read from a source checkout of that tag and its bundled docs. The public page <https://hermes-agent.nousresearch.com/docs/getting-started/updating> was fetched on **2026-12-21** and matches the bundled `updating.md` on the points checked (1 GiB snapshot cap, `updates.pre_update_backup`, `non_interactive_local_changes`). The checkout's `pyproject.toml` still said `1.0.6` while the tag was `v1.0.8`, so cite the tag, not that file.
- Safe Update column: hermes-safe-update **0.10.0**, as described by this repository's README, docs and CHANGELOG. Default values quoted here (5 GB free disk, 10 GB for the database copy, 3 minute idle window, 30 minute idle wait, 30 second close wait, 14 stale days) were checked against `internal/config/defaults.go`. Behaviour was **not** re-run for this comparison.
- Check date: 2026-12-21. Hermes changes quickly; re-check before relying on a row.

Legend: **Hermes** = Hermes already does this itself. **SU adds** = Safe Update does something Hermes v1.0.8 does not. **SU relies** = Safe Update just calls Hermes and reports. **UNVERIFIED** = could not be confirmed (reason below).

## Point by point

Open a point to see both sides. The line itself says who does it.

<details>
<summary><b>1. Pre-update snapshot of state</b>: <b>Hermes</b> / SU relies</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Yes. Default `quick` snapshot of small state files (pairing, cron, `config.yaml`, `.env`, `auth.json`, profile DBs) per agent into `state-snapshots/`; `full` adds a zip; `off` / `--no-backup`; `--backup` forces full. Best-effort: failure warns and the update continues [A1, A2] | Does not duplicate it. Calls `hermes update`, so Hermes' snapshot runs (README "What a run does" step 6) |

</details>
<details>
<summary><b>2. Large <code>state.db</code> (over 1 GiB)</b>: <b>SU adds</b> (copy + sizes + compaction offer)</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Quick snapshot skips any single file over 1 GiB, so a big `state.db` is not in it. Full zip (`--backup`) is the way to include it [A1, A3] | Shows the sizes of session databases over Hermes' 1 GiB snapshot limit on every run, `check` included (no row when none is over). Before the update it keeps its own verified copy of each such database (`statedb.backup: on`, needs `statedb.min_free_gb` free, default 10 GB); with `offline` hooks configured it copies every session database, of any size, before the hooks run. Offers Hermes' own `sessions optimize-storage` compaction on attended runs (Hermes 0.23+) (README "Big session databases") |

</details>
<details>
<summary><b>3. Waiting for / avoiding busy sessions</b>: <b>Both</b>; SU waits before anything is closed, Hermes drains the gateway</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Gateway-owned sessions only. Linux/macOS: each gateway is drained ("restart when idle"): new turns keep being served and live work is never interrupted on a timer (`agent.restart_after_turn_timeout`, 30 min, only sets the warning interval). The updater prints what it waits on every 30 s and gives up its wait after the "draining (up to N s)" budget; the update then goes on unpaused and the gateway restarts at its first idle moment. `--force` stops gateways at once and interrupts work. Windows pauses gateways with its own drain budget. Sessions not owned by a gateway are not waited on [A4, A5] | When a Hermes process is running, reads every profile's `state.db` read-only and waits while an open (non-cron) session was active in the last 3 min (default). Attended: `A` aborts, `F` goes on anyway; unattended: waits. Either way gives up after 30 min (exit 3, nothing changed). An unreadable DB counts as busy. Re-checks if the confirmation arrives more than 1 min after the question (README step 4) |

</details>
<details>
<summary><b>4. Closing the desktop app gracefully</b>: <b>SU adds</b> (CLI path)</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| CLI `hermes update` does not close the Desktop. On Windows a venv-holder guard refuses while the Desktop backend runs (`--force-venv` overrides, risky). The Desktop's own Update button does its own hand-off. macOS: a running installed `.app` copy is left alone and you are told to quit it [A6, A7] | Sends a normal close request, waits 30 s for the app to save, then force-closes; stops leftover backends/kernels; reopens afterwards (`desktop.relaunch`) (README steps 5, 10) |

</details>
<details>
<summary><b>5. Gateway pause / stop / restart</b>: <b>Hermes</b>; SU adds a fallback</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Yes. Linux/macOS: every gateway from this install is paused right before the checkout changes and restarted on new code before the product builds; recorded so a killed update is finished by the next `hermes` command. Windows: paused before, restarted after builds. `--no-gateway-restart` defers [A4, A8] | Relies on Hermes' pause. If its pre-flight probe says the pause would be blocked, or Hermes' pause fails before changing anything, it stops the gateway itself (`gateway stop`, `stop --all`, then a kill), runs the update, and restarts the gateway afterwards (one retry; if the gateway cannot be stopped the update does not run). Also stops the gateway for `offline` hooks and compaction (README steps 5-7) |

</details>
<details>
<summary><b>6. Verify the gateway runs the new commit</b>: <b>Both</b>; SU acts on a stale gateway and fails the run if it stays stale, Hermes only reports it (exit 0)</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Yes. After restart, each live gateway's running code is compared with the checkout; a stale one is printed with the restart command and recorded as a `gateway_restart` follow-up; exit stays 0 [A9] | Checks the gateway's reported commit (`gateway_state.json`, main home only). If it is alive on old code, restarts that one gateway once (never `--all`) and re-checks; starts a gateway that was up before if it is down (not on a half-updated tree). A gateway that still is not on the new code ends the run with `RESULT: PROBLEM`, exit 1 (README step 7) |

</details>
<details>
<summary><b>7. Concurrent-update lock</b>: <b>Hermes</b>; SU adds a lock for its own wrapper stages</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Yes. Update marker file plus a kernel checkout lock (`hermes-update.lock` in the git dir) held for the whole update process tree [A10] | Before starting, stops (exit 4) if Hermes' update marker is held or, on Windows, if Hermes' checkout lock is held (macOS/Linux have no lock probe); the lock is probed again right before closing when the last look is older than 1 min. Adds its own `.hermes-safe-update-run` lock for every run that closes Hermes, and keeps Hermes' update marker while Hermes is closed (README "Pre-flight stops", "The run lock") |

</details>
<details>
<summary><b>8. Elevated / admin terminal (Windows)</b>: <b>SU adds</b> (prevention)</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Not refused. After an elevated update it repairs the home-tree ACL so the normal account regains access (`windows_home_acl` step) [A11] | Refuses an administrator terminal (exit 4) before closing anything; `--allow-elevated` overrides. Also stops if entries in Hermes' `tools\` folder cannot be opened (`preflight.acl_check`) (README Quick start, pre-flight) |

</details>
<details>
<summary><b>9. Disk-space check</b>: <b>SU adds</b> (UNVERIFIED that Hermes has none elsewhere)</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Only in the Windows ZIP fallback (needs 1.2x the extracted size). No general pre-check of the git update path found [A12] | Stops (exit 4) unless free disk is at least `tunables.min_free_gb` (default 5 GB) (README step 2) |

</details>
<details>
<summary><b>10. Dirty checkout / stash</b>: <b>Hermes</b>; SU relies</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Yes, extensively. Autostash; interactive run asks to restore; non-interactive follows `updates.non_interactive_local_changes` (`stash` default / `discard`); `--keep-stash` parks edits; parked feature branch auto-switch; diverged local commits saved under `refs/hermes-update-backups/`; flat-install caveat [A13] | Reports a dirty checkout as information only; runs `hermes update --yes --keep-stash`, so local edits stay parked in `git stash` (README step 2, step 6) |

</details>
<details>
<summary><b>11. Channels (stable / main)</b>: <b>Hermes</b>; SU relies / adds a per-run override</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Yes. Official checkouts default to stable (latest published `vX.Y.Z`); forks/mirrors default to main. `--set-channel`, `--channel`, `--branch`; stored per install in `config.yaml` [A14] | `update.channel`: `follow` (default, uses Hermes' choice), `stable`, `main`; `channel` shows it, `channel set` calls `hermes update --set-channel` (README "Update channel") |

</details>
<details>
<summary><b>12. Holding for stable when checkout is newer than the release</b>: <b>SU adds</b> (for the explicit-stable case); same as Hermes for the never-chose case</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Install that never chose a channel only moves forward (stays put until a newer release). If you chose stable explicitly, Hermes moves the checkout back to the release without asking [A14] | Default `update.older_release: wait`: stays on your build, exit 0 "Waiting for stable" until a release contains it; `ask` or `--allow-rollback` asks with an explicit `Y`; unattended never rolls back. Asks git whether the release is an ancestor (README "A build that is newer than the latest release") |

</details>
<details>
<summary><b>13. Version pinning / target tag</b>: <b>SU adds</b> (a gate, not an installer). UNVERIFIED that no per-version <code>--channel</code> name exists in Hermes' remote archive</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| No `--target`. `hermes update --channel stable` installs the latest release; `--channel NAME` names come from the release archive; installers accept `--commit` pins (docs). No pin-a-tag option on `hermes update` found [A14, A15] | `update.target: vX.Y.Z` / `--target` (NEW in 0.10.0): proceeds only when the release Hermes would install equals the pin, never goes newer, re-asks Hermes right before updating, red Target row if Hermes still went newer; `Target:` line to gate scripts on. It cannot install an older tag (README "Pin a release") |

</details>
<details>
<summary><b>14. Rollback of code</b>: <b>Hermes</b> (code); SU covers settings only</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Automatic: syntax validation before/after the move; on failure `git reset --hard <pre-pull sha>` (or returns to the previous branch). Diverged-main backup refs; downgrade guard refuses a target older than the gateway runtime when `state.db` holds runtime history. Manual restore documented [A16, A17] | Rollback guard only decides whether to move to an older release (see row 12). No code rollback: "going back is a manual step". Desktop settings backed up and revertable (`revert-settings`) (README) |

</details>
<details>
<summary><b>15. Unfinished-update detection and repair</b>: <b>Both</b>; SU adds a visible verdict and a manual <code>repair</code> trigger</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Yes. SIGHUP ignored; Ctrl-C after code moved exits 130 and the next launch or `hermes update` finishes the owed steps; a killed checkout move is put back by the next `hermes` launch; pending-restart marker retried even when checkout is current; receipts in `logs/update_receipts/` [A18] | Detects an unfinished update from Hermes' receipts, its own log and a leftover marker; finishes it with the same `hermes update` (once, unattended); `repair` command and `R` offer when up to date; a `Desktop rebuild` row names `hermes desktop --force-build`. Docs say this was only tested with fakes (README "An update that did not finish") |

</details>
<details>
<summary><b>16. Desktop settings migration</b>: <b>SU adds</b> for per-window keys only; the shared preferences are already origin-independent in Hermes</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| No origin-to-origin copy. v1.0.8 does keep a defined set of machine-level UI preferences (theme/mode, sidebar, keybinds, tips and tours seen, sound) in `ui-preferences.json` next to the root home, shared across origins and seeded from localStorage on first contact; per-window state (layout, last route/session, scroll, zoom, drafts) stays in each origin's localStorage [A19] | After a verified update, copies desktop settings from the old local-storage origin to the one the app now uses (backup, copy, verify, swap, rollback); `migrate-settings`, `backup-settings`, `revert-settings`, `list-backups` (README "settings disappeared") |

</details>
<details>
<summary><b>17. Plugin updates</b>: <b>Hermes</b> (and auto); SU adds per-plugin prompts and pin awareness</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| `plugins.auto_apply` (default on): the gateway applies catalog plugin updates on its next check; `hermes update` prints "N plugin update(s) from the new catalog" and points at `hermes plugins update`; `hermes plugins update` / update-all exist [A20] | `extras.plugins` (`ask` default): lists catalog and git plugins with updates, asks per plugin, runs `hermes plugins update <name>`; leaves plugins installed with `--ref` pinned alone; folds Hermes' catalog notice into its row (README "Plugins, skills and tools") |

</details>
<details>
<summary><b>18. Plugin switched off by an update</b>: <b>Hermes</b> (disable + retry); SU adds a before/after check and an offer to re-enable</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Yes. A plugin that no longer fits is moved from `plugins.enabled` to `plugins.disabled`, `⚠ Disabled plugin ...` printed, recorded in the receipt and `plugins.disabled_by_update`; retried on later updates; `memory.provider` kept; `hermes doctor` reports [A21] | Reads plugin settings before and after; warns in the card and WARN log; attended run offers `hermes plugins enable <name>` (and `config set memory.provider`); unattended only reports (README "Plugins") |

</details>
<details>
<summary><b>19. Skill updates</b>: <b>Hermes</b>; SU relies</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Bundled skills synced during update (copied/updated/removed/moved report). Hub skills: `hermes skills update` [A22] | `extras.skills` (`ask`): lists hub skills with updates, asks, applies `hermes skills update` (README) |

</details>
<details>
<summary><b>20. Edited-skill merges</b>: <b>SU adds</b> (optional example)</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| A user-modified bundled skill is kept as is ("user-modified (kept)"), not merged; `hermes skills list-modified` to diff/reset [A22] | Ships an example `post-update` hook `examples/hooks/bundled-skill-merge` to keep edited bundled skills up to date (README "Hooks"); it is an example you configure, not a built-in step |

</details>
<details>
<summary><b>21. Tool (pm) checks</b>: <b>SU relies</b> (reports Hermes' own diagnostics)</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| PM provisions tools and the Python environment during the update; `hermes pm doctor` and `hermes pm status` are separate commands; docs recommend them after an update [A23] | Runs `hermes pm doctor` in its extras step and reports faults, naming a fix only where Hermes has a command; `check` lists newer tool versions with a per-tool pin marking (NEW: "pinned by Hermes \<ver>" / "not pinned" / "not at Hermes' pin", read from `pm/lock.json`). Never updates tools (README "Tools") |

</details>
<details>
<summary><b>22. GitHub rate limits / token</b>: <b>Hermes</b> for its own lookups; <b>SU adds</b> the token file and its own calls</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Yes. Credential ladder for its own GitHub API calls: `GITHUB_TOKEN`, `GH_TOKEN`, `gh auth token`, then anonymous; a 401 drops to anonymous; explains 403/429 [A24] | Its own API calls use `GITHUB_TOKEN`, `GH_TOKEN`, then `github.token_file` (NEW). A `token_file` token is also passed to `hermes update --check` as `GITHUB_TOKEN` (that command only, not `hermes update`). Logs source and HTTP status, never the token (README "GitHub token") |

</details>
<details>
<summary><b>23. Network retry</b>: <b>SU adds</b> a retry for the stable/release <code>--check</code> that Hermes does not make; it is the only retry on that path</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| A real `hermes update` retries channel-archive reads (R2 channel records) and PM downloads with a bounded backoff (up to 4 attempts, transient errors only). The stable release lookup (release pointer, GitHub release API) and `hermes update --check` make one attempt; git fetches have a hard timeout and report failure [A25] | On a release channel (stable, or follow resolving to one), a pre-flight `hermes update --check` that fails with a GitHub timeout/connect error is retried once after 20 s (NEW); other failures and the main-branch check are not retried (README "Pre-flight release check retried once") |

</details>
<details>
<summary><b>24. Unattended / scheduled use</b>: <b>Both</b></summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| `--yes` (no prompts), `--no-gateway-restart` (inside a gateway cgroup), `--list-venv-holders` for scripted Windows retry; `/update` from chat; cron-friendly [A26] | `--unattended` (never asks; still waits for idle sessions, exit 3 if still busy; finishes an unfinished update once); `--no-elevate`, `--plain`; one real scheduled Windows run reported; macOS/Linux untested (README FAQ "Can I schedule it?") |

</details>
<details>
<summary><b>25. Summary and exit codes</b>: <b>SU adds</b> (finer exit codes)</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Prints a completion line `Update complete! [branch @ sha]`, writes a receipt. Exit 0 even when follow-ups remain (stale gateway, failed desktop rebuild); 1 on failure; 2 for a refused image/package-managed install; 130 on Ctrl-C after code moved; `--list-venv-holders` 3 [A9, A27] | Summary card (Version, Channel, Target when pinned, Newer, Time, Hermes app, Source, Settings, Cleanup, Gateway, and the Plugins/Skills/Tools rows) and exit codes 0 ok / 1 needs attention / 2 launcher not found / 3 cancelled before any change / 4 pre-flight stop / 5 not a source checkout / 6 settings command refused (desktop running) / 64 usage (README "Exit codes") |

</details>
<details>
<summary><b>26. Logging</b>: <b>Both</b>, separate files</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Mirrors all output to `logs/update.log` (append-only); per-run JSON receipts (last 20 kept) with plan, steps, skips, restart outcome [A18, A27] | `logs/safe-update.log` plus timing history; no session titles or ids in the log; hook names and commit hashes appear (README FAQ) |

</details>
<details>
<summary><b>27. Hooks</b>: <b>SU adds</b> (UNVERIFIED absence in Hermes: grep only)</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| None found in the update path (only internal "historical hook" stubs) [A28] | `pre-close`, `offline`, `post-update`, `post-relaunch` user hooks with environment variables; `maintain` command reuses `offline` hooks (README "Hooks") |

</details>
<details>
<summary><b>28. Dry-run / check mode</b>: <b>Both</b>; Hermes <code>--plan</code> has no Safe Update equivalent</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| `--check` (compare only; may fetch git metadata) and `--plan` (read-only fleet preview: install kind, services, supervisors, restart mechanism) [A29] | `--check` runs its pre-flight, names the release, shows busy sessions, plugin/skill/tool findings, closes nothing; writes only git fetch data, its log and timing history (README Quick start) |

</details>
<details>
<summary><b>29. Maintenance without an update</b>: <b>SU adds</b></summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Not a feature of `hermes update` | `maintain`: close, run `offline` hooks and compaction, reopen, without `hermes update` |

</details>
<details>
<summary><b>30. Local mirror of the repository</b>: <b>SU adds</b></summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Not a feature (commit-graph upkeep and partial-clone repair only) | Optional bare mirror refreshed by a Hermes cron job (`mirror setup`) so commits are fetched before Hermes closes |

</details>
<details>
<summary><b>31. Multi-agent / multi-gateway fleets</b>: <b>Hermes</b></summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Yes. `--plan`, per-agent receipts, fleet verification, folds per-agent gateways into one multiplexed gateway when nothing blocks it [A4, A9] | Verifies only the main home's gateway. On macOS/Linux, a run that stopped several gateways brings back one (plain `gateway start`); the card names the rest (`hermes -p <profile> gateway start`). Not run on macOS/Linux (README "Known limitations") |

</details>
<details>
<summary><b>32. Platforms</b>: <b>Hermes</b> (broader)</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| Source installs on Linux, macOS, Windows (plus WSL2); Windows MSIX/Store, macOS app, AppImage use the Desktop updater; Docker, Nix, APT/Termux refuse (exit 2) and name their own command. Windows ZIP fallback when git fails early [A27, A30] | Managed source checkout only. Windows 10 amd64 tested; Windows 11, arm64: not run; macOS and Linux: **untested**, asks to confirm once. Packaged installs (MSIX, `.app`, Docker, Nix) exit 5 (README "Platforms", "Supported installs") |

</details>
<details>
<summary><b>33. Self-update-aware checks while running inside Hermes</b>: <b>Both</b> (different approach)</summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| `/update` from chat survives the pause by moving into its own scope; a chat agent's Windows update refuses to tree-kill its own ancestry [A4, A31] | Refuses to start from inside a Hermes chat or desktop terminal (exit 4); `--check` works anywhere |

</details>
<details>
<summary><b>34. Stale stable / security hint</b>: <b>SU adds</b></summary>
<br>

| `hermes update` v1.0.8 | hermes-safe-update |
|---|---|
| None found | `extras.stale_days` (14): row when the latest stable is older than that or security-looking commits wait on main, with the one-time way out `--channel main` |

</details>

Points: **34**.

## What has run for real

The Safe Update column was checked by reading the code. Which of these behaviours have run against a real Hermes, and which only in tests with fake Hermes output, as the README states it:

| Safe Update feature (rows) | Run for real | Tests with fakes only |
|---|---|---|
| Interactive update flow on Windows 10 amd64: idle wait, close, `hermes update`, verify, reopen (3, 4, 6) | Yes, many real updates | - |
| Unattended update (24) | One real update started by a Windows scheduled task | Everything else about scheduled use; macOS/Linux untested |
| Settings migration (16) | One real update migrated a real store from `http://127.0.0.1` to `file://`; a sandbox run on a copy of a real store with the real Electron | Every other scenario |
| Checkout-lock probe, elevation check, access walk (7, 8) | Lock probe against locks held by helper processes; access walk on a deny-read folder; elevation probe against the test token | Elevated `run`, a lock held by a real running `hermes update`, ARM64 lookup |
| Big-database check (2) | Hermes' own compaction check answered "no work" in a real update | A "work" answer; the verified copy of an over-1 GiB database |
| `offline` hooks and `maintain` (27, 29) | The example `bundled-skill-merge` hook on a scratch copy of a Hermes home | Both against a real Hermes |
| Unfinished-update finish, `R` offer, `repair` (15) | One pinned `repair` with Hermes v1.0.8 | Finishing an unfinished update; the `R` offer |
| Stable hold and rollback guard (12) | No real-run statement | Sandbox tests |
| Pin (13) | One `repair` pinned to the installed v1.0.8; `check` refused a pin to v1.0.7 | A pinned move to another version |
| Pre-flight retry (23) | One `check` recovered after a real GitHub timeout | The retry of the second check in a pinned run |
| Per-tool "Newer tools" (21) | The row on Hermes v1.0.8 (tools at Hermes' pin) | Every other case |
| Token file (22) | - | All of it |
| Plugin, skill and tool prompts, plugin guard (17-19, 21) | No real-run statement for the prompts | Tests |
| Gateway restart on macOS/Linux, several gateways (31), desktop close on macOS/Linux | - | Fakes; not run on a real Mac or Linux machine |
| Local mirror (30) | No real-run statement | Fakes |

## Where Hermes v1.0.8 already matches (or covers) Safe Update

Hermes does it itself: rows 1, 5, 7 (lock), 10 (dirty/stash), 11 (channels), 14 (code rollback), 15 (unfinished-update completion), 17 and 18 (plugin updates and switched-off plugins, including automatic retry), 19 (skills), 22 (token ladder for its own lookups, GitHub rate-limit messages), 23 (retry of channel-archive reads and PM downloads on real updates; the stable lookup and `--check` are single attempts), 24 (unattended `--yes`), 26 (log), 28 (`--check` and `--plan`), 31, 32.
Partial overlap: 2 (same 1 GiB cap; Safe Update adds the extra copy), 3 (drain vs wait), 6 (verification; Hermes reports, Safe Update also restarts and fails the run if the gateway stays stale), 12 (never-chose-channel installs already only move forward), 25.
Safe Update only relies on Hermes: 1, 10, 11 (switching), 19, 21.

## Rows marked UNVERIFIED

- 9 Hermes disk check: only the ZIP path was found; absence on the git path is from a search of `hermes_cli/`, `pm/` and the rest of the checkout, not a line-by-line read of `update_cmd.py`.
- 13 Pinning: channel names must match `[a-z0-9]+(-[a-z0-9]+)*` (32 characters at most), so a dotted tag like `v1.0.7` is not a legal name, and release channels resolve only `stable` and `canary`; an operator-published preview channel with a hyphenated name cannot be ruled out from source, but it would be a build record, not a release-tag pin.
- 27 Hooks: Hermes has a plugin and shell-hook system, but none of its events fire around `hermes update`; this is from a search of the update code and the updating doc.
- Safe Update column: every row was checked against the Go source (a code read; the tool was not run for this comparison). The corrections from that check are applied above.

# Evidence appendix

Paths are relative to the Hermes v1.0.8 checkout root (`<hermes home>/hermes-agent`); `updating.md` = `apps/docs/content/en/getting-started/updating.md` (public: https://hermes-agent.nousresearch.com/docs/getting-started/updating, fetched 2026-12-21). SU = the release-prep branch README.md unless noted.

- **A1** `updating.md:192` pre-update snapshot; "Automatic quick snapshots skip individual files larger than 1 GiB"; failure warns and continues. `hermes_cli/config_defaults.py:2285-2300` (`pre_update_backup: "quick"`, files over 1 GiB skipped, modes). `hermes_cli/update_cmd_maint.py:952-985` (`_run_pre_update_backup`: quick / full / off, "⚠ Pre-update snapshot FAILED").
- **A2** `hermes_cli/subcommands/update.py:33-40` (`--no-backup`, `--backup`); `updating.md:530-552` (full backup).
- **A3** `hermes_cli/update_cmd_maint.py:33-35` (`_PRE_UPDATE_SNAPSHOT_MAX_FILE_SIZE = 1 << 30`, comment on multi-GB state.db); `updating.md:262-271` ("Quick snapshots skip a `state.db` larger than 1 GiB; large stores need the full backup"); public page same text. SU "Big session databases" (README), `docs/configuration.md#statedb`.
- **A4** `updating.md:201-214` gateway downtime and pause; `updating.md:273-291` drain wait; `hermes_cli/update_cmd_posix_pause.py:17-24`; `hermes_cli/subcommands/update.py:68-76` (`--force`); `hermes_cli/update_cmd_windows.py:820-990` (Windows pause and drain budget).
- **A5** SU README steps 3-4 and `docs/how-it-works.md` "What busy means" (line ~135); defaults `idle_window_s` 180, `idle_wait_max_s` (README Troubleshooting: 30 min).
- **A6** `hermes_cli/update_cmd_windows.py:496-510` (venv-holder guard refuses on the Desktop backend; "must close the app"); `updating.md:569-581` (`--force-venv`, `--list-venv-holders`); `hermes_cli/subcommands/update.py:77-80`.
- **A7** `updating.md:197` (macOS `/Applications/Hermes.app` left alone if running; Windows rebuild skipped when update runs inside the Desktop); `updating.md:295-297`. SU README steps 5 and 10.
- **A8** `updating.md:198` (gateway auto-restart, service definitions rewritten); `updating.md:507-518` (`--no-gateway-restart`). SU README step 6 ("If Hermes' own gateway pause fails ... retries once").
- **A9** `updating.md:493` (receipts; per-agent fleet matrix; stale gateway recorded as `gateway_restart` follow-up; exit 0). SU README step 7.
- **A10** `hermes_cli/update_lock.py:1-17` (update marker and kernel checkout lock held for the process tree); `hermes_cli/gitlock.py`; `updating.md:619`. SU README "Pre-flight stops" and "The run lock".
- **A11** `hermes_cli/update_windows_acl.py:1-11, 83-111` (repairs home-tree ACL after an elevated update); `hermes_cli/update_cmd_maint.py:1232-1233` (`owed_step("windows_home_acl", ...)`). Absence of a refusal: grep of `update_cmd*.py` for elevated/administrator found no stop. SU README Quick start and "Pre-flight stops".
- **A12** `hermes_cli/update_cmd_zip.py:395-410` (free-space check, 1.2x, ZIP fallback only); `hermes_cli/update_cmd.py:1703` (generic hint after a failure). SU README step 2, `tunables.min_free_gb` default 5 GB.
- **A13** `updating.md:416-475` (branch handling, parked branch, local commits, non-interactive local changes, `--keep-stash`, `--yes`); `hermes_cli/update_cmd_stash.py`; `hermes_cli/config_defaults.py:2299-2310`. SU README steps 2 and 6 (`--keep-stash`).
- **A14** `updating.md:34-69` (channels, defaults, never-chose-channel only moves forward; explicit stable pins to release even if older); `hermes_cli/subcommands/update.py:81-114`; `hermes_cli/update_channel.py:1-30`; `hermes_cli/update_cmd_check.py:95-115`. SU README "Update channel" including "Safe Update never does that by default".
- **A15** `hermes_cli/subcommands/update.py` (full argparse: `--gateway --check --plan --list-venv-holders --no-backup --backup --yes --keep-stash --branch --switch-branch --force --force-venv --set-channel --install-id --channel --no-gateway-restart`; no `--target`/version flag); `updating.md:64-67` (installer `--commit` pin). SU README "Pin a release", CHANGELOG [0.10.0].
- **A16** `updating.md:194` (syntax validation and auto-rollback via `git reset --hard <pre-pull-sha>`); `updating.md:239-271` (rollback guidance); `updating.md:439-441` (`refs/hermes-update-backups/diverged-main-*`).
- **A17** `hermes_cli/update_downgrade_guard.py:1-12` (refuses a target that predates the gateway runtime while `state.db` holds runtime history). SU README "Known limitations" and "Pin a release" ("going back is a manual step").
- **A18** `updating.md:598-611` (SIGHUP ignored, `update.log`, Ctrl-C exit 130, owed steps finished next launch); `updating.md:520-528` (interrupted gateway restarts); `updating.md:613-620`; `updating.md:493` (receipts, 20 kept). SU README "An update that did not finish, and repair".
- **A19** `updating.md:197` (stage-and-swap desktop rebuild); `apps/desktop/electron/ui-preferences.ts:1-16, 24-25` and `apps/desktop/src/lib/ui-preferences/keys.ts:1-95` (machine-level `ui-preferences.json` shared across origins; what stays in localStorage); `hermes_cli/ui_preferences.py`. No origin-to-origin copy found. SU README "settings disappeared" and `docs/settings-migration.md`.
- **A20** `hermes_cli/plugins_auto_update.py:1-5, 255-267` (`plugins.auto_apply` default on; notice after `hermes update`). SU README "Plugins, skills and tools" (CHANGELOG/README: hides Hermes' two lines, adds them to its Plugins row).
- **A21** `updating.md:195` (plugins moved from `plugins.enabled` to `plugins.disabled`, `⚠ Disabled plugin`, `plugins.disabled_by_update`, retries, `memory.provider` kept). SU README "Plugins" ("Safe Update reads the plugin settings before ... compares them after").
- **A22** `hermes_cli/update_cmd_maint.py:703-720` (`sync_skills` summary: copied/updated/user-modified (kept)/removed/moved; `hermes skills list-modified`); `hermes_cli/skills_hub.py:1243` (`hermes skills update <name> --force`). SU README "Skills" and "Hooks" (example `bundled-skill-merge`).
- **A23** `updating.md:195, 583-593` (PM dependency preparation, post-update validation incl. `hermes pm status`); `apps/docs/content/en/reference/package-management.md:659, 672` (`hermes pm doctor`). SU README "Tools", CHANGELOG [0.10.0] "Newer tools" entry.
- **A24** `hermes_cli/github_api.py:1-15` (credential ladder, 60/h anonymous vs 5000/h); `hermes_cli/source_releases.py:304-314` (`/releases/latest` via the ladder); `hermes_cli/source_check.py:155-205`; `hermes_cli/update_cmd_git.py:544-549` (429/rate-limit message). SU README "GitHub token (optional)", CHANGELOG [0.10.0].
- **A25** `hermes_cli/release_channels.py:261-302` (`retrying_reads`, `ChannelReader.read_bytes`; "Only an explicit `hermes update` opts in"; passive checks one attempt); `pm/network.py:18, 93-135` (`retry_network`: 4 attempts, backoff, transient errors only, used for channel-archive reads and PM downloads); single-attempt reads: `hermes_cli/source_releases.py:262-273, 301-309, 332-343` (release pointer, GitHub release API), `hermes_cli/source_check.py:179-185`; `hermes_cli/update_cmd_check.py:248-262` (used on the apply path); `hermes_cli/update_cmd_check.py:95-115` (the `--check` path calls `resolve_source_target` without `retrying_reads`); `hermes_cli/update_cmd.py:227-293` (git network timeout, reported as failure). SU README "Pre-flight release check retried once".
- **A26** `updating.md:473-475, 507-518`, `hermes_cli/subcommands/update.py:41-44, 115-119`; `updating.md:630-638` (`/update`). SU README FAQ "Can I schedule it?".
- **A27** `hermes_cli/update_contract.py:1-5` (refusal exit 2 for image/package-managed installs); `updating.md:684-686`; `apps/docs/content/en/reference/cli-commands.md:1390` (`update.log`); `hermes_cli/update_cmd.py:533-560` (log mirroring). SU README "Exit codes".
- **A28** `hermes_cli/update_cmd.py:520, 528` (comments "Historical updater hook", not user hooks); no hook setting in `updating.md`. SU README "Hooks".
- **A29** `updating.md:477-489` (`--check`, `--plan`); `hermes_cli/subcommands/update.py:18-26`. SU README Quick start.
- **A30** `apps/docs/content/en/getting-started/platform-support.md` (Docker/Nix/Termux rows); `updating.md:11-23, 618` (install-type table, Windows ZIP fallback). SU README "Platforms", "Supported installs".
- **A31** `updating.md:207` (`/update` from chat survives the pause); `hermes_cli/update_cmd_windows.py:380-398` (refuses to tree-kill its own ancestry). SU README "Quick start" (exit 4 from inside a Hermes chat).

---

Previous: [Exit codes and FAQ](troubleshooting.md)
