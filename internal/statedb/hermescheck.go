package statedb

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cloudn8ive/hermes-safe-update/internal/execx"
)

// Hermes' own answer to "does compaction have work?" (Safe Update v0.10.0).
//
// The mirrored probe (CompactionWork) has to be re-read for every Hermes
// release. This asks Hermes' own SessionDB.fts_optimize_available() instead,
// with Hermes' own Python, so no list of versions is needed. Hermes' function
// answers False on a read-only handle and opening the file for writing may run
// migrations, so it is never asked about the live database or about Safe
// Update's verified copy: it is asked about a throwaway copy of that copy,
// which is deleted afterwards (also on failure and on timeout).

// HermesCheckTag prefixes the snippet's one result line (Hermes may print
// other things to stdout or stderr while it is imported).
const HermesCheckTag = "SAFE-UPDATE-FTS "

// DefaultHermesCheckTimeout is the hard limit for the snippet.
const DefaultHermesCheckTimeout = 120 * time.Second

// HermesCheckScript is run as
// `<hermes python> -I -B -c <script> <checkout> <database copy>` with
// HERMES_HOME pointing at an empty temp folder. It tries the Hermes 0.23.3+
// entry point (persistence_assembly.open_store_admin on a file) first and the
// older one (hermes_state.SessionDB) when that module does not exist. Nothing
// but the standard library and Hermes' own packages is used. One line is
// printed: HermesCheckTag + JSON.
const HermesCheckScript = `import json, os, sys
TAG = "` + HermesCheckTag + `"
def emit(d):
    sys.stdout.write(TAG + json.dumps(d) + "\n"); sys.stdout.flush()
def version(ck):
    try:
        with open(os.path.join(ck, "install-stamp.json"), encoding="utf-8-sig") as f:
            return str(json.load(f).get("baseVersion") or "")
    except Exception:
        return ""
def deps(ck):
    # Hermes' own packages (ruamel.yaml and more) live in the environment its
    # install selected, not in the base Python: select it the way Hermes does.
    # That lookup needs the real home; the home is swapped for the throwaway
    # one again before anything of Hermes' store code is imported.
    try:
        import ruamel.yaml
        return
    except ModuleNotFoundError:
        pass
    try:
        from pm.environments import activate_dependencies
    except ModuleNotFoundError:
        return
    from pathlib import Path
    tmp, real = os.environ.get("HERMES_HOME"), os.environ.get("SAFE_UPDATE_REAL_HOME")
    if real:
        os.environ["HERMES_HOME"] = real
    else:
        os.environ.pop("HERMES_HOME", None)
    try:
        activate_dependencies(Path(ck))
    finally:
        if tmp is None:
            os.environ.pop("HERMES_HOME", None)
        else:
            os.environ["HERMES_HOME"] = tmp
def run():
    ck, db = sys.argv[1], sys.argv[2]
    sys.path.insert(0, ck)
    from pathlib import Path
    p = Path(db)
    deps(ck)
    try:
        import persistence_assembly as pa
    except ModuleNotFoundError as e:
        if e.name != "persistence_assembly":
            raise
        pa = None
    if pa is not None:
        admin = pa.open_store_admin(p, read_only=False)
        if type(admin).__name__ == "AdminUnsupported":
            raise RuntimeError("this Hermes has no physical admin for the store")
        try:
            work = bool(admin.fts_optimize_available())
        finally:
            close = getattr(admin, "close", None)
            if close:
                close()
        return {"ok": True, "work": work, "hermes": version(ck), "api": "persistence_assembly.open_store_admin"}
    from hermes_state import SessionDB
    s = SessionDB(p, read_only=False)
    try:
        work = bool(s.fts_optimize_available())
    finally:
        s.close()
    return {"ok": True, "work": work, "hermes": version(ck), "api": "hermes_state.SessionDB"}
try:
    emit(run())
except BaseException as e:
    emit({"ok": False, "error": (type(e).__name__ + ": " + str(e))[:300]})
sys.stdout.flush()
os._exit(0)
`

// HermesCheckReq is one check of Hermes' own function on a copy of Source.
type HermesCheckReq struct {
	// Run starts the child (nil = execx.New()).
	Run execx.Runner
	// Python is Hermes' own interpreter; Checkout the Hermes checkout.
	Python, Checkout string
	// Source is Safe Update's verified copy. It is only read.
	Source string
	// Home is the real Hermes home. The snippet needs it only to find the
	// dependency environment of the install; "" = the platform default.
	Home string
	// ScratchRoot is where the throwaway folder is made (it holds the
	// database copy and the snippet's HERMES_HOME).
	ScratchRoot string
	// Free reports the free bytes of the volume holding a path; MinFree is
	// the space that must stay free after the throwaway copy.
	Free    func(path string) (uint64, error)
	MinFree uint64
	// KillTree stops the child and everything it started on a timeout.
	KillTree func(pid int) error
	// Timeout bounds the snippet (0 = DefaultHermesCheckTimeout).
	Timeout time.Duration
	// ArgsBeforeScript replaces the interpreter flags ("-I", "-B", "-c") that
	// come before the script; tests use it to run a stand-in interpreter.
	ArgsBeforeScript []string
}

// HermesCheck is Hermes' answer, or why there is none.
type HermesCheck struct {
	// Answered: Hermes answered; Work is then its fts_optimize_available().
	Answered bool
	Work     bool
	Hermes   string // Hermes version the snippet could read ("" = unknown)
	API      string // the entry point that answered
	Reason   string // why there is no answer (Answered false)
	Took     time.Duration
}

