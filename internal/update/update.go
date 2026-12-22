// Package update is the orchestrated flow: pre-flight, wait for idle,
// confirm, close, `hermes update`, verify, settings migration, relaunch,
// housekeeping, hooks, summary (python-behaviour §2, DECISIONS D1-D18).
// The flow is a list of Stage values; each stage reads and writes the run's
// Facts. All OS, Hermes and UI access goes through the interfaces in Deps,
// so the whole flow is testable with fakes.
//
// Ownership: this file (types/interfaces) = T1; everything else = I1b.
package update

import (
	"context"
	"log/slog"
	"time"

	"github.com/cloudn8ive/hermes-safe-update/internal/config"
	"github.com/cloudn8ive/hermes-safe-update/internal/cua"
	"github.com/cloudn8ive/hermes-safe-update/internal/execx"
	"github.com/cloudn8ive/hermes-safe-update/internal/extras"
	"github.com/cloudn8ive/hermes-safe-update/internal/gc"
	"github.com/cloudn8ive/hermes-safe-update/internal/hermes"
	"github.com/cloudn8ive/hermes-safe-update/internal/mirror"
	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
	"github.com/cloudn8ive/hermes-safe-update/internal/settings"
	"github.com/cloudn8ive/hermes-safe-update/internal/statedb"
	"github.com/cloudn8ive/hermes-safe-update/internal/timings"
	"github.com/cloudn8ive/hermes-safe-update/internal/ui"
)

// Deps are the collaborators of a run. Optional ones may be nil (the stage
// then shows an info row and moves on): Mirror, GC, CUA, Settings, Hooks.
type Deps struct {
	Config   *config.Config
	Platform *platform.Platform
	Runner   execx.Runner
	Log      *slog.Logger
	UI       ui.Renderer
	Clock    timings.Clock
	Sleep    func(ctx context.Context, d time.Duration) error // injectable; returns ctx.Err()
	// HermesEnv gives the extra environment for Hermes' own `hermes update
	// --check` only (the GitHub token from github.token_file, see
	// ghauth.Client.HermesEnv). nil = nothing extra. Never logged.
	HermesEnv func() map[string]string

	Locator  hermes.Locator
	Sessions hermes.Sessions
	Gateway  hermes.Gateway
	Repo     hermes.Repo
	Verifier hermes.Verifier

	Mirror mirror.Service
	GC     gc.Collector
	CUA    cua.Refresher
	// Extras looks after catalog plugins, hub skills and the bundled tools
	// (nil = the stage is skipped).
	Extras extras.Service
	// StateDB probes the session databases and copies an oversized one (nil =
	// the stage is skipped).
	StateDB  statedb.Service
	Settings settings.Service
	Hooks    HookRunner

	// Marker is the update-in-progress marker shared with Hermes.
	Marker Marker
	// RunLock is Safe Update's own run lock (nil = none; tests that do not
	// look at it leave it nil). It is held from the close stage to the end of
	// every run that closes Hermes.
	RunLock RunLock
	// Classify maps a process to "desktop", "gateway", "backend", "kernel"
	// or "" (hermes.Classify bound to the home and desktop markers).
	Classify func(p platform.Process) string
	// SelfPID is this process's pid (0 = os.Getpid()); tests set it so the
	// fake process table can place the updater in a parent chain.
	SelfPID int
	// Getenv reads the updater's environment for the inside-a-chat check
	// (nil = no environment signal, so tests never see the real one).
	Getenv func(string) string
	// SpawnMirrorSetup starts `mirror setup` in its own window (the offer
	// never blocks the run); nil = print the command instead.
	SpawnMirrorSetup func(ctx context.Context) error
	// Wire, when set, completes the install-dependent deps (Gateway, Repo,
	// Verifier, Marker, Classify, GC, CUA, Settings, Hooks) once the
	// install is located. Tests pre-wire Deps and leave it nil.
	Wire func(in hermes.Install, d *Deps)
	// ManagedPython finds Hermes' managed Python on disk now. Hooks get it
	// as HERMES_SAFE_UPDATE_PYTHON, asked at each hook point so a post-update
	// hook sees the interpreter the update installed. Nil = the path found
	// when the install was located.
	ManagedPython func() string
	// FileExists defaults to os.Stat; tests replace it.
	FileExists func(path string) bool
	// Route, when set, is the launcher route every `hermes ...` command of
	// this run goes through (the cmd wiring wraps the runners with it). The
	// run points it at the re-resolved launcher after the update. Nil = no
	// rerouting; a launcher that vanished then stays vanished.
	Route *hermes.LauncherRoute

	// Receipts reads Hermes' newest update receipt (nil = not looked at). It
	// says whether the previous update stopped before it finished.
	Receipts ReceiptSource
	// LogTail reads the end of the Safe Update log for the same question (nil
	// = the real file at LogPath).
	LogTail func(path string, limit int64) ([]byte, error)
	// Created reads a process's creation time (platform.ProcessCreated), for
	// the checkout-lock owner and the owner of an earlier run in the log. Nil
	// = unknown: a live pid is then not proven to be that process.
	Created func(pid int) (time.Time, bool)
	// CreateTimeReadable: Created reads the creation time of every process
	// this user can open (platform.CreateTimeReadable), so a pid it cannot
	// read is not a process of this user. false = nothing is concluded from
	// an unreadable creation time.
	CreateTimeReadable bool
	// Repair: the `repair` command. A run that finds no new commits goes on
	// anyway, with the repair wording, and asks the usual Y.
	Repair bool

	// CompactAskTimeoutS overrides how long the compaction question waits
	// (0 = compactAskTimeoutS; tests only).
	CompactAskTimeoutS int

	Title       string // header / console title
	Mode        Mode
	TimingsPath string // <home>/logs/safe-update-timings.json
	LogPath     string // shown in the summary's Log row
}

