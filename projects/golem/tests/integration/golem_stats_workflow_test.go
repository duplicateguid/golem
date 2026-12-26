//go:build integration && linux

package integration

import (
	"cmp"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// golem-stats.yaml scans the SBOMs of a run before it saves the run. The steps
// run here with a fake gol and gh, and a local repository as the remote.

const (
	statsWorkflow    = "golem-stats.yaml"
	statsSaveJob     = "save"
	statsPrepareStep = "prepare"
	statsRepoStep    = "repo"
	statsImagesStep  = "images"
	statsScanStep    = "scan"
	statsSaveName    = "Save the times of this run"
	statsBranch      = "golem-stats"
	statsGolemFile   = "golem-file"
	statsSBOMs       = "sboms"
	statsRecords     = "records"
	statsRunsFile    = "runs.jsonl"
	statsScansFile   = "scans.jsonl"
	statsCardFile    = "stats.svg"
	statsWarning     = "::warning::"
	statsSuccess     = "success"
	statsFailure     = "failure"
	statsNewCIHelp   = "--detail --dir --golem-file --list --scans"
	statsRecordHelp  = "--record-dir"
	statsRepoCopy    = "artifacts/sboms/repo-app.spdx.json"
	statsSecret      = "CVE-2026-1"

	envFakeCIHelp    = "FAKE_CI_HELP"
	envFakeScanHelp  = "FAKE_SCAN_HELP"
	envFakeFile      = "FAKE_GOLEM_FILE"
	envFakeFileError = "FAKE_GOLEM_FILE_ERROR"
	envFakeNoRecord  = "FAKE_NO_RECORD"
	envFakeScanExit  = "FAKE_SCAN_EXIT"
	envFakeSeen      = "FAKE_SEEN"
	envFakeCalls     = "FAKE_CALLS"
	envFakeBadScans  = "FAKE_BAD_SCANS"
	envFakeSaveFails = "FAKE_SAVE_FAILS"
	envFakeFailures  = "FAKE_GOLEM_FILE_FAILURES"
	envFakeReads     = "FAKE_READS"
	envFakeSleeps    = "FAKE_SLEEPS"
	envScansMaxBytes = "SCANS_MAX_BYTES"

	statsEnvGolemFile = "GOLEM_FILE"
	statsEnvScans     = "SCANS"
	statsBadGateway   = "HTTP 502"
	statsOldCIHelp    = "--dir --list"
	statsKeptScans    = "full"
	statsKeepAll      = " --detail full"

	// statsFakeGol prints a finding and a workflow command when it scans, which
	// the step must not pass on. As the plugin does, it brings scans.jsonl down
	// to the detail level with and without --scans.
	statsFakeGol = `#!/bin/sh
case "$*" in
"stats ci --help") echo "$FAKE_CI_HELP" ;;
"validate security --help") echo "$FAKE_SCAN_HELP" ;;
"validate security --skip-preflight --record-dir "*)
  find . -type f | sed 's|^\./||' | sort > "$FAKE_SEEN"
  echo "::error::CVE-2026-1 in openssl"
  echo "CVE-2026-1" >&2
  if [ -z "$FAKE_NO_RECORD" ]; then mkdir -p "$5"; echo '{}' > "$5/app.jsonl"; fi
  exit "${FAKE_SCAN_EXIT:-0}" ;;
"stats ci --dir "*" --list") ;;
"stats ci --dir "*)
  echo "$*" >> "$FAKE_CALLS"
  cat > "$4/runs.jsonl"
  if [ -n "$FAKE_SAVE_FAILS" ]; then exit 1; fi
  echo '<svg/>' > "$4/stats.svg"
  case "$*" in
  *" --scans "*)
    if [ -n "$FAKE_BAD_SCANS" ]; then exit 1; fi
    echo scanned > "$4/scans.jsonl" ;;
  *" --detail full"*) ;;
  *) if [ -e "$4/scans.jsonl" ]; then echo reduced > "$4/scans.jsonl"; fi ;;
  esac ;;
*) echo "unexpected: gol $*" >&2; exit 1 ;;
esac
`
	// statsFakeGh answers like gh: the body of an error goes to standard output.
	statsFakeGh = `#!/bin/sh
case "$*" in
"auth setup-git "*) ;;
*"/contents/.golem.yaml?ref=abc123"*)
  echo read >> "$FAKE_READS"
  if [ -n "$FAKE_GOLEM_FILE_ERROR" ] &&
    { [ -z "$FAKE_GOLEM_FILE_FAILURES" ] || [ "$(wc -l < "$FAKE_READS")" -le "$FAKE_GOLEM_FILE_FAILURES" ]; }; then
    echo '{"message":"no"}'; echo "gh: no ($FAKE_GOLEM_FILE_ERROR)" >&2; exit 1
  fi
  printf '%s' "$FAKE_GOLEM_FILE" ;;
*"/runs/7 --jq .workflow_id") echo 9 ;;
*"/runs/7 --jq "*) printf '7\t1\tpush\tabc123\n' ;;
*"/workflows/9/runs?"*) echo '{"workflow_runs":[]}' ;;
*"/runs/7/jobs?"*) echo '{"name":"build"}' ;;
*) echo "unexpected: gh $*" >&2; exit 1 ;;
esac
`
)

// statsFakes puts the fakes in front of PATH and sets what they answer.
func statsFakes(t *testing.T, env map[string]string) {
	t.Helper()
	bin := t.TempDir()
	writeExecutable(t, filepath.Join(bin, "gol"), statsFakeGol)
	writeExecutable(t, filepath.Join(bin, "gh"), statsFakeGh)
	// The retries do not wait in a test.
	writeExecutable(t, filepath.Join(bin, "sleep"), "#!/bin/sh\necho \"$*\" >> \"$FAKE_SLEEPS\"\n")
	all := map[string]string{
		"PATH":              bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"GITHUB_REPOSITORY": "acme/shop", "GITHUB_SHA": "abc123", "GITHUB_RUN_ID": "7",
		"GITHUB_SERVER_URL": "https://github.com",
		envFakeCIHelp:       statsNewCIHelp, envFakeScanHelp: statsRecordHelp,
		envFakeFile: "", envFakeFileError: "", envFakeNoRecord: "", envFakeScanExit: "",
		envFakeBadScans: "", envFakeSaveFails: "", envFakeFailures: "", envScansMaxBytes: "",
		envFakeReads: filepath.Join(bin, "reads"), envFakeSleeps: filepath.Join(bin, "sleeps"),
		envFakeSeen: filepath.Join(bin, "seen"), envFakeCalls: filepath.Join(bin, "calls"),
	}
	maps.Copy(all, env)
	for key, value := range all {
		t.Setenv(key, value)
	}
}

// statsStep is the step of the save job that match accepts.
func statsStep(t *testing.T, what string, match func(jobStep) bool) jobStep {
	t.Helper()
	return findJobStep(t, readWorkflowJob(t, statsWorkflow, statsSaveJob), what, match).step
}

func requireWarning(t *testing.T, log string, want bool) {
	t.Helper()
	if got := strings.Contains(log, statsWarning); got != want {
		t.Errorf("warned = %t, want %t:\n%s", got, want, log)
	}
}

// requireStatsOutput checks whether a step set the output name.
func requireStatsOutput(t *testing.T, outputs map[string]string, name string, want bool) {
	t.Helper()
	if got := outputs[name] != ""; got != want {
		t.Errorf("%s = %q, want one: %t", name, outputs[name], want)
	}
}

// readStatsGolemFile is what the golem file of the outputs holds, "" for none.
func readStatsGolemFile(t *testing.T, outputs map[string]string) string {
	t.Helper()
	if outputs[statsGolemFile] == "" {
		return ""
	}
	return readFileOrEmpty(t, outputs[statsGolemFile])
}

func TestGolemStatsPrepare(t *testing.T) {
	const full = "stats:\n  ci:\n    detail: full\n"
	tests := []struct {
		name string
		env  map[string]string
		// wantFile is what the golem file holds; "" means that there is none.
		wantFile                       string
		wantGolemFile, wantScan, warns bool
		wantReads                      int
	}{
		{name: "everything there", env: map[string]string{envFakeFile: full},
			wantFile: full, wantGolemFile: true, wantScan: true, wantReads: 1},
		{name: "no .golem.yaml", env: map[string]string{envFakeFileError: "HTTP 404"},
			wantGolemFile: true, wantScan: true, wantReads: 1},
		{name: "the read works on the last attempt",
			env:      map[string]string{envFakeFile: full, envFakeFileError: statsBadGateway, envFakeFailures: "2"},
			wantFile: full, wantGolemFile: true, wantScan: true, wantReads: 3},
		{name: "no .golem.yaml after a failed read",
			env:           map[string]string{envFakeFileError: "HTTP 404", envFakeFailures: "1"},
			wantGolemFile: true, wantScan: true, wantReads: 1},
		{name: ".golem.yaml cannot be read", env: map[string]string{envFakeFileError: statsBadGateway},
			warns: true, wantReads: 3},
		{name: "plugin without the flags", env: map[string]string{envFakeCIHelp: statsOldCIHelp}, warns: true},
		{name: "plugin without --golem-file", env: map[string]string{envFakeCIHelp: "--detail --scans"}, warns: true},
		{name: "plugin without --detail", env: map[string]string{envFakeCIHelp: "--golem-file --scans"}, warns: true},
		{name: "gol without --record-dir", env: map[string]string{envFakeFile: full, envFakeScanHelp: "--plan"},
			wantFile: full, wantGolemFile: true, warns: true, wantReads: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			statsFakes(t, tt.env)
			step := statsStep(t, "the preparation", stepWithID(statsPrepareStep))
			outputs, log, err := runGateScript(t, step, t.TempDir(), map[string]string{})
			if err != nil {
				t.Fatalf("%v\n%s", err, log)
			}
			requireWarning(t, log, tt.warns)
			requireStatsOutput(t, outputs, statsGolemFile, tt.wantGolemFile)
			requireStatsOutput(t, outputs, statsSBOMs, tt.wantScan)
			if got := readStatsGolemFile(t, outputs); got != tt.wantFile {
				t.Errorf("the golem file holds %q, want %q", got, tt.wantFile)
			}
			requireStatsRetries(t, tt.wantReads)
		})
	}
}

