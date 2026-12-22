package update

// update.target / --target: pin a run to one Hermes release tag.
//
// Hermes' own CLI has no way to install a given tag: `hermes update` takes
// a branch (--branch) or a channel (--channel), and on a release channel it
// always installs the newest release of that channel. So Safe Update cannot
// steer Hermes to a tag. What it can do safely is the subset: go on only
// when the release Hermes would install IS the target, and otherwise refuse
// before anything is closed, with nothing changed. It never lets Hermes go
// newer than the pin.

import (
	"context"
	"fmt"
	"regexp"
	"strconv"

	"github.com/cloudn8ive/hermes-safe-update/internal/apperr"
	"github.com/cloudn8ive/hermes-safe-update/internal/config"
	"github.com/cloudn8ive/hermes-safe-update/internal/execx"
	"github.com/cloudn8ive/hermes-safe-update/internal/hermes"
	"github.com/cloudn8ive/hermes-safe-update/internal/ui"
)

var semverRe = regexp.MustCompile(`v?(\d+)\.(\d+)\.(\d+)(?:\+(\d+|\?))?`)

// relVersion is a release version and, for an installed build, how many
// commits it is past that release ("v1.0.7+3.gabc" = 1.0.7 plus 3;
// "v1.0.7+?" = Hermes could not count them).
type relVersion struct {
	n         [3]int
	ahead     int
	uncounted bool
	ok        bool
}

// isRelease: v reads as exactly this release, with nothing past it.
func (v relVersion) isRelease(rel relVersion) bool {
	return v.ok && v.ahead == 0 && !v.uncounted && cmpRel(v, rel) == 0
}

func parseRel(s string) relVersion {
	m := semverRe.FindStringSubmatch(s)
	if m == nil {
		return relVersion{}
	}
	var v relVersion
	for i := 0; i < 3; i++ {
		v.n[i], _ = strconv.Atoi(m[i+1])
	}
	if m[4] == "?" {
		v.uncounted = true
	} else if m[4] != "" {
		v.ahead, _ = strconv.Atoi(m[4])
	}
	v.ok = true
	return v
}

// cmpRel orders two release numbers (the commits-ahead part is ignored).
func cmpRel(a, b relVersion) int {
	for i := 0; i < 3; i++ {
		switch {
		case a.n[i] < b.n[i]:
			return -1
		case a.n[i] > b.n[i]:
			return 1
		}
	}
	return 0
}

// targetOrigin says where the pin came from.
func (r *Run) targetOrigin() string {
	if r.Config.Run.TargetFlag {
		return "--target"
	}
	return "update.target in safe-update.yaml"
}

// The three states of the target line. Each is a distinct word, so no state
// is a substring of another (a script gates on the exact prefix
// "Target: v1.0.7 OK" together with exit code 0).
const (
	targetOK           = "OK"
	targetNotReachable = "NOT REACHABLE"
	targetRollbackOnly = "ROLLBACK ONLY"
)

// targetLine is the one line a script can gate on:
//
//	Target: v1.0.7 OK (Hermes' stable release is v1.0.7)
//	Target: v1.0.7 NOT REACHABLE (...)
//	Target: v1.0.7 ROLLBACK ONLY (...)   (older than installed, --allow-rollback given)
//
// It is one row on the screen and one log line, and ends with where the pin
// came from.
func (r *Run) targetLine(reachable bool, why string) {
	state := targetNotReachable
	if reachable {
		state = targetOK
	}
	r.targetLineState(state, why)
}

func (r *Run) targetLineState(state, why string) {
	t := r.Config.Update.Target
	r.Facts.TargetLine = fmt.Sprintf("Target: %s %s (%s)", t, state, why)
	r.rows(ui.Row{Key: "Target", Value: fmt.Sprintf("%s %s (%s), set by %s", t, state, why, r.targetOrigin())})
}

