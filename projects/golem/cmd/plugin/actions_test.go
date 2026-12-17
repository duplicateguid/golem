package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// localPlugin is a plugin directory outside the store, to install from.
func localPlugin(t *testing.T, name, version, extra string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	writePlugin(t, dir, manifestText(name, version, extra))
	return dir
}

// onlyResult is the one result of an action document on stdout.
func onlyResult(t *testing.T, stdout, action string) actionResult {
	t.Helper()
	checkSchemaFirst(t, stdout)
	doc := decode[actionDoc](t, stdout)
	if doc.Action != action || len(doc.Results) != 1 {
		t.Fatalf("document = %+v, want one %s result", doc, action)
	}
	res := doc.Results[0]
	if (res.Error == nil) != (doc.Error == nil) {
		t.Errorf("result error %+v and document error %+v disagree", res.Error, doc.Error)
	}
	return res
}

func TestInstallJSON(t *testing.T) {
	e := newTestEnv(t)
	source := localPlugin(t, notesPlugin, "0.3.0", "")

	stdout, _, err := runPlugin(t, "", "install", source, "--json")
	if err != nil {
		t.Fatalf("install --json: %v", err)
	}
	got := onlyResult(t, stdout, actionInstall)
	want := actionResult{Name: notesPlugin, Status: resultInstalled, To: "0.3.0", Message: "installed v0.3.0"}
	if got != want {
		t.Errorf("result = %+v, want %+v", got, want)
	}

	stdout, _, err = runPlugin(t, "", "install", source, "--json")
	if err == nil {
		t.Fatal("a second install of the directory succeeded")
	}
	got = onlyResult(t, stdout, actionInstall)
	if got.Status != resultFailed || got.Name != notesPlugin || got.From != "0.3.0" {
		t.Errorf("result = %+v, want notes failed from 0.3.0", got)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "plugins", notesPlugin)); err != nil {
		t.Errorf("plugin not installed: %v", err)
	}
}

// A release install reports the repo it came from, and a second one of the
// same version keeps the copy.
func TestInstallJSON_Release(t *testing.T) {
	e := newTestEnv(t)
	e.cache(t, cached(coreRepo, index.TrackCore, offering(provPlugin)))
	r := newReleaseServer(t)
	r.publish(t, "v"+testGol, platformAsset(provPlugin), "1.0.0", "")

	for _, want := range []actionResult{
		{Status: resultInstalled, Message: "installed v1.0.0"},
		{Status: resultAlreadyInstalled, From: "1.0.0", Message: "v1.0.0 already installed"},
	} {
		want.Name, want.To, want.Repo = provPlugin, "1.0.0", coreRepo
		stdout, _, err := runPlugin(t, "", "install", coreRepo+":"+provPlugin, "--json")
		if err != nil {
			t.Fatalf("install --json: %v\n%s", err, stdout)
		}
		if got := onlyResult(t, stdout, actionInstall); got != want {
			t.Errorf("result = %+v, want %+v", got, want)
		}
	}
}

// A hook's output goes to stderr, so stdout holds the document only.
func TestInstallJSON_HookOutputOnStderr(t *testing.T) {
	newTestEnv(t)
	source := localPlugin(t, notesPlugin, "0.3.0", "hooks:\n  install: echo building-notes\n")

	stdout, _, err := runPlugin(t, "", "install", source, "--json")
	if err != nil {
		t.Fatalf("install --json: %v", err)
	}
	if strings.Contains(stdout, "building-notes") {
		t.Errorf("stdout holds hook output:\n%s", stdout)
	}
	onlyResult(t, stdout, actionInstall)
}

func TestInstallFailures(t *testing.T) {
	newTestEnv(t)
	source := localPlugin(t, notesPlugin, "0.3.0", "")

	stdout, _, err := runPlugin(t, "", "install", source, "--repo", extrasRepo, "--json")
	if err == nil {
		t.Fatal("install of a directory with --repo succeeded")
	}
	got := onlyResult(t, stdout, actionInstall)
	if got.Status != resultFailed || got.Error == nil || got.Error.Code != codeInternal {
		t.Errorf("result = %+v, want a failed result", got)
	}

	stdout, _, err = runPlugin(t, "", "install", source, "--from-source", "org/repo", "--repo", extrasRepo)
	if err == nil || stdout != "" {
		t.Errorf("err = %v, stdout = %q, want an error and no output", err, stdout)
	}
}

func TestUpdateSingleJSON(t *testing.T) {
	tests := []struct {
		name       string
		plugin     string
		wantStatus string
		wantCode   string
	}{
		{name: "local copy", plugin: notesPlugin, wantStatus: resultUpdated},
		{name: "no source", plugin: lintPlugin, wantStatus: resultSkipped},
		{name: "not installed", plugin: clusterPlugin, wantStatus: resultFailed, wantCode: codeNotInstalled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			requireNone(t)
			source := localPlugin(t, notesPlugin, "0.3.0", "")
			e.install(t, notesPlugin, manifestText(notesPlugin, "0.2.0",
				"source:\n  type: local\n  local-path: "+source+"\n"))
			e.install(t, lintPlugin, manifestText(lintPlugin, "1.0.0", ""))

			stdout, _, err := runPlugin(t, "", "update", tt.plugin, "--json")
			if (err != nil) != (tt.wantCode != "") {
				t.Fatalf("err = %v", err)
			}
			got := onlyResult(t, stdout, actionUpdate)
			if got.Status != tt.wantStatus {
				t.Errorf("status = %q, want %q (%+v)", got.Status, tt.wantStatus, got)
			}
			if tt.wantCode != "" && (got.Error == nil || got.Error.Code != tt.wantCode) {
				t.Errorf("error = %+v, want code %q", got.Error, tt.wantCode)
			}
		})
	}
}