// requireStatsRetries checks how often .golem.yaml was read, with a short wait
// before each new attempt. A missing file is read once.
func requireStatsRetries(t *testing.T, reads int) {
	t.Helper()
	if got := strings.Count(readFileOrEmpty(t, os.Getenv(envFakeReads)), "\n"); got != reads {
		t.Errorf(".golem.yaml was read %d times, want %d", got, reads)
	}
	want := strings.Repeat("2\n", max(0, reads-1))
	if got := readFileOrEmpty(t, os.Getenv(envFakeSleeps)); got != want {
		t.Errorf("waited %q between the reads, want %q", got, want)
	}
}

// TestGolemStatsUnreadGolemFile runs the preparation and then the save with what
// it left: findings saved before stay, and no scan is added.
func TestGolemStatsUnreadGolemFile(t *testing.T) {
	statsFakes(t, map[string]string{envFakeFileError: statsBadGateway})
	prepare := statsStep(t, "the preparation", stepWithID(statsPrepareStep))
	outputs, log, err := runGateScript(t, prepare, t.TempDir(), map[string]string{})
	if err != nil {
		t.Fatalf("%v\n%s", err, log)
	}
	requireWarning(t, log, true)
	remote := statsRemote(t, statsKeptScans+"\n")
	_, log, err = runStatsSave(t, remote, outputs[statsGolemFile], outputs[statsRecords])
	if err != nil {
		t.Fatalf("%v\n%s", err, log)
	}
	requireStatsCalls(t, []string{statsKeepAll})
	requireStatsBranch(t, remote, statsKeptScans)
}

