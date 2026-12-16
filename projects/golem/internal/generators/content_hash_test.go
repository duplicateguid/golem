package generators

import (
	"strings"
	"testing"
)

// This file covers the content-hash stamp on `golem:generated` begin markers:
// a body that still matches the hash golem stamped was never edited,
// so `gol update workspace` upgrades it to the current template outright,
// while an edited body keeps today's report-don't-replace behaviour.

func TestContentHash(t *testing.T) {
	lf := "    desc: x\n    cmds: []\n"
	crlf := strings.ReplaceAll(lf, "\n", "\r\n")
	if got, want := ContentHash(crlf), ContentHash(lf); got != want {
		t.Fatalf("CRLF hash %s != LF hash %s", got, want)
	}
	h := ContentHash(lf)
	if !strings.HasPrefix(h, contentHashPrefix) || len(h) != len(contentHashPrefix)+contentHashLen {
		t.Fatalf("malformed hash %q", h)
	}
	if !isContentHash(h) {
		t.Fatalf("isContentHash(%q) = false", h)
	}
	if ContentHash(lf+"    - extra\n") == h {
		t.Fatal("different bodies hash equal")
	}
}

// TestContentHashKnownAnswer pins the stamp format with values computed outside
// golem (`printf … | sha256sum | cut -c1-12`). Every stamp 5.1.0 and later
// write is compared with ContentHash, so a change of algorithm, digest length
// or normalisation would orphan all of them; TestContentHash, which only checks
// the function against itself, cannot see that.
func TestContentHashKnownAnswer(t *testing.T) {
	const body = "    desc: x\n    cmds: []\n"
	tests := []struct {
		name    string
		content string
		version string
		want    string
	}{
		{"empty body", "", "", "sha256:e3b0c44298fc"},
		{"LF body", body, "", "sha256:8c48089b1f7b"},
		{"CRLF body hashes as LF", strings.ReplaceAll(body, "\n", "\r\n"), "", "sha256:8c48089b1f7b"},
		{"stamp carries the version", body, "5.1.0", "sha256:8c48089b1f7b@5.1.0"},
		{"stamp carries a prerelease version", body, "5.1.0-alpha.3+h1", "sha256:8c48089b1f7b@5.1.0-alpha.3+h1"},
		// The default task body, as stamped in every golden taskfile.
		{"default task body", "    cmds:\n      - task: build-projects\n", "", "sha256:7870d9b94587"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := contentStamp(tc.content, tc.version); got != tc.want {
				t.Fatalf("contentStamp(%q, %q) = %q, want %q", tc.content, tc.version, got, tc.want)
			}
		})
	}
}

func TestParseMarkerLineContentHash(t *testing.T) {
	h := ContentHash("body\n")
	tests := []struct {
		name     string
		style    MarkerStyle
		line     string
		wantName string
		wantVer  string
		wantHash string
	}{
		{"unstamped", MarkerStyleHash, "# golem:generated build-api 5", "build-api", "5", ""},
		{"stamped", MarkerStyleHash, "    # golem:generated build-api 5 " + h, "build-api", "5", h},
		{"stamped html", MarkerStyleHTML, "<!-- golem:generated intro 5 " + h + " -->", "intro", "5", h},
		{"stamped hugo", MarkerStyleHugo, "{{/* golem:generated nav 5 " + h + " */}}", "nav", "5", h},
		{"wrong algorithm ignored", MarkerStyleHash, "# golem:generated a 5 md5:0123456789ab", "a", "5", ""},
		{"short digest ignored", MarkerStyleHash, "# golem:generated a 5 sha256:abc", "a", "5", ""},
		{"non-hex digest ignored", MarkerStyleHash, "# golem:generated a 5 sha256:zzzzzzzzzzzz", "a", "5", ""},
		{"trailing words ignored", MarkerStyleHash, "# golem:generated a 5 note", "a", "5", ""},
		{"stamped with version", MarkerStyleHash, "# golem:generated a 5 " + h + "@5.1.0", "a", "5", h + "@5.1.0"},
		{"empty version ignored", MarkerStyleHash, "# golem:generated a 5 " + h + "@", "a", "5", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := parseMarkerLine(tc.line, tc.style.delims())
			if !m.isBegin || m.name != tc.wantName || m.version != tc.wantVer || m.hash != tc.wantHash {
				t.Fatalf("parseMarkerLine(%q) = %+v", tc.line, m)
			}
		})
	}
}

