package update

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/cloudn8ive/hermes-safe-update/internal/apperr"
	"github.com/cloudn8ive/hermes-safe-update/internal/config"
	"github.com/cloudn8ive/hermes-safe-update/internal/cua"
	"github.com/cloudn8ive/hermes-safe-update/internal/execx"
	"github.com/cloudn8ive/hermes-safe-update/internal/hermes"
	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
	"github.com/cloudn8ive/hermes-safe-update/internal/settings"
	"github.com/cloudn8ive/hermes-safe-update/internal/statedb"
	"github.com/cloudn8ive/hermes-safe-update/internal/timings"
	"github.com/cloudn8ive/hermes-safe-update/internal/ui"
)

// Fixed intervals of the Python updater (python-behaviour §3.1).
const (
	checkTimeout   = 300 * time.Second
	closePoll      = 3 * time.Second
	afterForceWait = 3 * time.Second
	gatewayPoll    = 5 * time.Second
	lateStartWait  = 20 * time.Second
	watchdogPoll   = 5 * time.Second
)

// Flow returns the stage list for a mode (design.md §3).
func Flow(mode Mode) []Stage {
	if mode == ModeMaintain {
		// close -> compaction question -> offline hooks -> gateway back ->
		// reopen. No remote check (so no stable hold and no "up to date"
		// verdict), no `hermes update`, no marker, no verify, no post-update
		// or post-relaunch hooks.
		return []Stage{
			{Key: "stepAside", Run: stepAside},
			{Key: "local", Run: stageLocal},
			{Key: "procs", Run: stageProcs},
			{Key: "wait", Run: stageMaintainWait},
			{Key: "statedb_pre", Run: stageStateDBPre, Skip: noBigStateDB},
			{Key: "close", Run: stageCloseMaintain},
			{Key: "statedb", Run: stageStateDB, Skip: noStateDBCompaction},
			{Key: "hooks_offline", Run: stageHooksOffline, Skip: noOfflineHooks},
			{Key: "restart", Run: stageGatewayRestore},
			{Key: "relaunch", Run: stageRelaunch, Skip: func(r *Run) bool { return !r.relaunchDue() }},
			{Key: "summary", Run: stageMaintainSummary},
		}
	}
	if mode == ModeCheck {
		return []Stage{
			{Key: "stepAside", Run: stepAside},
			{Key: "local", Run: stageLocal},
			{Key: "remote", Run: stageRemote},
			{Key: "procs", Run: stageProcs},
			{Key: "sessions", Run: stageSessions},
			{Key: "statedb", Run: stageStateDBCheck, Skip: noBigStateDB},
			{Key: "gc_preview", Run: stageGCPreview, Skip: func(r *Run) bool { return r.GC == nil }},
			{Key: "cua_status", Run: stageCUAStatus, Skip: func(r *Run) bool { return r.CUA == nil }},
			{Key: "extras", Run: stageExtras, Skip: extrasSkip},
			{Key: "summary", Run: stageCheckSummary},
		}
	}
	notVerified := func(r *Run) bool { return !r.Facts.Verified }
	return []Stage{
		{Key: "stepAside", Run: stepAside},
		{Key: "local", Run: stageLocal},
		{Key: "remote", Run: stageRemote},
		{Key: "procs", Run: stageProcs},
		{Key: "wait", Run: stageWait},
		{Key: "statedb_pre", Run: stageStateDBPre, Skip: noBigStateDB},
		{Key: "close", Run: stageClose},
		{Key: "statedb", Run: stageStateDB, Skip: noStateDBCompaction},
		{Key: "hooks_offline", Run: stageHooksOffline, Skip: noOfflineHooks},
		{Key: "gateway_stop", Run: stageUpdate},
		{Key: "verify", Run: stageVerify},
		{Key: "settings", Run: stageSettings, Skip: func(r *Run) bool {
			return !r.Facts.Verified || r.Settings == nil || !r.Config.Settings.AutoMigrate
		}},
		{Key: "hooks", Run: stageHooks, Skip: func(r *Run) bool { return r.Hooks == nil }},
		{Key: "relaunch", Run: stageRelaunch, Skip: func(r *Run) bool { return !r.relaunchDue() }},
		{Key: "cleanup", Run: stageCleanup, Skip: func(r *Run) bool { return r.GC == nil }},
		{Key: "cua", Run: stageCUA, Skip: func(r *Run) bool { return notVerified(r) || r.CUA == nil }},
		{Key: "plugin_guard", Run: stageGuard, Skip: func(r *Run) bool { return !r.guardPending() }},
		{Key: "extras", Run: stageExtras, Skip: extrasSkip},
		{Key: "summary", Run: stageUpdateSummary},
	}
}

// ---- 0 stepAside ----

func stepAside(ctx context.Context, r *Run) error {
	if r.Locator == nil {
		return fmt.Errorf("%w: no install locator", apperr.ErrLauncherMissing)
	}
	in, err := r.Locator.Locate(ctx)
	if err != nil {
		if errors.Is(err, apperr.ErrLauncherMissing) {
			r.stop("launcher not found: %v", err)
		}
		return err
	}
	r.Facts.Install = in
	if in.Kind != hermes.KindCheckout {
		r.info("%s", notCheckoutLine(in))
		return fmt.Errorf("%w (%s): %s", apperr.ErrNotCheckout, in.Kind, in.Advice())
	}
	if r.Wire != nil {
		r.Wire(in, &r.Deps)
	}
	r.routeInitial(in)
	return nil
}

// notCheckoutLine is the one-line reason for stepping aside.
func notCheckoutLine(in hermes.Install) string {
	if in.Kind == hermes.KindUnknown {
		return fmt.Sprintf("Not a managed Hermes source checkout: %s.", in.Advice())
	}
	return fmt.Sprintf("This Hermes install is a %s, not a managed source checkout: %s.", in.Kind, in.Advice())
}

// ---- 1 local (§2.2 1-5) ----

func stageLocal(ctx context.Context, r *Run) error {
	r.section("Pre-flight")
	if err := r.checkElevation(); err != nil {
		return err
	}
	deadLock, err := r.checkRunLock()
	if err != nil {
		return err
	}
	staleMarker := false
	if r.Marker != nil {
		pid, stale := r.Marker.Holder()
		if pid > 0 {
			r.stop("another update holds the marker (pid %d). Wait for it or close it first.", pid)
			return fmt.Errorf("%w: marker held by pid %d", apperr.ErrPreflightStop, pid)
		}
		staleMarker = stale
	}
	if err := r.checkCheckoutLock(ctx, staleMarker); err != nil {
		return err
	}
	if staleMarker && r.Mode != ModeMaintain {
		r.note("stale update marker found (owner dead); it will be replaced")
	}
	// The order matters (R2-N6): the marker and lock stops above run before
	// findUnfinished, which counts a log run whose process creation time is
	// unknown as gone. A live earlier update holds the marker or the lock and
	// has already stopped this run by here; reorder them and an update that is
	// still running would be taken for an unfinished one.
	r.findUnfinished(staleMarker)
	r.recoverRunLock(ctx, deadLock)
	if r.Mode == ModeMaintain && r.Facts.Previous != nil {
		// Maintenance on a half-updated tree would stop and start a gateway
		// that runs from memory, then start it on files that were left
		// part-way: the update has to be finished first.
		r.stop("the last update did not finish (%s). Finish it first: run hermes-safe-update repair. Nothing was closed or stopped.", r.previousWhat())
		return fmt.Errorf("%w: the last update did not finish; run repair first", apperr.ErrPreflightStop)
	}
	if r.Mode != ModeMaintain { // the tools folder matters to `hermes update`
		if err := r.checkACL(ctx); err != nil {
			return err
		}
	}
	need := r.Config.Tunables.MinFreeGB
	if free, err := r.Platform.Disk.Free(r.Facts.Install.Home); err != nil {
		r.warn("disk free: unknown (%v)", err)
	} else {
		gb := float64(free) / 1e9
		switch {
		case gb >= need:
			r.rows(ui.Row{Key: "disk free", Value: fmt.Sprintf("%.1f GB (enough)", gb)})
		case r.Mode == ModeMaintain:
			// No desktop rebuild here; the copy and the compaction check the
			// disk against statedb.min_free_gb themselves.
			r.rows(ui.Row{Key: "disk free", Value: fmt.Sprintf("%.1f GB (below %g GB; a copy or a compaction may be skipped)", gb, need)})
		default:
			r.rows(ui.Row{Key: "disk free", Value: fmt.Sprintf("%.1f GB (need %g GB, too little)", gb, need)})
			r.stop("not enough free disk space for the desktop rebuild")
			r.Facts.DiskLow = true
		}
	}
	if r.Repo != nil {
		if n, err := r.Repo.DirtyCount(ctx); err != nil {
			r.warn("checkout status unknown: %v", err)
		} else if n == 0 {
			r.rows(ui.Row{Key: "checkout", Value: "clean"})
		} else {
			r.rows(ui.Row{Key: "checkout", Value: fmt.Sprintf("%d modified tracked file(s) (the updater stashes them and keeps the stash)", n)})
		}
		short, full, err := r.Repo.Head(ctx)
		if err != nil {
			r.warn("current HEAD unknown: %v", err)
		}
		r.Facts.HeadShort = short
		if len(full) == 40 {
			r.Facts.HeadFull = full
		}
	}
	sha := "?"
	if r.Gateway != nil {
		if s := r.Gateway.State().CodeSHA; s != "" {
			sha = s[:min(10, len(s))]
		}
	}
	r.rows(ui.Row{Key: "version", Value: versionValue(r.Facts.HeadShort, sha)})
	r.Facts.VersionBefore = hermes.CurrentVersion(ctx, r.Runner, r.Facts.Install.Launcher)
	r.snapshotPlugins(ctx)
	r.startEarly(ctx)
	if r.Mode != ModeMaintain { // the update channel is not looked at
		r.startChannelProbe(ctx)
	}
	return nil
}

// earlyResult is the process listing (and gate probe) that runs beside the
// update check, as in the Python's side thread.
type earlyResult struct {
	procs  []platform.Process
	err    error
	probed bool
	gate   hermes.GateResult
	info   string
}

func (r *Run) startEarly(ctx context.Context) {
	ch := make(chan earlyResult, 1)
	r.early = ch
	go func() {
		var e earlyResult
		e.procs, e.err = r.Platform.Procs.List(ctx)
		if e.err == nil && r.Gateway != nil && r.count(e.procs)[hermes.ClassGateway] > 0 {
			e.probed = true
			e.gate, e.info = r.Gateway.Probe(ctx)
		}
		ch <- e
	}()
}

// ---- 2 remote (§2.3) ----

func stageRemote(ctx context.Context, r *Run) error {
	if err := remoteChecks(ctx, r); err != nil {
		return err
	}
	// Still nothing closed: a missing ARM64 toolchain is told (or stops the
	// run) here, once the update is known to be coming.
	return r.checkARM64For(ctx, r.Facts.Again != AgainNone)
}

func remoteChecks(ctx context.Context, r *Run) error {
	plan, err := r.channelPlan(ctx)
	if err != nil {
		return err // cancelled: never fall through to an update with a made-up plan
	}
	if plan.Stop != "" {
		r.stop("%s", plan.Stop)
		r.joinEarly(ctx)
		return fmt.Errorf("%w: update.channel %s is not possible with this Hermes", apperr.ErrPreflightStop, plan.Mode)
	}
	var pre *releaseCheck
	if plan.Pending {
		// Hermes has channels but its own choice could not be read offline:
		// the bare check names it on its first line.
		rc := r.runReleaseCheck(ctx, plan)
		pre = &rc
		if line := rc.parsed.Channel; rc.err == nil && line != "" {
			plan = plan.WithCheckedChannel(line)
			r.Facts.Channel.Plan = plan
			r.logPlan("channel resolved by `update --check`", plan)
			if !plan.Release {
				pre = nil // main: the main chain runs, exactly as in mode main
			}
		}
	}
	if plan.Release {
		return r.remoteRelease(ctx, plan, pre)
	}
	if r.Config.Update.Target != "" {
		return r.targetNotRelease(ctx)
	}
	c := r.checkForUpdates(ctx, plan)
	r.noteCheck(c)
	return r.verdict(ctx, c, "")
}

// verdict ends the remote stage from the check result. nothing is the line
// for "no update" ("" = the main wording).
func (r *Run) verdict(ctx context.Context, c hermes.UpdateCheck, nothing string) error {
	if c.Behind != nil && *c.Behind {
		return nil
	}
	if c.Behind != nil && r.Facts.Previous != nil {
		if r.Mode == ModeUpdate && (r.Facts.PreviousTried || r.Facts.OnceUnknown) && r.quiet() && !r.Config.Run.Force && !r.Repair {
			// An earlier run already set out to finish this update and could
			// not, or the log that would tell cannot be read. A run that asks
			// nobody tries once per unfinished update, so a scheduled task does
			// not close Hermes again every day; when that cannot be known it
			// does not try (closing Hermes is the worse mistake). The card
			// says so: this is not "up to date".
			why := "an earlier attempt to finish it failed"
			if !r.Facts.PreviousTried {
				why = "Safe Update's own log could not be read (logging.level warn or error also hides the lines it looks for), so it cannot tell whether an earlier attempt already failed"
			}
			r.Facts.FinishSkipped = why
			// warn, not info: it must reach the log at every logging.level,
			// or the skip leaves no trace in a scheduled task.
			r.warn("The last update did not finish, and %s; not trying again without asking. Run Hermes Safe Update from a terminal to try again.", why)
			r.joinEarly(ctx)
			return errUpToDate
		}
		// Nothing new, but the update before this one did not finish: Hermes'
		// own `update` finishes it without a flag, so the run goes on.
		r.goOnWithoutCommits(AgainFinish)
		if r.Mode == ModeUpdate {
			r.info("No new commits, but the last update did not finish; going on to finish it.")
		}
		return nil
	}
	if c.Behind != nil && r.Repair && r.Mode == ModeUpdate {
		r.goOnWithoutCommits(AgainRepair)
		r.info("No new commits; repairing: the update steps run again.")
		return nil
	}
	if r.Config.Run.Force {
		r.note("--force: running even though no update was found")
		return nil
	}
	if c.Behind != nil {
		if nothing == "" {
			nothing = "Nothing to update."
		}
		r.info("%s (use --force to run anyway).", strings.TrimSuffix(nothing, "."))
		early, _ := r.joinEarly(ctx) // never leave the side job running
		if r.repairCanBeAsked() {
			// Plugin, skill and tool questions come first: the repair offer
			// ends the run (any other key finishes it), so nothing may be
			// asked after it. A cancelled run (signal) skips the offer.
			r.runExtras(ctx)
			if ctx.Err() != nil {
				return errUpToDate
			}
			why := r.repairBlocker(ctx, early)
			maint := r.maintainOffer(ctx, early)
			if why != "" {
				r.info("A repair is not offered: %s", strings.TrimSuffix(why, ".")+".")
				if maint == "" {
					return errUpToDate
				}
			}
			choice, err := r.offerRepair(ctx, why == "", maint)
			if err != nil {
				return err
			}
			if choice != choiceNone {
				return nil
			}
		}
		return errUpToDate
	}
	r.stop("could not check for updates (see above); nothing was changed")
	r.joinEarly(ctx)
	return fmt.Errorf("%w: update check failed", apperr.ErrPreflightStop)
}

