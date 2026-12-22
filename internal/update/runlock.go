package update

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cloudn8ive/hermes-safe-update/internal/apperr"
	"github.com/cloudn8ive/hermes-safe-update/internal/config"
	"github.com/cloudn8ive/hermes-safe-update/internal/hermes"
	"github.com/cloudn8ive/hermes-safe-update/internal/ui"
)

// The run lock (`.hermes-safe-update-run`, see hermes.RunLock) is Safe
// Update's own. It is not Hermes' update marker: Hermes treats that file as
// "an update owns this install" and would wait, refuse and warn on a
// maintenance run; and a dead marker is read as an unfinished update, which a
// killed maintenance is not.
//
//	claimed   right before Hermes is closed, in every run that closes it (an
//	          update, a repair, a maintenance). Atomic: a second run never
//	          sees it half written, and a lock that cannot be claimed or a
//	          dead one that cannot be replaced stops the run (exit 4).
//	checked   in the pre-flight: a live lock stops a second run (exit 4); a
//	          dead lock of any kind (maintenance, update, repair) puts back
//	          what that run had stopped, in every run that is not a check
//	          (an up-to-date one too), where nothing holds state.db and no
//	          unfinished update is waiting (see restoreDeadRunDebt)
//	released  last, after the desktop app and the gateway are back
//
// What a dead run still owed (gateways it had stopped, the desktop app it
// had closed) is never thrown away unpaid: the dead lock stays where it is
// until it is repaid or this run's own lock replaces it (and carries the
// debt), and this run puts the debt back at its end like its own. What
// already runs pays its part (a running gateway is no debt), and a gateway
// this run stopped itself is never held back by a debt. A debt that stays
// unpayable for more than a week is given up with a warning.
//
// It does not keep Hermes' own launchers (the desktop app, `hermes gateway
// ensure`) out. An external supervisor has to read it (see the README); what
// still gets through is caught by the check after every offline hook.

// runKind is the kind the lock gets: what this run is.
func (r *Run) runKind() string {
	switch {
	case r.Mode == ModeMaintain:
		return hermes.RunKindMaintain
	case r.Repair || r.Facts.Again == AgainRepair || r.Facts.Again == AgainFinish:
		return hermes.RunKindRepair
	}
	return hermes.RunKindRun
}

// lockHelp is how to clear a lock by hand.
func (r *Run) lockHelp() string {
	return fmt.Sprintf("If no Safe Update run is going (it crashed, or the computer lost power), delete the file %s and run again.", r.RunLock.Path())
}

// checkRunLock runs in the pre-flight. A live lock stops the run. A lock
// whose process is gone is dealt with by recoverRunLock (after the unfinished
// update was looked for).
func (r *Run) checkRunLock() (dead *hermes.RunLockInfo, err error) {
	if r.RunLock == nil {
		return nil, nil
	}
	st := r.RunLock.State()
	switch {
	case st.Live:
		who := fmt.Sprintf("pid %d, %s", st.Info.Pid, orUnknownKind(st.Info.Kind))
		if st.Info.Pid <= 0 {
			who = st.Why
		}
		r.stop("another Safe Update run is in progress (%s). Wait for it to finish; Safe Update runs one at a time. %s", who, r.lockHelp())
		return nil, fmt.Errorf("%w: another Safe Update run holds the run lock (%s)", apperr.ErrPreflightStop, who)
	case st.Exists:
		info := st.Info
		return &info, nil
	}
	return nil, nil
}

// runWord names a kind of run in a sentence.
func runWord(kind string) string {
	switch kind {
	case hermes.RunKindMaintain:
		return "maintenance"
	case hermes.RunKindRun:
		return "update"
	case hermes.RunKindRepair:
		return "repair"
	}
	return "run"
}

func orUnknownKind(kind string) string {
	if kind == "" {
		return "unknown kind"
	}
	return kind
}

// lockDebt is what a dead run still owed.
type lockDebt struct {
	gateways int
	desktop  bool
}

func (d lockDebt) any() bool { return d.gateways > 0 || d.desktop }

// lockID tells one run lock from another: the holder's pid, its start and
// (where written) its creation time.
type lockID struct {
	pid     int
	started int64
	ct      float64
	hasCT   bool
}

func idOf(info *hermes.RunLockInfo) lockID {
	id := lockID{pid: info.Pid, started: info.Started}
	if info.CT != nil {
		id.ct, id.hasCT = *info.CT, true
	}
	return id
}

// debtGiveUpAge: a debt this old that still could not be put back (no
// gateway to start, no desktop app that can open) is given up, with a
// warning, instead of keeping a lock and a warning on every run.
const debtGiveUpAge = 7 * 24 * time.Hour