func TestManagedSectionHashRoundTrip(t *testing.T) {
	body := "    desc: x\n"
	tests := []struct {
		name         string
		hash         string
		content      string
		wantUnedited bool
	}{
		{"stamped and unedited", ContentHash(body), body, true},
		{"stamped then edited", ContentHash(body), body + "    cmds: []\n", false},
		{"unstamped", "", body, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			block := RenderSection(MarkerStyleHash, ManagedSection{Name: "t", Version: "5", Hash: tc.hash, Content: body})
			block = strings.Replace(block, body, tc.content, 1)
			sections := ParseManagedSections(block, MarkerStyleHash)
			if len(sections) != 1 {
				t.Fatalf("parsed %d sections from %q", len(sections), block)
			}
			if sections[0].Hash != tc.hash {
				t.Fatalf("hash = %q, want %q", sections[0].Hash, tc.hash)
			}
			if got := sections[0].Unedited(); got != tc.wantUnedited {
				t.Fatalf("Unedited() = %v, want %v", got, tc.wantUnedited)
			}
			if got := ParseSectionDocument(block, MarkerStyleHash).Render(); got != block {
				t.Fatalf("round trip changed bytes:\n%q\n%q", got, block)
			}
		})
	}
}

func TestContentStampOrdering(t *testing.T) {
	body := "    desc: x\n"
	tests := []struct {
		name     string
		onDisk   string
		rendered string
		want     bool
	}{
		{"older patch", "5.0.2", "5.1.0", true},
		{"older major", "4.9.9", "5.0.0", true},
		{"prerelease of an older core", "5.0.2-alpha.1+h1", "5.1.0", true},
		{"v prefix", "v5.0.0", "5.1.0", true},
		{"same version", "5.1.0", "5.1.0", false},
		{"same core prereleases", "5.1.0-alpha.1", "5.1.0-alpha.2", false},
		{"newer on disk", "5.2.0", "5.1.0", false},
		{"dev on disk", "dev", "5.1.0", false},
		{"dev rendering", "5.0.0", "dev", false},
		{"unversioned on disk", "", "5.1.0", false},
		{"two-part version", "5.1", "5.2.0", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			disk := ManagedSection{Content: body, Hash: contentStamp(body, tc.onDisk)}
			ref := ManagedSection{Content: body + "    cmds: []\n", Hash: contentStamp(body, tc.rendered)}
			if got := disk.Upgradable(ref); got != tc.want {
				t.Fatalf("Upgradable() = %v, want %v (disk %q, ref %q)", got, tc.want, disk.Hash, ref.Hash)
			}
		})
	}
	edited := ManagedSection{Content: body + "    # mine\n", Hash: contentStamp(body, "4.0.0")}
	if edited.Upgradable(ManagedSection{Hash: contentStamp(body, "5.0.0")}) {
		t.Fatal("an edited body is upgradable")
	}
	if got := contentStamp(body, "5.1.0 bad"); got != ContentHash(body) {
		t.Fatalf("a version with whitespace was embedded: %q", got)
	}
}

// TestFreshTaskfileStampsEveryTask pins that a generated taskfile certifies
// every managed task body it wrote.
func TestFreshTaskfileStampsEveryTask(t *testing.T) {
	root, _ := generatedWorkspace(t)
	sections := ParseManagedSections(readRepoFile(t, root, taskfileFile), MarkerStyleHash)
	if len(sections) == 0 {
		t.Fatal("no managed sections in a fresh taskfile")
	}
	for _, s := range sections {
		if !s.Unedited() {
			t.Errorf("section %q hash %q does not certify its body", s.Name, s.Hash)
		}
	}
}