// Marker is the `.hermes-update-in-progress` file (`<pid>\n<epoch>\n`).
type Marker interface {
	// Holder returns the pid of a live process holding the marker; stale is
	// true when a marker exists but its owner is dead or unreadable.
	Holder() (pid int, stale bool)
	// Claim writes our pid and the current time.
	Claim() error
	// Refresh rewrites the timestamp while the marker is still ours.
	Refresh() error
	// Release deletes the marker only if it is ours.
	Release() (released bool, err error)
}

// RunLock is Safe Update's run lock, `.hermes-safe-update-run` in the Hermes
// home (hermes.RunLock): one live run at a time, and a trace for the next run
// of what a killed one still owed.
type RunLock interface {
	// State reads the lock: whether there is one, whether its process lives,
	// and what it says (kind, gateways stopped, desktop due).
	State() hermes.RunLockState
	// Claim creates the lock (kind is hermes.RunKind*; desktop: the desktop
	// app ran and is to be reopened). hermes.ErrRunLockHeld = a live run has
	// it; hermes.ErrRunLockUnusable = it could not be created or a dead lock
	// could not be replaced. A dead lock that was replaced is returned, and
	// what it still owed is carried into the new one.
	Claim(kind string, desktop bool) (replaced *hermes.RunLockInfo, err error)
	// Path is the lock file (for messages).
	Path() string
	// SetGateways records how many gateway processes this run stops.
	SetGateways(n int) error
	// Release deletes the lock if it is ours.
	Release() (released bool, err error)
	// Remove deletes a lock whose process is gone.
	Remove() error
}

