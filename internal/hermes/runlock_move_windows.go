//go:build windows

package hermes

import (
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// winLockMover holds the run lock open with DELETE access and shares it for
// reading only (no FILE_SHARE_DELETE, no FILE_SHARE_WRITE). While it is open
// no other handle that could rename or delete the file can be opened (another
// claimer's mover, the open step of another run's MoveFileExW), and a handle
// like that which is already open makes this open fail with a sharing
// violation. So the bytes read through it are the bytes that are moved, and
// two claimers can never both move the same lock (os.Rename/MoveFileExW opens
// the name with delete sharing and renames by handle, so two of them could:
// the second moved the first one's freshly moved copy on to its own name).
type winLockMover struct {
	h    windows.Handle
	path string
}

const maxLockBytes = 1 << 20 // a run lock is a few lines

func openLockForMove(path string) (lockMover, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.DELETE|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return &winLockMover{h: h, path: path}, nil
}

func (m *winLockMover) content() ([]byte, error) {
	var out []byte
	buf := make([]byte, 4096)
	for len(out) <= maxLockBytes {
		var n uint32
		if err := windows.ReadFile(m.h, buf, &n, nil); err != nil {
			return nil, &os.PathError{Op: "read", Path: m.path, Err: err}
		}
		if n == 0 {
			return out, nil
		}
		out = append(out, buf[:n]...)
	}
	return nil, fmt.Errorf("read %q: longer than %d bytes", m.path, maxLockBytes)
}

// moveTo renames the very file the handle holds (never replacing anything).
// exact is always true: nothing could rename, delete or replace it between
// content and here.
func (m *winLockMover) moveTo(dst string) (bool, error) {
	abs, err := filepath.Abs(dst)
	if err != nil {
		return false, &os.LinkError{Op: "rename", Old: m.path, New: dst, Err: err}
	}
	name, err := windows.UTF16FromString(abs)
	if err != nil {
		return false, &os.LinkError{Op: "rename", Old: m.path, New: dst, Err: err}
	}
	name = name[:len(name)-1] // FileName carries no terminating NUL
	type fileRenameInfo struct {
		ReplaceIfExists uint32 // a BOOLEAN in a union with Flags
		RootDirectory   windows.Handle
		FileNameLength  uint32
		FileName        [1]uint16
	}
	size := int(unsafe.Offsetof(fileRenameInfo{}.FileName)) + 2*len(name) + 2
	buf := make([]uint64, (size+7)/8) // 8-byte aligned
	ri := (*fileRenameInfo)(unsafe.Pointer(&buf[0]))
	ri.FileNameLength = uint32(2 * len(name))
	copy(unsafe.Slice(&ri.FileName[0], len(name)), name)
	if err := windows.SetFileInformationByHandle(m.h, windows.FileRenameInfo, (*byte)(unsafe.Pointer(&buf[0])), uint32(size)); err != nil {
		return false, &os.LinkError{Op: "rename", Old: m.path, New: dst, Err: err}
	}
	return true, nil
}

func (m *winLockMover) close() {
	if m.h != 0 {
		_ = windows.CloseHandle(m.h)
		m.h = 0
	}
}