func runStatsSave(t *testing.T, remote, golemFile, scans string) (map[string]string, string, error) {
	t.Helper()
	return runGateScript(t, statsStep(t, "the save", stepNamed(statsSaveName)), t.TempDir(), map[string]string{
		"STATS_BRANCH": statsBranch, "DEFAULT_BRANCH": gateDefaultBranch, "REMOTE": remote,
		statsEnvGolemFile: golemFile, statsEnvScans: scans,
	})
}

func TestGolemStatsScan(t *testing.T) {
	const (
		repoSBOM  = "repo/app.spdx.json"
		repoScan  = "repo/scan/app.syft.json"
		imageSBOM = "images/app.spdx.json"
		imageCopy = "artifacts/sboms/image-app.spdx.json"
		oddName   = "images/$(touch pwned) ::error::x.spdx.json"
	)
	both := []string{repoSBOM, repoScan, imageSBOM}
	bothSeen := []string{imageCopy, statsRepoCopy, "artifacts/sboms/scan/repo-app.syft.json"}
	tests := []struct {
		name                string
		files               []string
		env                 map[string]string
		repo, images        string
		link                string // a link to a file, in the downloads
		wantSeen            []string
		wantRecords, warned bool
	}{
		{name: "repository and image of one name", files: both, wantSeen: bothSeen, wantRecords: true},
		{name: "no SBOMs"},
		{name: "other files are left out", files: []string{repoSBOM, "repo/.grype.yaml", "repo/taskfile.yml", "repo/x.json"},
			wantSeen: []string{statsRepoCopy}, wantRecords: true},
		{name: "a link is left out", files: []string{repoSBOM}, link: "images/evil.spdx.json",
			wantSeen: []string{statsRepoCopy}, wantRecords: true},
		{name: "a linked scan SBOM is left out", files: []string{repoSBOM}, link: repoScan,
			wantSeen: []string{statsRepoCopy}, wantRecords: true},
		{name: "a name that looks like code", files: []string{oddName},
			wantSeen: []string{"artifacts/sboms/image-$(touch pwned) ::error::x.spdx.json"}, wantRecords: true},
		{name: "one download failed", files: both, images: statsFailure,
			wantSeen: bothSeen[1:], wantRecords: true, warned: true},
		{name: "both downloads failed", files: both, repo: statsFailure, images: statsFailure, warned: true},
		{name: "the scan failed", files: both, env: map[string]string{envFakeNoRecord: "1", envFakeScanExit: "1"},
			wantSeen: bothSeen, warned: true},
		{name: "the scan saved nothing", files: both, env: map[string]string{envFakeNoRecord: "1"},
			wantSeen: bothSeen, warned: true},
		{name: "the scan failed for one SBOM", files: both, env: map[string]string{envFakeScanExit: "1"},
			wantSeen: bothSeen, wantRecords: true, warned: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			statsFakes(t, tt.env)
			sboms := statsDownloads(t, tt.files, tt.link)
			outputs, log, err := runGateScript(t, statsStep(t, "the scan", stepWithID(statsScanStep)), t.TempDir(), map[string]string{
				"SBOMS": sboms, "REPO_OUTCOME": cmp.Or(tt.repo, statsSuccess), "IMAGES_OUTCOME": cmp.Or(tt.images, statsSuccess),
			})
			if err != nil {
				t.Fatalf("%v\n%s", err, log)
			}
			requireWarning(t, log, tt.warned)
			if strings.Contains(log, statsSecret) || strings.Contains(log, "::error::") {
				t.Errorf("the log shows what the scan printed:\n%s", log)
			}
			seen := strings.FieldsFunc(readFileOrEmpty(t, os.Getenv(envFakeSeen)), func(r rune) bool { return r == '\n' })
			slices.Sort(seen)
			if !slices.Equal(seen, tt.wantSeen) {
				t.Errorf("scanned in a directory with %q, want %q", seen, tt.wantSeen)
			}
			requireStatsOutput(t, outputs, statsRecords, tt.wantRecords)
		})
	}
}