// stampSectionOnDisk rewrites a managed task body and its begin-marker hash, as
// an earlier golem (or a user edit, when hash does not match body) left it.
func stampSectionOnDisk(t *testing.T, root, name, body, hash string) {
	t.Helper()
	doc := ParseSectionDocument(readRepoFile(t, root, taskfileFile), MarkerStyleHash)
	if !doc.setStampedSection(ManagedSection{Name: name, Version: "5", Content: body, Hash: hash}) {
		t.Fatalf("no managed section %q", name)
	}
	writeRepoFile(t, root, taskfileFile, doc.Render())
}

// TestUpdateUpgradesUneditedSections is the upgrade behaviour table. "older" is
// the body an earlier template produced; the hash is what that golem stamped.
// Every row derives its older body from the current build-api template.
func TestUpdateUpgradesUneditedSections(t *testing.T) {
	const verboseArg = " {{.VERBOSE_ARG}}"
	changedLine := func(cur string) string { return strings.Replace(cur, verboseArg, "", 1) }
	droppedLine := func(cur string) string { return cur + "    silent: true\n" }
	withoutFirstLine := func(cur string) string {
		_, rest, _ := strings.Cut(cur, "\n")
		return rest
	}
	// The update runs as updateCLIVersion.
	stamped := func(body string) string { return contentStamp(body, "4.9.0") }
	stampedByNewer := func(body string) string { return contentStamp(body, "5.9.0") }
	unstamped := func(string) string { return "" }

	unchanged := func(cur string) string { return cur }

	tests := []struct {
		name string
		// onDisk derives the on-disk body from the current template.
		onDisk func(cur string) string
		// hashOf derives the stamped hash from the older template body.
		hashOf func(older string) string
		// edit is applied to the body after it was stamped (a user edit).
		edit            func(body string) string
		wantUpgraded    bool
		wantUnreconcile bool
	}{
		{name: "unedited, template changed a line", onDisk: changedLine, hashOf: stamped, wantUpgraded: true},
		{name: "unedited, template dropped a line", onDisk: droppedLine, hashOf: stamped, wantUpgraded: true},
		{
			name: "edited after stamping is reported, not replaced", onDisk: changedLine, hashOf: stamped,
			edit:            func(b string) string { return strings.Replace(b, "Build api project", "Build the api", 1) },
			wantUnreconcile: true,
		},
		{name: "unstamped body that is not the template keeps reporting", onDisk: changedLine, hashOf: unstamped, wantUnreconcile: true},
		{name: "newer CLI's changed line is kept as-is", onDisk: changedLine, hashOf: stampedByNewer},
		{name: "newer CLI's extra line is kept as-is", onDisk: droppedLine, hashOf: stampedByNewer},
		{name: "line a newer CLI dropped is not restored", onDisk: withoutFirstLine, hashOf: stampedByNewer},
		{
			name: "newer CLI's body edited after stamping is reconciled as before", onDisk: changedLine, hashOf: stampedByNewer,
			edit:            func(b string) string { return strings.Replace(b, "Build api project", "Build the api", 1) },
			wantUnreconcile: true,
		},
		{
			name: "line added inside pristine markers is kept", onDisk: unchanged, hashOf: stamped,
			edit: func(b string) string { return b + "    # my note\n" },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := generatedWorkspace(t)
			section := buildAPI
			current := sectionOnDisk(t, root, taskfileFile, section)
			older := tc.onDisk(sectionOnDisk(t, root, taskfileFile, section).Content)
			hash := tc.hashOf(older)
			body := older
			if tc.edit != nil {
				body = tc.edit(older)
			}
			stampSectionOnDisk(t, root, section, body, hash)

			res, err := UpdateWorkspace(root, updateCLIVersion, UpdateWorkspaceOptions{AssumeYes: true, Out: &strings.Builder{}})
			if err != nil {
				t.Fatalf("UpdateWorkspace: %v", err)
			}

			got := sectionOnDisk(t, root, taskfileFile, section)
			assertUpgradeOutcome(t, got, current, body, hash, tc.wantUpgraded)
			if gotU := len(res.Review.Unreconciled) > 0; gotU != tc.wantUnreconcile {
				t.Fatalf("unreconciled = %v, want %v (%v)", res.Review.Unreconciled, tc.wantUnreconcile, res.Review.Unreconciled)
			}
			assertStrictYAML(t, readRepoFile(t, root, taskfileFile))
			if !tc.wantUnreconcile {
				ctx := NewWizardContext(root) // drift as seen by the CLI that ran the update
				ctx.MajorVersion, ctx.CLIVersion = ParseMajorVersion(updateCLIVersion), updateCLIVersion
				if fd := driftFor(t, ctx, taskfileFile); fd.Drifted() {
					t.Fatalf("taskfile still drifted (state %s, sections %+v)", fd.State, fd.Sections)
				}
			}
		})
	}
}

