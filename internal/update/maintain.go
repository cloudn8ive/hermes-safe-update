package update

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cloudn8ive/hermes-safe-update/internal/apperr"
	"github.com/cloudn8ive/hermes-safe-update/internal/hermes"
	"github.com/cloudn8ive/hermes-safe-update/internal/ui"
)

// The maintain flow (Flow(ModeMaintain)): maintenance without an update.
//
//	stepAside, local, procs   as in an update (no remote check, so no "up to
//	                          date" verdict and no stable hold; no ACL check)
//	wait                      "nothing to maintain" ends the run here, before
//	                          anything is closed; else the busy-session wait and
//	                          the Y question, as in an update
//	statedb_pre, statedb      the compaction question and the compaction, as
//	                          in an update (no copy "for the update")
//	close                     the desktop app, leftover backends and kernels;
//	                          no pre-close hooks, no log line about finishing an
//	                          update and NO MARKER: nothing is updated, so a
//	                          run killed here must not leave an unfinished-update
//	                          marker behind
//	hooks_offline             strict stop of the gateway, holder check, copy,
//	                          hooks (see stageHooksOffline)
//	restart                   the gateway(s) that ran before are started again
//	                          and counted
//	relaunch                  as desktop.relaunch says; no post-relaunch hooks
//	                          (they react to an update)
//	summary                   its own card; exit 1 when an offline hook failed
//	                          or was skipped, or the gateway did not come back
//
// There is no verify, settings, post-update, cleanup, cua, plugin-guard or
// extras stage, and `hermes update` never runs.

// stageMaintainWait ends a run with nothing to do before Hermes is closed,
// and otherwise waits as an update does.
func stageMaintainWait(ctx context.Context, r *Run) error {
	if !offlineHooksConfigured(r) && (noBigStateDB(r) || r.compactWhyNot(ctx, true) != "") {
		r.info("nothing to maintain: no offline hook is configured and no session database can be compacted in this run")
		return errNothingToMaintain
	}
	return stageWait(ctx, r)
}

// maintainProblem records a problem of the maintain run itself.
func (r *Run) maintainProblem(format string, a ...any) {
	r.Facts.MaintainProblems = append(r.Facts.MaintainProblems, fmt.Sprintf(format, a...))
}

// stageGatewayRestore starts the gateway(s) again that ran before Hermes was
// closed and says whether they are back: a maintain run has no verify stage.
func stageGatewayRestore(ctx context.Context, r *Run) error {
	f := &r.Facts
	if r.Gateway == nil || !(f.GateStopped || f.GatewayBefore) {
		return nil
	}
	if running, err := r.procsOf(ctx, hermes.ClassGateway); err == nil && len(running) > 0 && !f.GateStopped {
		return nil // never stopped here, still running: nothing to restore
	}
	r.section("Gateway")
	r.ensureGatewayRunning(ctx)
	n, known := r.waitGatewayUp(ctx)
	if ctx.Err() != nil {
		return fmt.Errorf("%w: interrupted while the gateway was restarted", apperr.ErrCancelled)
	}
	switch {
	case !known:
		f.GateLine = "stopped for maintenance; whether it came back is not known (the process list could not be read)"
		r.maintainProblem("it is not known whether the gateway came back: the process list could not be read")
	case n == 0 && f.GW.NotStarted != "":
		f.GateLine = "stopped for maintenance and not restarted: " + f.GW.NotStarted
		r.maintainProblem("the gateway was not restarted: %s", f.GW.NotStarted)
	case n == 0:
		f.GateLine = "stopped for maintenance and did not come back (start it with: hermes gateway start)"
		r.maintainProblem("the gateway did not come back after the maintenance")
	default:
		f.GateLine = "stopped for maintenance, restarted"
		if f.GatewayMidHook {
			f.GateLine = "stopped for maintenance; a gateway was already running again while a hook ran (not started by Safe Update)"
		}
		if row, short := r.gatewayShortfall(n); short {
			r.warn("%s", row.Value)
			r.maintainProblem("%s", row.Value)
		}
	}
	return nil
}

// checkGateLineAfterRestart: a maintenance that was cut short (Ctrl+C) did not
// reach the restore stage, so the card's Gateway line is still the one written
// at the stop ("... restarted after"). Look again, and say what is true.
func (r *Run) checkGateLineAfterRestart(ctx context.Context, err error) {
	if r.Mode != ModeMaintain || r.Gateway == nil || err == nil || !(errors.Is(err, apperr.ErrCancelled) || errors.Is(err, context.Canceled)) {
		return
	}
	gws, perr := r.procsOf(ctx, hermes.ClassGateway)
	switch {
	case perr != nil:
		r.Facts.GateLine = "stopped for the maintenance; whether it was restarted is not known (the process list could not be read)"
	case len(gws) == 0 && r.Facts.GW.NotStarted != "":
		r.Facts.GateLine = "stopped for the maintenance and not restarted: " + r.Facts.GW.NotStarted
	case len(gws) == 0:
		r.Facts.GateLine = "stopped for the maintenance and NOT restarted (start it with: hermes gateway start)"
	default:
		r.Facts.GateLine = "stopped for the maintenance, restarted after"
	}
}

