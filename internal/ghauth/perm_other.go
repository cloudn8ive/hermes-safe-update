//go:build !windows

package ghauth

import "os"

// othersCanRead: group or world read bits.
func othersCanRead(path string) (others, known bool) {
	st, err := os.Stat(path)
	if err != nil {
		return false, false
	}
	return st.Mode().Perm()&0o044 != 0, true
}
