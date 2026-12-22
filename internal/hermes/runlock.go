package hermes

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cloudn8ive/hermes-safe-update/internal/fsx"
	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
)

// Kinds of run that hold the run lock.
const (
	RunKindRun      = "run"      // an update
	RunKindRepair   = "repair"   // an update that repairs or finishes one
	RunKindMaintain = "maintain" // maintenance without an update
)

// ErrRunLockHeld: a live Safe Update run holds the lock.
var ErrRunLockHeld = errors.New("another Safe Update run holds the run lock")

// ErrRunLockUnusable: the lock could not be claimed or a dead one could not
// be replaced. The run stops (nothing is closed): without the lock a second
// run or a watchdog would not know this one is going.
var ErrRunLockUnusable = errors.New("the run lock cannot be used")

const (
	// runLockFreshAge: a lock file that is empty or cannot be read, and was
	// written less than this long ago, counts as held (its writer may be in
	// the middle of writing it).
	runLockFreshAge = 5 * time.Second
	// runLockBootSlackS: a lock without a ct: line, started more than this
	// before the last boot, is dead (the boot time is read to the second).
	runLockBootSlackS = 2
	maxLockPid        = math.MaxUint32
	// runLockStrayAge: a leftover temporary or moved-away lock file older
	// than this is deleted at the next claim.
	runLockStrayAge = time.Hour
)

// RunLockInfo is what the lock file says. The body is plain lines:
//
//	<pid>                                          1..4294967295, digits only
//	<started, unix seconds>
//	ct:<creation time of the pid, 3 decimals>     (only when it could be read;
//	                                               digits and one dot, nothing else)
//	kind:run|repair|maintain
//	gateways:<gateway processes Safe Update stopped>
//	desktop:<1 when the desktop app ran and is to be reopened>
//	debtsince:<unix seconds when the oldest debt in it began>   (optional; only
//	                                               while it carries a debt)
//
// Pid 0 means the first line is not a valid pid; Malformed is set then and
// when a ct: line is not a plain finite number. A malformed lock is dead.
// The gateway watchdog (gateway_watchdog.py) reads the same rules; both test
// suites read testdata/runlock_vectors.json.
type RunLockInfo struct {
	Pid      int
	Started  int64
	CT       *float64
	Kind     string
	Gateways int
	Desktop  bool
	// DebtSince: unix seconds when the debt (gateways, desktop) began; 0 =
	// unknown (then Started is the age). Carried over by Claim.
	DebtSince int64
	Malformed bool
}

// RunLockState is the lock as found: Exists says a file is there, Live that
// the process named in it still runs (the same incarnation). Why says, in
// words, why a lock counts as live or as dead.
type RunLockState struct {
	Exists bool
	Live   bool
	Info   RunLockInfo // zero Pid: the file could not be read or names no valid pid
	Why    string
	Path   string

	raw []byte // the bytes the verdict was made from
}

// RunLock is Safe Update's run lock (RunLockFile). One run holds it; another
// run sees it live and stops. A lock whose process is gone tells the next
// run what the dead one still owed (the gateways and the desktop app).
//
// Publishing is atomic: the body is written to a temporary file in the same
// folder and hard-linked to the lock name (fails when the name exists), so
// the lock is never visible empty and two runs cannot both create it. A
// dead lock is replaced by holding it (see lockMover), checking that it is
// still what was judged dead and only then renaming it away; a live lock that
// replaced it meanwhile is never moved. (A plain os.Rename is not enough on
// Windows: MoveFileExW opens the name and renames by handle, so two racers
// could both "succeed", the second moving the first one's moved copy.)
// A failure to claim or to replace is an error, never a warning: the run
// stops.
type RunLock struct {
	Home  string
	Pid   int // our pid
	Procs platform.Procs
	Now   func() time.Time
	// Created reads a process's creation time (platform.ProcessCreated). It
	// is wired only where creation times are readable
	// (platform.CreateTimeReadable). There, a process that Alive reports but
	// whose creation time cannot be read is one this user's account cannot
	// open (another account, a system service): not a Safe Update run of this
	// user, so its lock is dead. nil = creation times are not readable here
	// (or unknown): a live pid then counts as the holder, and only the pid, a
	// recorded boot time and the lock's age decide.
	Created func(pid int) (time.Time, bool)
	// Boot is when the system last started (platform.BootTime). A lock
	// without a ct: line that started before it is dead. nil or ok=false =
	// not used.
	Boot func() (time.Time, bool)

	link     func(oldname, newname string) error // test seam; os.Link
	readFile func(name string) ([]byte, error)   // test seam; os.ReadFile
	remove   func(name string) error             // test seam; os.Remove
}