// targetStop ends the run before anything was closed (exit 4).
func (r *Run) targetStop(ctx context.Context, why, msg string) error {
	r.targetLine(false, why)
	r.stop("%s Nothing was changed.", msg)
	r.joinEarly(ctx)
	return fmt.Errorf("%w: target %s not reachable: %s", apperr.ErrPreflightStop, r.Config.Update.Target, why)
}

// targetNotRelease: a pin needs a release channel; main has no releases.
func (r *Run) targetNotRelease(ctx context.Context) error {
	return r.targetStop(ctx, "this run follows main, which has no releases",
		fmt.Sprintf("A pinned run (%s %s) needs a release channel, but this run follows main. Set update.channel: stable, or remove the pin.", r.targetOrigin(), r.Config.Update.Target))
}

// targetUnresolved prints the target line for a check Hermes could not
// answer (the caller stops the run as before).
func (r *Run) targetUnresolved() {
	if r.Config.Update.Target != "" {
		r.targetLine(false, "Hermes could not resolve the release it would install")
	}
}

// targetGate applies the pin to a release check Hermes answered. done=true
// means the run ends here with err (nil = nothing to do, exit 0); done=false
// means the release Hermes would install is the target and the usual
// release flow goes on.
func (r *Run) targetGate(ctx context.Context, c hermes.UpdateCheck, ch hermes.ChannelCheck) (done bool, err error) {
	t := r.Config.Update.Target
	tv := parseRel(t)
	if ch.Version == "" {
		return true, r.targetStop(ctx, "Hermes did not name the release it would install",
			fmt.Sprintf("Pinned %s, but Hermes did not say which release it would install, so the pin cannot be checked.", t))
	}
	if ch.Release != config.ChannelStable {
		// A preview build carries a plain version number too, but it is
		// another commit than the release of that number.
		return true, r.targetStop(ctx, fmt.Sprintf("this run follows the %s channel; a pin names a stable release", ch.Release),
			fmt.Sprintf("A pinned run (%s %s) needs the stable channel, but this run follows %s. Set update.channel: stable, or remove the pin.", r.targetOrigin(), t, ch.Release))
	}
	rel := "v" + ch.Version
	rv := parseRel(ch.Version)
	inst := parseRel(r.Facts.VersionBefore)
	r.Log.Info(fmt.Sprintf("target: %s (%s); Hermes would install %s; installed %q", t, r.targetOrigin(), rel, r.Facts.VersionBefore))

	switch cmpRel(tv, rv) {
	case 1:
		return true, r.targetStop(ctx, fmt.Sprintf("not a release Hermes offers; its newest is %s", rel),
			fmt.Sprintf("Pinned %s, but Hermes' newest %s release is %s: %s is unknown or not published yet.", t, r.channelName(ch), rel, t))
	case -1:
		r.rows(ui.Row{Key: "updates", Value: fmt.Sprintf("Pinned %s; %s available, not applied", t, rel)})
		// The version can lack its commit count, so it does not count as the
		// pin when Hermes says the checkout is at, or past, the newer release.
		pastPin := ch.Verdict == hermes.VerdictUpToDate || ch.Verdict == hermes.VerdictRollback
		if inst.isRelease(tv) && !pastPin {
			no := false
			c.Behind = &no
			r.noteCheck(c)
			r.targetLine(true, fmt.Sprintf("installed; %s available, not applied", rel))
			r.info("Nothing to update: Hermes is at the pinned release %s (%s %s is available and was not applied).", t, r.channelName(ch), rel)
			r.joinEarly(ctx)
			return true, errUpToDate
		}
		return true, r.targetStop(ctx, fmt.Sprintf("Hermes would install %s, not %s", rel, t),
			fmt.Sprintf("Pinned %s; %s available, not applied. Hermes can only update to the newest release (%s), so Safe Update cannot reach %s.", t, rel, rel, t))
	}
	// Hermes would install exactly the target.
	if !inst.ok {
		// Without the installed version the older-than-installed refusal
		// cannot be applied, so a pinned run does not guess.
		return true, r.targetStop(ctx, "installed version unknown; a pinned run needs it",
			fmt.Sprintf("Pinned %s, but `hermes --version` did not give the installed version, so Safe Update cannot tell whether the pin would move Hermes back.", t))
	}
	if cmpRel(inst, tv) > 0 || (cmpRel(inst, tv) == 0 && inst.ahead > 0) {
		if !r.Config.Run.AllowRollback {
			return true, r.targetStop(ctx, fmt.Sprintf("older than the installed %s", r.Facts.VersionBefore),
				fmt.Sprintf("Pinned %s is older than the installed %s; a pinned run does not move Hermes back unless --allow-rollback is given (it then asks first; an unattended run and check still refuse).", t, r.Facts.VersionBefore))
		}
		if ch.Verdict == hermes.VerdictWaitsForNext && !r.runsUpdateRegardless() {
			return true, r.targetWaits(ctx, rel) // --allow-rollback cannot move it either
		}
		r.targetLineState(targetRollbackOnly, fmt.Sprintf("older than the installed %s; only a run with --allow-rollback can reach it, and it asks first", r.Facts.VersionBefore))
		return false, nil
	}
	if r.pinPending(ch) {
		if cmpRel(inst, tv) == 0 {
			r.info("`hermes --version` reads %s, but Hermes' release check says the checkout is not at %s; going by the check", r.Facts.VersionBefore, rel)
		}
		switch {
		case ch.Verdict == hermes.VerdictWaitsForNext:
			return true, r.targetWaits(ctx, rel)
		case ch.Verdict == hermes.VerdictRollback && r.holdApplies():
			return true, r.targetHeld(ctx, ch, r.holdFromHermes(ctx, ch))
		case ch.Verdict == hermes.VerdictAvailable && r.holdApplies():
			return false, nil // the hold decides first; remoteRelease prints the line
		}
	}
	r.targetReleaseLine(ch)
	return false, nil
}