// recoverRunLock deals with a lock whose process is gone. A run that was
// killed part-way (a maintenance, an update, a repair) owes the gateway(s) it
// stopped and the desktop app it closed: what is not running now is put back
// now (not in a check, which changes nothing), unless something still holds
// state.db (the killed run's hook may still be writing) or the last update
// did not finish. Doing it here, before anything else, lets a run that ends
// early ("up to date") pay too. What is not put back now stays owed: the lock
// is left in place, and a run that closes Hermes puts it back at its end. A
// lock that owes nothing is removed.
func (r *Run) recoverRunLock(ctx context.Context, dead *hermes.RunLockInfo) {
	if dead == nil || r.RunLock == nil {
		return
	}
	kind := dead.Kind
	debt := lockDebt{dead.Gateways, dead.Desktop}
	if r.Mode == ModeCheck {
		if debt.any() {
			r.note("an earlier %s (pid %d) was stopped part-way; the next run that is not a check puts back the gateway and the desktop app it had stopped", runWord(kind), dead.Pid)
		}
		return
	}
	r.deadHandled, r.deadID = true, idOf(dead)
	var did []string
	owed := debt
	if kind == hermes.RunKindMaintain || debt.any() {
		r.note("an earlier %s (pid %d) was stopped part-way; Safe Update puts back what it had stopped", runWord(kind), dead.Pid)
		did, owed = r.restoreDeadRunDebt(ctx, dead)
	}
	if owed.any() && r.Clock != nil {
		if age := r.Clock.Now().Sub(time.Unix(dead.DebtAge(), 0)); age > debtGiveUpAge {
			r.warn("the earlier %s (pid %d) has owed %s for %d days and it could not be put back; Safe Update gives it up. Start it by hand if you want it (hermes gateway start; the desktop app)", runWord(kind), dead.Pid, debtText(owed), int(age/(24*time.Hour)))
			did = append(did, "gave up on "+debtText(owed)+" (owed for more than a week)")
			owed = lockDebt{}
		}
	}
	if owed.any() {
		r.owedGateways, r.owedDesktop = max(r.owedGateways, owed.gateways), r.owedDesktop || owed.desktop
		r.warn("the earlier %s (pid %d) still owes %s: the run lock %s is kept until it is put back (by a run that closes Hermes at its end, or by the next run that finds nothing holding state.db)", runWord(kind), dead.Pid, debtText(owed), r.RunLock.Path())
		did = append(did, "still owed: "+debtText(owed)+" (the lock is kept; the next run that can puts it back)")
	} else if err := r.RunLock.Remove(); err != nil {
		r.warn("could not remove the run lock of the earlier run: %v", err)
	}
	if kind == hermes.RunKindMaintain || debt.any() {
		if len(did) == 0 {
			did = []string{"nothing was left to put back"}
		}
		what := "Earlier maintenance"
		if kind != hermes.RunKindMaintain {
			what = "Earlier run"
		}
		r.extraRow(what, "it was stopped part-way (pid "+fmt.Sprint(dead.Pid)+"); now: "+strings.Join(did, "; "), ptr(ui.VerdictAttention))
	}
}

func debtText(d lockDebt) string {
	var parts []string
	if d.gateways > 0 {
		parts = append(parts, fmt.Sprintf("%d gateway process(es)", d.gateways))
	}
	if d.desktop {
		parts = append(parts, "the desktop app")
	}
	return strings.Join(parts, " and ")
}