func (l *RunLock) path() string { return joinPath(l.Home, RunLockFile) }

// Path is the lock file (for messages).
func (l *RunLock) Path() string { return l.path() }

func (l *RunLock) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

func asciiDigits(s string, minLen, maxLen int) (uint64, bool) {
	if len(s) < minLen || len(s) > maxLen {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseUint(s, 10, 64)
	return n, err == nil
}

// parseCT: ASCII digits, optionally one dot and more digits; nothing else
// (no sign, exponent, NaN, Inf, underscore, hex).
func parseCT(s string) (float64, bool) {
	if len(s) == 0 || len(s) > 20 {
		return 0, false
	}
	dots := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= '0' && c <= '9':
		case c == '.' && dots == 0 && i > 0 && i < len(s)-1:
			dots++
		default:
			return 0, false
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// ParseRunLock reads the lock body (BOM, CRLF and unknown lines are
// tolerated; see RunLockInfo for what is malformed). Exported for the
// shared test vectors.
func ParseRunLock(b []byte) RunLockInfo { return parseRunLock(b) }

func parseRunLock(b []byte) RunLockInfo {
	var info RunLockInfo
	lines := strings.Split(strings.TrimPrefix(string(b), "\ufeff"), "\n")
	for i, raw := range lines {
		line := strings.Trim(strings.TrimSuffix(raw, "\r"), " \t")
		switch {
		case i == 0:
			tok := line
			if k := strings.IndexAny(line, " \t"); k >= 0 {
				tok = line[:k]
			}
			if n, ok := asciiDigits(tok, 1, 10); ok && n >= 1 && n <= maxLockPid {
				info.Pid = int(n)
			}
		case i == 1:
			if n, ok := asciiDigits(line, 1, 12); ok {
				info.Started = int64(n)
			}
		case strings.HasPrefix(line, "ct:"):
			if v, ok := parseCT(strings.Trim(strings.TrimPrefix(line, "ct:"), " \t")); ok {
				info.CT = &v
			} else {
				info.CT, info.Malformed = nil, true
			}
		case strings.HasPrefix(line, "kind:"):
			info.Kind = strings.Trim(strings.TrimPrefix(line, "kind:"), " \t")
		case strings.HasPrefix(line, "gateways:"):
			if n, ok := asciiDigits(strings.Trim(strings.TrimPrefix(line, "gateways:"), " \t"), 1, 6); ok {
				info.Gateways = int(n)
			}
		case strings.HasPrefix(line, "desktop:"):
			info.Desktop = strings.Trim(strings.TrimPrefix(line, "desktop:"), " \t") == "1"
		case strings.HasPrefix(line, "debtsince:"):
			if n, ok := asciiDigits(strings.Trim(strings.TrimPrefix(line, "debtsince:"), " \t"), 1, 12); ok {
				info.DebtSince = int64(n)
			}
		}
	}
	if info.Pid == 0 {
		info.Malformed = true
	}
	return info
}

func (l *RunLock) body(info RunLockInfo) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "%d\n%d\n", info.Pid, info.Started)
	if info.CT != nil {
		fmt.Fprintf(&b, "ct:%.3f\n", *info.CT)
	}
	d := 0
	if info.Desktop {
		d = 1
	}
	fmt.Fprintf(&b, "kind:%s\ngateways:%d\ndesktop:%d\n", info.Kind, info.Gateways, d)
	if info.DebtSince > 0 && (info.Gateways > 0 || info.Desktop) {
		fmt.Fprintf(&b, "debtsince:%d\n", info.DebtSince)
	}
	return []byte(b.String())
}