// assertUpgradeOutcome checks a section after update: either replaced by the
// current template and restamped by the CLI that ran the update, or left
// byte-for-byte with its hash.
func assertUpgradeOutcome(t *testing.T, got, current ManagedSection, body, hash string, upgraded bool) {
	t.Helper()
	if upgraded {
		if got.Content != current.Content || got.Hash != contentStamp(current.Content, updateCLIVersion) {
			t.Fatalf("not upgraded: got %+v, want template %+v", got, current)
		}
		return
	}
	if got.Content != body {
		t.Fatalf("body changed:\n--- got ---\n%s\n--- want ---\n%s", got.Content, body)
	}
	if got.Hash != hash {
		t.Fatalf("hash = %q, want it kept as %q", got.Hash, hash)
	}
}

// TestUpdateStampsPristineUnstampedSection covers the adoption path: a marker
// with no hash around a body identical to the current template is stamped,
// so the next template change can upgrade it.
func TestUpdateStampsPristineUnstampedSection(t *testing.T) {
	root, ctx := generatedWorkspace(t)
	current := sectionOnDisk(t, root, taskfileFile, buildAPI)
	stampSectionOnDisk(t, root, buildAPI, current.Content, "")

	updateWorkspaceYes(t, root, false)

	want := contentStamp(current.Content, "5.0.0")
	if got := sectionOnDisk(t, root, taskfileFile, buildAPI); got.Hash != want {
		t.Fatalf("stamp = %q, want %q", got.Hash, want)
	}
	if fd := driftFor(t, ctx, taskfileFile); fd.Drifted() {
		t.Fatalf("taskfile still drifted (state %s)", fd.State)
	}
}

// TestGenerateNeverLaundersAnEditedBody pins that re-rendering a taskfile (the
// `generate all` path) carries each hash over verbatim instead of re-hashing the
// body on disk: an edited body must stay recognisably edited.
func TestGenerateNeverLaundersAnEditedBody(t *testing.T) {
	tests := []struct {
		name         string
		edit         func(string) string
		wantUnedited bool
	}{
		{name: "unedited stays certified", edit: func(b string) string { return b }, wantUnedited: true},
		{name: "edited stays uncertified", edit: func(b string) string { return b + "    # mine\n" }, wantUnedited: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root, ctx := generatedWorkspace(t)
			current := sectionOnDisk(t, root, taskfileFile, buildAPI)
			stampSectionOnDisk(t, root, buildAPI, tc.edit(current.Content), current.Hash)

			plan, err := RenderPlan(ctx)
			if err != nil {
				t.Fatalf("RenderPlan: %v", err)
			}
			if _, err := WritePlan(root, plan, true); err != nil {
				t.Fatalf("WritePlan: %v", err)
			}

			got := sectionOnDisk(t, root, taskfileFile, buildAPI)
			if got.Hash != current.Hash {
				t.Fatalf("hash = %q, want it carried over as %q", got.Hash, current.Hash)
			}
			if got.Unedited() != tc.wantUnedited {
				t.Fatalf("Unedited() = %v, want %v", got.Unedited(), tc.wantUnedited)
			}
		})
	}
}

