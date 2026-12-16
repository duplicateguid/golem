package config

// OverrideSystemConfigDir points the machine-wide config directory at dir and
// returns a function that restores the previous value, so tests do not depend
// on the ambient writability of /etc.
func OverrideSystemConfigDir(dir string) func() {
	old := systemConfigDir
	systemConfigDir = dir
	return func() { systemConfigDir = old }
}
