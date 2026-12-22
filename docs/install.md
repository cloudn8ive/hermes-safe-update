# Install options, shortcuts, updating and uninstall

<sub>[README](../README.md) · **Install** · [What a run does](running.md) · [Channels and pinning](channels.md) · [Maintenance and hooks](maintenance.md) · [Plugins, skills, tools](extras.md) · [Desktop settings](settings-migration.md) · [Configuration](configuration.md) · [Platforms and limits](compatibility.md) · [Exit codes and FAQ](troubleshooting.md) · [Comparison](comparison.md)</sub>

The basic Windows install is in the [README](../README.md#install). This page has
the rest: PATH, macOS and Linux, building it yourself, shortcuts, updating,
version numbers and uninstall.

**On this page**

- [Optional: put it on PATH](#optional-put-it-on-path)
- [macOS and Linux](#macos-and-linux)
  - [Build it yourself](#build-it-yourself)
- [Shims](#shims)
  - [Shortcuts](#shortcuts)
- [Updating the tool](#updating-the-tool)
- [Which version am I running?](#which-version-am-i-running)
- [Uninstall](#uninstall)

## Optional: put it on PATH

You only need this if you want to type `hermes-safe-update` in any terminal.
The shims and the `.\hermes-safe-update.exe` form in Quick start work without it.

- By hand: Settings, search for "Edit environment variables for your
  account", select `Path`, Edit, New, paste
  `%LOCALAPPDATA%\Programs\hermes-safe-update`, OK.
- Or in PowerShell. This adds the folder to your user `Path` once, keeps
  what is already there and does not run twice over:
  ```powershell
  $d="$env:LOCALAPPDATA\Programs\hermes-safe-update"; $k=[Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment',$true); $p=@($k.GetValue('Path','','DoNotExpandEnvironmentNames') -split ';' | ? {$_}); if (($p | % {$_.TrimEnd('\')}) -notcontains $d) { $k.SetValue('Path',(($p+$d) -join ';'),'ExpandString') }; $k.Close()
  ```
  Open a new terminal afterwards; open ones keep the old `Path`.

## macOS and Linux

> [!WARNING]
> These builds are **untested**. If you try one, please tell us how it went
> through the [platform test report](../../../issues/new?template=platform_test_report.yml);
> success and failure reports both help.

1. Download `hermes-safe-update-<os>-<arch>` and `SHA256SUMS`, then check it:
   `sha256sum -c --ignore-missing SHA256SUMS` (macOS: `shasum -a 256 -c
   --ignore-missing SHA256SUMS`).
2. `chmod +x hermes-safe-update-<os>-<arch>`, then move it to a folder on your
   `PATH`, for example `~/.local/bin/hermes-safe-update`.
3. macOS blocks the first run of a downloaded, unsigned program. Clear the
   quarantine flag with `xattr -d com.apple.quarantine <file>` (or approve it
   in System Settings, Privacy & Security).
4. Before a command that closes or updates something it warns and asks you
   to confirm, once (see [Platforms](compatibility.md#platforms)).
5. Optional: download the shell shims `hermes-safe-update.sh` and
   `hermes-update-check.sh`, plus `hermes-safe-update.desktop` (Linux) or the
   two `.command` files (macOS), and put them in `~/.local/bin` next to the
   binary. They give you a menu entry or a Finder double-click (see
   [Shims](#shims)). `SHA256SUMS` covers them too.

### Build it yourself

To build it yourself you need Go 1.26 or newer:
`scripts/build-all.sh v0.1.0` (git-bash, macOS, Linux) or
`powershell -File scripts\build-all.ps1 -Version v0.1.0`. Output and
`SHA256SUMS` go to `dist/`. A version you pass is used exactly as given (that
is how releases are built, byte for byte the same everywhere). Without one,
or with `dev`, a local build gets a version worked out from the repository,
see [Which version am I running?](#which-version-am-i-running).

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
From a terminal you can run the binary directly instead.

> [!NOTE]
> Tested so far: the
> `.sh` and `.command` shims run in automated tests on Linux (dash, and bash in
> POSIX mode, which is what macOS uses for `sh`), and the `.desktop` entry
> passes `desktop-file-validate`. Neither has been tried in a real Linux
> desktop session or on a Mac yet.

### Shortcuts

#### Windows

Desktop shortcut:

1. Right-click the desktop, New, Shortcut.
2. Target: `%LOCALAPPDATA%\Programs\hermes-safe-update\hermes-safe-update.cmd`
   (or `hermes-update-check.cmd` for the look-only check). Next, name it, Finish.

Start menu entry: do the same, but save the shortcut in
`%APPDATA%\Microsoft\Windows\Start Menu\Programs` (paste that into Explorer's
address bar), or move the finished shortcut there.

Or in PowerShell, one shortcut per shim:

```powershell
$t="$env:LOCALAPPDATA\Programs\hermes-safe-update\hermes-safe-update.cmd"; $l=(New-Object -ComObject WScript.Shell).CreateShortcut("$env:APPDATA\Microsoft\Windows\Start Menu\Programs\Safe Hermes update.lnk"); $l.TargetPath=$t; $l.WorkingDirectory=Split-Path $t; $l.Save()
```

A shim passes its arguments through, so a second shortcut for
[maintenance](maintenance.md#maintenance-without-an-update-maintain) is the same shim with
`maintain` as the shortcut's arguments (`$l.Arguments="maintain"` in the line
above, or the shortcut's Target field: `...\hermes-safe-update.cmd maintain`).
On macOS and Linux run `hermes-safe-update.sh maintain`, or edit a copy of the
`Exec=` line of the `.desktop` entry. The tool never creates them itself.

#### Linux

`scripts/hermes-safe-update.desktop` is an application menu entry
("Hermes Safe Update", with "Hermes Update Check (look only)" as its
right-click action). It opens a terminal and runs the two `.sh` shims from
`~/.local/bin`; if you keep them elsewhere, edit the two `Exec=` lines.

```sh
cp hermes-safe-update.desktop ~/.local/share/applications/
```

It is this tool's own entry; Hermes' entry (`com.nousresearch.hermes.desktop`)
belongs to Hermes and is left alone.

#### macOS

There is no Start menu to add to. Double-click
`hermes-safe-update.command` (or `hermes-update-check.command`) in Finder;
it opens Terminal and runs the shim next to it, so keep the `.command` and
`.sh` files together. Make the `.command` files runnable once and clear the
download flag:

```sh
cd ~/.local/bin
chmod +x hermes-safe-update.command hermes-update-check.command
xattr -d com.apple.quarantine hermes-safe-update.command hermes-update-check.command
```

Drag a `.command` file to the Dock (right part, next to the Trash) for a
one-click launcher.

## Updating the tool

1. Close the tool if it is running. **Do not replace it during an update.**
2. Download the new release and check its hash as in [Install](../README.md#install).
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

---

Next: [What a run does](running.md)