// statsDownloads is a directory with what the download steps left: files, and a
// link to a real SBOM at link unless it is "".
func statsDownloads(t *testing.T, files []string, link string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range files {
		writeStatsFile(t, filepath.Join(dir, name), "{}")
	}
	if link == "" {
		return dir
	}
	outside := filepath.Join(t.TempDir(), "outside.json")
	writeFile(t, outside, "{}")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, link)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, link)); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeStatsFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, content)
}

// statsRemote is a bare repository. With scans it has a stats branch that holds
// a scan file from before, with that content.
func statsRemote(t *testing.T, scans string) string {
	t.Helper()
	remote := t.TempDir()
	statsGit(t, remote, "init", "-q", "--bare")
	if scans == "" {
		return remote
	}
	r := newGateRepo(t)
	for _, name := range []string{statsRunsFile, statsScansFile, statsCardFile} {
		writeFile(t, filepath.Join(r.dir, name), statsKeptScans+"\n")
	}
	writeFile(t, filepath.Join(r.dir, statsScansFile), scans)
	r.git("add", ".")
	r.git("commit", "-q", "-m", "before")
	r.git("push", "-q", remote, "HEAD:refs/heads/"+statsBranch)
	return remote
}

func statsGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestGolemStatsSave(t *testing.T) {
	const (
		golemFile = "/work/golem.yaml"
		records   = "/work/records"
		withFile  = " --golem-file " + golemFile
		withScans = " --scans " + records
	)
	tests := []struct {
		name           string
		golemFile      string
		scans          string
		before         bool // the branch has a scan file
		env            map[string]string
		wantCalls      []string // the arguments after the directory
		wantScans      string   // the scan file on the branch, "" for none
		warned, failed bool
	}{
		{name: "plugin without the flags", before: true, env: map[string]string{envFakeCIHelp: statsOldCIHelp},
			wantCalls: []string{""}, wantScans: "reduced"},
		{name: "settings not known", before: true,
			wantCalls: []string{statsKeepAll}, wantScans: statsKeptScans},
		{name: "a scan without settings is not added", scans: records, before: true,
			wantCalls: []string{statsKeepAll}, wantScans: statsKeptScans},
		{name: "a run without a scan", golemFile: golemFile, wantCalls: []string{withFile}},
		{name: "the first scan", golemFile: golemFile, scans: records,
			wantCalls: []string{withFile + withScans}, wantScans: "scanned"},
		{name: "a scan after others", golemFile: golemFile, scans: records, before: true,
			wantCalls: []string{withFile + withScans}, wantScans: "scanned"},
		{name: "findings are removed without a scan", golemFile: golemFile, before: true,
			wantCalls: []string{withFile}, wantScans: "reduced"},
		{name: "a scan that cannot be saved", golemFile: golemFile, scans: records, before: true,
			env:       map[string]string{envFakeBadScans: "1"},
			wantCalls: []string{withFile + withScans, withFile}, wantScans: "reduced", warned: true},
		{name: "nothing can be saved", golemFile: golemFile, before: true,
			env:       map[string]string{envFakeSaveFails: "1"},
			wantCalls: []string{withFile}, wantScans: statsKeptScans, failed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			statsFakes(t, tt.env)
			before := ""
			if tt.before {
				before = statsKeptScans + "\n"
			}
			remote := statsRemote(t, before)
			_, log, err := runStatsSave(t, remote, tt.golemFile, tt.scans)
			if (err != nil) != tt.failed {
				t.Fatalf("error = %v, want one: %t\n%s", err, tt.failed, log)
			}
			requireWarning(t, log, tt.warned)
			requireStatsCalls(t, tt.wantCalls)

			requireStatsBranch(t, remote, tt.wantScans)
		})
	}
}

