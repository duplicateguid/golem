//go:build !unix

package index

import "os"

// tryLock cannot lock where flock(2) does not exist, so cache writes there
// are atomic but not serialised.
func tryLock(*os.File) (bool, error) { return true, nil }