// Facts collect what a run learned; stages fill them, the summary reads them.
type Facts struct {
	Install     hermes.Install
	HeadFull    string
	HeadAfter   string // full HEAD read after the update (verify); "" = unknown
	Check       hermes.UpdateCheck
	Procs       map[string]int // class -> count (desktop, gateway, backend, kernel)
	Gate        hermes.GateResult
	GateInfo    string
	GateStopped bool
	// GateStopFailed: a stop for the compaction or the offline hooks failed
	// this run (the gateway was started again); the other does not retry.
	GateStopFailed bool
	// GateDown: after Hermes was closed, the gateway was verified down (a
	// stop by this run that worked, or no gateway running); see dbQuiet.
	GateDown bool
	GateLine string
	// GatewaysStopped is how many gateway processes ran when Safe Update
	// stopped them (compaction, offline hooks). The card names it when fewer
	// run again: a restart that brings back one gateway does not bring back
	// the gateways of the other profiles on every OS.
	GatewaysStopped int
	// GatewayMidHook: the check after the offline hooks found a gateway
	// running (one Safe Update did not start: it had stopped them).
	GatewayMidHook bool
	// OfflineProblems are the reasons an offline stage did not do its job
	// (a hook skipped, failed or timed out; no copy; a holder). A maintain run
	// ends with exit 1 when there are any; an update only shows the rows.
	OfflineProblems []string
	// OfflineCopies are the verified copies made right before the offline
	// hooks (statedb.backup on): the rollback point of what a hook changes.
	OfflineCopies []CopyResult
	// MaintainProblems are the reasons a maintain run needs attention that
	// are not about a hook (the gateway did not come back, a compaction
	// failed).
	MaintainProblems []string
	DesktopWas       bool // desktop was running before close (relaunch only then)
	Versions         [2]string
	VersionBefore    string // `hermes --version` read in pre-flight (settings backup manifest)
	TargetLine       string // "Target: vX.Y.Z OK|NOT REACHABLE|ROLLBACK ONLY (...)" when update.target / --target is set
	// TargetStop: the re-check right before `hermes update` found the pin no
	// longer reachable, or got no answer (why); the update was not run.
	TargetStop string
	// TargetUnchecked: that re-check gave no answer (it failed or named no
	// release), so TargetStop says nothing about the pin itself.
	TargetUnchecked bool
	// TargetAfter / TargetOvershoot: the installed release after the update
	// compared with the pin (TargetOvershoot = the newer version installed).
	TargetAfter     string
	TargetOvershoot string
	TargetMissed    bool // after the update the pin is not confirmed installed
	Estimate        time.Duration
	TClose          time.Time
	TReopen         time.Time
	UpdateRC        int
	UpdateOutput    string
	Verified        bool // never flipped by later stages (rule 8)
	VerifyLine      string
	// NotApplied is Hermes' own "changed nothing" reason for an exit 1 of
	// `hermes update` (hermes.NotAppliedNote); "" otherwise.
	NotApplied string
	Settings   *settings.Report
	GC         *gc.Result
	GCLocked   []hermes.GCLocked // old sets `hermes update` could not remove (file in use)
	CUA        *cua.Result
	HookRows   []ui.Row
	Warnings   int

	HeadShort   string
	DiskLow     bool
	GateProbed  bool
	Busy        []hermes.Session
	Closed      bool // the close stage stopped the desktop (relaunch is due if DesktopWas)
	Relaunched  bool
	GCPreview   *gc.Result
	CUAStatus   *cua.Status
	MirrorState *mirror.Status
	// What the pre-flight seed learned about the mirror, so the summary can
	// say how fresh the source was when the update started: it was fetched
	// from GitHub during this run, or already matched GitHub's tip.
	MirrorRefreshed bool
	MirrorCurrent   bool
	CheckedAt       time.Time // when the pre-flight check finished

	// NotReopened is why a relaunch that was tried did not bring the app up
	// (summary row "Hermes app").
	NotReopened string

	// Pre-flight saw whether a gateway was running before the update. Only
	// then does verify require (and restart) one afterwards; an unknown
	// state keeps the old "must run" behaviour.
	GatewayKnown  bool
	GatewayBefore bool

	// Channel is how this run picked its Hermes update channel and what
	// Hermes said about it (see ChannelFacts).
	Channel ChannelFacts

	// UpdateStarted: `hermes update` was started by this run (the gateway
	// guards of the abort paths only apply after that).
	UpdateStarted bool
	// GW is what the verify and abort paths learned about the gateway (see
	// GatewayFacts).
	GW GatewayFacts
	// Launcher is what the post-update launcher check found (see
	// LauncherFacts).
	Launcher LauncherFacts

	// Previous is the update before this run when it stopped before it
	// finished (nil: it finished, or nothing could be found out).
	Previous *hermes.PreviousUpdate
	// PreviousTried: an earlier run of Safe Update already set out to finish
	// that same update (logFinishing) and it is still unfinished.
	PreviousTried bool
	// OnceUnknown: Safe Update's own log could not be read, so whether an
	// earlier run already tried to finish the update is not known. A run that
	// asks nobody then does not try (it fails toward not closing Hermes).
	OnceUnknown bool
	// FinishSkipped is why a run that asks nobody did not finish the
	// unfinished update ("" = it did not skip); the summary card says so.
	FinishSkipped string
	// NothingNew: the update check found no new commits and the run went on
	// anyway (an unfinished update to finish, or a repair; in check mode: the
	// row only). Again says why an update run goes on.
	NothingNew bool
	Again      Again
	// Hold is set when the run ended by waiting for stable (the release is
	// not newer than this build and update.older_release is wait).
	Hold *Hold
	// HermesHeld is set when `hermes update` itself held this build (its
	// own "Holding at this build" wording) and HEAD did not move: Hermes
	// ran its "already up to date" tail on the same code and did not update.
	HermesHeld *hermes.ApplyHold
	// CatalogNotices are the end-of-update "N plugin update(s) from the new
	// catalog" lines of `hermes update` (Hermes v0.23.0), one per profile.
	CatalogNotices []hermes.CatalogNotice
	// SD is the session-database stage (statedb.go).
	SD StateDBFacts
	// Confirmed: the user already said yes (R on the up-to-date screen), so
	// the Y prompt is not asked a second time.
	Confirmed bool

	// DesktopNotVerified: the desktop app verify ran and failed.
	DesktopNotVerified bool

	// ExtraRows are the card rows of the extras stage (plugins, skills,
	// tools, stale stable).
	ExtraRows []ui.Row
	// ExtrasRan: the stage ran in this run.
	ExtrasRan bool
	// PluginUpdateRan: `hermes plugins update` was started in this run, so
	// the plugin snapshot of the pre-flight is stale.
	PluginUpdateRan bool
	// PluginsBefore is plugins.enabled, plugins.disabled and memory.provider
	// as the pre-flight read them, before anything was closed (nil: not read).
	// The guard compares it with the state after the Hermes update.
	PluginsBefore *extras.State
}