// noCommitSkips are the steps an update without new commits does not run (no
// fetch, no pull; its output never says "Code updated!" or "Update complete!").
var noCommitSkips = []string{"fetch", "pull", "finalize", "restart"}

// goOnWithoutCommits records that the run goes on although no commit is
// waiting, and tells the estimator, so the footer and the "about N min" in the
// prompt do not wait for steps that cannot happen.
func (r *Run) goOnWithoutCommits(again Again) {
	r.Facts.NothingNew = true
	if r.Mode != ModeUpdate {
		return
	}
	r.Facts.Again = again
	zero := 0
	r.withEst(func(e *timings.Estimator) {
		e.SetConditions(timings.Conditions{Commits: &zero})
		for _, k := range noCommitSkips {
			e.ExpectSkip(k, true)
		}
	})
	r.Log.Info("update without new commits", slog.String("why", string(again)))
}

// repairCanBeAsked: the R offer needs a person at a console (typing on stdin,
// not only a console on stdout: a task with stdin redirected would wait the
// whole window for nobody) and is never made to a run that is not allowed to
// ask (unattended, --yes, check), or that goes on anyway (--force).
func (r *Run) repairCanBeAsked() bool {
	c := r.Config.Run
	return r.Mode == ModeUpdate && !c.Unattended && !c.Yes && !c.Force &&
		r.Platform != nil && r.Platform.Console != nil && r.Platform.Console.IsTerminal() && r.Platform.Console.InputIsTerminal()
}

// repairBlocker says what the run already knows would stop it before it
// closed Hermes, so an R that cannot work is not offered. "" = nothing known.
func (r *Run) repairBlocker(ctx context.Context, early earlyResult) string {
	switch {
	case r.Facts.DiskLow:
		return "there is not enough free disk space for the desktop rebuild (see the stop above)"
	case r.chatEnv() != "":
		return "this run is inside a Hermes chat, and updating would stop the process that runs it"
	}
	if _, ok := r.chatAncestor(early.procs); ok {
		return "this run is inside a Hermes chat, and updating would stop the process that runs it"
	}
	// The pre-flight stops that come after this stage would end the run after
	// the R. The ARM64 stop is the only one known now; the probe has no
	// effect, and the warning of the default mode waits for the R.
	return r.arm64RepairBlocker(ctx)
}

// noCommitPlan is the plan of an update without new commits, on a copy of the
// estimator: the run's own estimator is left alone until someone says yes.
func (r *Run) noCommitPlan() *timings.Estimator {
	var hist []timings.Record
	r.withEst(func(e *timings.Estimator) { hist = e.History })
	c, zero := r.Facts.Check, 0
	plan := timings.NewEstimator(timings.KindUpdate, timings.UpdateSteps(r.Config.Tunables.StepSeconds), hist, r.Config.Tunables, r.Clock)
	plan.SetConditions(timings.Conditions{Source: c.Source, Mirror: ptr(c.Source == "mirror"), NPM: c.NPM, PyDeps: c.PyDeps, Commits: &zero})
	for _, k := range noCommitSkips {
		plan.ExpectSkip(k, true)
	}
	return plan
}

// offerChoice is the answer of the up-to-date question.
type offerChoice int

const (
	choiceNone     offerChoice = iota // any other key, the timeout or Ctrl+C
	choiceRepair                      // R
	choiceMaintain                    // M
)

// maintainOffer is the text of the M option ("" = not offered): maintenance
// only makes sense when an offline hook is configured or a session database
// could be compacted, and never from inside a Hermes chat (it closes Hermes).
func (r *Run) maintainOffer(ctx context.Context, early earlyResult) string {
	if r.chatEnv() != "" {
		return ""
	}
	if _, ok := r.chatAncestor(early.procs); ok {
		return ""
	}
	what := ""
	switch {
	case offlineHooksConfigured(r):
		what = "your offline hooks run"
		if !noBigStateDB(r) && r.compactWhyNot(ctx, true) == "" {
			what += " and the session database can be compacted"
		}
	case !noBigStateDB(r) && r.compactWhyNot(ctx, true) == "":
		what = "the session database can be compacted"
	default:
		return ""
	}
	return fmt.Sprintf("Press M for maintenance only: Hermes closes, %s, then Hermes reopens (no update), %s",
		what, withRough(fmt.Sprintf("about %d min", minutes(r.maintainPlan().PlannedTotal("close"))), r.maintainPlan().RoughNote("close")))
}

// maintainPlan is the plan of a maintain run, on a copy of the estimator.
func (r *Run) maintainPlan() *timings.Estimator {
	var hist []timings.Record
	r.withEst(func(e *timings.Estimator) { hist = e.History })
	plan := timings.NewEstimator(timings.KindMaintain, timings.UpdateSteps(r.stepSeed()), hist, r.Config.Tunables, r.Clock)
	for _, k := range maintainSkips {
		plan.ExpectSkip(k, true)
	}
	return plan
}

// offerRepair is the one window of the up-to-date screen: R repairs this
// install (the run goes on as if the Y of the close prompt was given; every
// safety step still applies), M (when maintain is the text of that option)
// runs maintenance only, anything else, Ctrl+C included, or the timeout
// leaves things as they are.
func (r *Run) offerRepair(ctx context.Context, repairOK bool, maintain string) (offerChoice, error) {
	tun := r.Config.Tunables
	keys := []rune{}
	var text string
	if repairOK {
		plan := r.noCommitPlan()
		text = fmt.Sprintf("Hermes is up to date. Press R to repair this install: Hermes closes and the update steps run again (dependencies, builds, gateway restart), %s.",
			withRough(fmt.Sprintf("about %d min", minutes(plan.PlannedTotal("close"))), plan.RoughNote("close")))
		keys = append(keys, 'r')
	} else {
		text = "Hermes is up to date."
	}
	if maintain != "" {
		text += " " + strings.TrimSuffix(maintain, ".") + "."
		keys = append(keys, 'm')
	}
	end := "Any other key ends the run without repairing"
	if !repairOK {
		end = "Any other key ends the run"
	}
	text += fmt.Sprintf(" %s (it ends by itself in %s).", end, ui.CountdownText(tun.ConfirmTimeoutS))
	r.drainInput()
	// every key but R and M ends the window, as the text says
	a, err := r.askSpec(ctx, ui.PromptSpec{Text: text, Keys: keys, Timeout: tun.ConfirmTimeout(), CountdownLabel: "ending in", AbortOnCtrlC: true, AnyKey: true}, text, true)
	if err != nil {
		return choiceNone, err
	}
	switch {
	case a.Key == 'r' && repairOK:
		r.goOnWithoutCommits(AgainRepair)
		r.Facts.Confirmed = true
		r.info("Repairing: Hermes closes and the update steps run again.")
		return choiceRepair, nil
	case a.Key == 'm' && maintain != "":
		r.switchToMaintain()
		return choiceMaintain, nil
	}
	return choiceNone, nil
}

// switchToMaintain turns this run into a maintain run after the M answer:
// the mode, the estimator's kind and the rest of the stage list (Execute swaps
// it once the remote stage returns). The answer was the confirmation.
func (r *Run) switchToMaintain() {
	r.Mode = ModeMaintain
	r.toMaintain = true
	if r.Facts.DiskLow {
		// The low-disk stop is about rebuilding the desktop app, which a
		// maintenance does not do (the copy and the compaction check the disk
		// against statedb.min_free_gb themselves, as `maintain` does).
		r.Facts.DiskLow = false
		r.note("free disk space is below what an update needs; a maintenance does not rebuild the desktop app, so it goes on (a copy or a compaction may be skipped)")
	}
	r.Facts.Confirmed = true
	r.withEst(func(e *timings.Estimator) { e.SetKind(timings.KindMaintain) })
	r.expectMaintainSteps()
	r.Log.Info("up-to-date screen: maintenance only")
	r.info("Maintenance only: Hermes closes, your offline hooks run, then Hermes reopens. Nothing is updated.")
}

func kindText(v *bool, changed string) string {
	switch {
	case v == nil:
		return "unknown"
	case *v:
		return changed
	}
	return "unchanged"
}

// depsText is kindText for the dependency rows of a run that has new commits.
// The check compares the checkout's dependency files with the target's, so
// "unchanged" only says the new commits do not touch them. When the last
// update did not finish (any of the unfinished signals), it may have left
// work owed that this comparison cannot see (a failed install, an unbuilt
// app), so the line says that instead of a bare "unchanged". Safe Update does
// not know which step stopped from the comparison; it says only what it
// knows. what is what Hermes may redo, e.g. "reinstall the Python packages".
func (r *Run) depsText(v *bool, changed, what string) string {
	if v != nil && !*v && r.Facts.Previous != nil {
		return "unchanged in the new commits; the last update did not finish, so Hermes may still " + what
	}
	return kindText(v, changed)
}

func (r *Run) reportCheck(c hermes.UpdateCheck, via string) {
	if c.Behind != nil && *c.Behind {
		n := "new commits"
		if c.Commits != nil {
			n = fmt.Sprintf("%d new commit(s)", *c.Commits)
		}
		r.rows(ui.Row{Key: "updates", Value: fmt.Sprintf("%s on main (%s)", n, via)},
			ui.Row{Key: "python deps", Value: r.depsText(c.PyDeps, "changed, will be reinstalled", "reinstall the Python packages")},
			ui.Row{Key: "node packages", Value: r.depsText(c.NPM, "changed, will be reinstalled (slower build)", "rebuild the Node packages")})
		return
	}
	r.rows(ui.Row{Key: "updates", Value: fmt.Sprintf("none, already up to date (%s)", via)})
}

func (r *Run) checkForUpdates(ctx context.Context, plan hermes.Plan) hermes.UpdateCheck {
	in := r.Facts.Install
	if r.Mirror != nil {
		st := r.Mirror.Status()
		r.Facts.MirrorState = &st
		if st.OK && r.Facts.HeadFull != "" {
			res := r.Mirror.Seed(ctx, in.Checkout)
			if res.Used {
				// Re-read the status: a refresh inside the seed moved
				// LastOK, and the pre-flight copy above is older than that.
				st = r.Mirror.Status()
				r.Facts.MirrorState = &st
				r.Facts.MirrorRefreshed, r.Facts.MirrorCurrent = res.Refreshed, res.Current
				r.Facts.CheckedAt = r.Clock.Now()
				proof := "not proven"
				if res.Complete {
					proof = "yes"
				}
				r.info("mirror: checkout seeded from the local mirror in %s (nothing left to download from GitHub: %s)", fmtDuration(res.Took), proof)
				if res.Commits != nil {
					behind := *res.Commits > 0
					c := hermes.UpdateCheck{Behind: &behind, Commits: res.Commits, Source: "mirror"}
					if behind && r.Repo != nil {
						c.NPM, c.PyDeps = r.Repo.DiffKinds(ctx, hermes.MainRef)
					}
					r.reportCheck(c, "local mirror")
					return c
				}
				r.info("mirror: commit count unavailable; asking GitHub instead")
			} else if res.Reason != "" && res.Reason != "no mirror set up" {
				r.info("mirror: not used (%s); checking GitHub directly", res.Reason)
			}
		}
		if r.Facts.HeadFull != "" {
			if cmp := r.Mirror.APICompare(ctx, r.Facts.HeadFull); cmp != nil {
				n := cmp.Commits
				behind := n > 0
				c := hermes.UpdateCheck{Behind: &behind, Commits: &n, Source: "api"}
				if behind {
					c.NPM, c.PyDeps = hermes.ClassifyChanged(cmp.Files, cmp.FilesComplete)
				}
				r.reportCheck(c, "GitHub API")
				return c
			}
			r.info("GitHub API unavailable; checking with git fetch")
		}
	}
	// The fallback check asks for the same branch the update installs
	// (`--branch main`): a bare `--check` follows Hermes' own channel, which
	// is stable on an official checkout and would answer for the wrong target.
	res, err := r.Runner.Run(ctx, execx.Cmd{Argv: append([]string{in.Launcher}, plan.CheckArgv...), Timeout: checkTimeout, Env: r.hermesUpdateEnv()})
	if err != nil {
		return hermes.UpdateCheck{Source: "git", Detail: err.Error()}
	}
	c := hermes.InterpretUpdateCheck(res.Output, res.Code)
	r.info("%s", c.Detail)
	if c.Behind != nil && *c.Behind && r.Repo != nil {
		c.NPM, c.PyDeps = r.Repo.DiffKinds(ctx, hermes.MainRef)
	}
	if c.Behind != nil {
		r.reportCheck(c, "git fetch")
	}
	return c
}

var utf8Env = map[string]string{"PYTHONIOENCODING": "utf-8"}

