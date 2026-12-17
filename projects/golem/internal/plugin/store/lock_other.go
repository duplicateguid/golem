//go:build !unix && !windows

package store

import "os"

// tryLock cannot lock where neither flock(2) nor LockFileEx exists, so store
// writes there are atomic but not serialised between processes, as the index
// cache's are.
func tryLock(*os.File) (bool, error) { return true, nil }
