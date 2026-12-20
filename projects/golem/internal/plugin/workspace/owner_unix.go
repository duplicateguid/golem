//go:build unix

package workspace

import (
	"os"
	"syscall"
)

// ownerOf is the user id that owns the file info describes; known is false
// when the platform does not say.
func ownerOf(info os.FileInfo) (uid int, known bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}
