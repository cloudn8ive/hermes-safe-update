package hermes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudn8ive/hermes-safe-update/internal/platform"
)

// The second shape the night gate's stress run showed ("2 claimers won the
// lock" with "could not be put back (... Cannot create a file when that file
// already exists)"), made deterministic.
//
// Claimer A judged the old lock dead. Before A moves it, another run (W, pid
// 77) has replaced it with its own live lock. If A moves W's live lock away
// to compare it, the lock name is empty until A puts it back; a third claimer
// (Y, pid 88) publishes in that gap, A's put-back fails, and W and Y both
// hold "the" lock while W's file is stranded as <lock>.dead.*. The test plays
// Y from A's put-back link seam: exactly inside the gap.
//
// A fixed run lock never moves a lock it has not just read as the one it
// judged dead: W's lock stays where it is and nobody can slip in.
func TestRunLockALiveLockIsNeverMovedAwayFromUnderItsName(t *testing.T) {
	l, procs, path := newRunLock(t, 4242)
	deadBody := []byte("99\n1\nkind:maintain\ngateways:1\ndesktop:0\n")
	if err := os.WriteFile(path, deadBody, 0o644); err != nil {
		t.Fatal(err)
	}
	st := l.State() // A judges it dead
	if st.Live || !st.Exists {
		t.Fatalf("setup: %+v", st)
	}
	procs.Add(platform.Process{PID: 77})
	procs.Add(platform.Process{PID: 88})
	if err := os.WriteFile(path, []byte(liveBody), 0o644); err != nil { // W replaced it
		t.Fatal(err)
	}
	yBody := "88\n1790000001\nkind:run\ngateways:0\ndesktop:0\n"
	l.link = func(oldname, newname string) error {
		if strings.Contains(oldname, ".dead.") { // A's put-back: Y publishes first
			if err := os.WriteFile(newname, []byte(yBody), 0o644); err != nil {
				return err
			}
		}
		return os.Link(oldname, newname)
	}
	taken, err := l.takeDead(st)
	if err != nil || taken {
		t.Fatalf("takeDead = %v, %v; want W's live lock left alone", taken, err)
	}
	if got := readMarker(t, path); got != liveBody {
		t.Errorf("the lock is %q, want W's live lock (it was moved away and someone else got in)", got)
	}
	if left, _ := filepath.Glob(path + ".*"); len(left) != 0 {
		t.Errorf("files left behind: %v", left)
	}
}
