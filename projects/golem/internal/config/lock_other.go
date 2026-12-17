//go:build !unix

package config

import "os"

// tryLock cannot lock where flock(2) does not exist, so writes there are
// atomic but not serialised.
func tryLock(*os.File) (bool, error) { return true, nil }

// keepOwner has nothing to keep where files have no unix owner.
func keepOwner(string, string) {}
