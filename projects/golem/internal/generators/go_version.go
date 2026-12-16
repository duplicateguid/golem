package generators

import (
	"bytes"
	"errors"
	"fmt"
	"go/version"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// targetGoVersionFn reports the Go toolchain version golem itself was built
// with, in canonical "go1.N.P" form (the same format as runtime.Version and
// `go env GOVERSION`). This is the version docs/go.mod is managed to: because
// golem is kept on the latest Go, the toolchain it ships with is the "latest"
// target. Indirected as a variable so tests can pin it deterministically.
var targetGoVersionFn = runtime.Version

// localGoVersionFn reports the Go version installed on the user's machine.
// Indirected so tests can simulate older/newer/absent Go without a real
// toolchain.
var localGoVersionFn = localGoVersion

// localGoVersion returns the locally installed Go version ("go1.N.P") via
// `go env GOVERSION`. It returns an error when the go binary is absent or the
// version cannot be determined.
func localGoVersion() (string, error) {
	if _, err := execLookPathFn("go"); err != nil {
		return "", err
	}
	out, err := exec.Command("go", "env", "GOVERSION").Output()
	if err != nil {
		return "", err
	}
	v := strings.TrimSpace(string(out))
	if v == "" {
		return "", errors.New("empty GOVERSION")
	}
	return v, nil
}

// goDirectiveRe matches the module-level `go` directive line in a go.mod file.
// The anchor at column 0 avoids matching the tab-indented entries inside a
// require ( ... ) block.
var goDirectiveRe = regexp.MustCompile(`(?m)^go [^\n]*$`)

// bumpDocsGoVersion rewrites the `go` directive in docs/go.mod to golem's
// target Go version, but only when the user's locally installed Go is at least
// that version. Every failure mode here is a non-fatal warning: the managed
// template refresh has already succeeded by the time this runs, so a missing,
// older, or unreadable Go toolchain must never fail `generate docs --update`.
func bumpDocsGoVersion(docsDir string) {
	goModPath := filepath.Join(docsDir, "go.mod")
	exists, err := PathExists(goModPath)
	if err != nil {
		PrintWarn(fmt.Sprintf("%v — skipping docs/go.mod Go version bump", err))
		return
	}
	if !exists {
		return
	}

	target := targetGoVersionFn()
	local, err := localGoVersionFn()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			PrintWarn("go not found on PATH — skipping docs/go.mod Go version bump")
			return
		}
		PrintWarn(fmt.Sprintf("could not determine local Go version: %v — skipping docs/go.mod Go version bump", err))
		return
	}
	if !version.IsValid(local) || !version.IsValid(target) {
		PrintWarn(fmt.Sprintf(
			"could not determine Go version (local=%q target=%q) — skipping docs/go.mod bump",
			local, target))
		return
	}
	if version.Compare(local, target) < 0 {
		PrintWarn(fmt.Sprintf(
			"local Go %s is older than golem's target %s — update Go to refresh docs/go.mod; skipping bump",
			local, target))
		return
	}

	changed, err := rewriteGoDirective(goModPath, strings.TrimPrefix(target, "go"))
	if err != nil {
		PrintWarn(fmt.Sprintf("failed to bump docs/go.mod Go version: %v", err))
		return
	}
	if changed {
		PrintStatus("Bumped docs/go.mod to " + target)
	}
}

// rewriteGoDirective replaces the `go` directive in the go.mod at path with
// "go <goVer>". It reports whether the file content changed. An absent
// directive is an error; an already-current directive is a no-op (changed
// false, nil error).
func rewriteGoDirective(path, goVer string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	if !goDirectiveRe.Match(data) {
		return false, fmt.Errorf("no 'go' directive found in %s", path)
	}
	updated := goDirectiveRe.ReplaceAll(data, []byte("go "+goVer))
	if bytes.Equal(updated, data) {
		return false, nil
	}
	if err := os.WriteFile(path, updated, 0o644); err != nil {
		return false, err
	}
	return true, nil
}

// renderGoMod renders the docs go.mod template, stamping the `go` directive
// with golem's target Go version. On the (practically impossible) event of a
// template error, it falls back to substituting the GoVersion placeholder
// directly so the generated go.mod stays usable rather than containing an
// unexpanded template action.
func renderGoMod() string {
	goVer := strings.TrimPrefix(targetGoVersionFn(), "go")
	out, err := RenderTemplate("go.mod", goModTmpl, map[string]string{
		"GoVersion": goVer,
	})
	if err != nil {
		return strings.ReplaceAll(goModTmpl, "{{.GoVersion}}", goVer)
	}
	return out
}