// TestGolemStatsScansLimit saves with a small limit on the scan file. Without
// settings the plugin leaves the file of the branch as it is.
func TestGolemStatsScansLimit(t *testing.T) {
	const (
		first  = "scan-1"
		second = "scan-2"
		third  = "scan-3"
		large  = "a-scan-that-is-over-the-limit-on-its-own"
	)
	lines := func(records ...string) string { return strings.Join(records, "\n") + "\n" }
	tests := []struct {
		name   string
		max    string // "" is the limit of the workflow
		before string
		broken bool // awk fails
		want   string
		// wantWarning is what the warning says, "" for none.
		wantWarning string
	}{
		{name: "the limit of the workflow", before: lines(first, large), want: lines(first, large)},
		{name: "under the limit", max: "100", before: lines(first, second), want: lines(first, second)},
		{name: "at the limit", max: "14", before: lines(first, second), want: lines(first, second)},
		{name: "the oldest are dropped", max: "20", before: lines(first, second, third),
			want: lines(second, third), wantWarning: "dropped the 1 oldest scans, and 0 scans"},
		{name: "one byte over", max: "13", before: lines(first, second),
			want: lines(second), wantWarning: "dropped the 1 oldest scans, and 0 scans"},
		{name: "a record over the limit on its own", max: "20", before: lines(first, second, large),
			want: lines(first, second), wantWarning: "dropped the 0 oldest scans, and 1 scans"},
		{name: "only a record over the limit", max: "20", before: lines(large),
			want: "", wantWarning: "dropped the 0 oldest scans, and 1 scans"},
		{name: "the file cannot be cut", max: "7", before: lines(first, second), broken: true,
			want: lines(first, second), wantWarning: "Could not bring scans.jsonl down"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			statsFakes(t, map[string]string{envScansMaxBytes: tt.max})
			if tt.broken {
				bin := t.TempDir()
				writeExecutable(t, filepath.Join(bin, "awk"), "#!/bin/sh\nexit 1\n")
				t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			}
			remote := statsRemote(t, tt.before)
			_, log, err := runStatsSave(t, remote, "", "")
			if err != nil {
				t.Fatalf("%v\n%s", err, log)
			}
			requireWarning(t, log, tt.wantWarning != "")
			if !strings.Contains(log, tt.wantWarning) {
				t.Errorf("the log does not say %q:\n%s", tt.wantWarning, log)
			}
			// show fails when the branch does not have the file, so an empty one is
			// told apart from none.
			if got := statsGit(t, remote, "show", statsBranch+":"+statsScansFile); got != strings.TrimSpace(tt.want) {
				t.Errorf("the branch has the scans %q, want %q", got, tt.want)
			}
			if got := statsGit(t, remote, "show", statsBranch+":"+statsRunsFile); !strings.Contains(got, `"id":7`) {
				t.Errorf("the times of the run were not saved: %q", got)
			}
		})
	}
}

