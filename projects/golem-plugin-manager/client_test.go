package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const coreContracts = "../golem/cmd/plugin/testdata/contracts"

func contract(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "contracts", name))
	if err != nil {
		t.Fatalf("reading the fixture: %v", err)
	}
	return string(data)
}

// stubCommand answers every command but FetchInstalled's with stdout, and
// records the arguments of the last one.
func stubCommand(t *testing.T, stdout string) *[]string {
	t.Helper()
	return stubCommandResult(t, stdout, "", 0)
}

func stubCommandResult(t *testing.T, stdout, stderr string, code int) *[]string {
	t.Helper()
	old := commandFn
	t.Cleanup(func() { commandFn = old })
	got := &[]string{}
	commandFn = func(args ...string) *exec.Cmd {
		*got = args
		script := "printf '%s' " + shellQuote(stdout) + "; printf '%s' " + shellQuote(stderr) +
			" >&2; exit " + string(rune('0'+code))
		return exec.Command("sh", "-c", script)
	}
	return got
}

// The copies of the golden files must be the core's.
func TestContractCopiesAreCurrent(t *testing.T) {
	if _, err := os.Stat(coreContracts); err != nil {
		t.Skip("the core module is not beside this one")
	}
	// Every golden file of the core has a copy: a missing one fails here
	// instead of leaving its decoder untested.
	golden, err := os.ReadDir(coreContracts)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range golden {
		if _, err := os.Stat(filepath.Join("testdata", "contracts", e.Name())); err != nil {
			t.Errorf("%s has no copy here: %v", e.Name(), err)
		}
	}
	entries, err := os.ReadDir(filepath.Join("testdata", "contracts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		want, err := os.ReadFile(filepath.Join(coreContracts, e.Name()))
		if err != nil {
			t.Fatalf("%s: %v", e.Name(), err)
		}
		if !bytes.Equal([]byte(contract(t, e.Name())), want) {
			t.Errorf("%s differs from the core's golden file", e.Name())
		}
	}
}

func TestFetchSearch(t *testing.T) {
	args := stubCommand(t, contract(t, "search.json"))
	doc, err := FetchSearch()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"plugin", "search", "--json"}; !slices.Equal(*args, want) {
		t.Errorf("args = %v", *args)
	}
	if len(doc.Results) != 3 || doc.Results[1].ReleaseTag != "lint-v0.4.0" || len(doc.Cache.FailedRepos) != 1 {
		t.Errorf("doc = %+v", doc)
	}
}

func TestFetchRepos(t *testing.T) {
	args := stubCommand(t, contract(t, "repo-list.json"))
	doc, err := FetchRepos()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"plugin", "repo", "list", "--json"}; !slices.Equal(*args, want) {
		t.Errorf("args = %v", *args)
	}
	if len(doc.Repos) != 3 || len(doc.Layers) != 3 || *doc.Layers[1].Serial != 1 || !doc.Repos[2].Removable {
		t.Errorf("doc = %+v", doc)
	}
}

func TestFetchInfo(t *testing.T) {
	args := stubCommand(t, contract(t, "info.json"))
	doc, err := FetchInfo("cluster")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"plugin", "info", "cluster", "--json"}; !slices.Equal(*args, want) {
		t.Errorf("args = %v", *args)
	}
	p := doc.Plugin
	if !doc.Installed || p.Name != "cluster" || len(p.Commands) != 3 || len(p.Versions) != 2 ||
		p.Versions[1].LockedBy[0] != "/home/u/src/legacy-app" || p.PreviousVersion != "1.1.0" {
		t.Errorf("doc = %+v", doc)
	}
	if _, err := FetchInfo("--config"); !errors.Is(err, errFlagName) {
		t.Errorf("err = %v, want errFlagName", err)
	}
}

