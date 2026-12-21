package plugin

import (
	"fmt"
	"os"
	"path/filepath"
)

// ghStandIns are the always-failing gh commands [RunWithoutGH] writes: a shell
// script, and the batch file Windows finds instead.
var ghStandIns = map[string]string{
	"gh":     "#!/bin/sh\necho 'gh is not available in tests' >&2\nexit 1\n",
	"gh.bat": "@echo gh is not available in tests 1>&2\r\n@exit /b 1\r\n",
}

// RunWithoutGH runs run with an always-failing gh first on PATH, so no test
// reaches GitHub or reads the owner's gh login. A test that needs gh puts its
// own stand-in ahead of this one. It returns run's exit code, or 1 without
// running it when the stand-in cannot be written. For a TestMain only.
func RunWithoutGH(run func() int) int {
	restore, err := blockGH()
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "gol test isolation: %v\n", err)
		return 1
	}
	defer restore()
	return run()
}

// blockGH puts the failing gh first on PATH until restore is called.
func blockGH() (restore func(), err error) {
	dir, err := os.MkdirTemp("", "golem-no-gh-*")
	if err != nil {
		return nil, err
	}
	path := os.Getenv("PATH")
	restore = func() {
		_ = os.Setenv("PATH", path)
		_ = os.RemoveAll(dir)
	}
	for name, script := range ghStandIns {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			restore()
			return nil, err
		}
	}
	// Setting a PATH made of a temp directory and the old PATH cannot fail.
	_ = os.Setenv("PATH", dir+string(os.PathListSeparator)+path)
	return restore, nil
}