// hermesUpdateEnv is the environment of Hermes' `update --check` (release
// and main-path check): utf8Env plus HermesEnv (the file token, so that
// Hermes' own release lookup is not anonymous). Only those checks get it;
// `hermes update` itself gets utf8Env only: it respawns gateways that keep
// its environment, so the file token may not reach it. Tokens set in Safe
// Update's own environment are inherited as usual. Without one, Hermes looks
// its release up with a token in Hermes' own `.env`, or `gh auth token`, else
// anonymous.
func (r *Run) hermesUpdateEnv() map[string]string {
	if r.HermesEnv == nil {
		return utf8Env
	}
	extra := r.HermesEnv()
	if len(extra) == 0 {
		return utf8Env
	}
	m := make(map[string]string, len(utf8Env)+len(extra))
	for k, v := range utf8Env {
		m[k] = v
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

// ---- 3 procs (§2.2 8-9) ----

func (r *Run) joinEarly(ctx context.Context) (earlyResult, error) {
	if r.early == nil {
		l, err := r.Platform.Procs.List(ctx)
		return earlyResult{procs: l, err: err}, err
	}
	select {
	case e := <-r.early:
		r.early = nil
		return e, e.err
	case <-ctx.Done():
		return earlyResult{}, ctx.Err()
	}
}

func (r *Run) classify(p platform.Process) string {
	if r.Classify == nil {
		return ""
	}
	return r.Classify(p)
}

func (r *Run) count(ps []platform.Process) map[string]int {
	out := map[string]int{}
	for _, p := range ps {
		if c := r.classify(p); c != "" {
			out[c]++
		}
	}
	return out
}

// procsOf lists the processes of one class (fresh snapshot).
func (r *Run) procsOf(ctx context.Context, class ...string) ([]platform.Process, error) {
	l, err := r.Platform.Procs.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("process listing failed: %w", err)
	}
	var out []platform.Process
	for _, p := range l {
		c := r.classify(p)
		for _, want := range class {
			if c == want {
				out = append(out, p)
			}
		}
	}
	return out, nil
}

func runningText(counts map[string]int) string {
	var parts []string
	for _, c := range []string{hermes.ClassDesktop, hermes.ClassGateway, hermes.ClassBackend, hermes.ClassKernel} {
		switch n := counts[c]; {
		case n == 1:
			parts = append(parts, c)
		case n > 1:
			parts = append(parts, fmt.Sprintf("%s ×%d", c, n))
		}
	}
	if len(parts) == 0 {
		return "nothing"
	}
	return strings.Join(parts, ", ")
}

// chatAncestor walks our parent chain in the snapshot and returns the first
// ancestor that is a gateway, backend or kernel of this install (the updater
// is then running inside a Hermes chat and stopping Hermes would kill it). A
// missing parent, a cycle or a parent that started after its child (pid
// reuse) ends the walk quietly: that is not an error.
func (r *Run) chatAncestor(procs []platform.Process) (platform.Process, bool) {
	self := r.SelfPID
	if self <= 0 {
		self = os.Getpid()
	}
	byPID := make(map[int]platform.Process, len(procs))
	for _, p := range procs {
		byPID[p.PID] = p
	}
	cur, ok := byPID[self]
	for hops := 0; ok && hops < 64; hops++ {
		parent, found := byPID[cur.PPID]
		if !found || parent.PID == cur.PID || parent.PID <= 0 {
			break
		}
		if !parent.Created.IsZero() && !cur.Created.IsZero() && parent.Created.After(cur.Created) {
			break
		}
		switch r.classify(parent) {
		case hermes.ClassGateway, hermes.ClassBackend, hermes.ClassKernel:
			return parent, true
		}
		cur = parent
	}
	return platform.Process{}, false
}

const insideChatMessage = "Run this from a normal terminal or a shortcut, not from inside a Hermes chat: updating would stop the process that runs it."

// chatEnv is the second inside-a-chat signal, for when the parent chain is
// broken (an intermediate process such as `start` or an MSYS shell already
// exited). Hermes sets HERMES_SESSION_ID and HERMES_AGENT=true in every agent
// terminal child; the Start menu and the desktop palette rows (explorer.exe
// opens the shim, so the child has explorer's environment) carry neither.
// HERMES_DESKTOP alone is deliberately not a signal. Returns the variable
// name that matched, or "".
func (r *Run) chatEnv() string {
	if r.Getenv == nil {
		return ""
	}
	if strings.TrimSpace(r.Getenv("HERMES_SESSION_ID")) != "" {
		return "HERMES_SESSION_ID"
	}
	if strings.EqualFold(strings.TrimSpace(r.Getenv("HERMES_AGENT")), "true") {
		return "HERMES_AGENT"
	}
	return ""
}

func stageProcs(ctx context.Context, r *Run) error {
	e, err := r.joinEarly(ctx)
	if err != nil {
		return fmt.Errorf("process listing failed: %w", err)
	}
	if r.Mode != ModeCheck { // an update or maintenance would stop what runs this
		if a, ok := r.chatAncestor(e.procs); ok {
			r.Log.Info("updater started from inside Hermes", slog.String("signal", "ancestor"), slog.Int("ancestor_pid", a.PID), slog.String("class", r.classify(a)))
			r.stop(insideChatMessage)
			return fmt.Errorf("%w: started from inside a Hermes chat (ancestor pid %d)", apperr.ErrPreflightStop, a.PID)
		}
		if name := r.chatEnv(); name != "" {
			r.Log.Info("updater started from inside Hermes", slog.String("signal", "environment"), slog.String("variable", name))
			r.stop(insideChatMessage)
			return fmt.Errorf("%w: started from inside a Hermes chat (%s is set)", apperr.ErrPreflightStop, name)
		}
	}
	r.Facts.Procs = r.count(e.procs)
	r.recordGatewayBefore()
	r.rows(ui.Row{Key: "running", Value: runningText(r.Facts.Procs)})
	if r.Facts.Procs[hermes.ClassGateway] > 0 && r.Gateway != nil && r.Mode != ModeMaintain {
		if !e.probed {
			e.gate, e.info = r.Gateway.Probe(ctx)
		}
		r.Facts.GateProbed, r.Facts.Gate, r.Facts.GateInfo = true, e.gate, e.info
		switch e.gate {
		case hermes.GateOK:
			r.info("gateway pause check: OK (%s)", e.info)
		case hermes.GateBlocked:
			r.info("gateway pause check: BLOCKED (%s). The update will stop the gateway first and start it again afterwards.", e.info)
		case hermes.GateNotApplicable:
			r.info("gateway pause check: not applicable on this OS")
		default:
			r.info("gateway pause check: unknown (%s)", e.info)
		}
	}
	if r.Facts.DiskLow {
		return fmt.Errorf("%w: not enough free disk space", apperr.ErrPreflightStop)
	}
	return nil
}

// recordGatewayBefore notes whether a gateway ran before the update: a
// classified gateway process, or a live pid in gateway_state.json (covers a
// gateway the process classifier does not claim). Verify only requires and
// restarts a gateway that was running.
func (r *Run) recordGatewayBefore() {
	before := r.Facts.Procs[hermes.ClassGateway] > 0
	if !before && r.Gateway != nil {
		before = hermes.AliveFunc(r.Platform.Procs)(r.Gateway.State().PID)
	}
	r.Facts.GatewayKnown, r.Facts.GatewayBefore = true, before
}

// gatewayNotRequired: pre-flight saw no gateway, so verification neither
// waits for one nor starts one.
func (r *Run) gatewayNotRequired() bool {
	return r.Facts.GatewayKnown && !r.Facts.GatewayBefore && !r.Facts.GateStopped
}

// ---- 4 wait (§2.7 1-3, D2, D3) ----

const sessionsUnreadableID = "sessions unreadable"

func sessionLines(busy []hermes.Session) string {
	var b strings.Builder
	for _, s := range busy {
		fmt.Fprintf(&b, "\n%s  %s  (last activity %ds ago)", s.ID, s.Title, int(s.Idle.Seconds()))
	}
	return b.String()
}

// sessionLogLines is the log's version of sessionLines: no id, no title,
// only a running number and the idle time. A session-store read error shows
// as "unreadable" (its text is not a session).
func sessionLogLines(busy []hermes.Session) string {
	var b strings.Builder
	for i, s := range busy {
		if s.ID == sessionsUnreadableID {
			fmt.Fprintf(&b, "\nsession %d (state unreadable)", i+1)
			continue
		}
		fmt.Fprintf(&b, "\nsession %d (busy, last activity %ds ago)", i+1, int(s.Idle.Seconds()))
	}
	return b.String()
}

func (r *Run) busySessions(ctx context.Context) []hermes.Session {
	if r.Sessions == nil {
		return nil
	}
	busy, err := r.Sessions.Busy(ctx, r.Config.Tunables.IdleWindow())
	if err != nil {
		// never guess idle (rule 1)
		busy = append(busy, hermes.Session{Profile: "hermes", ID: sessionsUnreadableID, Title: err.Error()})
	}
	return busy
}

func stageWait(ctx context.Context, r *Run) error {
	if err := waitToClose(ctx, r); err != nil {
		return err
	}
	// The close stage is next, in every mode (F, --yes and --unattended
	// included): the lock is looked at once more when the last look is old.
	if err := r.recheckLockBeforeClose(ctx); err != nil {
		return err
	}
	return r.recheckHeadBeforeClose(ctx)
}

// recheckHeadBeforeClose looks at the checkout's HEAD once more before
// Hermes is closed. On a release channel the stable hold (and the rollback
// guard) decided from the HEAD read in the pre-flight, and the confirm prompt
// or the wait for idle sessions can take minutes: a manual `hermes update
// --branch main` or `git pull` that finishes in that window moves HEAD past
// the release, and the release argv would then move Hermes back with no
// question. A HEAD that is not the pre-flight one (or cannot be read) stops
// the run before anything is closed (exit 4); running it again decides anew.
// Stopping is the simpler of the two correct answers: re-deciding here would
// mean redoing the whole remote stage after the user answered a prompt about
// the old state, and a changed checkout is rare.
func (r *Run) recheckHeadBeforeClose(ctx context.Context) error {
	if r.Repo == nil || !r.Facts.Channel.Plan.Release || r.Facts.HeadFull == "" {
		return nil
	}
	_, full, err := r.Repo.Head(ctx)
	if err == nil && full == r.Facts.HeadFull {
		return nil
	}
	why := "its current commit could not be read"
	if err == nil {
		why = "its commit is no longer the one this run checked"
	}
	r.Log.Warn("checkout HEAD changed before closing Hermes", slog.String("was", short(r.Facts.HeadFull, 12)), slog.String("now", short(full, 12)), slog.Bool("read_failed", err != nil))
	r.stop("The Hermes checkout changed while Safe Update waited (%s). Nothing was changed. Run Safe Update again.", why)
	return fmt.Errorf("%w: the Hermes checkout changed while waiting", apperr.ErrPreflightStop)
}

// lockRecheckAfter is how old the last checkout-lock probe may be when the
// close stage is about to start. An update that started in the gap (during
// the prompt, an idle wait of up to idle_wait_max_s, a slow check) holds the
// lock, and hermes update would refuse to run after Hermes was closed. A
// probe costs microseconds and never blocks.
const lockRecheckAfter = 60 * time.Second

// recheckLockBeforeClose probes the checkout lock again when the last probe is
// older than lockRecheckAfter (or there was none that got an answer). Held:
// the usual pre-flight stop, exit 4, nothing closed.
func (r *Run) recheckLockBeforeClose(ctx context.Context) error {
	if !r.lockProbedAt.IsZero() && r.Clock.Now().Sub(r.lockProbedAt) <= lockRecheckAfter {
		return nil
	}
	return r.checkCheckoutLock(ctx, false)
}

func waitToClose(ctx context.Context, r *Run) error {
	l, err := r.Platform.Procs.List(ctx)
	if err != nil {
		return fmt.Errorf("process listing failed: %w", err)
	}
	counts := r.count(l)
	r.Facts.DesktopWas = counts[hermes.ClassDesktop] > 0
	if len(counts) == 0 {
		r.info("desktop app: not running, nothing to close")
		return nil
	}
	if !r.Facts.DesktopWas {
		r.info("desktop app: not running; %s will still be stopped", runningText(counts))
	}
	tun := r.Config.Tunables
	for {
		forced, err := r.waitForIdle(ctx)
		if err != nil {
			return err
		}
		if r.Config.Run.Unattended || r.Config.Run.Yes || r.Facts.Confirmed {
			return nil
		}
		total := r.plannedTotal("close")
		text := r.closePrompt(total)
		asked := r.Clock.Now()
		r.drainInput()
		// a repair's text says that any other key aborts, so every key does;
		// the other questions ignore keys they do not list (D3)
		a, err := r.askSpec(ctx, ui.PromptSpec{Text: text, Keys: []rune{'y', 'n', 'a', 'q', '\r', 0x1b}, Timeout: tun.ConfirmTimeout(), CountdownLabel: "auto-cancel in", AbortOnCtrlC: true, AnyKey: r.Facts.Again == AgainRepair}, text, false)
		if err != nil {
			return err
		}
		if a.Key != 'y' {
			r.info("aborted (no confirmation); nothing was changed")
			return fmt.Errorf("%w: not confirmed", apperr.ErrCancelled)
		}
		// The sessions were last looked at before the prompt. After a long
		// wait a chat may have started a turn that Hermes would now cut off,
		// so look again before closing. A user who already chose F (close
		// despite active sessions) has answered that question: not asked again.
		// The checkout lock is a different question (F says nothing about it):
		// it is looked at again here when its last probe is old, so a held
		// lock stops the run before a long wait for busy sessions starts.
		if err := r.recheckLockBeforeClose(ctx); err != nil {
			return err
		}
		if forced || r.Clock.Now().Sub(asked) <= confirmRecheckAfter {
			return nil
		}
		busy := r.busySessions(ctx)
		if len(busy) == 0 {
			return nil
		}
		r.info("%d session(s) became active while the confirmation waited; waiting for them to finish before closing Hermes", len(busy))
	}
}

// closePrompt is the question before Hermes is closed. It says out loud what
// is special about this run: an update before it that did not finish (finished
// by this one, with or without new commits), or a repair.
func (r *Run) closePrompt(total time.Duration) string {
	tun := r.Config.Tunables
	est := withRough(fmt.Sprintf("about %d min", minutes(total)), r.roughNote("close"))
	auto := ui.CountdownText(tun.ConfirmTimeoutS)
	if r.Mode == ModeMaintain {
		return fmt.Sprintf("Hermes will close for maintenance: your offline hooks run with Hermes closed and the gateway stopped, then Hermes reopens. Nothing is updated; that takes %s. Press Y to continue now, any other key to abort (auto-abort in %s).", est, auto)
	}
	prev := r.previousParen()
	switch r.Facts.Again {
	case AgainFinish:
		return fmt.Sprintf("The last update did not finish%s%s. Hermes will close to finish it; that takes %s. Press Y to finish it now, any other key to abort (auto-abort in %s).", prev, r.triedText(), est, auto)
	case AgainRepair:
		return fmt.Sprintf("This repairs the Hermes install: Hermes closes and the update steps run again (dependencies, builds, gateway restart); that takes %s. Press Y to start the repair. Any other key aborts, and nothing is changed (auto-abort in %s).", est, auto)
	}
	also := ""
	if r.Facts.Previous != nil {
		also = fmt.Sprintf(" This update also finishes the previous update, which did not finish%s%s.", prev, r.triedText())
	}
	return fmt.Sprintf("Hermes will close for the update.%s The update takes %s. Press Y to continue now, any other key to abort (auto-abort in %s).", also, est, auto)
}

// confirmRecheckAfter is how long the "Press Y" prompt may wait before the
// busy-session check is repeated after the answer: the idle window is three
// minutes, and the default prompt waits ten, so a quick answer needs no second
// look (and costs no extra read) while a long one does. The checkout lock has
// its own, age-based rule (lockRecheckAfter).
const confirmRecheckAfter = 60 * time.Second

// waitForIdle blocks until no session is busy, or the user presses F to close
// Hermes anyway (forced). The idle budget (idle_wait_max_s) starts at each
// call: it is the time one waiting episode may take, and a second episode
// after a long confirmation wait must not inherit the first one's spent time.
func (r *Run) waitForIdle(ctx context.Context) (forced bool, err error) {
	tun := r.Config.Tunables
	start := r.Clock.Now()
	for !forced {
		busy := r.busySessions(ctx)
		r.Facts.Busy = busy
		if len(busy) == 0 {
			break
		}
		head := fmt.Sprintf("%d active in the last %d min", len(busy), tun.IdleWindowS/60)
		r.rowsLog(ui.Row{Key: "sessions", Value: head + sessionLines(busy)}, head+sessionLogLines(busy))
		if r.Clock.Now().Sub(start) >= tun.IdleWaitMax() {
			r.stop("sessions still active after %d min; nothing was changed. Re-run when idle.", tun.IdleWaitMaxS/60)
			return false, fmt.Errorf("%w: sessions still active", apperr.ErrCancelled)
		}
		if r.Config.Run.Unattended {
			if err := r.Sleep(ctx, tun.IdlePoll()); err != nil {
				return false, err
			}
			continue
		}
		a, err := r.ask(ctx, "Waiting for them to finish. Press A to abort, F to close Hermes anyway (running turns will be cut off).",
			[]rune{'a', 'f', 'q', 'n', 0x1b}, tun.IdlePoll(), "checking again in")
		if err != nil {
			return false, err
		}
		switch {
		case a.Abort || a.Key == 'a' || a.Key == 'q' || a.Key == 'n' || a.Key == 0x1b:
			r.info("aborted by user; nothing was changed")
			return false, fmt.Errorf("%w: aborted by user", apperr.ErrCancelled)
		case a.Key == 'f':
			r.info("user chose to close Hermes despite active sessions")
			forced = true
		}
	}
	return forced, nil
}

// ---- 5 close (§2.7 4-6, §2.8 marker) ----

func stageClose(ctx context.Context, r *Run) error { return r.closeHermes(ctx, true) }

// stageCloseMaintain closes Hermes for a maintain run: nothing is updated,
// so no "finishing" log line, no pre-close hooks (they prepare an update) and
// above all no update marker (a run killed here must not leave an "unfinished
// update" behind for the next run to find).
func stageCloseMaintain(ctx context.Context, r *Run) error { return r.closeHermes(ctx, false) }

// closeHermes closes the desktop app and the leftover backends and kernels.
// forUpdate adds what only an update does: the finishing log line, the
// pre-close hooks and the marker.
func (r *Run) closeHermes(ctx context.Context, forUpdate bool) error {
	// From here on this run owns the install: a second Safe Update run (and a
	// watchdog that reads the lock) must keep out until everything is back.
	// First of all, so that a run that loses the race neither writes its
	// "finishing" log line nor runs its pre-close hooks.
	if err := r.claimRunLock(ctx); err != nil {
		return err
	}
	if forUpdate {
		r.logFinishingAttempt()
		r.runHooks(ctx, config.HookPreClose, "unknown", nil)
	}
	desk, err := r.procsOf(ctx, hermes.ClassDesktop)
	if err != nil {
		return err
	}
	if len(desk) > 0 {
		r.section("Close")
	}
	for _, p := range desk {
		r.info("closing desktop app (pid %d)", p.PID)
		if err := r.Platform.App.RequestClose(ctx, p.PID); err != nil {
			r.Log.Warn("close request failed", slog.Int("pid", p.PID), slog.String("error", err.Error()))
		}
	}
	deadline := r.Clock.Now().Add(r.Config.Tunables.GracefulClose())
	for len(desk) > 0 && r.Clock.Now().Before(deadline) {
		if err := r.Sleep(ctx, closePoll); err != nil {
			return err
		}
		if desk, err = r.procsOf(ctx, hermes.ClassDesktop); err != nil {
			return err
		}
	}
	if len(desk) > 0 {
		for _, p := range desk {
			r.info("desktop pid %d did not close gracefully; forcing", p.PID)
			if b := r.Platform.App.CloseBlocker(p.PID); b != "" {
				r.note("%s", b)
			}
			if err := r.Platform.App.ForceClose(ctx, p); err != nil {
				r.Log.Warn("force close failed", slog.Int("pid", p.PID), slog.String("error", err.Error()))
			}
		}
		if err := r.Sleep(ctx, afterForceWait); err != nil {
			return err
		}
		if desk, err = r.procsOf(ctx, hermes.ClassDesktop); err != nil {
			return err
		}
		if len(desk) > 0 {
			r.stop("desktop app did not exit")
			return fmt.Errorf("%w: the desktop app did not exit", apperr.ErrCancelled)
		}
	}
	left, err := r.procsOf(ctx, hermes.ClassBackend, hermes.ClassKernel)
	if err != nil {
		return err
	}
	for _, p := range left {
		r.info("stopping leftover %s pid %d", r.classify(p), p.PID)
		if err := r.Platform.Procs.KillTree(ctx, p); err != nil {
			r.warn("could not stop pid %d: %v", p.PID, err)
		}
	}
	r.Facts.Closed = true
	r.Facts.Estimate = r.plannedTotal("close")
	r.Facts.TClose = r.Clock.Now()
	if forUpdate {
		r.claimMarker()
	}
	return nil
}

// claimMarker writes the marker only now (rule 5) and keeps it fresh.
func (r *Run) claimMarker() {
	if r.Marker == nil {
		return
	}
	if err := r.Marker.Claim(); err != nil {
		r.warn("could not write the update marker: %v", err)
		return
	}
	r.claimed = true
	every := r.Config.Tunables.MarkerRefresh()
	if every <= 0 {
		return
	}
	done := make(chan struct{})
	t := time.NewTicker(every)
	go func() {
		for {
			select {
			case <-done:
				return
			case <-t.C:
				_ = r.Marker.Refresh()
			}
		}
	}()
	r.stopRefresh = func() { t.Stop(); close(done) }
}

// ---- 6 hermes update (§2.8) ----

func stageUpdate(ctx context.Context, r *Run) error {
	blocked := false
	if r.Config.Update.Target != "" {
		// Pinned: Hermes installs the newest release, so ask again right
		// before it runs; a release that appeared since pre-flight stops the
		// update here, before the gateway is touched, through the same path
		// as a gateway that would not stop (nothing updated, all restored).
		if why := r.targetRecheck(ctx); why != "" {
			blocked = true
			r.Facts.TargetStop = why
		}
	}
	if !blocked && r.Facts.Gate == hermes.GateBlocked {
		ok := r.clearPauseGate(ctx, "blocked in pre-flight; stopping the gateway first")
		blocked = !ok
		// The offline stop (or the compaction's) may have stopped it already:
		// that stays true, and its card line stays.
		r.Facts.GateStopped = r.Facts.GateStopped || ok
		switch {
		case !ok:
			r.Facts.GateLine = "blocked: the gateway could not be stopped cleanly; nothing changed"
		case r.Facts.GateLine == "":
			r.Facts.GateLine = "stopped before the update (its lock could not be mapped), restarted after"
		}
	}
	rc, out := 1, ""
	if blocked {
		r.info("aborted before `hermes update` ran; nothing was changed")
	} else {
		var err error
		rc, out, err = r.runUpdate(ctx)
		if err != nil {
			r.Facts.UpdateRC, r.Facts.UpdateOutput = rc, out
			r.warn("interrupted by user during the update; the updater's own rollback/receipt applies")
			return fmt.Errorf("%w: interrupted during the update (%v)", apperr.ErrUpdateProblem, err)
		}
		r.info("hermes update exit code: %d", rc)
	}
	if rc != 0 && !r.Facts.GateStopped {
		if m := hermes.PauseGateRe.FindStringSubmatch(out); m != nil && r.nothingChanged(ctx, out) {
			r.info("`hermes update` stopped at its gateway pause before changing anything: %s", m[1])
			if r.clearPauseGate(ctx, "retrying once with the gateway stopped") {
				r.Facts.GateStopped = true
				r.Facts.GateLine = "update retried with the gateway stopped (its lock could not be mapped)"
				var err error
				rc, out, err = r.runUpdate(ctx)
				if err != nil {
					r.Facts.UpdateRC, r.Facts.UpdateOutput = rc, out
					return fmt.Errorf("%w: interrupted during the update (%v)", apperr.ErrUpdateProblem, err)
				}
				r.info("hermes update exit code (retry): %d", rc)
			} else {
				r.Facts.GateLine = "blocked: the gateway could not be stopped cleanly; nothing changed"
			}
		}
	}
	r.Facts.UpdateRC, r.Facts.UpdateOutput = rc, out
	r.Facts.Channel.Applied = hermes.ParseUpdateRelease(out)
	r.noteSnapshotSkips(out)
	if m := hermes.UpdateCompleteRe.FindStringSubmatch(out); m != nil {
		r.Facts.Versions = [2]string{m[1], m[2]}
	}
	r.readApplyOutput(ctx, rc, out)
	return nil
}

// readApplyOutput takes the two v0.8.1 messages out of the output of `hermes
// update`: Hermes' own hold, and the end-of-update catalog plugin notice.
// Neither changes how the update is verified.
func (r *Run) readApplyOutput(ctx context.Context, rc int, out string) {
	for _, n := range hermes.ParseCatalogNotices(out) {
		r.Facts.CatalogNotices = append(r.Facts.CatalogNotices, n)
		r.Log.Info("hermes update: plugin catalog notice", slog.String("profile", n.Label), slog.Int("count", n.Count),
			slog.String("plugins", strings.Join(n.Names, ",")), slog.Int("dropped_names", n.Dropped))
	}
	r.askOtherProfiles(ctx)
	h, ok := hermes.ParseApplyHold(out)
	if !ok {
		return
	}
	r.Log.Info("hermes update: Hermes printed its own hold", slog.String("channel", h.Channel), slog.String("release", h.SHA12), slog.Int("rc", rc))
	switch {
	case rc != 0:
		r.Log.Info("hermes update: the hold is not taken as a hold because the update did not exit 0")
	case r.Facts.Versions[0] != "":
		r.warn("`hermes update` printed a hold and also \"Update complete!\"; going by the output of the update, not the hold")
	case r.Repo == nil || r.Facts.HeadFull == "":
		r.Log.Info("hermes update: the hold is not taken as a hold because HEAD before the update is not known")
	default:
		_, full, err := r.Repo.Head(ctx)
		switch {
		case err != nil || len(full) != 40:
			r.warn("Hermes printed a hold but HEAD after the update could not be read; not treated as a hold")
		case full != r.Facts.HeadFull:
			r.warn("`hermes update` said it held this build, but HEAD moved from %s to %s; going by HEAD", short(r.Facts.HeadFull, 10), short(full, 10))
		default:
			r.Facts.HermesHeld = &h
			r.Log.Info("hermes update: held this build; HEAD did not move", slog.String("head", short(full, 10)))
		}
	}
}

// nothingChanged: HEAD is still the pre-flight HEAD and the updater never
// got to fetching.
func (r *Run) nothingChanged(ctx context.Context, out string) bool {
	if r.Facts.HeadFull == "" || r.Repo == nil || strings.Contains(out, hermes.FetchingMarker) {
		return false
	}
	_, full, err := r.Repo.Head(ctx)
	return err == nil && full == r.Facts.HeadFull
}

// gcLockedNote replaces Hermes' "dependency generation cleanup skipped:
// [WinError 5] … <path>.pyd" line on the screen. The log keeps the raw line.
// The promise in it is checked at the end (leftoverSets): if the set is still
// there after our own cleanup, the summary says so.
const gcLockedNote = "Hermes left an old dependency set in place (a file was in use); the cleanup step at the end removes it"

func isGCLockedLine(line string) bool {
	_, ok := hermes.ParseGCLocked(line)
	return ok
}

// leftoverSets lists the old dependency sets named by "cleanup skipped, file
// in use" lines of this run that are still on disk. A line whose path could
// not be read counts as still there, because nothing can prove it is gone.
func (r *Run) leftoverSets() []hermes.GCLocked {
	var left []hermes.GCLocked
	seen := map[string]bool{}
	for _, g := range r.Facts.GCLocked {
		key := g.Dir
		if key == "" {
			key = "?"
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		if g.Dir == "" || r.FileExists(g.Dir) {
			left = append(left, g)
		}
	}
	return left
}

// cuaHandled reports whether this run does the deferred cua-driver refresh
// itself (after verification). Without logon-task support (macOS, Linux) the
// cua service does nothing, so Hermes' own hint has to reach the user.
func (r *Run) cuaHandled() bool {
	return r.CUA != nil && r.Platform != nil && r.Platform.Autostart != nil && r.Platform.Autostart.Supported()
}

// displayLine filters `hermes update` output for the screen ("" = hide).
func displayLine(line string) string {
	switch {
	case isGCLockedLine(line):
		indent := line[:len(line)-len(strings.TrimLeft(line, " 	"))]
		return indent + gcLockedNote
	case strings.Contains(line, hermes.CuaDeferred):
		return "→ cua-driver (Computer Use) refresh: handled by the safe updater after verification"
	case strings.Contains(line, hermes.CuaManualHint):
		return ""
	}
	for _, h := range hermes.HiddenUpdateLines {
		if strings.Contains(line, h) {
			return ""
		}
	}
	return line
}

func (r *Run) runUpdate(ctx context.Context) (int, string, error) {
	r.Facts.UpdateStarted = true
	r.refreshPluginSnapshot(ctx)
	argv := append([]string{r.Facts.Install.Launcher}, r.updateArgs()...)
	cmdline := "hermes " + strings.Join(r.updateArgs(), " ")
	r.UI.Command(cmdline)
	r.Log.Info("== Running: " + cmdline) // starts with logRunningPrefix: unfinished.go reads it back

	last := r.Clock.Now()
	var lastMu = &r.mu
	filter := &outputFilter{cuaHintStays: !r.cuaHandled()}
	stopWatch := make(chan struct{})
	go func() { // silence watchdog: one note per silent stretch
		t := time.NewTicker(watchdogPoll)
		defer t.Stop()
		warned := false
		for {
			select {
			case <-stopWatch:
				return
			case <-t.C:
				lastMu.Lock()
				quiet := r.Clock.Now().Sub(last)
				lastMu.Unlock()
				if quiet > r.Config.Tunables.SilentWarn() && !warned {
					warned = true
					r.info("  (no output for %ds: builds can be silent for a long time; still waiting)", int(quiet.Seconds()))
				} else if quiet < r.Config.Tunables.SilentWarn() {
					warned = false
				}
			}
		}
	}()
	defer close(stopWatch)

	// The child shares this console, so a Ctrl+C reaches `hermes update`
	// directly and its own rollback/receipt applies (as in the Python). Our
	// context must not hard-kill it mid-pull: only the timeout may, and then
	// the whole tree goes (Python kill_tree), not just the launcher.
	res, err := r.Runner.Stream(context.WithoutCancel(ctx), execx.Cmd{
		Argv: argv, Dir: r.Facts.Install.Home, Timeout: r.Config.Tunables.UpdateTimeout(), ShowWindow: true,
		Env: utf8Env, // not hermesUpdateEnv: no file token for `hermes update`
		KillTree: func(pid int) error {
			return r.Platform.Procs.KillTree(context.WithoutCancel(ctx), platform.Process{PID: pid})
		},
	}, func(line string) {
		lastMu.Lock()
		last = r.Clock.Now()
		lastMu.Unlock()
		if step := hermes.TriggerFor(line); step != "" {
			r.stage(step)
			if step == "gateway_stop" && r.Facts.GW.TStop.IsZero() {
				r.Facts.GW.TStop = r.Clock.Now()
			}
		}
		r.Log.Info("  | " + line)
		if g, ok := hermes.ParseGCLocked(line); ok {
			r.Facts.GCLocked = append(r.Facts.GCLocked, g)
		}
		if shown := filter.display(line); strings.TrimSpace(shown) != "" {
			r.UI.Output(shown)
		}
	})
	if res.TimedOut {
		r.stop("update exceeded %d min; it was stopped", r.Config.Tunables.UpdateTimeoutS/60)
	}
	code := res.Code
	if code == 0 && res.TimedOut {
		code = execx.CodeTimeout
	}
	if err == nil && ctx.Err() != nil {
		err = ctx.Err() // Ctrl+C arrived while it ran
	}
	// The update can replace or delete the launcher; find it again before
	// anything else runs `hermes ...` (verify, rescue, relaunch, hooks).
	r.reresolveLauncher(context.WithoutCancel(ctx))
	return code, res.Output, err
}

// clearPauseGate stops the gateway so `hermes update` can map its lock
// (§2.5); on failure the gateway is started again.
func (r *Run) clearPauseGate(ctx context.Context, reason string) bool {
	r.info("gateway pause gate: %s", reason)
	if r.Gateway == nil {
		return false
	}
	if err := r.Gateway.Stop(ctx); err != nil {
		r.stop("gateway could not be stopped: %v", err)
		r.ensureGatewayRunning(ctx)
		return false
	}
	gate, info := r.Gateway.Probe(ctx)
	if gate == hermes.GateBlocked {
		r.stop("the update would still be blocked after stopping the gateway: %s", info)
		r.ensureGatewayRunning(ctx)
		return false
	}
	if gate == hermes.GateUnknown {
		r.info("gateway pause gate: clear (probe unavailable: %s; the updater decides)", info)
	} else {
		r.info("gateway pause gate: clear")
	}
	return true
}

// ensureGatewayRunning starts the gateway when none runs (abort paths).
func (r *Run) ensureGatewayRunning(ctx context.Context) {
	if r.Gateway == nil {
		return
	}
	if gws, err := r.procsOf(ctx, hermes.ClassGateway); err == nil && len(gws) > 0 {
		return
	}
	if r.Facts.GW.NotStarted != "" {
		return // the verify stage already refused, and said why
	}
	if ok, why := r.gatewayStartAllowed(ctx, true); !ok {
		r.Facts.GW.NotStarted = why
		r.warn("the gateway is down and was not started: %s", why)
		return
	}
	if err := r.Gateway.Start(ctx); err != nil {
		r.warn("gateway could not be restarted: %v (start it with: hermes gateway start)", err)
		return
	}
	r.info("gateway restarted")
}

// ---- 7 verify (§2.9, D17) ----

func stageVerify(ctx context.Context, r *Run) error {
	r.section("Verify")
	var head string
	if r.Repo != nil {
		_, head, _ = r.Repo.Head(ctx)
	}
	r.Facts.HeadAfter = head
	// refused: the early start below was refused, and said so.
	refused := false
	if r.Facts.GateStopped && r.Gateway != nil {
		if gws, err := r.procsOf(ctx, hermes.ClassGateway); err == nil && len(gws) == 0 {
			// Safe Update stopped this gateway itself, so it is down whatever
			// Hermes did; the same guard as every other start still applies
			// (a half-written tree after a torn update, Hermes' own hold).
			if ok, why := r.gatewayStartAllowed(ctx, true); !ok {
				refused = true
				r.Facts.GW.NotStarted = why
				r.warn("the gateway is not running and was not started: %s", why)
			} else {
				err := r.Gateway.Start(ctx)
				r.info("gateway start (it was stopped for the update): %s", errText(err))
			}
		}
	}
	var st hermes.GatewayState
	alive := false
	noGateway := r.gatewayNotRequired()
	if noGateway {
		r.info("no gateway was running before the update; not checking or starting one")
		r.rows(ui.Row{Key: "gateway", Value: "not running before the update (left alone)"})
	} else if r.Gateway != nil {
		w := hermes.GatewayWait{
			State: r.Gateway.State, Alive: hermes.AliveFunc(r.Platform.Procs),
			Sleep: func(d time.Duration) { _ = r.Sleep(ctx, d) },
			Max:   r.Config.Tunables.VerifyWait(), Poll: gatewayPoll,
		}
		if refused {
			// A gateway that was deliberately not started will not come up
			// by waiting for it.
			st, alive = r.Gateway.State(), false
		} else {
			st, alive = w.Wait(ctx, head)
		}
		switch {
		case alive && head != "" && st.CodeSHA != "" && st.CodeSHA != head:
			// alive, but Hermes never moved it to the new code
			st, alive = r.restartStale(ctx, w, head, st)
		case !alive && !refused:
			// A gateway is down after the update. gatewayStartAllowed(torn):
			// an update that did not finish (non-zero exit, no "Update
			// complete!") must not start one on a half-written tree; a clean
			// exit, or one after "Update complete!", is never torn there, so
			// passing true is the same as computing it.
			if ok, why := r.gatewayStartAllowed(ctx, true); !ok {
				r.Facts.GW.NotStarted = why
				r.warn("the gateway is not running and was not started: %s", why)
			} else {
				r.info("gateway not running; starting it")
				err := r.Gateway.Start(ctx)
				r.info("gateway start: %s", errText(err))
				_ = r.Sleep(ctx, lateStartWait)
				st = r.Gateway.State()
				alive = hermes.AliveFunc(r.Platform.Procs)(st.PID)
				if err != nil {
					r.Facts.GW.RescueErr = errText(err)
				} else if alive && !r.Facts.GateStopped {
					// Safe Update, not Hermes, brought it back (when Safe
					// Update stopped it itself, the Gateway row says so).
					r.Facts.GW.Rescued, r.Facts.GW.Via = true, r.startedVia()
					if start := r.Facts.GW.TStop; !start.IsZero() {
						r.Facts.GW.Down = r.Clock.Now().Sub(start)
					} else if !r.Facts.TClose.IsZero() {
						r.Facts.GW.Down = r.Clock.Now().Sub(r.Facts.TClose)
					}
				}
			}
		}
	}
	if !noGateway {
		r.rows(ui.Row{Key: "gateway", Value: gatewayText(head, st, alive, r.heldNoUpdate())})
	}
	vok, vout := false, "no verifier"
	if r.Verifier != nil {
		vok, vout = r.Verifier.VerifyDesktop(ctx)
	}
	vrc := 0
	if vok {
		r.rows(ui.Row{Key: "desktop app", Value: "build verified"})
	} else {
		vrc = 1
		r.Facts.DesktopNotVerified = r.Verifier != nil
		r.rows(ui.Row{Key: "desktop app", Value: "not verified: " + execx.Tail(vout, 300)})
	}
	res := hermes.EvaluateUpdate(hermes.VerifyInput{
		RC: r.Facts.UpdateRC, Output: r.Facts.UpdateOutput, Head: head, Gateway: st, Alive: alive, VerifyRC: vrc,
		NoGateway: noGateway,
	})
	r.Facts.Verified = res.OK
	r.Facts.VerifyLine = res.Line
	if res.NotApplied && res.CodeOK && (vrc == 0 || r.Verifier == nil) && r.Facts.Previous == nil && r.Facts.Again != AgainFinish &&
		r.Facts.GW.NotStarted == "" && r.Facts.GW.RescueErr == "" {
		// Hermes changed nothing and everything is back as it was: the
		// summary may say so. Otherwise (gateway down, desktop build not
		// verified, an earlier update still unfinished) the STOP line stays
		// but the headline keeps pointing at RESULT.
		r.Facts.NotApplied = res.Note
	}
	r.Facts.GW.Tolerated = res.RelaunchTolerated
	if res.Note != "" {
		r.stop("%s", res.Note)
	}
	if res.OK {
		r.say(ui.LevelOK, "", "%s", res.Line)
	} else {
		r.say(ui.LevelResult, "", "%s. Full log: %s", res.Line, r.LogPath)
	}
	if r.Config.Update.Target != "" && r.Facts.TargetStop == "" {
		r.targetAfterUpdate(ctx)
	}
	return nil
}

func errText(err error) string {
	if err == nil {
		return "ok"
	}
	return err.Error()
}

func short(s string, n int) string {
	if s == "" {
		return "?"
	}
	return s[:min(n, len(s))]
}

func gatewayText(head string, st hermes.GatewayState, alive, held bool) string {
	if head != "" && st.CodeSHA == head && alive {
		if held {
			return "running this build " + short(head, 10)
		}
		return "running the new code " + short(head, 10)
	}
	return fmt.Sprintf("code %s, expected %s, alive %t", short(st.CodeSHA, 10), short(head, 10), alive)
}

// ---- 8 settings ----

func stageSettings(ctx context.Context, r *Run) error {
	r.section("Settings")
	after := hermes.CurrentVersion(ctx, r.Runner, r.Facts.Install.Launcher)
	if after == "" {
		after = r.Facts.Versions[1] // "Update complete! (a → b)"
	}
	r.Settings.SetHermesVersions(r.Facts.VersionBefore, after)
	rep, err := r.Settings.Migrate(ctx)
	if err != nil {
		var oe *settings.OriginError
		if errors.As(err, &oe) {
			// the error text already names the backup and the exact command
			r.warn("desktop settings migration failed: %v", err)
			return nil
		}
		r.warn("desktop settings migration failed: %v (the update itself is fine; run: hermes-safe-update migrate-settings)", err)
		return nil
	}
	r.Facts.Settings = &rep
	if rep.Line != "" {
		r.rows(ui.Row{Key: "settings", Value: rep.Line})
	}
	return nil
}

// ---- 9 relaunch (§2.10) ----

// relaunchDue applies desktop.relaunch. "auto" reopens an app that was
// running when the update started (as before the key existed); "always"
// also reopens one that was already closed, but only after a verified
// update and never in an unattended run (those only give back what they
// took); "never" leaves it closed. --no-relaunch beats all three.
func (r *Run) relaunchDue() bool {
	f := r.Facts
	if !f.Closed || r.Config.Run.NoRelaunch || r.relaunchTried {
		return false
	}
	switch r.Config.Desktop.Relaunch {
	case config.RelaunchNever:
		return false
	case config.RelaunchAlways:
		return f.DesktopWas || (r.relaunchOK() && !r.Config.Run.Unattended && f.Install.Desktop != "")
	}
	return f.DesktopWas
}

// relaunchOK is the "verified" of desktop.relaunch: the update was verified,
// or (maintain) the maintenance went through without a problem.
func (r *Run) relaunchOK() bool {
	if r.Mode == ModeMaintain {
		return !r.maintainFailed()
	}
	return r.Facts.Verified
}

func stageRelaunch(ctx context.Context, r *Run) error {
	r.relaunch(ctx)
	if r.Facts.Relaunched && r.Mode != ModeMaintain {
		// Runs on a hold too: pre-close ran and Hermes was closed and reopened.
		// Not after maintenance: post-relaunch hooks react to an update.
		r.runHooks(ctx, config.HookPostRelaunch, resultWord(r), nil)
	}
	return nil
}

func (r *Run) relaunch(ctx context.Context) {
	r.relaunchTried = true
	defer func() { r.Facts.TReopen = r.Clock.Now() }()
	if r.owedDesktop {
		if why := r.debtStartBlocked(ctx); why != "" {
			r.warn("the desktop app was not reopened: %s", why)
			r.Facts.NotReopened = "the maintenance that was killed earlier may have left a process with state.db open: " + why
			return
		}
	}
	exe := r.Facts.Install.Desktop
	if exe == "" || !r.FileExists(exe) {
		r.warn("desktop exe missing: %s (run: hermes desktop --force-build)", exe)
		r.Facts.NotReopened = "the desktop app file is missing; run: hermes desktop --force-build"
		return
	}
	if ok, why := r.Platform.App.CanLaunch(exe); !ok {
		r.note("desktop app not reopened: %s", why)
		r.Facts.NotReopened = why
		return
	}
	if err := r.Platform.App.Launch(ctx, exe, nil); err != nil {
		r.warn("could not reopen the desktop app: %v", err)
		r.Facts.NotReopened = "it could not be started (see above)"
		return
	}
	r.Facts.Relaunched = true
	r.info("relaunched Hermes desktop")
}

// ---- 10 cleanup, 11 cua (§2.11) ----

func stageCleanup(ctx context.Context, r *Run) error {
	if !r.Facts.Verified {
		r.info("post-update cleanup and cua-driver refresh skipped: update not verified")
		return nil
	}
	r.section("Dependency generation cleanup")
	res, err := r.GC.Run(ctx, false)
	switch {
	case err != nil:
		r.warn("generation cleanup failed: %v (the update itself is unaffected)", err)
	case res.Skipped != "":
		r.note("generation cleanup skipped: %s", res.Skipped)
	}
	if err == nil {
		r.Facts.GC = &res
		if res.Line != "" {
			r.rows(ui.Row{Key: "removed", Value: res.Line})
		}
	}
	// The screen note for Hermes' own skipped cleanup promised that this step
	// removes the set: say so out loud when it did not.
	for _, g := range r.leftoverSets() {
		r.warn("old dependency set %s is still in place after the cleanup (a file in it was in use); the next update retries it", shortGen(g.Gen))
	}
	return nil
}

// shortGen is the first 8 characters of a generation id (all that is shown).
func shortGen(gen string) string {
	if gen == "" {
		return "(unknown)"
	}
	return gen[:min(8, len(gen))]
}

func stageCUA(ctx context.Context, r *Run) error {
	res := r.CUA.Refresh(ctx, cua.Options{
		UpdateOutput: r.Facts.UpdateOutput, Unattended: r.Config.Run.Unattended, NoElevate: r.Config.Run.NoElevate,
	})
	if !res.Ran {
		return nil
	}
	r.Facts.CUA = &res
	if res.OK {
		r.rows(ui.Row{Key: "cua-driver", Value: res.Line})
	} else {
		r.warn("cua-driver: %s", res.Line)
	}
	return nil
}

// ---- 12 hooks ----

func resultWord(r *Run) string {
	if r.Facts.Verified {
		return "verified"
	}
	return "problem"
}

// noOfflineHooks skips the offline stage when no hook is configured for it
// (or there is no runner, or Hermes is not closed: it never is not, past
// the close stage, but the hooks' promise is "Hermes is offline").
func noOfflineHooks(r *Run) bool {
	return !r.Facts.Closed || !offlineHooksConfigured(r)
}

// hookTimeoutS is a hook's timeout_s, or the default of its point when it
// names none (the config loader sets it; a test or a caller that builds hooks
// by hand may not).
func hookTimeoutS(h config.Hook) int {
	if h.TimeoutS > 0 {
		return h.TimeoutS
	}
	return config.DefaultTimeoutFor(h.When)
}

// offlineHooksConfigured: there is a runner and at least one offline hook.
func offlineHooksConfigured(r *Run) bool {
	return r.Hooks != nil && len(r.Config.HooksFor(config.HookOffline)) > 0
}

// hookHeartbeat is how often a running offline hook is reported (a variable
// so a test need not wait a minute).
var hookHeartbeat = 60 * time.Second

// offlineKey is the card key of an offline hook's row: the same name as a
// post-update hook of that name would have, told apart.
func offlineKey(name string) string { return name + " (offline)" }

// stageHooksOffline runs the offline hooks: the desktop app is closed, and
// the gateway (which holds every state.db) is stopped here when it runs,
// the same way the compaction stops it. It comes after the compaction, so
// the compaction's verified copy, or the one made right before the hooks
// (statedb.backup on), is the rollback point for what a hook changes.
//
// What the hooks are promised is checked, not assumed: a stop that cannot be
// verified (process list unreadable, a live gateway Safe Update does not
// recognise), a process that still holds the databases (desktop, backend,
// kernel, gateway, or, on Windows, any process that has state.db, -wal or
// -shm open) or a failed copy skips the hooks, with one warning and a row per
// hook. The hooks run one at a time, and the same check is made after each of
// them: a gateway that comes back while hook 1 runs (a supervisor, the desktop
// app, `hermes gateway ensure`, a child the hook left) stops hook 2 and the
// hooks after it from starting, each with a "skipped" row. Nothing here fails
// an update; a maintain run reports it in its exit code. A non-nil error is
// Ctrl+C (nothing updated yet; Hermes is reopened by the end-of-run steps).
func stageHooksOffline(ctx context.Context, r *Run) error {
	hooks := r.Config.HooksFor(config.HookOffline)
	r.section("Offline hooks")
	why := ""
	if r.Facts.GateStopFailed {
		why = "the gateway could not be stopped earlier in this run"
	} else if ok, w := r.stopGatewayForOffline(ctx); !ok {
		why = w
	}
	if why == "" && ctx.Err() == nil {
		why = r.offlineHolders(ctx)
	}
	if why == "" && ctx.Err() == nil {
		why = r.copyBeforeOfflineHooks(ctx)
		if why == "" && ctx.Err() == nil {
			// a copy takes minutes: look once more right before the hooks
			why = r.offlineHolders(ctx)
		}
	}
	if ctx.Err() != nil {
		return fmt.Errorf("%w: interrupted before the offline hooks", apperr.ErrCancelled)
	}
	if why != "" {
		r.skipOfflineHooks(hooks, why)
		return nil
	}
	// Look again after EACH hook, whatever came out of it, exit 0 too: nothing
	// keeps a gateway (a supervisor that restarts it, the desktop app) from
	// coming back while a hook runs, and a hook that exits 0 says nothing
	// about that. A killed hook's children may live on too (the kill takes the
	// tree as it was listed). The next hook does not start while anything holds
	// the databases.
	var holder holderReport
	checked := false
	tally := r.runHooks(ctx, config.HookOffline, "unknown", func(HookOutcome) bool {
		holder, checked = r.holdersNow(context.WithoutCancel(ctx)), true
		return holder.text == ""
	})
	tally.total = len(hooks)
	if !checked {
		holder = r.holdersNow(context.WithoutCancel(ctx)) // no hook ran: still look
	}
	if ctx.Err() != nil {
		var at, what string
		switch {
		case tally.cutName != "":
			at, what = "the offline hook "+tally.cutName, "it was stopped part-way and may have changed the database"
		case tally.ran == 0:
			at, what = "the offline hooks (before the first one started)", "no hook had run"
		case tally.ran >= tally.total:
			at, what = "the offline hooks (after the last one finished)", "every hook had finished, and the database may have changed"
		default:
			at, what = "the offline hooks (between two hooks)", "the hooks that had run may have changed the database"
		}
		r.stop("Ctrl+C during %s; %s. %s; Hermes will be reopened.%s",
			at, what, r.nothingRanText(), holderSuffix(holder.text))
		if tally.ran == 0 {
			return fmt.Errorf("%w: interrupted before the first offline hook", apperr.ErrCancelled)
		}
		return apperr.StoppedPartWay("interrupted during %s; the database may have changed", at)
	}
	if holder.text != "" {
		what := "while the offline hooks ran, or right after: " + holder.text
		if tally.timedOut {
			what = "after the timed-out hook: " + holder.text
		}
		row := ui.Row{Key: "state.db", Value: "the hook ran with a holder present (" + what + ")", Verdict: ptr(ui.VerdictAttention)}
		r.warn("an offline hook ran with state.db not free: %s", holder.text)
		r.rows(row)
		r.Facts.HookRows = append(r.Facts.HookRows, row)
		r.Facts.OfflineProblems = append(r.Facts.OfflineProblems, "a gateway or process opened state.db while the offline hooks ran: "+holder.text)
		r.Facts.GatewayMidHook = r.Facts.GatewayMidHook || holder.gateway
		if tally.ran < len(hooks) {
			after := ""
			if tally.ran > 0 {
				after = hooks[tally.ran-1].Name
			}
			r.skipRemainingOfflineHooks(hooks[tally.ran:], after, holder.text)
		}
	}
	return nil
}

// skipRemainingOfflineHooks gives each hook that did not start a "skipped"
// row: something held the databases after the hook before it.
func (r *Run) skipRemainingOfflineHooks(rest []config.Hook, after, holder string) {
	why := "a process held the session database after the hook before it (" + holder + ")"
	if after != "" {
		why = "a process held the session database after the offline hook " + after + " (" + holder + ")"
	}
	r.warn("the remaining %d offline hook(s) did not start: %s", len(rest), why)
	for _, h := range rest {
		row := ui.Row{Key: offlineKey(h.Name), Value: "skipped: " + why, Verdict: ptr(ui.VerdictAttention)}
		r.rows(row)
		r.Facts.HookRows = append(r.Facts.HookRows, row)
	}
	r.Facts.OfflineProblems = append(r.Facts.OfflineProblems, fmt.Sprintf("%d offline hook(s) did not start: %s", len(rest), why))
}

// nothingRanText is "The update was not run" or the maintain version.
func (r *Run) nothingRanText() string {
	if r.Mode == ModeMaintain {
		return "The rest of the maintenance was not run"
	}
	return "The update was not run"
}

func holderSuffix(holder string) string {
	if holder == "" {
		return ""
	}
	return " " + holder + "."
}

// skipOfflineHooks is the one warning and the rows of a skip.
func (r *Run) skipOfflineHooks(hooks []config.Hook, why string) {
	r.warn("offline hooks skipped: they need state.db free, and %s", why)
	for _, h := range hooks {
		row := ui.Row{Key: offlineKey(h.Name), Value: "skipped: " + why, Verdict: ptr(ui.VerdictAttention)}
		r.rows(row)
		r.Facts.HookRows = append(r.Facts.HookRows, row)
	}
	r.Facts.OfflineProblems = append(r.Facts.OfflineProblems, "the offline hooks were skipped: "+why)
}

// holderReport is the answer of the holder check: text is "" when nothing is
// known to hold the databases; gateway says a gateway is among the holders.
// classified counts the Hermes processes (desktop, backend, kernel, gateway)
// found; foreign are the findings that no classified process explains (a
// gateway pid Safe Update does not recognise, a process with state.db open,
// a file that could not be checked); unreadable says the process list could
// not be read.
type holderReport struct {
	text       string
	gateway    bool
	classified int
	foreign    []string
	unreadable bool
}

// offlineHolders says what still holds the session databases (""= nothing
// that Safe Update can see); see holdersNow.
func (r *Run) offlineHolders(ctx context.Context) string { return r.holdersNow(ctx).text }

// Probes of the database files: a file that is open for a moment (an
// indexer, a virus scanner, a backup tool) is looked at again before it is
// called a holder.
const dbProbeTries = 3

var dbProbePause = time.Second

// holdersNow looks at what holds the session databases. It fails closed: a
// process list that cannot be read counts as a holder, and so does a database
// file the OS could not be asked about (access denied, a link). It looks at
// the classified Hermes processes, at a live gateway pid in gateway_state.json
// that is not classified (see stateGatewayPID), and, where the OS can say
// (Windows), at the files themselves: a process Safe Update does not know (a
// `hermes chat`, a dashboard, a backup tool) that has state.db, state.db-wal
// or state.db-shm open is named by file. A file finding with no Hermes
// process behind it is probed up to dbProbeTries times, dbProbePause apart,
// before it counts: a classified Hermes process is a holder at once.
func (r *Run) holdersNow(ctx context.Context) holderReport {
	h := r.holdersScan(ctx)
	if !h.unreadable && len(h.foreign) == 0 && r.Platform != nil && r.Platform.Procs != nil {
		// nothing unknown has the databases open: the hook of an earlier,
		// killed run is not writing (see gatewayStartAllowed)
		r.holdersClean = true
	}
	return h
}

func (r *Run) holdersScan(ctx context.Context) holderReport {
	r.holderChecks++
	if r.Platform == nil || r.Platform.Procs == nil {
		return holderReport{}
	}
	ps, err := r.procsOf(ctx, hermes.ClassDesktop, hermes.ClassBackend, hermes.ClassKernel, hermes.ClassGateway)
	if err != nil {
		return holderReport{text: "the process list could not be read, so it is not known whether anything still holds state.db", unreadable: true}
	}
	var held, foreign []string
	var gateway bool
	classified := map[int]bool{}
	for _, p := range ps {
		c := r.classify(p)
		gateway = gateway || c == hermes.ClassGateway
		held = append(held, fmt.Sprintf("%s (pid %d)", c, p.PID))
		classified[p.PID] = true
	}
	if pid := r.stateGatewayPID(); pid > 0 && !classified[pid] && hermes.AliveFunc(r.Platform.Procs)(pid) {
		gateway = true
		foreign = append(foreign, fmt.Sprintf("a gateway (pid %d) that is not recognised as this install's", pid))
	}
	files := r.busyDBFiles()
	for try := 1; try < dbProbeTries && len(ps) == 0 && len(foreign) == 0 && len(files) > 0 && transient(files); try++ {
		if r.Sleep == nil || r.Sleep(ctx, dbProbePause) != nil {
			break
		}
		files = r.busyDBFiles()
	}
	for _, f := range files {
		foreign = append(foreign, f.text)
	}
	held = append(held, foreign...)
	if len(held) == 0 {
		return holderReport{}
	}
	return holderReport{text: "still held by " + strings.Join(held, ", "), gateway: gateway, classified: len(ps), foreign: foreign}
}

// transient: none of the findings is a link, which looking again cannot change.
func transient(files []dbFinding) bool {
	for _, f := range files {
		if f.link {
			return false
		}
	}
	return true
}

// stateGatewayPID is the pid in gateway_state.json when it can still be a
// running gateway: Hermes stamps its own pid into every record, the
// "stopped" one included, so after a stop the file keeps a dead process's pid
// that Windows may hand to another process. A record that says the gateway
// stopped (or never started) names none; nor does one whose process was
// created after the record was last written (it cannot be the writer).
func (r *Run) stateGatewayPID() int {
	if r.Gateway == nil {
		return 0
	}
	st := r.Gateway.State()
	if st.PID <= 0 {
		return 0
	}
	switch st.GatewayState {
	case "stopped", "startup_failed":
		return 0
	}
	if r.Created != nil && st.UpdatedAt != "" {
		if written, err := time.Parse(time.RFC3339Nano, st.UpdatedAt); err == nil {
			started, ok := r.Created(st.PID)
			if ok && started.After(written.Add(stateRecordSlack)) {
				return 0
			}
			if !ok && r.CreateTimeReadable {
				// a process this user cannot open is not the gateway Hermes
				// started under this account (and a reused pid is mostly
				// that): not a holder on the strength of the pid alone
				return 0
			}
		}
	}
	return st.PID
}

// stateRecordSlack: how much later than the record a process may have been
// created and still be its writer (clock rounding).
const stateRecordSlack = 5 * time.Second

// dbFile is one session database file the holder check looks at.
type dbFile struct{ profile, path string }

// stateDBFiles are the state.db files of every profile (or just the home's
// when no database service is wired).
func (r *Run) stateDBFiles() []dbFile {
	home := r.Facts.Install.Home
	if home == "" {
		return nil
	}
	if r.StateDB == nil {
		return []dbFile{{"default", filepath.Join(home, "state.db")}}
	}
	var out []dbFile
	for _, d := range r.StateDB.Find(home) {
		out = append(out, dbFile{d.Profile, d.Path})
	}
	return out
}

// dbFinding is one session database file that could not be shown to be free.
type dbFinding struct {
	text string
	link bool // a link: not followed, so it cannot be checked at all
}

// busyDBFiles asks the OS whether another process has a session database file
// open (platform.Access: an open for delete access with every share mode
// fails with a sharing violation while a SQLite process has the file; nothing
// is written). It fails closed: an existing file the probe could not open
// (access denied, a link, any other error) is reported as unchecked. Only
// "this OS has no probe" (macOS, Linux) is no finding.
func (r *Run) busyDBFiles() []dbFinding {
	if r.Platform == nil || r.Platform.Access == nil {
		return nil
	}
	var out []dbFinding
	for _, f := range r.stateDBFiles() {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			name := filepath.Base(f.path) + suffix
			res := r.Platform.Access.Probe(f.path+suffix, platform.AccessModify)
			switch {
			case res.Missing:
				// no such file (a -wal or -shm that is not there): nothing holds it
			case res.Busy:
				out = append(out, dbFinding{text: fmt.Sprintf("a process that has %s open (%s)", name, f.profile)})
			case res.Denied:
				// Also a file that is delete-pending: somebody has it open.
				out = append(out, dbFinding{text: fmt.Sprintf("%s (%s) could not be checked: access was denied, so a process may have it open", name, f.profile)})
			case res.Reparse:
				out = append(out, dbFinding{text: fmt.Sprintf("%s (%s) is a link, which is not followed, so it could not be checked", name, f.profile), link: true})
			case res.Err != nil && errors.Is(res.Err, platform.ErrNotSupported):
				// this OS has no probe: no finding, only the process list counts
			case res.Err != nil:
				r.Log.Info("state.db file probe gave no answer", slog.String("profile", f.profile), slog.String("file", name), slog.String("error", res.Err.Error()))
				out = append(out, dbFinding{text: fmt.Sprintf("%s (%s) could not be checked (%v)", name, f.profile, res.Err)})
			}
		}
	}
	return out
}

// copyBeforeOfflineHooks makes a verified copy of every session database
// (any size) right before the hooks, when statedb.backup is on and the run has
// no copy of it yet (the compaction's copy counts: it is older than the hook's
// change too). The hooks are the user's own code and may delete sessions;
// Hermes' own pre-update snapshot only comes after them. The copy keeps
// statedb.min_free_gb free and replaces the older copy of that profile, so it
// costs one database's worth of disk. A copy that cannot be made skips the
// hooks ("" = go on): a run that promised a rollback point must not change the
// data without one. statedb.backup: off is the way out.
func (r *Run) copyBeforeOfflineHooks(ctx context.Context) string {
	if r.StateDB == nil || !r.backupOn() || r.Facts.Install.Home == "" {
		return ""
	}
	var need []statedb.DB
	for _, d := range r.StateDB.Find(r.Facts.Install.Home) {
		if !r.copiedAfterClose(d.Profile) {
			need = append(need, d)
		}
	}
	if len(need) == 0 {
		return ""
	}
	stamp := r.Clock.Now().Format("20060102-150405")
	var good, bad []string
	for _, d := range need {
		cr, err := r.copyOne(ctx, d, stamp)
		if err != nil {
			return "" // Ctrl+C; the caller sees ctx.Err()
		}
		r.Facts.OfflineCopies = append(r.Facts.OfflineCopies, cr)
		if cr.Note != "" {
			bad = append(bad, d.Profile+" "+cr.Note)
		} else {
			good = append(good, fmt.Sprintf("%s (%s)", d.Profile, statedb.FormatSize(cr.Size)))
		}
	}
	if len(bad) > 0 {
		r.extraRow("state.db copy", "before the offline hooks: "+strings.Join(bad, "; "), ptr(ui.VerdictAttention))
		return "Safe Update could not make its verified copy first (" + strings.Join(bad, "; ") + "), and the hooks change the database (statedb.backup: off runs them without a copy)"
	}
	r.extraRow("state.db copy", "verified copy before the offline hooks, the rollback point for what they change: "+strings.Join(good, ", ")+" in backups\\"+stateDBDir, ptr(ui.VerdictGood))
	return ""
}

// stageHooks runs the post-update hooks: after a verified update, with
// Hermes still closed, before the relaunch stage. post-relaunch hooks run
// at the end of stageRelaunch.
func stageHooks(ctx context.Context, r *Run) error {
	if r.heldNoUpdate() {
		// Hooks react to new code (merge bundled skills, rebuild a tool).
		// Hermes held this build, so there is none.
		r.Log.Info("post-update hooks skipped: Hermes held this build, nothing was updated")
		return nil
	}
	if r.Facts.Verified {
		r.runHooks(ctx, config.HookPostUpdate, resultWord(r), nil)
	}
	return nil
}

// heldNoUpdate: Hermes held this build and the run was not one that sets out
// to repair or finish something (then the steps it ran were the point).
func (r *Run) heldNoUpdate() bool {
	return r.Facts.HermesHeld != nil && r.Facts.Again == AgainNone
}

// heldRow is the "Hermes held" row of the card.
func (r *Run) heldRow() ui.Row {
	h := r.Facts.HermesHeld
	text := "Hermes kept this build: " + h.Why() + ", so there is nothing to update to yet. It stays here until a newer " + h.Channel + " release ships; to follow every commit instead: hermes-safe-update channel set main"
	if r.Facts.Again != AgainNone {
		text += ". The steps of the " + string(r.Facts.Again) + " ran on this build"
	}
	if h.StashFiles > 0 {
		text += ". Hermes also stashed " + strconv.Itoa(h.StashFiles) + " local modification(s) this run and did NOT restore them"
		if h.StashRef != "" {
			text += " (stash ref " + h.StashRef + "; review with: git stash show --stat " + h.StashRef + ", in the Hermes checkout)"
		}
	}
	return ui.Row{Key: "Hermes held", Value: text}
}

// absOrEmpty is p when it is an absolute path, else "": a hook gets a path it
// can use from any working directory, or nothing.
func absOrEmpty(p string) string {
	if p == "" || !filepath.IsAbs(p) {
		return ""
	}
	return p
}

// hookEnv is the environment contract of every hook (README, Hooks). The
// variables are only ever added, never renamed or removed. All of them are
// always set; an unknown value is the empty string.
//
//	HERMES_SAFE_UPDATE_STAGE    the hook's `when` value
//	HERMES_SAFE_UPDATE_RESULT   verified | problem | unknown (pre-close, offline)
//	HERMES_SAFE_UPDATE_HOME     the Hermes home (the root, not a profile)
//	HERMES_SAFE_UPDATE_CHECKOUT the source checkout being updated
//	HERMES_SAFE_UPDATE_PYTHON   Hermes' managed Python, looked up now
//	HERMES_SAFE_UPDATE_MODE     update | maintain (a maintain run only runs
//	                            offline hooks)
func (r *Run) hookEnv(when config.HookWhen, result string) map[string]string {
	in := r.Facts.Install
	python := in.Python
	if r.ManagedPython != nil {
		// Asked at the hook point, not taken from pre-flight: the update
		// replaces the interpreter (its folder name carries a version).
		python = r.ManagedPython()
	}
	mode := "update"
	if r.Mode == ModeMaintain {
		mode = "maintain"
	}
	return map[string]string{
		"HERMES_SAFE_UPDATE_STAGE":    string(when),
		"HERMES_SAFE_UPDATE_RESULT":   result,
		"HERMES_SAFE_UPDATE_HOME":     absOrEmpty(in.Home),
		"HERMES_SAFE_UPDATE_CHECKOUT": absOrEmpty(in.Checkout),
		"HERMES_SAFE_UPDATE_PYTHON":   absOrEmpty(python),
		"HERMES_SAFE_UPDATE_MODE":     mode,
	}
}

// hookTally is what one point's hooks did, for the caller that must react.
type hookTally struct {
	failed   bool   // a hook exited non-zero (not cut off by Ctrl+C)
	timedOut bool   // a hook was killed by its timeout
	cutName  string // the hook Ctrl+C cut off ("" = none)
	ran      int    // hooks that were started (their outcomes came back)
	total    int    // hooks configured for the point (set by the offline stage)
}

// runHooks runs one point's hooks; problems are WARN rows only. At the offline
// point the rows say "(offline)", carry an attention verdict when something
// went wrong, and every hook problem is recorded for a maintain run's exit
// code. Ctrl+C marks only the hook that was cut off as interrupted; the rows
// of hooks that finished stay.
func (r *Run) runHooks(ctx context.Context, when config.HookWhen, result string, each func(HookOutcome) bool) hookTally {
	var t hookTally
	if r.Hooks == nil {
		return t
	}
	offline := when == config.HookOffline
	if offline {
		defer r.announceOfflineHooks(ctx)()
	}
	outs := r.Hooks.Run(ctx, when, r.hookEnv(when, result), each)
	t.ran = len(outs)
	attn := func(bad bool) *ui.Verdict {
		if offline && bad {
			return ptr(ui.VerdictAttention)
		}
		return nil
	}
	for i, o := range outs {
		key := o.Name
		if offline {
			key = offlineKey(o.Name)
		}
		val := o.LastLine
		if val == "" {
			val = "done"
		}
		bad := false
		switch {
		case ctx.Err() != nil && i == len(outs)-1 && (o.ExitCode != 0 || o.TimedOut):
			// Ctrl+C killed this hook: the run is ending, not a hook failure.
			r.info("hook %s interrupted", o.Name)
			t.cutName = o.Name
			val, bad = "interrupted (stopped part-way; it may have changed the database)", true
		case o.TimedOut:
			r.warn("hook %s timed out after %s", o.Name, fmtDuration(o.Took))
			if offline {
				r.info("raise timeout_s on the hook %s in safe-update.yaml to allow it longer (the default for offline hooks is %d min)", o.Name, config.DefaultOfflineHookTimeoutS/60)
			}
			t.timedOut, bad = true, true
			val = "timed out"
			r.logHookTail(o, true)
		case o.ExitCode != 0:
			r.warn("hook %s failed (exit %d): %s", o.Name, o.ExitCode, o.LastLine)
			t.failed, bad = true, true
			if offline {
				val = fmt.Sprintf("failed (exit %d): %s", o.ExitCode, val)
			}
			r.logHookTail(o, true)
		default:
			r.logHookTail(o, false)
		}
		if offline && bad {
			r.Facts.OfflineProblems = append(r.Facts.OfflineProblems, "the offline hook "+o.Name+" did not finish: "+val)
		}
		row := ui.Row{Key: key, Value: val, Verdict: attn(bad)}
		if t.cutName == o.Name && ctx.Err() != nil && !offline {
			continue // a cut hook of another point: the info line is all it gets
		}
		r.rows(row)
		r.Facts.HookRows = append(r.Facts.HookRows, row)
	}
	return t
}

// logHookTail writes the end of a hook's output to the log: at info for a
// hook that failed or timed out, at debug otherwise (the output can name
// sessions, and the log is pasted into bug reports).
func (r *Run) logHookTail(o HookOutcome, problem bool) {
	if o.Tail == "" {
		return
	}
	if problem {
		r.Log.Info("hook output (end): "+o.Name, slog.String("tail", o.Tail))
		return
	}
	r.Log.Debug("hook output (end): "+o.Name, slog.String("tail", o.Tail))
}

// announceOfflineHooks says what is about to run and for how long it may, and
// keeps saying that it is still running (an offline hook takes minutes; the
// hook's own output is not shown). The result stops the heartbeat.
func (r *Run) announceOfflineHooks(ctx context.Context) func() {
	hooks := r.Config.HooksFor(config.HookOffline)
	var parts []string
	for _, h := range hooks {
		parts = append(parts, fmt.Sprintf("%s (allowed up to %d min)", h.Name, max(1, hookTimeoutS(h)/60)))
	}
	if len(parts) == 0 {
		return func() {}
	}
	r.info("running offline hook(s): %s; their output is not shown here, only the last line on the card", strings.Join(parts, ", "))
	started := r.Clock.Now()
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		t := time.NewTicker(hookHeartbeat)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				r.info("  (offline hooks still running: %d min so far)", int(r.Clock.Now().Sub(started).Minutes()))
			}
		}
	}()
	return func() { close(done); <-finished }
}

