//go:build windows

package ghauth

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// othersCanRead reads the file's DACL (best effort) and reports whether an
// allow entry gives read access to a group that means "other users":
// Everyone, Authenticated Users, BUILTIN\Users, Guests, Interactive. A file
// without a DACL (FAT/exFAT drives, a NULL DACL) is readable by everyone.
// Deny entries are not weighed (best effort: this only decides a warning).
func othersCanRead(path string) (others, known bool) {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false, false
	}
	dacl, _, err := sd.DACL()
	if errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) || (err == nil && dacl == nil) {
		return true, true // no DACL: no access control at all
	}
	if err != nil {
		return false, false
	}
	var groups []*windows.SID
	for _, k := range []windows.WELL_KNOWN_SID_TYPE{windows.WinWorldSid, windows.WinAuthenticatedUserSid,
		windows.WinBuiltinUsersSid, windows.WinBuiltinGuestsSid, windows.WinInteractiveSid} {
		if s, err := windows.CreateWellKnownSid(k); err == nil {
			groups = append(groups, s)
		}
	}
	const readBits = windows.FILE_READ_DATA | windows.GENERIC_READ | windows.GENERIC_ALL
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(dacl, i, &ace) != nil || ace == nil {
			return false, false
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || uint32(ace.Mask)&readBits == 0 {
			continue
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		for _, g := range groups {
			if sid.Equals(g) {
				return true, true
			}
		}
	}
	return false, true
}
