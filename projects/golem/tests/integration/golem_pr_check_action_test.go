//go:build integration && linux

package integration

import (
	"path/filepath"
	"strings"
	"testing"
)

const (
	golemPRCheckDir = "golem-pr-check"
	golemPRCheckSh  = "golem-pr-check.sh"

	// prCheckGh answers the commit list with FAKE_COMMITS, already in the form
	// the script's --jq makes, and version.yaml of the base with FAKE_BASE.
	prCheckGh = `#!/bin/sh
case "$*" in
*/pulls/7/commits*) printf '%s\n' "$FAKE_COMMITS" ;;
*/contents/version.yaml*) printf '%s\n' "$FAKE_BASE" ;;
*) echo "unexpected: gh $*" >&2; exit 1 ;;
esac
`
)

func TestGolemPRCheck(t *testing.T) {
	const (
		base      = "major: 1\nminor: 2\npatch: 3"
		raised    = "major: 1\nminor: 2\npatch: 4\n"
		goodTitle = "feat: add pagination"
		goodList  = "aaaaaaaaa feat: add pagination\nbbbbbbbbb fix(api)!: drop a field"
		badList   = "aaaaaaaaa feat: add pagination\nbbbbbbbbb more work"
		badCommit = "Commit bbbbbbbbb does not follow Conventional Commits: more work"
		badTitle  = "PR title check failed"
		notRaised = "version.yaml was not bumped"
	)
	tests := []struct {
		name, title, commits, head string
		env                        map[string]string
		want                       []string // errors; none means the check passes
	}{
		{"all good", goodTitle, goodList, raised, nil, nil},
		{"bad title", "more work", goodList, raised, nil, []string{badTitle}},
		{"bad commit", goodTitle, badList, raised, nil, []string{badCommit}},
		{"version not raised", goodTitle, goodList, base, nil, []string{notRaised}},
		{"every problem is reported", "more work", badList, base, nil, []string{badTitle, badCommit, notRaised}},
		{"commits off", goodTitle, badList, raised, map[string]string{"CHECK_COMMITS": "false"}, nil},
		{"version off", goodTitle, goodList, base, map[string]string{"CHECK_VERSION": "false"}, nil},
		{"not a pull request", goodTitle, goodList, raised, map[string]string{"PR_NUMBER": ""}, []string{"needs a pull_request event"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newActionSandbox(t)
			s.writeExe(filepath.Join(s.bin, "gh"), prCheckGh)
			s.write("work/version.yaml", tt.head)
			for key, value := range map[string]string{
				"PR_TITLE": tt.title, "PR_NUMBER": "7", "BASE_REF": "main", "REPO": "acme/app",
				"CHECK_VERSION": "true", "CHECK_COMMITS": "true", "FAKE_COMMITS": tt.commits, "FAKE_BASE": base,
			} {
				s.env[key] = value
			}
			for key, value := range tt.env {
				s.env[key] = value
			}

			run := s.run(golemPRCheckDir, golemPRCheckSh)
			if (run.err == nil) != (len(tt.want) == 0) {
				t.Errorf("exit = %v, want %d errors:\n%s", run.err, len(tt.want), run.out)
			}
			for _, want := range tt.want {
				if !strings.Contains(run.out, want) {
					t.Errorf("the output does not contain %q:\n%s", want, run.out)
				}
			}
		})
	}
}