// Again says why an update run goes on although no commit is waiting.
type Again string

const (
	AgainNone   Again = ""       // there are new commits (or --force)
	AgainFinish Again = "finish" // the last update did not finish: finish it
	AgainRepair Again = "repair" // repair this install (R, or the repair command)
)

// ChannelFacts records the release-channel side of a run. Filled by the
// remote stage (Plan, Check) and the update stage (Applied).
type ChannelFacts struct {
	// Plan is the decision: configured mode, Hermes capabilities, Hermes' own
	// channel (Plan.Resolved: record | default | unknown | check), whether
	// this is a release channel (Plan.Release), the channel acted on
	// (Plan.Effective, "" if still unknown) and the exact argv of the update
	// (Plan.UpdateArgv) and of the check. Zero before the remote stage.
	Plan hermes.Plan
	// Check is the parsed `hermes update --check` of a release channel
	// (verdict, release label "stable v0.22.1", version, sha12, reason).
	// Zero on the main path.
	Check hermes.ChannelCheck
	// Applied is what the output of `hermes update` said about the channel and
	// the release it switched to. Authoritative for the Channel row.
	Applied hermes.UpdateRelease
}

// Name is the channel the run acted on, by decreasing authority: the update
// output, the check line, the plan; "" when none of them knows.
func (c ChannelFacts) Name() string {
	for _, s := range []string{c.Applied.Channel, c.Check.Channel, c.Plan.Effective, c.Plan.Resolved.Channel} {
		if s != "" {
			return s
		}
	}
	return ""
}

