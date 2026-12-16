//go:build !unix

package install

// lockFile cannot lock where flock(2) does not exist; the plugin is published
// for linux/amd64 only, so other platforms install unserialized.
func lockFile(string) (func(), error) { return unlockNothing, nil }

// unlockNothing releases the lock lockFile did not take.
func unlockNothing() {
	// Nothing was locked, so there is nothing to release.
}