// ---- 13 summary (§2.12) ----

// sourceLine says where the update's commits came from. For the mirror it
// says how fresh the mirror was when the update started, not how old its
// last refresh is by the time the card is drawn: a refresh inside this run
// is "refreshed at the start of this run", a mirror that already matched
// GitHub's tip says so, and only an unproven mirror falls back to the age
// of its last refresh measured at that moment.
func (r *Run) sourceLine() string {
	if p := r.Facts.Channel.Plan; p.Release {
		// the release path never fetches, mirrors or compares main
		return "Hermes release check (channel " + r.channelNameForRow() + ")"
	}
	switch r.Facts.Check.Source {
	case "mirror":
		f := r.Facts
		switch {
		case f.MirrorRefreshed:
			return "local mirror, refreshed at the start of this run"
		case f.MirrorCurrent:
			return "local mirror, up to date with GitHub at the start of this run"
		}
		age := "never refreshed"
		if st := f.MirrorState; st != nil && !st.LastOK.IsZero() {
			at := f.CheckedAt
			if at.IsZero() {
				at = r.Clock.Now()
			}
			age = ageBeforeText(at.Sub(st.LastOK))
		}
		return "local mirror, " + age
	case "api":
		return "GitHub (checked via the API)"
	case "git":
		return "GitHub (git fetch)"
	}
	return ""
}

