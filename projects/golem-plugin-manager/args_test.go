package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

const (
	hookText    = "make build && ./bin/notes migrate --all"
	hookOld     = "make build && ./bin/notes migrate"
	extrasRepo  = "acme/golem-extras"
	notesPlugin = "notes"
)

func TestBuildActionArgs(t *testing.T) {
	tests := []struct {
		name   string
		action string
		target target
		want   []string
		err    error
	}{
		{"update", verbUpdate, target{name: "foo"}, []string{"plugin", "update", "--", "foo"}, nil},
		{"remove", verbRemove, target{name: "foo"}, []string{"plugin", "remove", "--yes", "--", "foo"}, nil},
		{"enable", verbEnable, target{name: "foo"}, []string{"plugin", "enable", "--", "foo"}, nil},
		{"disable", verbDisable, target{name: "foo"}, []string{"plugin", "disable", "--", "foo"}, nil},
		{"rollback", verbRollback, target{name: "foo"}, []string{"plugin", "rollback", "--", "foo"}, nil},
		{"reinstall", verbReinstall, target{name: "foo", repo: "a/b"},
			[]string{"plugin", "install", "--force", "--", "foo"}, nil},
		{"install by repo", verbInstall, target{name: "lint", repo: extrasRepo},
			[]string{"plugin", "install", "--repo=" + extrasRepo, "--", "lint"}, nil},
		{"install by name", verbInstall, target{name: "semver"}, []string{"plugin", "install", "--", "semver"}, nil},
		{"sync", verbSync, target{name: "/home/u/src/app"}, []string{"plugin", "sync", "--dir=/home/u/src/app"}, nil},
		{"sync relative", verbSync, target{name: "-x"}, nil, errBadDir},
		{"flag as name", verbUpdate, target{name: "--allow-hooks"}, nil, errNoName},
		{"empty name", verbRemove, target{}, nil, errNoName},
		{"flag as repo", verbInstall, target{name: "lint", repo: "-x/y"}, nil, errBadRepo},
		{"repo with spaces", verbInstall, target{name: "lint", repo: "a b/c"}, nil, errBadRepo},
		{"unknown verb", "custom", target{name: "foo"}, nil, errUnknownVerb},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := buildActionArgs(tc.action, tc.target)
			if !errors.Is(err, tc.err) || !slices.Equal(got, tc.want) {
				t.Errorf("= %v, %v; want %v, %v", got, err, tc.want, tc.err)
			}
		})
	}
}

func TestWithJSON(t *testing.T) {
	tests := []struct{ in, want []string }{
		{[]string{"plugin", "update", "--", "a"}, []string{"plugin", "update", "--json", "--", "a"}},
		{[]string{"plugin", "update"}, []string{"plugin", "update", "--json"}},
	}
	for _, tc := range tests {
		if got := withJSON(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("withJSON(%v) = %v", tc.in, got)
		}
	}
}

// sampleConsent is the consent of the spec's sample with a retry bound to
// its hook, as gol writes it after the ruling of §5.9.
func sampleConsent(retry ...string) Consent {
	if retry == nil {
		retry = []string{"plugin", "update", notesPlugin, flagAllowHookSHA, hookHash(hookText), flagRemember, flagJSON}
	}
	return Consent{
		Repo: extrasRepo, Plugin: notesPlugin, Version: "0.3.0", Reason: "hook-changed",
		Hooks: Hooks{Update: hookText}, Approved: map[string]string{verbUpdate: hookOld},
		WorkingDir: "/home/u/.config/golem/plugin-store/notes/0.3.0",
		Retry:      retry, hashes: []string{hookHash(hookText)},
	}
}

