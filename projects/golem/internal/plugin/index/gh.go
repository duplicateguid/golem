package index

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
)

const (
	ghCommand       = "gh"
	refsTagsPrefix  = "refs/tags/"
	notFoundMarker  = "HTTP 404"
	releaseNotFound = "release not found"

	// releaseJQ turns one GitHub release object into one JSON line.
	releaseJQ = `{tag: .tag_name, publishedAt: .published_at, prerelease: .prerelease, draft: .draft, ` +
		`assets: [.assets[] | {name: .name, url: .browser_download_url, digest: .digest, size: .size}]}`

	// maxDescriptorBytes bounds a descriptor read from a remote repo.
	maxDescriptorBytes = 1 << 20
)

var (
	// runGHFn runs gh; a seam so tests never reach the network.
	runGHFn = runGH
	// lookPathFn finds gh on PATH.
	lookPathFn = exec.LookPath

	errNotFound = errors.New("not found")
	errTooLarge = errors.New("larger than the size limit")

	safeTagRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/+-]*$`)
)

type outputLimitKey struct{}

// withOutputLimit makes runGH refuse more than limit bytes of output.
func withOutputLimit(ctx context.Context, limit int) context.Context {
	return context.WithValue(ctx, outputLimitKey{}, limit)
}

// cappedBuffer collects output up to max bytes; a max of 0 is no limit.
type cappedBuffer struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.max > 0 && b.buf.Len()+len(p) > b.max {
		b.over = true
		return 0, errTooLarge
	}
	return b.buf.Write(p)
}

// runGH runs gh and returns its stdout. A 404 wraps errNotFound.
func runGH(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, ghCommand, args...)
	limit, _ := ctx.Value(outputLimitKey{}).(int)
	stdout := &cappedBuffer{max: limit}
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = stdout, &stderr
	err := cmd.Run()
	if stdout.over {
		return nil, fmt.Errorf("gh output is %w of %d bytes", errTooLarge, limit)
	}
	if err == nil {
		return stdout.buf.Bytes(), nil
	}
	msg := oneLine(stderr.String())
	if strings.Contains(msg, notFoundMarker) || strings.Contains(msg, releaseNotFound) {
		return nil, fmt.Errorf("%w: %s", errNotFound, msg)
	}
	if msg == "" {
		return nil, err
	}
	return nil, fmt.Errorf("gh: %s", msg)
}

func oneLine(s string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return first
}

func ignoreNotFound(err error) error {
	if errors.Is(err, errNotFound) {
		return nil
	}
	return err
}

// ghAsset and ghRelease are what releaseJQ emits.
type ghAsset struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

type ghRelease struct {
	Tag         string    `json:"tag"`
	PublishedAt string    `json:"publishedAt"`
	Prerelease  bool      `json:"prerelease"`
	Draft       bool      `json:"draft"`
	Assets      []ghAsset `json:"assets"`
}

func (r ghRelease) asset(name string) (ghAsset, bool) {
	i := slices.IndexFunc(r.Assets, func(a ghAsset) bool { return a.Name == name })
	if i < 0 {
		return ghAsset{}, false
	}
	return r.Assets[i], true
}

// parseReleases reads one release per line, dropping drafts and releases
// whose tag is not safe to pass on.
func parseReleases(out []byte) ([]ghRelease, error) {
	var rels []ghRelease
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var r ghRelease
		if err := json.Unmarshal(line, &r); err != nil {
			return nil, fmt.Errorf("reading the release list: %w", err)
		}
		if !r.Draft && safeTag(r.Tag) {
			rels = append(rels, r)
		}
	}
	return rels, sc.Err()
}

func safeTag(tag string) bool {
	return safeTagRe.MatchString(tag) && !strings.Contains(tag, "..")
}