// runsUpdateRegardless: this run sets out to run `hermes update` whatever the
// release check says (repair, --force, finishing an unfinished update). The
// pin gate leaves such a run to the usual flow.
func (r *Run) runsUpdateRegardless() bool {
	return r.Mode == ModeUpdate && (r.Repair || r.Config.Run.Force || r.Facts.Previous != nil)
}

// pinPending: a pinned run that has the pin only if this run installs it. The
// release Hermes names is the pin here, and Hermes says "up to date" only when
// the checkout is at that commit. The version is no proof: Hermes leaves out
// the commits past a release when it could not count them.
func (r *Run) pinPending(ch hermes.ChannelCheck) bool {
	return r.Config.Update.Target != "" && !r.runsUpdateRegardless() && ch.Verdict != hermes.VerdictUpToDate
}

func (r *Run) targetReleaseLine(ch hermes.ChannelCheck) {
	r.targetLine(true, fmt.Sprintf("Hermes' %s release is v%s", r.channelName(ch), ch.Version))
}

// targetWaits: Hermes keeps the installed build until its next release.
func (r *Run) targetWaits(ctx context.Context, rel string) error {
	return r.targetStop(ctx, fmt.Sprintf("Hermes keeps the installed %s until its next release, so this run would not install %s", r.Facts.VersionBefore, rel),
		fmt.Sprintf("Pinned %s, but Hermes says this checkout waits for the next release, so it would not install %s.", r.Config.Update.Target, rel))
}

// targetHeld: the stable hold keeps the installed build, so the pin is not met.
func (r *Run) targetHeld(ctx context.Context, ch hermes.ChannelCheck, rel holdRelation) error {
	return r.targetStop(ctx, r.holdWords(fmt.Sprintf("waiting for stable: v%s is not confirmed to contain the installed build, so this run would not install it", ch.Version)),
		r.holdText(ch, rel)+" "+r.holdWords(holdChange))
}