// ownCT is our creation time in the lock's text form (see Marker.ownCT).
func (l *RunLock) ownCT() *float64 {
	if l.Created == nil {
		return nil
	}
	t, ok := l.Created(l.Pid)
	if !ok || t.IsZero() {
		return nil
	}
	ms := (t.UnixNano() + 500_000) / 1_000_000
	v, _ := strconv.ParseFloat(fmt.Sprintf("%d.%03d", ms/1000, ms%1000), 64)
	return &v
}

// judge says whether the process named in a valid lock still runs, and why.
//
//	pid gone                                       dead
//	creation time of the pid unreadable            dead (Created wired, i.e.
//	    only where creation times are readable): a run under this user's
//	    account, elevated or not, can be opened, so a pid that cannot be
//	    opened is another account's or a service's process, not that run
//	    (what stays undetected: a Safe Update run under another account)
//	creation time differs from ct: by more than    dead (the pid was reused)
//	    MarkerCreateTimeToleranceS
//	no ct: line, and started before the last boot  dead (nothing survives it)
//	    -- not with a ct: line, which already proves the same process; the
//	    kernel's boot time moves with a forward clock step, the lock's
//	    started does not
//	otherwise                                      live
func (l *RunLock) judge(info RunLockInfo) (bool, string) {
	if info.Malformed || info.Pid <= 0 {
		return false, "the lock file is malformed"
	}
	if l.Procs == nil || !l.Procs.Alive(info.Pid) {
		return false, fmt.Sprintf("its process (pid %d) is gone", info.Pid)
	}
	if l.Created != nil {
		actual, ok := l.Created(info.Pid)
		if !ok || actual.IsZero() {
			return false, fmt.Sprintf("pid %d cannot be opened by this user, so it is not a Safe Update run (the pid was reused)", info.Pid)
		}
		if info.CT != nil && math.Abs(float64(actual.UnixNano())/1e9-*info.CT) > MarkerCreateTimeToleranceS {
			return false, fmt.Sprintf("pid %d belongs to another process now (its creation time differs)", info.Pid)
		}
	}
	if l.Boot != nil && info.CT == nil && info.Started > 0 {
		if boot, ok := l.Boot(); ok && info.Started+runLockBootSlackS < boot.Unix() {
			return false, "it was started before the last boot of this computer"
		}
	}
	return true, fmt.Sprintf("pid %d is a running Safe Update", info.Pid)
}

// fresh: the file was written less than runLockFreshAge ago (real clock: it
// is compared with the file system's own modification time).
func (l *RunLock) fresh() bool {
	fi, err := os.Stat(l.path())
	if err != nil {
		return true
	}
	// A modification time in the future (a clock set back, a network home
	// with a skewed clock) is not "just written": it counts as old.
	age := time.Since(fi.ModTime())
	return age >= 0 && age < runLockFreshAge
}

// State reads the lock.
//
//	no file                                  no lock
//	unreadable, or empty (nothing but white space), and fresh    held
//	unreadable or empty, older                                   dead
//	a malformed body (see RunLockInfo)                           dead
//	a valid body: see judge; our own pid is never "another run" dead
func (l *RunLock) State() RunLockState {
	st := RunLockState{Path: l.path()}
	b, err := os.ReadFile(l.path())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return st
		}
		st.Exists = true
		if l.fresh() {
			st.Live, st.Why = true, fmt.Sprintf("the lock file cannot be read (%v) and was written just now", err)
		} else {
			st.Why = fmt.Sprintf("the lock file cannot be read (%v) and is not new", err)
		}
		return st
	}
	st.Exists, st.raw = true, b
	if len(bytes.TrimSpace(bytes.TrimPrefix(b, []byte("\ufeff")))) == 0 {
		if l.fresh() {
			st.Live, st.Why = true, "the lock file is empty and was written just now (its run may be writing it)"
		} else {
			st.Why = "the lock file is empty"
		}
		return st
	}
	st.Info = parseRunLock(b)
	if st.Info.Pid > 0 && st.Info.Pid == l.Pid {
		st.Why = "the lock names this run itself"
		return st
	}
	st.Live, st.Why = l.judge(st.Info)
	return st
}