// ageBeforeText is the age of the mirror's last refresh as of the moment the
// run started, for a mirror whose freshness was not proven.
func ageBeforeText(d time.Duration) string {
	switch m := int(d.Minutes()); {
	case m < 1:
		return "refreshed just before this run"
	case m < 120:
		return fmt.Sprintf("refreshed %d min before this run", m)
	default:
		return fmt.Sprintf("refreshed %d h before this run", m/60)
	}
}

func ageText(d time.Duration) string {
	switch m := int(d.Minutes()); {
	case m < 1:
		return "refreshed just now"
	case m < 120:
		return fmt.Sprintf("refreshed %d min ago", m)
	default:
		return fmt.Sprintf("refreshed %d h ago", m/60)
	}
}

// versionNote is the parenthesis of the Version row: how far the update
// moved the checkout. The pre-flight count is only a forecast (`hermes update`
// fetches GitHub itself, a few minutes later, and main moves), so the order
// of trust is: git on the real old and new HEAD, then the "Found N new
// commit(s)" line of `hermes update`, then (main only) the pre-flight number.
//
// A count is only given when git can count before..after AND after descends
// from before (nothing in before is missing from after). A checkout moved
// back (a rollback the user confirmed) says "moved back N commits"; a move
// that did neither (the two histories diverged) gets no number. A release
// channel never falls back to a forecast: the pre-flight number is about a
// different target.
func (r *Run) versionNote(ctx context.Context) string {
	f := r.Facts
	if r.Repo != nil && f.HeadFull != "" && f.HeadAfter != "" && f.HeadFull != f.HeadAfter {
		fwd, okF := r.Repo.CommitCount(ctx, f.HeadFull, f.HeadAfter)
		back, okB := r.Repo.CommitCount(ctx, f.HeadAfter, f.HeadFull)
		if okF && okB {
			switch {
			case fwd > 0 && back == 0:
				r.Log.Info("installed commits", slog.Int("count", fwd), slog.String("from", "git"))
				return commitsText(fwd)
			case fwd == 0 && back > 0:
				r.Log.Info("installed commits: the checkout moved back", slog.Int("count", back), slog.String("from", "git"))
				return "moved back " + commitsText(back)
			}
			r.Log.Info("installed commits: no count (the new HEAD does not descend from the old one)", slog.Int("ahead", fwd), slog.Int("behind", back))
			return ""
		}
	}
	if n, ok := hermes.ParseFoundCommits(f.UpdateOutput); ok {
		r.Log.Info("installed commits", slog.Int("count", n), slog.String("from", "hermes update output"))
		return commitsText(n)
	}
	if f.Check.Commits != nil && !f.Channel.Plan.Release {
		return commitsText(*f.Check.Commits)
	}
	return ""
}

