# Plugins, skills, tools and the local mirror

<sub>[README](../README.md) · [Install](install.md) · [What a run does](running.md) · [Channels and pinning](channels.md) · [Maintenance and hooks](maintenance.md) · **Plugins, skills, tools** · [Desktop settings](settings-migration.md) · [Configuration](configuration.md) · [Platforms and limits](compatibility.md) · [Exit codes and FAQ](troubleshooting.md) · [Comparison](comparison.md)</sub>

What the tool looks at besides Hermes itself, and an optional local copy of the
Hermes repository.

**On this page**

- [Plugins, skills and tools (extras)](#plugins-skills-and-tools-extras)
- [Local mirror (optional)](#local-mirror-optional)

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
  run if not.

  A plugin update cannot switch a plugin off; `hermes update` can
  (a dependency rebuild that no longer builds a plugin did once, and cleared
  `memory.provider`). So Safe Update reads the plugin settings before the
  Hermes update and compares them after it: if Hermes switched a plugin off,
  the card and a WARN say so, and an attended run asks once to put it back
  with Hermes' own `hermes plugins enable <name>` (then `hermes config set
  memory.provider <name>` if the provider was cleared).

  It never edits
  `config.yaml`. `--unattended`, `--yes` and `check` only report and name
  the commands. Nothing is applied when this run's Hermes was not verified.
- **Skills**: hub skills with an update, applied with `hermes skills update`
  after a Y.
- **Pinned plugins**: a plugin installed with `hermes plugins install <name>
  --ref <sha>` is never asked about or updated. Hermes' named `plugins update`
  would move it off the commit you chose, and the check does not say it is
  held, so Safe Update reads Hermes' install record (read-only) and shows
  `notes-demo pinned to 89abcdef (not updated; hermes plugins update notes-demo
  moves it off the pin)`.

  A plugin whose record cannot be read is skipped with
  a note, not updated. This includes a git-installed plugin that has no entry
  in the install record: its pin state is unknown, so Safe Update leaves it
  alone (more cautious than Hermes itself).
- **After a Hermes update** (v0.23.0 and later): Hermes ends `hermes update` with
  "N plugin update(s) from the new catalog". Safe Update hides those two lines
  and adds them to the Plugins row; the questions still come from its own
  check, so nothing is asked twice, and a name only Hermes listed is shown with
  the command.

  With `extras.plugins: off` the row carries the notice and the
  command.

  Hermes compares installed plugins with the catalog copy in its own
  checkout, which can pin an older commit than the live catalog; a name the
  plugin check in the same run found current against the live catalog is shown
  as "found it current ... nothing to do", not as an update to apply.

  After a
  repair (the check ran before the repair started) the note is added to the
  check's Plugins row.
- **Tools**: faults `hermes pm doctor` finds (for example `git: files changed
  since install`), with the fix named only where Hermes has a command for it;
  `check` also lists newer tool versions, per tool, from Hermes' `pm/lock.json`:
  a tool at Hermes' pin reads "pinned by Hermes \<version> (they update with a
  Hermes release)", a tool Hermes does not pin reads "not pinned (can be
  updated now)", and a tool in the lock at another version reads "not at
  Hermes' pin".

  Without a readable lock file the row makes no pin claim.

  Tools
  are never updated here.
- **Stale stable**: on a release channel, a row when the latest stable
  release is older than `extras.stale_days` (14) or when security-looking
  commits are waiting on main, with the one-time way out
  (`hermes-safe-update --channel main`). Nothing happens by itself.

On an attended up-to-date run the order is: verdict, the read-only probes,
one question per plugin, the skills question, and only then the repair offer.

<img src="img/screen-extras.png" width="820" alt="An up-to-date run at a console asks whether to update one plugin, updates it, then asks whether to update one hub skill. Both questions say which key updates and that any other key skips.">

The program's own output from its end-to-end tests; names and versions are made up.

The rows (Plugins, Skills, Tools, ...) are shown once, in the end card; the
log keeps the stage line and the card line.

A Hermes command that stops at a
`[y/N]` question nobody can answer (a capability consent, for example) is cut
after 60 seconds of silence and the row names the command to run in a
terminal (15 minutes stays the hard cap).

Ctrl+C during a plugin or skills
step prints at once that the step is being finished and for how long at most.

| Setting | Default | Values |
|---|---|---|
| `extras.plugins` | `ask` | `ask`, `report`, `off` |
| `extras.skills` | `ask` | `ask`, `report`, `off` |
| `extras.tools` | `report` | `report`, `off` |
| `extras.stale_days` | `14` | days; `0` = no row |

Details: [docs/configuration.md](configuration.md#extras).

## Local mirror (optional)

GitHub's git endpoint can be slow. `hermes-safe-update mirror setup` clones
the Hermes repository into a local bare copy (a download of the full
repository) and creates a Hermes cron job that refreshes it every 4 hours, so
new commits are copied from disk before Hermes is closed.

- If the mirror is
missing, the tool checks GitHub directly.

- If it is stale, it is refreshed from
GitHub first and then used; only if that refresh fails does the tool fall back
to GitHub.

`mirror status` shows its state; `mirror setup --path DIR` picks
the location.

After a run on a real console it may offer to set the mirror
up (never with `--unattended`); answer `N` to stop being asked.

---

Previous: [Maintenance and hooks](maintenance.md) · Next: [Desktop settings](settings-migration.md)