// restoreDeadRunDebt starts the gateway and reopens the desktop app that a
// dead run (any kind) had stopped, where they are not running now. It says
// what it did and what is still owed.
//
// What already runs pays its part first: a running gateway is no gateway debt
// and a running desktop app no desktop debt, whatever else holds files. Only
// what is left to start looks at what holds the databases (the check of the
// offline hooks): the killed run's hook may outlive it (a hook has its own
// console, no job object ties it to Safe Update) and still be writing
// state.db. While anything unknown has the database open, or the process list
// cannot be read, nothing is started. The restart's refusal does not leak into
// this run's own gateway restart (GW.NotStarted is kept as it was). On an
// unfinished update nothing is started on that tree.
func (r *Run) restoreDeadRunDebt(ctx context.Context, dead *hermes.RunLockInfo) (did []string, owed lockDebt) {
	what := runWord(dead.Kind)
	needGW := dead.Gateways > 0 && r.Gateway != nil
	needDesk := dead.Desktop && r.desktopRelaunchAllowed()
	if !needGW && !needDesk {
		return nil, lockDebt{}
	}
	if needGW {
		if gws, err := r.procsOf(ctx, hermes.ClassGateway); err == nil && len(gws) > 0 {
			did = append(did, "the gateway already runs")
			needGW = false
		}
	}
	if needDesk {
		if desk, err := r.procsOf(ctx, hermes.ClassDesktop); err == nil && len(desk) > 0 {
			did = append(did, "the desktop app already runs")
			needDesk = false
		}
	}
	if !needGW && !needDesk {
		return did, lockDebt{}
	}
	saved := r.Facts.GW.NotStarted
	r.Facts.GW.NotStarted = ""
	defer func() { r.Facts.GW.NotStarted = saved }()
	if why := r.debtStartBlocked(ctx); why != "" {
		r.warn("the earlier %s had stopped the gateway and the desktop app, but nothing was started: %s. It may be a hook of that %s, still running; start the gateway when it ends", what, why, what)
		did = append(did, "nothing was started: "+why)
		if needGW {
			owed.gateways = dead.Gateways
		}
		owed.desktop = needDesk
		return did, owed
	}
	unfinished := "run Safe Update first"
	if dead.Kind != hermes.RunKindMaintain {
		unfinished = "it stays owed until that update is finished"
	}
	if needGW {
		gws, err := r.procsOf(ctx, hermes.ClassGateway)
		switch {
		case err != nil:
			r.warn("the earlier %s had stopped %d gateway process(es); the process list could not be read, so none was started", what, dead.Gateways)
			did = append(did, "the gateway was not started (process list unreadable)")
			owed.gateways = dead.Gateways
		case len(gws) > 0:
			did = append(did, "the gateway already runs")
		case r.Facts.Previous != nil:
			r.warn("the earlier %s had stopped the gateway, but the last update did not finish, so it is not started on that tree; %s", what, unfinished)
			did = append(did, "the gateway was not started (the last update did not finish)")
			owed.gateways = dead.Gateways
		default:
			r.ensureGatewayRunning(ctx)
			if now, e := r.procsOf(ctx, hermes.ClassGateway); e == nil && len(now) > 0 {
				did = append(did, "the gateway was started again")
			} else {
				did = append(did, "the gateway could not be started (start it with: hermes gateway start)")
				owed.gateways = dead.Gateways
			}
		}
	}
	if needDesk {
		desk, err := r.procsOf(ctx, hermes.ClassDesktop)
		switch {
		case err != nil:
			did = append(did, "the desktop app was not reopened (process list unreadable)")
			owed.desktop = true
		case len(desk) > 0:
			did = append(did, "the desktop app already runs")
		case r.Facts.Previous != nil:
			// the same guard as the gateway's: the tree is half-updated
			r.warn("the earlier %s had closed the desktop app, but the last update did not finish, so it is not reopened on that tree; %s", what, unfinished)
			did = append(did, "the desktop app was not reopened (the last update did not finish)")
			owed.desktop = true
		default:
			r.relaunch(ctx)
			if r.Facts.Relaunched {
				did = append(did, "the desktop app was reopened")
			} else {
				did = append(did, "the desktop app was not reopened: "+r.Facts.NotReopened)
				owed.desktop = true // still owed: the lock is kept, not deleted unpaid
			}
			// This run's own reopen at its end is still due.
			r.relaunchTried, r.Facts.Relaunched, r.Facts.NotReopened = false, false, ""
			r.Facts.TReopen = time.Time{}
		}
	}
	return did, owed
}

// debtStartBlocked says why a gateway or desktop app that an earlier killed
// run owed must not be started now (""= it may): the process list cannot be
// read, or something Safe Update does not know has state.db open while no
// Hermes process runs (a running Hermes process explains open files, so with
// one the unknown holder is not looked at: the check cannot tell a Hermes
// process's own hold from a hook's, README "limits").
func (r *Run) debtStartBlocked(ctx context.Context) string {
	h := r.holdersNow(context.WithoutCancel(ctx))
	if h.unreadable || (h.classified == 0 && len(h.foreign) > 0) {
		return h.text
	}
	return ""
}

// desktopRelaunchAllowed: desktop.relaunch and --no-relaunch let a reopen
// happen at all.
func (r *Run) desktopRelaunchAllowed() bool {
	return !r.Config.Run.NoRelaunch && r.Config.Desktop.Relaunch != config.RelaunchNever
}