func commitsText(n int) string {
	if n == 1 {
		return "1 commit"
	}
	return fmt.Sprintf("%d commits", n)
}

// newerBudget caps the whole "did anything newer appear while this ran" look.
var newerBudget = 6 * time.Second // a var so a test can shorten it

// newerRow says, after a verified update, that something newer than what was
// installed appeared while the update ran: on main, that main moved; on a
// release channel, that a newer release was published (main moving is not
// news there: main is always ahead of a release). It is a courtesy: best
// effort, a few seconds at most, silent when anything fails, and it never
// touches Verified or the exit code.
func (r *Run) newerRow(ctx context.Context) string {
	head := r.Facts.HeadAfter
	if !r.Facts.Verified || r.Mirror == nil || len(head) != 40 {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, newerBudget)
	defer cancel()
	if r.Facts.Channel.Plan.Release {
		n, ok := r.Mirror.NewerRelease(cctx, head)
		switch {
		case !ok:
			r.Log.Debug("newer release: could not find out; row left out")
			return ""
		case !n.Ahead:
			r.Log.Info("newer release: none, the latest release is not past what was installed", slog.String("latest", n.Tag))
			return ""
		}
		r.Log.Info("newer release: published during the run", slog.String("tag", n.Tag))
		return fmt.Sprintf("release %s was published while this ran; run Safe Update again when convenient", n.Tag)
	}
	n, ok := r.Mirror.NewerThan(cctx, r.Facts.Install.Checkout, head)
	switch {
	case !ok:
		r.Log.Debug("newer commits: could not find out; row left out")
		return ""
	case !n.Ahead:
		r.Log.Info("newer commits: none, main did not move during the run")
		return ""
	}
	what := "Newer commits"
	if n.Commits != nil && *n.Commits > 0 {
		r.Log.Info("newer commits: main moved", slog.Int("commits", *n.Commits))
		what = fmt.Sprintf("%d more commits", *n.Commits)
		if *n.Commits == 1 {
			what = "1 more commit"
		}
	} else {
		r.Log.Info("newer commits: main moved (count unknown)")
	}
	return what + " landed on GitHub while this ran; run Safe Update again when convenient"
}

