//go:build !unix

package workspace

import "os"

// ownerOf: this platform has no file owners the check could use.
func ownerOf(os.FileInfo) (uid int, known bool) { return 0, false }