// Claim publishes the lock. A lock whose process is gone is replaced (and
// returned, so the run can take over what it still owed: the replaced lock's
// gateways and desktop are carried into the new one); a live one is
// ErrRunLockHeld. Any other failure is ErrRunLockUnusable. desktop says
// whether the desktop app ran and is to be reopened. When the claim fails
// after a dead lock with a debt was taken away, the debt is handed back (see
// handBack): a failed claim never deletes it.
func (l *RunLock) Claim(kind string, desktop bool) (*RunLockInfo, error) {
	info := RunLockInfo{Pid: l.Pid, Started: l.now().Unix(), CT: l.ownCT(), Kind: kind, Desktop: desktop}
	l.sweepStray()
	var replaced *RunLockInfo
	fail := func(err error) (*RunLockInfo, error) {
		l.handBack(replaced)
		return nil, err
	}
	for attempt := 0; attempt < 5; attempt++ {
		err := l.publish(l.body(info))
		if err == nil {
			return replaced, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return fail(fmt.Errorf("%w: create %q: %v", ErrRunLockUnusable, l.path(), err))
		}
		st := l.State()
		if !st.Exists {
			continue // it went away between the two looks: try again
		}
		if st.Live {
			return fail(l.heldError(st))
		}
		taken, terr := l.takeDead(st)
		if terr != nil {
			return fail(terr)
		}
		if taken && (st.Info.Pid > 0 || st.Info.Gateways > 0 || st.Info.Desktop) {
			dead := st.Info
			replaced = &dead
			info.Gateways = max(info.Gateways, dead.Gateways)
			info.Desktop = info.Desktop || dead.Desktop
			if dead.Gateways > 0 || dead.Desktop {
				info.DebtSince = dead.DebtAge()
			}
		}
	}
	return fail(fmt.Errorf("%w: %q keeps changing", ErrRunLockUnusable, l.path()))
}

// DebtAge is when the debt in this lock began (DebtSince, else Started).
func (i RunLockInfo) DebtAge() int64 {
	if i.DebtSince > 0 {
		return i.DebtSince
	}
	return i.Started
}

// handBack: the claim failed after it took a dead lock with a debt away.
// Where no lock is there now the dead lock is written back as it was; where
// another run's lock is there (it published in the gap) the debt is added to
// that lock, so a run that sees it still finds what the dead one owed.
// Best effort: nothing more can be done about a failure here.
func (l *RunLock) handBack(dead *RunLockInfo) {
	if dead == nil || (dead.Gateways == 0 && !dead.Desktop) {
		return
	}
	b, err := os.ReadFile(l.path())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			_ = l.publish(l.body(*dead))
		}
		return
	}
	cur := parseRunLock(b)
	if cur.Malformed || cur.Pid == l.Pid {
		return
	}
	cur.Gateways = max(cur.Gateways, dead.Gateways)
	cur.Desktop = cur.Desktop || dead.Desktop
	cur.DebtSince = dead.DebtAge()
	_ = fsx.WriteFileAtomic(l.path(), l.body(cur), 0o644)
}

// sweepStray deletes what a killed claim, a moved-away lock or a virus
// scanner left beside the lock (<lock>.*.tmp, <lock>.dead.*, the temporary
// file of an atomic rewrite) when it is older than runLockStrayAge.
func (l *RunLock) sweepStray() {
	dir, base := filepath.Dir(l.path()), filepath.Base(l.path())
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		n := e.Name()
		stray := (strings.HasPrefix(n, base+".") && (strings.HasSuffix(n, ".tmp") || strings.HasPrefix(n, base+".dead."))) ||
			strings.HasPrefix(n, "."+base+".tmp-")
		if !stray || e.IsDir() {
			continue
		}
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > runLockStrayAge {
			_ = os.Remove(filepath.Join(dir, n))
		}
	}
}

func (l *RunLock) heldError(st RunLockState) error {
	if st.Info.Pid > 0 {
		return fmt.Errorf("%w (pid %d)", ErrRunLockHeld, st.Info.Pid)
	}
	return fmt.Errorf("%w (%s)", ErrRunLockHeld, st.Why)
}

var tmpSeq atomic.Uint64