// appRow says why the desktop app was not reopened (empty when it was, when
// there is no desktop app, or when nothing needs explaining).
func (r *Run) appRow() string {
	f, pol := r.Facts, r.Config.Desktop.Relaunch
	why := ""
	switch {
	case f.Relaunched, f.Install.Desktop == "":
		return ""
	case r.Config.Run.NoRelaunch:
		why = "--no-relaunch was given"
	case pol == config.RelaunchNever:
		if !f.DesktopWas {
			return "" // closed before, stays closed: nothing to explain
		}
		why = `desktop.relaunch is "never"`
	case f.NotReopened != "":
		why = f.NotReopened
	case f.DesktopWas:
		return ""
	case r.Config.Run.Unattended:
		why = "it was closed when " + r.runWord() + " started, and unattended runs only reopen an app they closed"
	case f.NotApplied != "":
		why = "it was closed when the update started, and Hermes changed nothing"
	case !r.relaunchOK() && r.Mode == ModeMaintain:
		why = "it was closed when maintenance started, and the maintenance had a problem"
	case !f.Verified && r.Mode != ModeMaintain:
		why = "it was closed when the update started, and the update is not verified"
	case pol == config.RelaunchAlways:
		return "" // due, so a failure above would have set NotReopened
	default:
		why = "it was closed when " + r.runWord() + " started; set desktop.relaunch: always to reopen it"
	}
	return "not reopened (" + why + ")"
}

// runWord is "the update" or "maintenance", for the sentences shared by both.
func (r *Run) runWord() string {
	if r.Mode == ModeMaintain {
		return "maintenance"
	}
	return "the update"
}

func addRow(rows []ui.Row, k, v string) []ui.Row {
	if v == "" {
		return rows
	}
	return append(rows, ui.Row{Key: k, Value: v})
}