// waitGatewayUp polls for the gateway processes until as many run as Safe
// Update stopped (at least one) or verify_wait_s is over. It returns how many
// run at the end; known is false when the process list could not be read at
// the last look (then n says nothing).
func (r *Run) waitGatewayUp(ctx context.Context) (n int, known bool) {
	want := max(1, r.Facts.GatewaysStopped)
	deadline := r.Clock.Now().Add(r.Config.Tunables.VerifyWait())
	for {
		gws, err := r.procsOf(ctx, hermes.ClassGateway)
		n, known = len(gws), err == nil
		if known && n >= want {
			return n, true
		}
		if ctx.Err() != nil || !r.Clock.Now().Before(deadline) {
			return n, known
		}
		_ = r.Sleep(ctx, gatewayPoll)
	}
}

// gatewayShortfall is the card row for fewer gateways than Safe Update
// stopped: a restart brings back one gateway (on macOS and Linux `gateway
// start` is per profile; on Windows `start --all` serves every profile), and
// the others stay down unless someone starts them. running is how many run now.
func (r *Run) gatewayShortfall(running int) (ui.Row, bool) {
	stopped := r.Facts.GatewaysStopped
	if stopped < 2 || running >= stopped {
		return ui.Row{}, false
	}
	return ui.Row{Key: "Gateways", Verdict: ptr(ui.VerdictAttention),
		Value: fmt.Sprintf("%d of the %d gateway processes that were stopped run again; start the others, one per profile, with: hermes -p <profile> gateway start", running, stopped)}, true
}

// gatewayShortfallNow is gatewayShortfall for the gateways running now (the
// update's card; nothing here changes its verdict).
func (r *Run) gatewayShortfallNow(ctx context.Context) []ui.Row {
	if r.Gateway == nil || r.Facts.GatewaysStopped < 2 {
		return nil
	}
	gws, err := r.procsOf(ctx, hermes.ClassGateway)
	if err != nil {
		return nil
	}
	if row, short := r.gatewayShortfall(len(gws)); short {
		return []ui.Row{row}
	}
	return nil
}

// maintainProblems is every reason the run needs attention, in order.
func (r *Run) maintainProblems() []string {
	p := append(append([]string(nil), r.Facts.OfflineProblems...), r.Facts.MaintainProblems...)
	// A compaction that was asked for and did not work is part of the job.
	for _, c := range r.Facts.SD.Compact {
		if !c.Ran && !strings.HasPrefix(c.Note, "already") {
			p = append(p, fmt.Sprintf("the compaction of %s did not run: %s", c.Profile, c.Note))
		}
	}
	return p
}

// maintainFailed: something the maintenance was for did not happen.
func (r *Run) maintainFailed() bool { return len(r.maintainProblems()) > 0 }

// stageMaintainSummary is the card of a maintain run.
func stageMaintainSummary(_ context.Context, r *Run) error {
	f := &r.Facts
	if f.TReopen.IsZero() {
		f.TReopen = r.Clock.Now()
	}
	problems := r.maintainProblems()
	failed := len(problems) > 0
	r.complete(!failed)
	headline := "Maintenance done."
	switch {
	case failed:
		headline = "Maintenance needs attention: see the rows below and the lines above."
	case len(f.HookRows) == 0 && len(f.SD.Compact) == 0:
		headline = "Maintenance done: there was nothing to do."
	}
	var rows []ui.Row
	rows = append(rows, r.extraRows()...)
	rows = addRow(rows, "Gateway", f.GateLine)
	rows = append(rows, f.HookRows...)
	for _, p := range r.Facts.MaintainProblems {
		rows = append(rows, ui.Row{Key: "Problem", Value: p, Verdict: ptr(ui.VerdictAttention)})
	}
	if !f.TClose.IsZero() {
		t := fmtDuration(f.TReopen.Sub(f.TClose)) + " for the maintenance"
		if f.Relaunched {
			t = fmtDuration(f.TReopen.Sub(f.TClose)) + " until Hermes reopened"
		}
		if f.Estimate > 0 {
			t += fmt.Sprintf("  (estimate was %s)", fmtDuration(f.Estimate))
		}
		rows = addRow(rows, "Time", t)
	}
	rows = addRow(rows, "Hermes app", r.appRow())
	if f.Warnings > 0 {
		rows = addRow(rows, "Warnings", fmt.Sprintf("%d (see above)", f.Warnings))
	}
	rows = addRow(rows, "Log", r.LogPath)
	r.summary(ui.Card{OK: ptr(!failed), Headline: headline, Rows: rows})
	if failed {
		return fmt.Errorf("%w: %s", apperr.ErrMaintenanceProblem, strings.Join(problems, "; "))
	}
	return nil
}

// maintainInterruptedCard is the card after Ctrl+C past the close stage; the
// end-of-run steps have already reopened Hermes and restarted the gateway.
func (r *Run) maintainInterruptedCard() ui.Card {
	f := &r.Facts
	var rows []ui.Row
	rows = append(rows, r.extraRows()...)
	rows = addRow(rows, "Gateway", f.GateLine)
	rows = append(rows, f.HookRows...)
	rows = addRow(rows, "Hermes app", r.appRow())
	rows = addRow(rows, "Log", r.LogPath)
	headline := "Maintenance was interrupted (Ctrl+C) before a hook or the compaction had changed anything; Hermes was reopened. See the STOP line above."
	if len(f.HookRows) > 0 || len(f.SD.Compact) > 0 {
		headline = "Maintenance was interrupted (Ctrl+C); a hook or the compaction may have changed the database. See the STOP line above."
	}
	return ui.Card{OK: ptr(false), Headline: headline, Rows: rows}
}