// uniq is a name part no other run and no other call uses.
func (l *RunLock) uniq() string {
	return fmt.Sprintf("%d.%d.%d", l.Pid, time.Now().UnixNano(), tmpSeq.Add(1))
}

// publish makes the lock appear with its whole body, or not at all: write a
// temporary file, hard-link it to the lock name (an error that is
// fs.ErrExist when the name is taken), remove the temporary name. A file
// system without hard links gets the plain exclusive create instead, where
// the lock can be seen empty for a moment (State holds a fresh empty lock).
func (l *RunLock) publish(body []byte) error {
	tmp := l.path() + "." + l.uniq() + ".tmp"
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return err
	}
	defer os.Remove(tmp)
	link := l.link
	if link == nil {
		link = os.Link
	}
	err := link(tmp, l.path())
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	// no hard links here (or the link was refused): create exclusively
	f, ferr := os.OpenFile(l.path(), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if ferr != nil {
		return ferr
	}
	_, werr := f.Write(body)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(l.path())
		return werr
	}
	return nil
}

// lockMover holds the lock file while takeDead reads it and moves it away
// (runlock_move_*.go). On Windows nothing can rename, delete or replace the
// file while it is held, so what is moved is what was read (exact).
type lockMover interface {
	content() ([]byte, error)
	// moveTo renames the held file to dst. exact: the file now at dst is
	// the one content read.
	moveTo(dst string) (exact bool, err error)
	close()
}

// isJudged says whether b is the lock that st judged dead: the same bytes,
// or, when it was not read when it was judged (so there is nothing to
// compare with), what b says is dead too. Empty is what the empty-and-old
// verdict would have said; a valid lock must be dead.
func (l *RunLock) isJudged(st RunLockState, b []byte) bool {
	if bytes.Equal(b, st.raw) {
		return true
	}
	if st.raw != nil {
		return false
	}
	if len(bytes.TrimSpace(bytes.TrimPrefix(b, []byte("\ufeff")))) == 0 {
		return true
	}
	if info := parseRunLock(b); info.Pid != l.Pid {
		live, _ := l.judge(info)
		return !live
	}
	return false
}

// takeDead moves the dead lock out of the way, but only the file that was
// judged dead. The lock is opened for the move first (see lockMover) and
// read through that handle: if another run replaced it in between, that
// run's lock is left where it is and never moved (moving a live lock away,
// even to put it back, leaves the name empty, and a third run could publish
// in that gap). Sharing violations while another claimer or a scanner holds
// the file are retried. Where the move is not exact (not Windows: the file
// can change between the read and the rename), what was moved is compared
// again and anything but the judged dead lock is put back, as is a moved
// file that cannot be read. taken says the judged lock is gone now. An error
// (ErrRunLockUnusable) says what to do by hand.
func (l *RunLock) takeDead(st RunLockState) (taken bool, err error) {
	dst := l.path() + ".dead." + l.uniq()
	cantReplace := func(e error) error {
		return fmt.Errorf("%w: the dead run lock %q cannot be replaced (%v); delete that file by hand and run again", ErrRunLockUnusable, l.path(), e)
	}
	var m lockMover
	if oerr := fsx.Retry(func() (e error) { m, e = openLockForMove(l.path()); return }); oerr != nil {
		if errors.Is(oerr, fs.ErrNotExist) {
			return false, nil // somebody else removed it first
		}
		return false, cantReplace(oerr)
	}
	before, cerr := m.content()
	if cerr == nil && !l.isJudged(st, before) {
		m.close()
		return false, nil // another run's lock is there now: leave it alone
	}
	exact, merr := m.moveTo(dst)
	m.close()
	if merr != nil {
		if errors.Is(merr, fs.ErrNotExist) {
			return false, nil
		}
		return false, cantReplace(merr)
	}
	exact = exact && cerr == nil
	got, rerr := l.read(dst)
	if rerr != nil {
		if exact && errors.Is(rerr, fs.ErrNotExist) {
			// what was moved is the judged dead lock, and its moved copy
			// is gone already (a stray sweep: an old dead lock keeps its
			// old modification time): nothing is left to take
			return true, nil
		}
		if perr := l.putBack(dst); perr != nil {
			return false, perr
		}
		return false, fmt.Errorf("%w: the dead run lock %q could not be read after it was moved (%v), so it was left where it was. Run again; if it keeps happening, delete that file by hand", ErrRunLockUnusable, l.path(), rerr)
	}
	same := l.isJudged(st, got)
	if exact && !bytes.Equal(got, before) {
		same = false // cannot happen while the file is held; be safe
	}
	if same {
		_ = l.rm(dst)
		return true, nil
	}
	// not what was judged: a run replaced the lock in between. Put it back.
	if perr := l.putBack(dst); perr != nil {
		return false, perr
	}
	return false, nil
}

