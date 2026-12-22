//go:build windows

package hermes

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// testRenameByHandle renames the link a handle was opened through, the way
// MoveFileExW does its second step (NtSetInformationFile FileRenameInformation).
func testRenameByHandle(h windows.Handle, to string) error {
	name, err := windows.UTF16FromString(to)
	if err != nil {
		return err
	}
	name = name[:len(name)-1] // no terminating NUL in FileName
	type renameInfo struct {
		Flags          uint32 // ReplaceIfExists (BOOLEAN in a union)
		RootDirectory  windows.Handle
		FileNameLength uint32
		FileName       [1]uint16
	}
	size := int(unsafe.Offsetof(renameInfo{}.FileName)) + 2*len(name) + 2
	buf := make([]byte, size+8)
	ri := (*renameInfo)(unsafe.Pointer(&buf[0]))
	ri.FileNameLength = uint32(2 * len(name))
	copy(unsafe.Slice(&ri.FileName[0], len(name)), name)
	return windows.SetFileInformationByHandle(h, windows.FileRenameInfo, &buf[0], uint32(size))
}

// The night gate's failure ("changed while it was being replaced and could
// not be put back (link <lock>.dead.<B> <lock>: The system cannot find the
// file specified)"), made deterministic.
//
// os.Rename on Windows is MoveFileExW, which is two steps: open the source
// name (DELETE access, sharing read|write|delete), then rename by that handle.
// Claimer A has done step 1 on the dead lock when claimer B renames the same
// lock to <lock>.dead.<B>. A's handle follows the link, so A's step 2 moves
// <lock>.dead.<B> on to <lock>.dead.<A>, and both renames report success.
// B then cannot read its moved copy (FILE_NOT_FOUND) and cannot put it back
// (FILE_NOT_FOUND again): ErrRunLockUnusable for a claimer that should have
// lost (ErrRunLockHeld) or won.
//
// The test plays A with a real handle opened like MoveFileExW opens it, and
// does A's step 2 from B's read seam: exactly between B's rename and B's
// read. A fixed run lock must not let B's move run while A's handle is open;
// A then finishes on its own (the timer only lets the simulated A finish, it
// does not decide the outcome: B cannot move the file until A's handle is
// closed, however long that takes).
func TestRunLockTwoRenamesOfOneDeadLockCannotChain(t *testing.T) {
	l, _, path := newRunLock(t, 4242)
	deadBody := "99\n1\nkind:maintain\ngateways:1\ndesktop:0\n"
	if err := os.WriteFile(path, []byte(deadBody), 0o644); err != nil {
		t.Fatal(err)
	}
	st := l.State()
	if st.Live || !st.Exists {
		t.Fatalf("setup: %+v", st)
	}
	p16, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	// A, step 1 of MoveFileExW
	h, err := windows.CreateFile(p16, windows.DELETE|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	aDst := path + ".dead.5010.1.1"
	var once sync.Once
	var aErr error
	finishA := func() { // A, step 2 of MoveFileExW, then A's handle closes
		once.Do(func() {
			aErr = testRenameByHandle(h, aDst)
			windows.CloseHandle(h)
		})
	}
	defer finishA()
	l.readFile = func(name string) ([]byte, error) {
		if strings.Contains(name, ".dead.") {
			finishA()
		}
		return os.ReadFile(name)
	}
	timer := time.AfterFunc(100*time.Millisecond, finishA)
	defer timer.Stop()

	taken, err := l.takeDead(st)
	finishA()
	if err != nil {
		t.Fatalf("takeDead: %v (another claimer's rename of the same lock must not strand this one)", err)
	}
	b, rerr := os.ReadFile(aDst)
	aHasIt := rerr == nil && aErr == nil
	switch {
	case taken && aHasIt:
		t.Fatalf("both claimers moved the dead lock: B took it and A holds %q", aDst)
	case !taken && !aHasIt:
		t.Fatalf("nobody has the dead lock (A's rename: %v; read: %v)", aErr, rerr)
	case aHasIt && string(b) != deadBody:
		t.Fatalf("A moved %q, not the dead lock", b)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the dead lock is still under its name: %v", err)
	}
	_ = os.Remove(aDst)
	assertNoStrayOrEmpty(t, filepath.Dir(path))
}

func assertNoStrayOrEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		t.Errorf("file left: %s", e.Name())
	}
}