func TestRetryArgs(t *testing.T) {
	sha := hookHash(hookText)
	allow := flagAllowHookSHA + "=" + sha
	want := []string{"plugin", "update", allow, "--", notesPlugin}
	withRepo := []string{"plugin", "install", flagRepo + "=" + extrasRepo, argsEnd, notesPlugin}
	tests := []struct {
		name   string
		retry  []string
		always bool
		job    []string // the arguments of the job that met the consent
		repo   string   // the repo of the consent, when not the sample's
		want   []string
	}{
		{name: "always keeps remember", retry: nil, always: true, want: append(slices.Clone(want[:3]), flagRemember, "--", notesPlugin)},
		{name: "once drops remember", retry: nil, want: want},
		{name: "joined flag", retry: []string{"plugin", "update", allow, "--", notesPlugin}, want: want},
		{name: "upper case hash", retry: []string{"plugin", "update", flagAllowHookSHA, strings.ToUpper(sha), notesPlugin},
			want: []string{"plugin", "update", flagAllowHookSHA + "=" + strings.ToUpper(sha), "--", notesPlugin}},
		{name: "own repo", job: withRepo,
			retry: []string{"plugin", "update", notesPlugin, allow, "--repo", extrasRepo},
			want:  []string{"plugin", "update", allow, "--repo=" + extrasRepo, "--", notesPlugin}},
		{name: "own force", job: []string{"plugin", "install", flagForce, argsEnd, notesPlugin},
			retry: []string{"plugin", "update", notesPlugin, flagForce, allow},
			want:  []string{"plugin", "update", flagForce, allow, "--", notesPlugin}},
		{name: "flags of an earlier answer", job: []string{"plugin", "update", allow, flagRemember, argsEnd, notesPlugin},
			retry: []string{"plugin", "update", notesPlugin, allow}, want: want},
		{name: "repo dropped", job: withRepo, retry: []string{"plugin", "update", notesPlugin, allow}},
		{name: "repo swapped", job: withRepo,
			retry: []string{"plugin", "update", notesPlugin, allow, "--repo=evil/repo"}},
		{name: "consent of another repo", job: withRepo, repo: "evil/repo",
			retry: []string{"plugin", "update", notesPlugin, allow, "--repo=" + extrasRepo}},
		{name: "consent repo not a repo", repo: "https://example.invalid/x",
			retry: []string{"plugin", "update", notesPlugin, allow}},
		{name: "repo the job did not have", retry: []string{"plugin", "update", notesPlugin, allow, "--repo=" + extrasRepo}},
		{name: "force the job did not have", retry: []string{"plugin", "update", notesPlugin, allow, flagForce}},
		{name: "from source", retry: []string{"plugin", "update", notesPlugin, allow, "--from-source=evil/x"}},
		{name: "branch", retry: []string{"plugin", "update", notesPlugin, allow, "--branch=pwn"}},
		{name: "checksum", retry: []string{"plugin", "update", notesPlugin, allow, "--checksum=00"}},
		{name: "asset change", retry: []string{"plugin", "update", notesPlugin, allow, "--accept-asset-change"}},
		{name: "hash missing", retry: []string{"plugin", "update", notesPlugin, flagAllowHookSHA}},
		{name: "bare allow-hooks", retry: []string{"plugin", "update", notesPlugin, "--allow-hooks"}},
		{name: "both", retry: []string{"plugin", "update", notesPlugin, "--allow-hooks", allow}},
		{name: "no allow", retry: []string{"plugin", "update", notesPlugin, flagJSON}},
		{name: "another hash", retry: []string{"plugin", "update", notesPlugin, flagAllowHookSHA, hookHash("rm -rf ~")}},
		{name: "another plugin", retry: []string{"plugin", "update", "report", allow}},
		{name: "two plugins", retry: []string{"plugin", "update", notesPlugin, "report", allow}},
		{name: "after the end", retry: []string{"plugin", "update", allow, "--", notesPlugin, "report"}},
		{name: "another verb", retry: []string{"plugin", "remove", notesPlugin, allow}},
		{name: "not plugin", retry: []string{"repo", "update", notesPlugin, allow}},
		{name: "unknown flag", retry: []string{"plugin", "update", notesPlugin, allow, "--exec=sh"}},
		{name: "value on a switch", retry: []string{"plugin", "update", notesPlugin, allow, "--json=false"}},
		{name: "missing value", retry: []string{"plugin", "update", notesPlugin, allow, "--repo"}},
		{name: "flag as value", retry: []string{"plugin", "update", notesPlugin, allow, "--repo", "--force"}},
		{name: "too short", retry: []string{"plugin", "update"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := sampleConsent(tc.retry...)
			if tc.repo != "" {
				c.Repo = tc.repo
			}
			got, err := retryArgs(c, job{action: verbUpdate, args: tc.job}, tc.always)
			if tc.want == nil {
				if err == nil {
					t.Fatalf("retry %v accepted as %v", tc.retry, got)
				}
				return
			}
			if err != nil || !slices.Equal(got, tc.want) {
				t.Errorf("= %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestRetryRefusesAnInvalidPlugin(t *testing.T) {
	c := sampleConsent("plugin", "update", "-x", flagAllowHookSHA, hookHash(hookText))
	c.Plugin = "-x"
	if _, err := retryArgs(c, job{action: verbUpdate}, false); err == nil {
		t.Error("a plugin named like a flag was accepted")
	}
}