// claimRunLock takes the run lock right before Hermes is closed. A live lock
// (another run started in the meantime) stops this run, nothing closed yet;
// so does a lock that cannot be written or a dead one that cannot be
// replaced: a run that goes on without the lock would leave a second run and
// a gateway watchdog unaware of it, and maintenance has no other fence. A
// dead lock this claim replaced hands over what it owed.
func (r *Run) claimRunLock(ctx context.Context) error {
	if r.RunLock == nil || r.lockHeld {
		return nil
	}
	replaced, err := r.RunLock.Claim(r.runKind(), r.Facts.DesktopWas)
	if err != nil {
		if errors.Is(err, hermes.ErrRunLockHeld) {
			r.stop("%v. Wait for it to finish; Safe Update runs one at a time. %s", err, r.lockHelp())
		} else {
			r.stop("the run lock cannot be used: %v. Nothing was closed or stopped. %s", err, r.lockHelp())
		}
		return fmt.Errorf("%w: %v", apperr.ErrPreflightStop, err)
	}
	r.lockHeld = true
	r.Log.Info("run lock claimed: " + r.runKind())
	if replaced != nil {
		r.adoptDeadLock(ctx, replaced)
	}
	return nil
}

// adoptDeadLock: this run's lock replaced a dead one that owed gateways or
// the desktop app. When the pre-flight dealt with that lock, what is still
// owed is what it left (r.owedGateways, r.owedDesktop): the replaced lock's
// own numbers are stale (a part-paid debt still says all of it). One that
// appeared after the pre-flight (none was handled, or a different one: a
// second run claimed, stopped the gateway and died in the gap before this
// claim) is seen only here: what already runs pays, the rest is taken over.
// What the pre-flight left owed stays owed either way (max below).
func (r *Run) adoptDeadLock(ctx context.Context, dead *hermes.RunLockInfo) {
	gateways, desktop := dead.Gateways, dead.Desktop
	if r.deadHandled && r.deadID == idOf(dead) {
		gateways, desktop = r.owedGateways, r.owedDesktop
	} else {
		if gateways > 0 && r.runs(ctx, hermes.ClassGateway) {
			gateways = 0
		}
		if desktop && r.runs(ctx, hermes.ClassDesktop) {
			desktop = false
		}
	}
	if gateways > 0 {
		r.owedGateways = max(r.owedGateways, gateways)
		r.Facts.GatewayKnown, r.Facts.GatewayBefore = true, true
	}
	if desktop {
		r.owedDesktop = true
		r.Facts.DesktopWas = true
	}
	if gateways > 0 || desktop {
		r.Log.Info("run lock: took over what a dead run owed", "gateways", gateways, "desktop", desktop)
	}
}

// runs: a process of the class is running (false when that cannot be told).
func (r *Run) runs(ctx context.Context, class string) bool {
	if r.Platform == nil || r.Platform.Procs == nil {
		return false
	}
	ps, err := r.procsOf(ctx, class)
	return err == nil && len(ps) > 0
}

// lockGateways records, before a stop, how many gateway processes Safe Update
// is about to stop.
func (r *Run) lockGateways(n int) {
	if r.RunLock == nil || !r.lockHeld {
		return
	}
	if err := r.RunLock.SetGateways(n); err != nil {
		r.Log.Warn("run lock not updated: " + err.Error())
	}
}

// releaseRunLock gives the lock back; it is the last thing finally does. A
// lock that carries a debt of an earlier dead run that this run could not
// repay (a process still had state.db open, the gateway would not start) is
// kept: this run is about to be dead too, and the next run finds the debt in
// the file, as it would have found the earlier run's.
func (r *Run) releaseRunLock() {
	if r.RunLock == nil || !r.lockHeld {
		return
	}
	if what := r.debtLeft(); what != "" {
		r.warn("the run lock %s is kept: %s is still owed from the earlier run that was stopped part-way, and the next run puts it back", r.RunLock.Path(), what)
		r.lockHeld = false
		return
	}
	r.lockHeld = false
	if ok, err := r.RunLock.Release(); err != nil {
		r.warn("could not release the run lock: %v", err)
	} else if ok {
		r.Log.Info("released run lock")
	}
}

// debtLeft says what an earlier dead run owed that is still not put back at
// the end of this run ("" = nothing). Not knowing counts as owed.
func (r *Run) debtLeft() string {
	if r.owedGateways == 0 && !r.owedDesktop {
		return ""
	}
	ctx := context.Background()
	var left []string
	if r.owedGateways > 0 && r.Gateway != nil {
		if gws, err := r.procsOf(ctx, hermes.ClassGateway); err != nil || len(gws) == 0 {
			left = append(left, "the gateway")
		}
	}
	if r.owedDesktop && r.desktopRelaunchAllowed() && !r.Facts.Relaunched {
		if desk, err := r.procsOf(ctx, hermes.ClassDesktop); err != nil || len(desk) == 0 {
			left = append(left, "the desktop app")
		}
	}
	return strings.Join(left, " and ")
}