// targetRecheck asks Hermes once more, right before `hermes update`, which
// release it would install. Hermes always installs the newest release of the
// channel, so a release published since pre-flight (procs, the wait for
// sessions and the close can take a while) would otherwise be installed
// silently. A GitHub stall gets the same single retry as the pre-flight
// check. "" = still the target; otherwise why the update must not run
// (Facts.TargetUnchecked: the check gave no answer, so the pin may be fine).
func (r *Run) targetRecheck(ctx context.Context) string {
	t := r.Config.Update.Target
	plan := r.Facts.Channel.Plan
	if len(plan.CheckArgv) == 0 {
		r.Facts.TargetUnchecked = true
		return r.targetRecheckStop(t, "the release check could not be repeated right before the update")
	}
	// No "label: value" shape: the terminal would split the sentence.
	r.info("Asking Hermes once more which release it would install, right before `hermes update` (pinned to %s)", t)
	rc := r.runReleaseCheck(ctx, plan)
	why := ""
	r.Facts.TargetUnchecked = true
	switch {
	case rc.err != nil:
		why = "the release check right before the update failed: " + rc.err.Error()
	case rc.res.Code != 0 || rc.res.TimedOut || rc.parsed.Verdict == hermes.VerdictUnresolved:
		why = fmt.Sprintf("the release check right before the update failed (rc=%d)", rc.res.Code)
	case rc.parsed.Version == "":
		why = "Hermes did not name the release it would install right before the update"
	default:
		r.Facts.TargetUnchecked = false
		if cmpRel(parseRel(rc.parsed.Version), parseRel(t)) != 0 {
			why = fmt.Sprintf("v%s appeared during the run", rc.parsed.Version)
		}
	}
	if r.Facts.TargetUnchecked && rc.err == nil {
		r.info("update --check (rc=%d): %s", rc.res.Code, execx.Tail(rc.res.Output, 400))
	}
	if why == "" {
		r.info("Target: %s is still the release Hermes would install", t)
		return ""
	}
	return r.targetRecheckStop(t, why)
}

func (r *Run) targetRecheckStop(t, why string) string {
	r.targetLine(false, why)
	r.stop("Pinned %s, but %s. `hermes update` was not run and nothing was updated; Hermes is brought back as it was.", t, why)
	return why
}

// targetAfterUpdate compares the installed release with the pin once the
// update ran. Hermes going newer than the pin is never accepted silently, and
// only a version that reads exactly the pin, on a checkout that moved or was
// at the release already, confirms it.
func (r *Run) targetAfterUpdate(ctx context.Context) {
	t := r.Config.Update.Target
	after := hermes.CurrentVersion(ctx, r.Runner, r.Facts.Install.Launcher)
	if after == "" {
		after = r.Facts.Versions[1] // "Update complete! (a → b)"
	}
	av, tv := parseRel(after), parseRel(t)
	stayed := r.Facts.HeadFull != "" && r.Facts.HeadAfter == r.Facts.HeadFull && r.Facts.Channel.Check.Verdict != hermes.VerdictUpToDate
	missed := func(format string, args ...any) {
		r.Facts.TargetAfter = fmt.Sprintf(format, args...)
		r.Facts.TargetMissed = true
		r.warn("%s", r.Facts.TargetAfter)
	}
	switch {
	case !av.ok:
		missed("the installed version after the update could not be read; the pin %s is not confirmed", t)
	case cmpRel(av, tv) < 0:
		// A failed or rolled-back update leaves Hermes below the pin; that
		// is not a confirmation.
		missed("installed %s is below the pin %s; the pin was not reached", after, t)
	case stayed:
		missed("Hermes stayed on the installed %s; the pin %s was not installed", after, t)
	case cmpRel(av, tv) > 0 || av.ahead > 0:
		r.Facts.TargetOvershoot = after
		r.Facts.TargetAfter = fmt.Sprintf("Hermes went to %s, newer than the pin %s; not silently accepted. Safe Update cannot install a tag, so going back is by hand: see the log", after, t)
		r.stop("%s", r.Facts.TargetAfter)
	case av.uncounted:
		missed("installed %s: Hermes could not count the commits past %s; the pin is not confirmed", after, t)
	default: // exactly the pin
		r.info("Target: %s confirmed after the update (installed %s)", t, after)
	}
}
