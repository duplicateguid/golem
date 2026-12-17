package plugin

import "errors"

// Kinds of install and update failure that a caller reports with its own
// error and exit code (plugin spec §0.2, §4.9). A changed release asset has
// [ErrAssetChanged].
var (
	// ErrChecksumMismatch: the bytes are not the ones expected.
	ErrChecksumMismatch = errors.New("checksum mismatch")
	// ErrDownloadFailed: a release listing or asset could not be fetched.
	ErrDownloadFailed = errors.New("download failed")
	// ErrIncompatiblePlatform: the plugin is published for other platforms.
	ErrIncompatiblePlatform = errors.New("no package for this platform")
	// ErrNoAsset: the release was read and holds no package of the plugin
	// that runs here.
	ErrNoAsset = errors.New("no release asset for the plugin")
	// ErrNoRelease: no release of the plugin matches, so none was read.
	ErrNoRelease = errors.New("no matching release")
)

// kinded is an error that is also of a kind; it reads as the error alone.
type kinded struct {
	error
	kind error
}

func (k kinded) Unwrap() []error { return []error{k.error, k.kind} }

// asKind marks err as being of kind, nil staying nil.
func asKind(err, kind error) error {
	if err == nil {
		return nil
	}
	return kinded{error: err, kind: kind}
}
