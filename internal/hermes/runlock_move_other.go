//go:build !windows

package hermes

import (
	"fmt"
	"io"
	"os"

	"github.com/cloudn8ive/hermes-safe-update/internal/fsx"
)

// osLockMover: rename(2) moves a name atomically, so two claimers cannot both
// move one lock. What it cannot do is hold the file still between the read
// and the rename: moveTo reports exact only when the moved file is the one
// that was read (same inode); otherwise takeDead compares the moved copy and
// puts it back as before.
type osLockMover struct {
	f    *os.File
	path string
}

const maxLockBytes = 1 << 20 // a run lock is a few lines

func openLockForMove(path string) (lockMover, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return &osLockMover{f: f, path: path}, nil
}

func (m *osLockMover) content() ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(m.f, maxLockBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxLockBytes {
		return nil, fmt.Errorf("read %q: longer than %d bytes", m.path, maxLockBytes)
	}
	return b, nil
}

func (m *osLockMover) moveTo(dst string) (bool, error) {
	if err := fsx.Rename(m.path, dst); err != nil {
		return false, err
	}
	held, err1 := m.f.Stat()
	moved, err2 := os.Stat(dst)
	return err1 == nil && err2 == nil && os.SameFile(held, moved), nil
}

func (m *osLockMover) close() {
	if m.f != nil {
		_ = m.f.Close()
		m.f = nil
	}
}