// preMarker1066Body is the reported shape: a pre-marker task the user customised
// (extra vars, a pinned build image with an explanatory comment, extra steps).
const preMarker1066Body = `    desc: "Build api project"
    vars:
      PROJECT_DIR: "{{.ROOT_DIR}}/projects/api"
    cmds:
      - task: clean-project
        vars:
          PROJECT_NAME: api
      - cmd: mkdir -p artifacts/projects/api
      # Pin an EXACT image: the floating tag cannot build this target.
      - cmd: gol build go api --build-image example.com/sdk/10:2.1.29 {{.SKIP_VALIDATION_ARG}} {{.VERBOSE_ARG}}
      - cmd: cp -r projects/api/artifacts/* artifacts/projects/api/
`

// TestPreMarkerCustomisedTaskSurvivesEveryWritePath is a regression test:
// no write path — update, update --force-managed-sections, or generate — may
// replace a customised pre-marker task with the template body.
func TestPreMarkerCustomisedTaskSurvivesEveryWritePath(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T, root string, ctx *WizardContext)
	}{
		{"update --yes", func(t *testing.T, root string, _ *WizardContext) { updateWorkspaceYes(t, root, false) }},
		{"update --yes --force-managed-sections", func(t *testing.T, root string, _ *WizardContext) {
			updateWorkspaceYes(t, root, false)
			updateWorkspaceYes(t, root, true)
		}},
		{"generate all", func(t *testing.T, root string, ctx *WizardContext) {
			plan, err := RenderPlan(ctx)
			if err != nil {
				t.Fatalf("RenderPlan: %v", err)
			}
			if _, err := WritePlan(root, plan, true); err != nil {
				t.Fatalf("WritePlan: %v", err)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root, ctx := preMarkerWorkspace(t)
			original := taskBodyOnDisk(t, root, buildAPI)
			writeRepoFile(t, root, taskfileFile, strings.Replace(readRepoFile(t, root, taskfileFile), original, preMarker1066Body, 1))

			tc.run(t, root, ctx)

			if got := taskBodyOnDisk(t, root, buildAPI); got != preMarker1066Body {
				t.Fatalf("customised task replaced:\n%s", got)
			}
			if _, marked := sectionContentByName(ParseManagedSections(readRepoFile(t, root, taskfileFile), MarkerStyleHash))[buildAPI]; marked {
				t.Fatal("customised pre-marker task was claimed with markers")
			}
		})
	}
}

// TestNewerBodySurvivesReconcilingItsFile pins the reconcile half of the
// newer-body guard: when another section drifts, the file is reconciled as a
// whole, and a body a newer CLI wrote (here missing a line this older template
// has) must come through untouched rather than be repaired toward the older
// template.
func TestNewerBodySurvivesReconcilingItsFile(t *testing.T) {
	root, _ := generatedWorkspace(t)
	current := sectionOnDisk(t, root, taskfileFile, buildAPI)
	_, newer, _ := strings.Cut(current.Content, "\n")
	stamp := contentStamp(newer, "5.9.0")
	stampSectionOnDisk(t, root, buildAPI, newer, stamp)
	setSectionOnDisk(t, root, taskfileFile, "clean-projects", "5", "    desc: Clean all project artifacts\n")

	res := updateWorkspaceYes(t, root, false)

	if len(res.Review.Unreconciled) != 0 {
		t.Fatalf("unreconciled: %v", res.Review.Unreconciled)
	}
	got := sectionOnDisk(t, root, taskfileFile, buildAPI)
	if got.Content != newer || got.Hash != stamp {
		t.Fatalf("newer body changed: %+v", got)
	}
	if !strings.Contains(sectionOnDisk(t, root, taskfileFile, "clean-projects").Content, "rm -rf artifacts/projects") {
		t.Fatal("the drifted sibling section was not repaired")
	}
}
