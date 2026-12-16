//go:build !unix

package config

import "os"

// tryLock cannot lock where flock(2) does not exist; the plugin is published for
// linux/amd64 only, so other platforms edit unserialised. Save still refuses to
// overwrite a file that changed after it was loaded.
func tryLock(*os.File) (bool, error) { return true, nil }