func TestListContract(t *testing.T) {
	stubStreams(t, contract(t, "list.json"), "", 0)
	got, err := FetchInstalled()
	if err != nil {
		t.Fatal(err)
	}
	items := MergeState(got)
	if len(items) != 3 || items[0].AvailableVersion != "1.3.0" || !items[0].UpdateAvailable ||
		items[1].Status != statusInvalid || items[2].Lock.Status != lockSatisfied {
		t.Errorf("items = %+v", items)
	}
	// The `described` key of a list entry reaches the manager's own view.
	described := map[string]bool{}
	for _, p := range got {
		described[p.Name] = p.Described
	}
	if len(described) != 3 || described["cluster"] || !described["semver"] {
		t.Errorf("described = %v, want semver only", described)
	}
}

func TestMissingPluginIsNotInstalled(t *testing.T) {
	stubStreams(t, `[{"name":"semver","version":"-","status":"missing","enabled":false,"required":true}]`, "", 0)
	got, err := FetchInstalled()
	if err != nil {
		t.Fatal(err)
	}
	if items := MergeState(got); items[0].Installed {
		t.Error("a missing plugin must not count as installed")
	}
}

func TestReadFailures(t *testing.T) {
	tests := []struct {
		name, stdout, stderr string
		code                 int
		want                 []string
		wantCode             string
	}{
		{name: "error document", code: 1, stderr: "Error: nope",
			stdout: `{"schema":1,"error":{"code":"brand-new-code","message":"a new failure"}}`,
			want:   []string{"running gol plugin search", "a new failure", "brand-new-code"}, wantCode: "brand-new-code"},
		{name: "stderr only", code: 1, stderr: "\x1b[31mboom\x1b[0m",
			want: []string{"running gol plugin search", "boom"}},
		{name: "nothing said", code: 1, want: []string{"(no stderr)"}},
		{name: "not json", stdout: "not json", want: []string{"parse search results"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubCommandResult(t, tc.stdout, tc.stderr, tc.code)
			_, err := FetchSearch()
			if err == nil {
				t.Fatal("expected an error")
			}
			checkContains(t, err.Error(), tc.want...)
			checkLacks(t, err.Error(), "\x1b")
			checkCoreError(t, err, tc.wantCode, tc.code)
		})
	}
}

// checkCoreError checks the code and exit status, when err carries them.
func checkCoreError(t *testing.T, err error, code string, exit int) {
	t.Helper()
	var failure *CoreError
	if errors.As(err, &failure) && (failure.Code != code || failure.ExitCode != exit) {
		t.Errorf("code %q exit %d, want %q %d", failure.Code, failure.ExitCode, code, exit)
	}
}

// checkExit checks the exit status, when err carries one.
func checkExit(t *testing.T, err error, exit int) {
	t.Helper()
	var failure *CoreError
	if errors.As(err, &failure) && failure.ExitCode != exit {
		t.Errorf("exit = %d, want %d", failure.ExitCode, exit)
	}
}

// outcome is the statuses of a result and the last error code among them.
func outcome(doc ActionDoc) (statuses []string, errCode string) {
	for _, r := range doc.Results {
		statuses = append(statuses, r.Status)
		if r.Error != nil {
			errCode = r.Error.Code
		}
	}
	return statuses, errCode
}

func TestRunAction(t *testing.T) {
	const skipped = `{"schema":1,"action":"update","results":[{"name":"notes","status":"skipped",` +
		`"message":"no asset","error":{"code":"no-asset","message":"no asset for linux/amd64"}}]}`
	tests := []struct {
		name, stdout, stderr string
		code                 int
		statuses             []string
		errCode              string
		wantErr              bool
	}{
		{name: "golden result", stdout: contract(t, "action-result.json"), code: 4,
			statuses: []string{"updated", "consent-required", "failed"}, errCode: "asset-changed", wantErr: true},
		{name: "rollback", stdout: contract(t, "rollback.json"), statuses: []string{"rolled-back"}},
		{name: "sync", stdout: contract(t, "sync.json"), code: 4,
			statuses: []string{"synced", "failed"}, errCode: "checksum-mismatch", wantErr: true},
		{name: "skipped with no asset", stdout: skipped, statuses: []string{"skipped"}, errCode: "no-asset"},
		{name: "invalid name", code: 2, wantErr: true, statuses: []string{"failed"}, errCode: "invalid-name",
			stdout: `{"schema":1,"results":[{"status":"failed","error":{"code":"invalid-name"}}]}`},
		{name: "consent", code: 3, wantErr: true},
		{name: "partial", code: 5, wantErr: true},
		{name: "garbage on success", stdout: "oops", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			args := stubCommandResult(t, tc.stdout, tc.stderr+"log line", tc.code)
			doc, log, err := RunAction([]string{"plugin", "update", "notes"})
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v", err)
			}
			if want := []string{"plugin", "update", "notes", "--json"}; !slices.Equal(*args, want) {
				t.Errorf("args = %v", *args)
			}
			if log != "log line" {
				t.Errorf("log = %q", log)
			}
			statuses, errCode := outcome(doc)
			if !slices.Equal(statuses, tc.statuses) || errCode != tc.errCode {
				t.Errorf("statuses %v code %q", statuses, errCode)
			}
			checkExit(t, err, tc.code)
		})
	}
}