func stageUpdateSummary(ctx context.Context, r *Run) error {
	f := r.Facts
	r.noticeFallback()
	if r.Facts.TReopen.IsZero() {
		r.Facts.TReopen = r.Clock.Now()
	}
	r.complete(f.Verified)
	unfinished := hermes.UnfinishedSteps(f.UpdateOutput)
	done := "Hermes is updated and verified"
	switch f.Again {
	case AgainFinish:
		done = "Unfinished update finished and verified"
	case AgainRepair:
		done = "Repair finished and verified"
	}
	headline := done + "."
	heldNoUpdate := r.heldNoUpdate()
	if heldNoUpdate {
		// Hermes ran its "already up to date" tail on the same code. Nothing
		// was updated, so the card must not say it was.
		done = "Hermes did not update: it held this build (" + f.HermesHeld.Why() + ")"
		headline = done + "."
	}
	switch {
	case f.TargetStop != "" && f.TargetUnchecked:
		// The re-check gave no answer: nothing is known against the pin.
		again := "Run Safe Update again."
		if f.Again == AgainRepair {
			again = "Run the repair again."
		}
		headline = "Nothing was updated: the pinned release " + r.Config.Update.Target + " could not be confirmed (" + f.TargetStop + "). " + again
	case f.TargetStop != "":
		// The pin's re-check right before `hermes update` refused it.
		headline = "Nothing was updated: the pinned release " + r.Config.Update.Target + " is no longer the one Hermes would install (" + f.TargetStop + ")."
	case f.TargetOvershoot != "":
		headline = "Hermes went newer than the pin " + r.Config.Update.Target + ": see the Target row."
	case !f.Verified && f.NotApplied != "":
		// Hermes stopped before changing anything and said so.
		headline = "Hermes stopped before changing anything: see STOP above."
	case !f.Verified:
		headline = "The update needs attention: see RESULT above."
	case f.TargetMissed:
		what := done // a held build: "Hermes did not update: ..."
		switch {
		case heldNoUpdate:
		case f.Again == AgainFinish:
			what = "Unfinished update finished"
		case f.Again == AgainRepair:
			what = "Repair finished"
		default:
			what = "Hermes updated"
		}
		headline = what + ", but the pinned release " + r.Config.Update.Target + " is not confirmed: see the Target row."
	case len(unfinished) == 1:
		headline = done + ", but 1 step did not finish."
	case len(unfinished) > 1:
		headline = fmt.Sprintf("%s, but %d steps did not finish.", done, len(unfinished))
	}
	if !f.Verified && f.TargetMissed {
		headline += " The pinned release " + r.Config.Update.Target + " is not confirmed."
	}
	var rows []ui.Row
	if f.HermesHeld != nil {
		rows = append(rows, r.heldRow())
	}
	if f.Versions[0] != "" {
		v := f.Versions[0] + " → " + f.Versions[1]
		if note := r.versionNote(ctx); note != "" {
			v += "  (" + note + ")"
		}
		rows = addRow(rows, "Version", v)
	} else if f.Again != AgainNone && f.HeadShort != "" && f.HeadFull != "" && f.HeadAfter == f.HeadFull {
		// no new commits: the checkout stays where it was, and that is right
		rows = addRow(rows, "Version", f.HeadShort+"  (unchanged; no new commits)")
	}
	rows = addRow(rows, "Channel", r.channelRow())
	if f.TargetStop != "" {
		rows = append(rows, ui.Row{Key: "Target", Value: f.TargetLine, Verdict: ptr(ui.VerdictAttention)})
	} else if f.TargetAfter != "" {
		v := ui.VerdictAttention
		if f.TargetOvershoot != "" {
			v = ui.VerdictBad
		}
		rows = append(rows, ui.Row{Key: "Target", Value: f.TargetAfter, Verdict: ptr(v)})
	}
	rows = addRow(rows, "Newer", r.newerRow(ctx))
	if !f.TClose.IsZero() {
		took := r.Facts.TReopen.Sub(f.TClose)
		t := fmtDuration(took) + " for the update"
		if f.Relaunched {
			t = fmtDuration(took) + " until Hermes reopened"
		}
		if f.Estimate > 0 {
			t += fmt.Sprintf("  (estimate was %s)", fmtDuration(f.Estimate))
		}
		rows = addRow(rows, "Time", t)
	}
	rows = addRow(rows, "Hermes app", r.appRow())
	if f.Again != AgainNone && f.DesktopNotVerified {
		// The finishing run (or repair) only redoes what Hermes thinks is
		// owed; a desktop app it does not see (a torn swap that left none)
		// is not rebuilt. Hermes has a full rebuild of its own; it takes
		// minutes and Hermes is closed already, so it is named, never run.
		rows = append(rows, ui.Row{Key: "Desktop rebuild", Value: "the desktop app did not verify; to rebuild it from scratch run `" + hermes.DesktopForceBuildCmd + "` (several minutes; Safe Update does not run it)", Verdict: ptr(ui.VerdictAttention)})
	}
	rows = addRow(rows, "Source", r.sourceLine())
	if f.Settings != nil {
		rows = addRow(rows, "Settings", f.Settings.Line)
	}
	cleanup := ui.Row{Key: "Cleanup"}
	if f.GC != nil {
		cleanup.Value = f.GC.Line
	}
	if n := len(r.leftoverSets()); n > 0 {
		// Hermes' own cleanup was blocked by a file in use and ours did not
		// remove the set either (or never ran): never show a clean row.
		left := fmt.Sprintf("%d old dependency set(s) still in place (a file was in use); the next update retries", n)
		if cleanup.Value != "" {
			left = cleanup.Value + "; " + left
		}
		cleanup.Value, cleanup.Verdict = left, ptr(ui.VerdictAttention)
	}
	if cleanup.Value != "" {
		rows = append(rows, cleanup)
	}
	if f.CUA != nil {
		rows = addRow(rows, "cua-driver", f.CUA.Line)
	}
	rows = append(rows, r.extraRows()...)
	rows = addRow(rows, "Gateway", f.GateLine)
	rows = append(rows, r.gatewayRows()...)
	rows = append(rows, r.gatewayShortfallNow(ctx)...)
	if lr, ok := r.launcherRow(); ok {
		rows = append(rows, lr)
	}
	rows = append(rows, f.HookRows...)
	for _, u := range unfinished {
		rows = append(rows, ui.Row{Key: "Not finished", Value: u.String(), Verdict: ptr(ui.VerdictAttention)})
	}
	if f.Warnings > 0 {
		rows = addRow(rows, "Warnings", fmt.Sprintf("%d (see above)", f.Warnings))
	}
	rows = addRow(rows, "Log", r.LogPath)
	r.summary(ui.Card{OK: ptr(f.Verified && f.TargetOvershoot == "" && !f.TargetMissed), Headline: headline, Rows: rows})
	r.offerMirror(ctx)
	if f.TargetStop != "" && f.TargetUnchecked {
		return fmt.Errorf("%w: target %s could not be confirmed: %s", apperr.ErrPreflightStop, r.Config.Update.Target, f.TargetStop)
	}
	if f.TargetStop != "" {
		return fmt.Errorf("%w: target %s not reachable: %s", apperr.ErrPreflightStop, r.Config.Update.Target, f.TargetStop)
	}
	if f.TargetOvershoot != "" {
		return fmt.Errorf("%w: Hermes went to %s, newer than the pin %s", apperr.ErrUpdateProblem, f.TargetOvershoot, r.Config.Update.Target)
	}
	if !f.Verified {
		return fmt.Errorf("%w: %s", apperr.ErrUpdateProblem, f.VerifyLine)
	}
	if f.TargetMissed {
		return fmt.Errorf("%w: %s", apperr.ErrUpdateProblem, f.TargetAfter)
	}
	return nil
}

func (r *Run) summary(c ui.Card) {
	r.summaryShown = true
	for i := range c.Rows {
		c.Rows[i] = cleanRow(c.Rows[i])
	}
	r.Log.Info("SUMMARY " + c.Headline)
	for _, row := range c.Rows {
		v := row.Value
		if lv, ok := r.logRows[row.Key]; ok {
			v = lv
		}
		r.Log.Info("SUMMARY   " + row.Key + ": " + v)
	}
	r.UI.Summary(c)
}

// ---- check-only stages (§2.4) ----

func stageSessions(ctx context.Context, r *Run) error {
	busy := r.busySessions(ctx)
	r.Facts.Busy = busy
	if len(busy) == 0 {
		r.rows(ui.Row{Key: "sessions", Value: "none active"})
	} else {
		head := fmt.Sprintf("%d active", len(busy))
		r.rowsLog(ui.Row{Key: "sessions", Value: head + sessionLines(busy)}, head+sessionLogLines(busy))
	}
	return nil
}

// versionValue is the head, plus a gateway note only when the running
// gateway is on a different commit (first 8 characters, like the Python UI).
func versionValue(head, gatewaySHA string) string {
	if head[:min(8, len(head))] == gatewaySHA[:min(8, len(gatewaySHA))] {
		return head
	}
	return fmt.Sprintf("%s (gateway on %s)", head, gatewaySHA)
}

func stageGCPreview(ctx context.Context, r *Run) error {
	r.section("Dependency generation cleanup (dry run)")
	res, err := r.GC.Run(ctx, true)
	if err != nil {
		r.warn("generation cleanup preview failed: %v", err)
		return nil
	}
	r.Facts.GCPreview = &res
	for _, l := range res.Lines {
		r.info("  %s", strings.TrimSpace(l))
	}
	return nil
}

func stageCUAStatus(ctx context.Context, r *Run) error {
	st := r.CUA.Status(ctx)
	r.Facts.CUAStatus = &st
	r.rows(ui.Row{Key: "cua-driver", Value: "logon task " + st.Text})
	return nil
}

func stageCheckSummary(ctx context.Context, r *Run) error {
	f := r.Facts
	r.info("Pre-flight passed; check mode, Hermes was not touched.")
	r.complete(true)
	var rows []ui.Row
	rows = addRow(rows, "Channel", r.channelRow())
	if f.Previous != nil {
		rows = addRow(rows, "Last update", r.previousRowValue())
	}
	avail := "yes"
	switch {
	case f.NothingNew:
		avail = "no new commits (the last update still needs finishing)"
	case f.Channel.Plan.Release:
		avail = r.releaseAvailable(f.Check.Commits)
	case f.Check.Commits != nil:
		avail = fmt.Sprintf("%d new commit(s)", *f.Check.Commits)
	}
	rows = addRow(rows, "Available", avail)
	rows = addRow(rows, "Python deps", r.depsText(f.Check.PyDeps, "changed, will be reinstalled", "reinstall the Python packages"))
	rows = addRow(rows, "Node packages", r.depsText(f.Check.NPM, "changed, will be reinstalled (slower build)", "rebuild the Node packages"))
	rows = addRow(rows, "Checked via", r.sourceLine())
	var hist []timings.Record
	r.withEst(func(e *timings.Estimator) { hist = e.History })
	plan := timings.NewEstimator(timings.KindUpdate, timings.UpdateSteps(r.Config.Tunables.StepSeconds), hist, r.Config.Tunables, r.Clock)
	plan.SetConditions(timings.Conditions{Source: f.Check.Source, Mirror: ptr(f.Check.Source == "mirror"), NPM: f.Check.NPM, PyDeps: f.Check.PyDeps, Commits: f.Check.Commits})
	if f.Check.PyDeps != nil {
		plan.ExpectSkip("pydeps", !*f.Check.PyDeps)
	}
	if f.NothingNew {
		for _, k := range noCommitSkips {
			plan.ExpectSkip(k, true)
		}
	}
	rows = addRow(rows, "Update time", withRough(fmt.Sprintf("about %d min once Hermes closes", minutes(plan.PlannedTotal("close"))), plan.RoughNote("close")))
	rows = addRow(rows, "Running", runningText(f.Procs))
	if f.GateProbed {
		switch f.Gate {
		case hermes.GateOK:
			rows = addRow(rows, "Gateway", "update can pause it")
		case hermes.GateBlocked:
			rows = addRow(rows, "Gateway", "lock can't be mapped: the update will stop it first")
		case hermes.GateNotApplicable:
			rows = addRow(rows, "Gateway", "pause check not applicable on this OS")
		default:
			rows = addRow(rows, "Gateway", "pause check unavailable (see log)")
		}
	}
	s := fmt.Sprintf("%d active in the last %d min", len(f.Busy), r.Config.Tunables.IdleWindowS/60)
	if len(f.Busy) > 0 {
		s += " (the update waits for them)"
	}
	rows = addRow(rows, "Sessions", s)
	if g := f.GCPreview; g != nil {
		switch {
		case g.Skipped != "":
			rows = addRow(rows, "Cleanup", "skipped: "+g.Skipped)
		case g.Count > 0:
			rows = addRow(rows, "Cleanup", fmt.Sprintf("%d old dependency set(s), ~%d MB to free", g.Count, g.MB))
		default:
			rows = addRow(rows, "Cleanup", "nothing to remove yet")
		}
	}
	if f.CUAStatus != nil {
		rows = addRow(rows, "cua-driver", f.CUAStatus.Text)
	}
	rows = append(rows, r.extraRows()...)
	if st := f.MirrorState; st != nil {
		if st.OK {
			var tail string
			if !st.LastOK.IsZero() {
				tail += ", " + ageText(r.Clock.Now().Sub(st.LastOK))
			}
			if !st.JobActive {
				tail += "; no background refresh job"
			}
			rows = addRow(rows, "Mirror", st.ConfiguredPath+tail)
			// the folder is the user's choice and may be personal
			r.logRows = map[string]string{"Mirror": "set up" + tail}
		} else {
			rows = addRow(rows, "Mirror", "none (optional; updates check GitHub directly)")
		}
	}
	headline := "Update available. Hermes was not touched."
	if f.NothingNew {
		headline = "The last update did not finish. Hermes was not touched."
	}
	r.summary(ui.Card{OK: nil, Headline: headline, Rows: rows})
	r.offerMirror(ctx)
	return nil
}

// ---- mirror offer (§2.12) ----

func (r *Run) offerMirror(ctx context.Context) {
	if r.Mirror == nil || !r.Config.Mirror.Offer || ctx.Err() != nil {
		return
	}
	st := r.Mirror.Status()
	if st.Complete() || st.Declined {
		return
	}
	if r.Config.Run.Unattended || !r.Platform.Console.IsTerminal() {
		r.note("no local update mirror here; run `hermes-safe-update mirror setup` to speed up updates")
		return
	}
	var text, logText string
	if st.OK {
		const f = "Keep the local update mirror current in the background (a script-only Hermes job every 4 hours, no agent, nothing uploaded; mirror at %s)?"
		text = fmt.Sprintf(f, st.ConfiguredPath)
		logText = fmt.Sprintf(f, "<mirror folder>")
	} else {
		path, gb, why := r.Mirror.Location(ctx)
		if path == "" {
			r.note("a local update mirror would make updates faster, but %s; not offered", why)
			return
		}
		download := "One-time 10-20 min download in its own window, then"
		if r.SpawnMirrorSetup == nil { // macOS/Linux: no window of its own to open
			download = "One-time 10-20 min download (S shows the one command to run in a terminal), then"
		}
		text = fmt.Sprintf("Optional: make future updates faster with a local mirror of the Hermes source (%.1f GB at %s; %s). "+
			"%s a script-only job keeps it current every 4 hours; "+
			"nothing is uploaded, and updates work the same without it.", gb, path, why, download)
		logText = fmt.Sprintf("Optional: make future updates faster with a local mirror of the Hermes source (%.1f GB at <mirror folder>; %s).", gb, why)
	}
	const keysText = " Press S to set it up, N to never ask again, any other key for not now."
	text += keysText
	logText += keysText
	a, err := r.askLog(ctx, text, logText, []rune{'s', 'n', 'y', 'q', '\r', 0x1b}, time.Duration(r.Config.Mirror.OfferTimeoutS)*time.Second, "skipping in")
	if err != nil {
		return
	}
	switch a.Key {
	case 's':
		if r.SpawnMirrorSetup == nil {
			r.info("run `hermes-safe-update mirror setup` in a terminal to set it up")
			return
		}
		if err := r.SpawnMirrorSetup(ctx); err != nil {
			r.warn("mirror setup could not start: %v", err)
			return
		}
		r.info("mirror setup started in its own window")
	case 'n':
		if err := r.Mirror.Decline(); err != nil {
			r.warn("could not save the answer: %v", err)
			return
		}
		r.info("mirror setup: won't ask again (run `hermes-safe-update mirror setup` any time)")
	default:
		r.info("mirror setup: skipped for now")
	}
}