// Run is the state of one invocation shared by its stages.
type Run struct {
	Deps
	Facts Facts
	Est   *timings.Estimator
	runState

	started      time.Time
	early        chan earlyResult // process list + gate probe, run beside the update check
	claimed      bool
	stopRefresh  func()
	finalized    bool
	timingsSaved bool
	// lockProbedAt is when the checkout lock was last probed with an answer
	// (zero: never). The close stage re-probes when it is old.
	lockProbedAt time.Time
	// arm64Done: the ARM64 toolchain check has been decided for this run.
	// arm64Rep is the probe it rests on (nil: not probed yet).
	arm64Done bool
	arm64Rep  *hermes.ARM64Report
	// lockNotProbedLogged: the "checkout lock: not probed" line was written.
	lockNotProbedLogged bool
	// extrasDone: the extras stage has run (or was decided against) in this run.
	extrasDone bool
	// guardDone: the plugin guard has looked at the Hermes update of this run.
	guardDone bool
	// pluginsRefreshed: the plugin snapshot was retaken before the update.
	pluginsRefreshed bool
	// extrasAbsent: one extras question timed out with no key at all, so
	// nobody is at the console; the other questions are not asked.
	extrasAbsent bool
	// noticeFolded: the catalog notice of `hermes update` was put into a
	// Plugins row (so the summary does not add a second one).
	noticeFolded bool
	// pluginsCurrent are the plugins this run's live plugin check found
	// current (or found already current when updating); nil = no check ran.
	// pluginsSeen are all the names that check listed; pluginsUpdated the
	// ones Safe Update updated cleanly. The catalog notice of `hermes update`
	// compares with the catalog copy in Hermes' checkout, which can pin an
	// older commit than the one installed, so a name it lists that is current
	// or updated needs nothing.
	pluginsCurrent, pluginsSeen, pluginsUpdated map[string]bool
	// pluginsOff are the plugins Hermes counts as not enabled (latest check).
	pluginsOff map[string]bool
	// otherOff are, per other profile named in the notice, the plugins Hermes
	// reports as not enabled there (askOtherProfiles).
	otherOff map[string]map[string]bool
	// pluginsRow is the index+1 of the Plugins row the plugin check added
	// (0 = none); a notice read later in the run is appended to it.
	pluginsRow int
	// toMaintain: the R/M question of the up-to-date screen was answered M;
	// Execute swaps the rest of the stage list for the maintain flow.
	toMaintain bool
	// holderChecks: how many times the offline holder check ran (tests).
	holderChecks int
	// optimizeHelpKnown, optimizeHelpOK: the `sessions optimize-storage --help`
	// probe was run (and whether the command exists).
	optimizeHelpKnown, optimizeHelpOK bool
	// lockHeld: this run holds the run lock (released last in finally).
	lockHeld bool
	// owedGateways, owedDesktop: what an earlier run that died owed (the
	// gateway processes it had stopped, the desktop app it had closed) and
	// that has not been put back yet. This run treats them as running before
	// it started, so its own end-of-run steps put them back; the dead lock
	// stays until this run claims its own (which carries the debt over).
	owedGateways int
	owedDesktop  bool
	// deadHandled: the pre-flight dealt with a dead run lock (what it left
	// owed is in owedGateways/owedDesktop; the lock's own numbers are stale).
	deadHandled bool
	// deadID: which dead lock the pre-flight handled (pid, start, creation
	// time). Its account applies at the claim only when the claim replaced
	// that same lock; a different dead lock (a second run that died after the
	// pre-flight) brings its own debt.
	deadID lockID
	// holdersClean: a holder check of this run found nothing unknown holding
	// state.db, so the hook of an earlier killed run is not writing: a debt
	// no longer holds back a start.
	holdersClean bool
}

// Stage is one step of the flow. Key matches a timings.Step key (the footer
// advances on it); Run returns nil to continue, an apperr sentinel to stop
// with that exit code. Skip, when set, is evaluated first.
type Stage struct {
	Key  string
	Run  func(ctx context.Context, r *Run) error
	Skip func(r *Run) bool
}

// Estimate is the stage's current time estimate.
func (s Stage) Estimate(r *Run) time.Duration {
	if r == nil || r.Est == nil {
		return 0
	}
	return r.Est.Estimate(s.Key)
}

// HookRunner runs the user's hooks for one point of the flow. A hook's
// failure or timeout is a WARN row; it never changes the verified result.
type HookRunner interface {
	// Run runs every hook of that point in file order. After each hook,
	// each (when not nil) is called with its outcome; false = start no
	// further hook (the caller found a reason, e.g. a process that now holds
	// state.db).
	Run(ctx context.Context, when config.HookWhen, env map[string]string, each func(HookOutcome) bool) []HookOutcome
}

// HookOutcome is one hook's result.
type HookOutcome struct {
	Name     string
	ExitCode int
	TimedOut bool
	LastLine string // summary row value
	Tail     string // end of the output (log only, for a failed or timed-out hook)
	Took     time.Duration
}

// Mode selects the flow.
type Mode int

const (
	ModeUpdate Mode = iota
	ModeCheck
	// ModeMaintain is the `maintain` command: close Hermes, run the offline
	// hooks (and the compaction, when asked), reopen. No update check, no
	// `hermes update`, no marker (see Flow).
	ModeMaintain
)

// ReceiptSource says whether the newest update receipt of Hermes records an
// update that stopped before it finished (hermes.ReceiptReader).
type ReceiptSource interface {
	Unfinished() (*hermes.PreviousUpdate, error)
	// NewestFinished is when the newest update that ran to its end began
	// (zero: none is known).
	NewestFinished() (time.Time, error)
}