// putBack links a moved-away lock back to the lock name and deletes the moved
// name; when the lock cannot be put back the error says what to do by hand.
func (l *RunLock) putBack(dst string) error {
	link := l.link
	if link == nil {
		link = os.Link
	}
	if lerr := link(dst, l.path()); lerr != nil {
		return fmt.Errorf("%w: the run lock %q changed while it was being replaced and could not be put back (%v); the moved copy is %q. Check that no Safe Update run is going, then delete both files", ErrRunLockUnusable, l.path(), lerr, dst)
	}
	_ = l.rm(dst)
	return nil
}

func (l *RunLock) read(name string) (b []byte, err error) {
	rd := l.readFile
	if rd == nil {
		rd = os.ReadFile
	}
	err = fsx.Retry(func() (e error) { b, e = rd(name); return })
	return b, err
}

func (l *RunLock) rm(name string) error {
	rm := l.remove
	if rm == nil {
		rm = os.Remove
	}
	return fsx.Retry(func() error { return rm(name) })
}

// SetGateways records how many gateway processes this run stops (written
// before the stop, so a run killed during it still says so). The number only
// grows: the gateways of a dead lock that this lock took over stay counted. A
// lock that is not ours is left alone.
func (l *RunLock) SetGateways(n int) error {
	b, err := os.ReadFile(l.path())
	if err != nil {
		return nil
	}
	info := parseRunLock(b)
	if info.Pid != l.Pid {
		return nil
	}
	info.Gateways = max(info.Gateways, n)
	return fsx.WriteFileAtomic(l.path(), l.body(info), 0o644)
}

// Release deletes the lock only if it is ours. A sharing violation (a
// watchdog or a virus scanner has the file open) is retried. A lock that still
// cannot be deleted is rewritten without a debt first: left as it is, it
// would read as this run's own gateways and desktop app still owed.
func (l *RunLock) Release() (bool, error) {
	b, err := l.read(l.path())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("release run lock %q: %w", l.path(), err)
	}
	info := parseRunLock(b)
	if info.Pid != l.Pid {
		return false, nil
	}
	if err := l.rm(l.path()); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		info.Gateways, info.Desktop, info.DebtSince = 0, false, 0
		_ = fsx.WriteFileAtomic(l.path(), l.body(info), 0o644)
		return false, fmt.Errorf("release run lock %q: %w", l.path(), err)
	}
	return true, nil
}

// Remove deletes a lock whose process is gone (after its leftovers were
// dealt with). A live lock is never removed; a dead one that cannot be
// removed is an error naming the file.
func (l *RunLock) Remove() error {
	st := l.State()
	if st.Live {
		return ErrRunLockHeld
	}
	if !st.Exists {
		return nil
	}
	_, err := l.takeDead(st)
	return err
}

// identityAlive (the update marker's test, not the run lock's: see
// RunLock.judge): pid is alive and, when a creation time was recorded and
// the process's can be read, it is the same incarnation (within Hermes'
// tolerance). A creation time that cannot be read proves nothing against
// the pid, so the process counts as the holder.
func identityAlive(procs platform.Procs, created func(int) (time.Time, bool), pid int, ct *float64) bool {
	if pid <= 0 || procs == nil || !procs.Alive(pid) {
		return false
	}
	if ct == nil || created == nil {
		return true
	}
	actual, ok := created(pid)
	if !ok || actual.IsZero() {
		return true
	}
	return math.Abs(float64(actual.UnixNano())/1e9-*ct) <= MarkerCreateTimeToleranceS
}
