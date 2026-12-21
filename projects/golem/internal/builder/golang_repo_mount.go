package builder

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

const (
	// containerRepoRoot is where MountRepo places the git repository root
	// inside the Go build container.
	containerRepoRoot = "/repo"
	// fmtBindMountRW mounts a host directory read-write at a given path.
	fmtBindMountRW = "type=bind,src=%s,dst=%s"
	// flagWorkdir sets the container working directory.
	flagWorkdir = "--workdir"
	// envEntrypointWorkdirPrefix and envTestResultsDirPrefix point the build
	// image's entrypoint and build-and-test at the nested project directory.
	envEntrypointWorkdirPrefix = "ENTRYPOINT_WORKDIR="
	envTestResultsDirPrefix    = "TEST_RESULTS_DIR="
	// argBuildVCSOff disables VCS stamping, which would otherwise find the
	// mounted .git and fail on its ownership or on a worktree's host path.
	argBuildVCSOff = "-buildvcs=false"
	buildVCSFlag   = "buildvcs"
	envGoFlagsKey  = "GOFLAGS"
)

// errProjectNotInRepo is returned when MountRepo is set for a project that
// is not inside a git repository.
var errProjectNotInRepo = errors.New("--mount-repo: project is not inside a git repository")

// errReservedEnv is returned when --env sets ENTRYPOINT_WORKDIR together with
// --mount-repo.
var errReservedEnv = errors.New("--env ENTRYPOINT_WORKDIR conflicts with --mount-repo, which sets the build directory")

// containerMountArgs returns the Docker arguments that place the project in
// the build container. By default these are the local replace mounts, the
// caller's environment, then the project mounted read-write at /app. With
// mountRepo the git repository root is mounted read-only at /repo, the
// project read-write on top of it at its own path, and the working directory
// moved there, so tests can read sibling files of the repository through
// relative paths. Local replace mounts are then unnecessary: an in-repo
// sibling already sits at its relative path under /repo.
func containerMountArgs(absDir string, opts GoBuildOptions) ([]string, error) {
	if !opts.MountRepo {
		args := localReplaceMountArgs(absDir)
		args = append(args, DockerEnvArgs(opts.ExtraEnv)...)
		return append(args, flagMount, fmt.Sprintf(fmtBindMount, filepath.ToSlash(absDir))), nil
	}
	if err := rejectReservedEnv(opts.ExtraEnv); err != nil {
		return nil, err
	}
	mounts, err := repoMountArgs(absDir)
	if err != nil {
		return nil, err
	}
	return append(DockerEnvArgs(opts.ExtraEnv), mounts...), nil
}

// repoMountArgs builds the nested repository and project mounts.
func repoMountArgs(absDir string) ([]string, error) {
	root, ok := repoRootForDirFn(absDir)
	if !ok {
		return nil, fmt.Errorf("%w: %s", errProjectNotInRepo, absDir)
	}
	projectDir := absDir
	if resolved, err := filepath.EvalSymlinks(absDir); err == nil {
		projectDir = resolved
	}
	rel, err := filepath.Rel(root, projectDir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("%w: %s is outside %s", errProjectNotInRepo, projectDir, root)
	}
	dst := path.Join(containerRepoRoot, filepath.ToSlash(rel))
	return []string{
		flagMount, fmt.Sprintf(fmtBindMountRO, filepath.ToSlash(root), containerRepoRoot),
		flagMount, fmt.Sprintf(fmtBindMountRW, filepath.ToSlash(absDir), dst),
		flagWorkdir, dst,
		"-e", envEntrypointWorkdirPrefix + dst,
		"-e", envTestResultsDirPrefix + path.Join(dst, "artifacts", dirTestResults),
	}, nil
}

// rejectReservedEnv refuses a caller-supplied ENTRYPOINT_WORKDIR under
// MountRepo: the build image runs from it, and golem computes it there.
func rejectReservedEnv(env []string) error {
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if key+"=" == envEntrypointWorkdirPrefix {
			return errReservedEnv
		}
	}
	return nil
}

// buildVCSArgs returns -buildvcs=false when MountRepo is on and the caller
// has not already chosen a -buildvcs value through ExtraArgs or GOFLAGS.
func buildVCSArgs(opts GoBuildOptions) []string {
	if !opts.MountRepo || buildVCSAlreadySet(opts) {
		return nil
	}
	return []string{argBuildVCSOff}
}

func buildVCSAlreadySet(opts GoBuildOptions) bool {
	for _, arg := range opts.ExtraArgs {
		if strings.HasPrefix(strings.TrimLeft(arg, "-"), buildVCSFlag) {
			return true
		}
	}
	for _, env := range opts.ExtraEnv {
		key, value, _ := strings.Cut(env, "=")
		if key == envGoFlagsKey && strings.Contains(value, buildVCSFlag) {
			return true
		}
	}
	return false
}