type hermesCheckJSON struct {
	OK     bool   `json:"ok"`
	Work   *bool  `json:"work"`
	Hermes string `json:"hermes"`
	API    string `json:"api"`
	Error  string `json:"error"`
}

// HermesOptimizeCheck asks Hermes' own fts_optimize_available() about a
// throwaway copy of req.Source. The source is never modified (its size and
// modification time are compared before and after; a change is a failure).
// Any failure (no Python, no disk, import error, exception, timeout, a result
// that is not exactly one JSON line) is Answered=false with the reason.
func HermesOptimizeCheck(ctx context.Context, req HermesCheckReq) (res HermesCheck) {
	start := time.Now()
	defer func() { res.Took = time.Since(start) }()
	fail := func(format string, a ...any) HermesCheck {
		return HermesCheck{Reason: fmt.Sprintf(format, a...)}
	}
	switch {
	case req.Python == "":
		return fail("Hermes' Python was not found")
	case req.Checkout == "":
		return fail("the Hermes checkout is not known")
	case req.Source == "":
		return fail("there is no verified copy to check")
	case req.ScratchRoot == "":
		return fail("no scratch folder")
	case req.Free == nil:
		return fail("no free-space function")
	}
	before, err := os.Stat(req.Source)
	if err != nil {
		return fail("the verified copy cannot be read: %v", err)
	}
	if err := os.MkdirAll(req.ScratchRoot, 0o755); err != nil {
		return fail("cannot create %s: %v", req.ScratchRoot, err)
	}
	free, err := req.Free(req.ScratchRoot)
	if err != nil {
		return fail("free disk space could not be read (%v)", err)
	}
	need := uint64(before.Size()) + uint64(WALAllowance)
	if free < need || free-need < req.MinFree {
		return fail("only %s free; a throwaway copy needs about %s (file and an allowance) and %s must stay free",
			FormatSize(int64(free)), FormatSize(int64(need)), FormatSize(int64(req.MinFree)))
	}
	dir, err := os.MkdirTemp(req.ScratchRoot, "safe-update-fts-")
	if err != nil {
		return fail("cannot create a throwaway folder: %v", err)
	}
	defer removeAll(dir)
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		return fail("cannot create a throwaway home: %v", err)
	}
	dbCopy := filepath.Join(dir, "state.db")
	if err := copyFile(ctx, req.Source, dbCopy); err != nil {
		return fail("the throwaway copy failed: %v", err)
	}

	run := req.Run
	if run == nil {
		run = execx.New()
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = DefaultHermesCheckTimeout
	}
	pre := req.ArgsBeforeScript
	if pre == nil {
		pre = []string{"-I", "-B", "-c"}
	}
	argv := append(append([]string{req.Python}, pre...), HermesCheckScript, req.Checkout, dbCopy)
	r, err := run.Run(ctx, execx.Cmd{
		Argv:     argv,
		Dir:      req.Checkout,
		Env:      map[string]string{"HERMES_HOME": home, "SAFE_UPDATE_REAL_HOME": req.Home, "PYTHONIOENCODING": "utf-8"},
		Timeout:  timeout,
		KillTree: req.KillTree,
	})
	switch {
	case err != nil:
		return fail("could not be run: %v", err)
	case r.TimedOut:
		return fail("no answer within %d s; it was stopped", int(timeout.Seconds()))
	case r.Code != 0:
		return fail("exit code %d: %s", r.Code, tailOf(r.Output))
	}
	out, perr := parseHermesCheck(r.Output)
	if after, serr := os.Stat(req.Source); serr != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return fail("the verified copy changed during the check (it must not); the answer is not used")
	}
	if perr != nil {
		return fail("%v", perr)
	}
	return HermesCheck{Answered: true, Work: *out.Work, Hermes: out.Hermes, API: out.API}
}

func parseHermesCheck(output string) (hermesCheckJSON, error) {
	var lines []string
	for _, l := range strings.Split(output, "\n") {
		if l = strings.TrimRight(l, "\r"); strings.HasPrefix(l, HermesCheckTag) {
			lines = append(lines, strings.TrimPrefix(l, HermesCheckTag))
		}
	}
	if len(lines) != 1 {
		return hermesCheckJSON{}, fmt.Errorf("no single result line (%d found): %s", len(lines), tailOf(output))
	}
	var j hermesCheckJSON
	if err := json.Unmarshal([]byte(lines[0]), &j); err != nil {
		return hermesCheckJSON{}, errors.New("the result line is not JSON")
	}
	if !j.OK {
		if j.Error == "" {
			j.Error = "failed"
		}
		return hermesCheckJSON{}, errors.New(j.Error)
	}
	if j.Work == nil {
		return hermesCheckJSON{}, errors.New("the result has no answer")
	}
	return j, nil
}

func tailOf(s string) string {
	s = strings.Join(strings.Fields(execx.Tail(s, 300)), " ")
	if s == "" {
		return "(no output)"
	}
	return s
}

// removeAll deletes the throwaway folder; on Windows a just-killed child may
// still hold a file for a moment, so it retries.
func removeAll(dir string) {
	for i := 0; i < 20; i++ {
		if os.RemoveAll(dir) == nil {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func copyFile(ctx context.Context, src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()
	buf := make([]byte, 4<<20)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, rerr := in.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				return werr
			}
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			return rerr
		}
	}
}

// FileSHA256 is the hex sha256 of a file (tests compare the verified copy
// before and after a check).
func FileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