// requireStatsBranch checks what the stats branch holds: one commit, and the scan
// file with scans, unless that is "".
func requireStatsBranch(t *testing.T, remote, scans string) {
	t.Helper()
	want := []string{statsRunsFile, statsCardFile}
	if scans != "" {
		want = []string{statsRunsFile, statsScansFile, statsCardFile}
		if got := statsGit(t, remote, "show", statsBranch+":"+statsScansFile); got != scans {
			t.Errorf("the branch has the scans %q, want %q", got, scans)
		}
	}
	if files := strings.Fields(statsGit(t, remote, "ls-tree", "--name-only", statsBranch)); !slices.Equal(files, want) {
		t.Errorf("the branch holds %v, want %v", files, want)
	}
	if got := statsGit(t, remote, "rev-list", "--count", statsBranch); got != "1" {
		t.Errorf("the branch has %s commits, want 1", got)
	}
}

// requireStatsCalls compares what followed `stats ci --dir <dir>` in each call.
func requireStatsCalls(t *testing.T, want []string) {
	t.Helper()
	var got []string
	for line := range strings.Lines(readFileOrEmpty(t, os.Getenv(envFakeCalls))) {
		_, args, _ := strings.Cut(strings.TrimSpace(line), "--dir ")
		_, rest, found := strings.Cut(args, " ")
		if found {
			rest = " " + rest
		}
		got = append(got, rest)
	}
	if !slices.Equal(got, want) {
		t.Errorf("gol stats ci was called with %q, want %q", got, want)
	}
}