func TestConsentIsDecoded(t *testing.T) {
	stubCommandResult(t, contract(t, "action-result.json"), "", 3)
	doc, _, err := RunAction([]string{"plugin", "update"})
	var failure *CoreError
	if !errors.As(err, &failure) || !strings.Contains(failure.Error(), "(no stderr)") {
		t.Fatalf("err = %v", err)
	}
	c := doc.Results[1].Consent
	if c == nil || c.Approved["update"] == "" || c.Hooks.Update == "" {
		t.Fatalf("consent = %+v", c)
	}
	if len(c.Retry) != 7 || c.Retry[3] != flagAllowHookSHA {
		t.Errorf("retry = %v", c.Retry)
	}
}

// The core's sample retry has the shape the screen accepts, and its hash is
// that of the hook shown. A hash of any other hook is refused.
func TestContractRetry(t *testing.T) {
	stubCommandResult(t, contract(t, "action-result.json"), "", 3)
	doc, _, _ := RunAction([]string{cmdPlugin, verbUpdate})
	c := *doc.Results[1].Consent
	j := job{action: verbUpdate}
	other := c
	other.Retry = slices.Clone(c.Retry)
	other.Retry[4] = hookHash(c.Hooks.Update + " --other")
	if args, err := retryArgs(other, j, false); err == nil {
		t.Errorf("hash of another hook accepted: %v", args)
	}
	if c.Retry[4] != hookHash(c.Hooks.Update) {
		t.Errorf("sample hash %s is not the hash of the hook shown", c.Retry[4])
	}
	args, err := retryArgs(c, j, false)
	want := []string{cmdPlugin, verbUpdate, flagAllowHookSHA + "=" + c.Retry[4], argsEnd, "notes"}
	if err != nil || !slices.Equal(args, want) {
		t.Errorf("args = %v, %v", args, err)
	}
}

func TestContractRepoHooks(t *testing.T) {
	doc, err := decodeRepoDoc(verbRepoHooks, []byte(contract(t, "repo-hooks.json")))
	if err != nil || doc.Hooks != hooksAllow || !slices.Equal(doc.CoveredPlugins, []string{"notes"}) {
		t.Errorf("doc = %+v, %v", doc, err)
	}
}

func TestSanitize(t *testing.T) {
	doc := struct {
		Name  string
		List  []string
		Map   map[string]string
		Ptr   *DocError
		Nil   *DocError
		Count int
		inner string
	}{
		Name:  "a\x1b[31mb\tc" + string(rune(0x202e)) + "\r\nd",
		List:  []string{"\x07bell"},
		Map:   map[string]string{"k": "v\x00"},
		Ptr:   &DocError{Message: "m\u009b"},
		inner: "kept",
	}
	sanitize(&doc)
	if doc.Name != "a[31mb c\nd" || doc.List[0] != "bell" || doc.Map["k"] != "v" || doc.Ptr.Message != "m" {
		t.Errorf("doc = %+v %+v", doc, doc.Ptr)
	}
	if got := oneLine(" a \n\n b "); got != "a b" {
		t.Errorf("oneLine = %q", got)
	}
}
