package config

// OverrideConfigDir sets the config directory to dir and returns a function
// that restores the previous value. Intended for use in tests.
func OverrideConfigDir(dir string) func() {
	old := configDir
	configDir = dir
	return func() { configDir = old }
}