// A release plugin goes through the same states under --json as in text, and
// a changed asset exits 4 with its code.
func TestUpdateJSON_Release(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		publish    func(t *testing.T, r *releaseServer)
		wantStatus string
		wantCode   string
		wantExit   int
	}{
		{
			name: "up to date",
			args: []string{provPlugin},
			publish: func(t *testing.T, r *releaseServer) {
				r.publish(t, provTag, platformAsset("prov"), "1.0.0", "")
			},
			wantStatus: resultUpToDate,
		},
		{
			name: "changed asset",
			args: []string{provPlugin},
			publish: func(t *testing.T, r *releaseServer) {
				r.publish(t, provTag, platformAsset("prov"), "1.0.0", "payload")
			},
			wantStatus: resultFailed, wantCode: codeAssetChanged, wantExit: cmdutil.ExitIntegrity,
		},
		{
			name: "changed asset in update all",
			publish: func(t *testing.T, r *releaseServer) {
				r.publish(t, provTag, platformAsset("prov"), "1.0.0", "payload")
			},
			wantStatus: resultFailed, wantCode: codeAssetChanged, wantExit: cmdutil.ExitIntegrity,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newTestEnv(t)
			r := newReleaseServer(t)
			installProv(t, r)
			tt.publish(t, r)

			stdout, _, err := runPlugin(t, "", append([]string{"update", "--json"}, tt.args...)...)
			assertExit(t, err, tt.wantExit)
			got := onlyResult(t, stdout, actionUpdate)
			if got.Status != tt.wantStatus || got.Name != provPlugin {
				t.Errorf("result = %+v, want status %q", got, tt.wantStatus)
			}
			if tt.wantCode != "" && (got.Error == nil || got.Error.Code != tt.wantCode) {
				t.Errorf("error = %+v, want code %q", got.Error, tt.wantCode)
			}
		})
	}
}

// assertExit asserts err exits with code; 0 means no error.
func assertExit(t *testing.T, err error, code int) {
	t.Helper()
	got := exitCodeOf(err)
	if got != code {
		t.Errorf("exit code = %d (%v), want %d", got, err, code)
	}
}

func TestUpdateText_ChangedAssetExitsIntegrity(t *testing.T) {
	for _, args := range [][]string{{provPlugin}, nil} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			newTestEnv(t)
			r := newReleaseServer(t)
			installProv(t, r)
			r.publish(t, provTag, platformAsset("prov"), "1.0.0", "payload")

			_, _, err := runPlugin(t, "", append([]string{"update"}, args...)...)
			assertExit(t, err, cmdutil.ExitIntegrity)
		})
	}
}

func TestUpdateAllJSON_UnreadableStore(t *testing.T) {
	newTestEnv(t)
	writeTestFile(t, config.PluginDir(), "not a directory")
	stdout, _, err := runPlugin(t, "", "update", "--json")
	if err == nil {
		t.Fatal("update of an unreadable store succeeded")
	}
	if doc := decode[failureDoc](t, stdout); doc.Error == nil || doc.Error.Code != codeInternal {
		t.Errorf("document = %+v, want an error", doc)
	}
}

func TestRemoveEnableDisableJSON(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		action     string
		wantStatus string
		wantCode   string
	}{
		{name: "remove", args: []string{"remove", notesPlugin, "--yes"}, action: actionRemove,
			wantStatus: resultRemoved},
		{name: "remove without yes", args: []string{"remove", notesPlugin}, action: actionRemove,
			wantStatus: resultRefused, wantCode: codeConfirmationRequired},
		{name: "remove required", args: []string{"remove", semverPlugin, "--yes"}, action: actionRemove,
			wantStatus: resultRefused, wantCode: "required-plugin"},
		{name: "remove absent", args: []string{"remove", clusterPlugin, "--yes"}, action: actionRemove,
			wantStatus: resultFailed, wantCode: codeNotInstalled},
		{name: "disable", args: []string{"disable", notesPlugin}, action: actionDisable,
			wantStatus: resultDisabled},
		{name: "enable", args: []string{"enable", notesPlugin}, action: actionEnable,
			wantStatus: resultEnabled},
		{name: "disable required", args: []string{"disable", semverPlugin}, action: actionDisable,
			wantStatus: resultRefused, wantCode: "required-plugin"},
		{name: "enable absent", args: []string{"enable", clusterPlugin}, action: actionEnable,
			wantStatus: resultFailed, wantCode: codeNotInstalled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			e.install(t, notesPlugin, manifestText(notesPlugin, "0.2.0", ""))
			e.install(t, semverPlugin, manifestText(semverPlugin, "1.0.3", ""))

			stdout, _, err := runPlugin(t, "", append(tt.args, "--json")...)
			if (err != nil) != (tt.wantCode != "") {
				t.Fatalf("err = %v", err)
			}
			got := onlyResult(t, stdout, tt.action)
			if got.Status != tt.wantStatus {
				t.Errorf("status = %q, want %q (%+v)", got.Status, tt.wantStatus, got)
			}
			if tt.wantCode != "" && (got.Error == nil || got.Error.Code != tt.wantCode) {
				t.Errorf("error = %+v, want code %q", got.Error, tt.wantCode)
			}
		})
	}
}
