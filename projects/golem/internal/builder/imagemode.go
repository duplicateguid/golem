package builder

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// ImageModeArg is the build arg through which Golem tells a Dockerfile whether
// this is a publishing build. A Dockerfile opts in simply by declaring it:
//
//	ARG GOLEM_IMAGE_MODE=auto
//
// Golem then passes GOLEM_IMAGE_MODE=published for every CI build of that
// image, and passes nothing at all otherwise, leaving the Dockerfile's own
// default in force. Dockerfiles that do not declare the arg never see it, so
// this cannot emit an "unused build argument" warning in consumer repos.
const ImageModeArg = "GOLEM_IMAGE_MODE"

// ImageModePublished is the value Golem passes in CI.
const ImageModePublished = "published"

// dockerBuildArgFlag is the CLI flag used to pass a build arg.
const dockerBuildArgFlag = "--build-arg"

// argDirectiveRe matches an ARG instruction and captures its operands.
var argDirectiveRe = regexp.MustCompile(`(?i)^\s*ARG\s+(.+)$`)

// declaresBuildArg reports whether a Dockerfile declares the named ARG. As
// elsewhere in this package, a Dockerfile that does not exist declares nothing:
// reporting its absence is docker build's job, not this parser's.
func declaresBuildArg(dockerfilePath, name string) (bool, error) {
	f, err := os.Open(dockerfilePath)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("opening Dockerfile %s: %w", dockerfilePath, err)
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		if argLineDeclares(scanner.Text(), name) {
			return true, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return false, fmt.Errorf(errFmtReadingDockerfile, dockerfilePath, err)
	}
	return false, nil
}

// argLineDeclares reports whether a single Dockerfile line is an ARG
// instruction declaring name. One ARG may declare several operands, each
// optionally carrying a default value.
func argLineDeclares(line, name string) bool {
	m := argDirectiveRe.FindStringSubmatch(line)
	if m == nil {
		return false
	}
	for _, operand := range strings.Fields(m[1]) {
		declared, _, _ := strings.Cut(operand, "=")
		if declared == name {
			return true
		}
	}
	return false
}

// buildImageModeArgs returns the --build-arg flags that tell a Dockerfile this
// is a publishing build.
//
// This exists because a BuildKit secret is deliberately NOT part of a layer's
// cache key — that is what keeps secrets out of the cache, but it also means a
// RUN step that behaves differently with and without a secret has the same
// cache key either way. On a persistent builder (a self-hosted runner, a
// developer's daemon) a layer produced by a tokenless local build can therefore
// be reused verbatim by a publishing build, resurrecting exactly the defect a
// mandatory secret is meant to prevent: an image that ships without its private
// payload, having "succeeded".
//
// Passing the mode explicitly makes it part of the cache key, so a CI build can
// never reuse a local build's layer. It also removes the guesswork: the image
// is told what it is being built for rather than inferring it from whether a
// secret happened to be mounted.
func buildImageModeArgs(dockerfilePath string) ([]string, error) {
	if !isCIFn() {
		return nil, nil
	}
	declared, err := declaresBuildArg(dockerfilePath, ImageModeArg)
	if err != nil || !declared {
		return nil, err
	}
	return []string{dockerBuildArgFlag, fmt.Sprintf("%s=%s", ImageModeArg, ImageModePublished)}, nil
}