// TestGolemStatsScanSteps pins how the scan is wired: it cannot fail the job, the
// step that reads the SBOMs has no token, and the names are those the builds use.
func TestGolemStatsScanSteps(t *testing.T) {
	job := readWorkflowJob(t, statsWorkflow, statsSaveJob)
	wantPermissions := map[string]string{permissionsContents: "write", "actions": "read"}
	if !maps.Equal(job.Permissions, wantPermissions) {
		t.Errorf("permissions = %v, want exactly %v", job.Permissions, wantPermissions)
	}
	requireUnconditional(t, statsWorkflow, findJobStep(t, job, "the save", stepNamed(statsSaveName)))

	const whenSBOMs = "${{ steps.prepare.outputs.sboms != '' }}"
	conditions := map[string]string{
		statsPrepareStep: "", statsRepoStep: whenSBOMs, statsImagesStep: whenSBOMs, statsScanStep: whenSBOMs,
	}
	for id, want := range conditions {
		step := findJobStep(t, job, id, stepWithID(id)).step
		if step.If != want {
			t.Errorf("%s: if = %q, want %q", id, step.If, want)
		}
		if step.ContinueOnError != true {
			t.Errorf("%s: continue-on-error = %v, want true", id, step.ContinueOnError)
		}
	}

	requireNoToken(t, "the scan step", findJobStep(t, job, "the scan", stepWithID(statsScanStep)).step.Env)
	requireNoToken(t, "every step of the job", job.Env)

	requireStatsWiring(t, job)

	uploads := map[string]string{statsRepoStep: "golem-build-projects.yaml", statsImagesStep: "golem-build-docker.yaml"}
	for id, file := range uploads {
		pattern := findJobStep(t, job, id, stepWithID(id)).step.With["pattern"]
		findJobStep(t, readWorkflowJob(t, file, "build"), "the upload of "+pattern, func(s jobStep) bool {
			return strings.HasPrefix(s.Uses, "actions/upload-artifact@") && s.With["name"] == pattern
		})
	}
}

// requireStatsWiring pins what each step hands to the next. The names are those
// the script tests read and set.
func requireStatsWiring(t *testing.T, job workflowJob) {
	t.Helper()
	output := func(step, name string) string { return "${{ steps." + step + ".outputs." + name + " }}" }
	outcome := func(step string) string { return "${{ steps." + step + ".outcome }}" }
	sboms := output(statsPrepareStep, statsSBOMs)

	paths := map[string]string{statsRepoStep: sboms + "/repo", statsImagesStep: sboms + "/images"}
	for id, want := range paths {
		if got := findJobStep(t, job, id, stepWithID(id)).step.With["path"]; got != want {
			t.Errorf("%s: path = %q, want %q", id, got, want)
		}
	}

	envs := []struct {
		what  string
		match func(jobStep) bool
		want  map[string]string
	}{
		{"the scan", stepWithID(statsScanStep), map[string]string{
			"SBOMS": sboms, "REPO_OUTCOME": outcome(statsRepoStep), "IMAGES_OUTCOME": outcome(statsImagesStep),
		}},
		{"the save", stepNamed(statsSaveName), map[string]string{
			statsEnvGolemFile: output(statsPrepareStep, statsGolemFile),
			statsEnvScans:     output(statsScanStep, statsRecords),
			"GH_TOKEN":        "${{ github.token }}",
			"STATS_BRANCH":    "${{ inputs.stats-branch }}",
			"DEFAULT_BRANCH":  "${{ github.event.repository.default_branch }}",
			"REMOTE":          "${{ github.server_url }}/${{ github.repository }}",
		}},
	}
	for _, e := range envs {
		if got := findJobStep(t, job, e.what, e.match).step.Env; !maps.Equal(got, e.want) {
			t.Errorf("%s: env = %v, want %v", e.what, got, e.want)
		}
	}
}

func requireNoToken(t *testing.T, where string, env map[string]string) {
	t.Helper()
	for name, value := range env {
		if strings.Contains(value, "token") || strings.Contains(value, "secrets.") {
			t.Errorf("%s has a token in %s", where, name)
		}
	}
}
