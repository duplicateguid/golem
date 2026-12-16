//go:build integration && linux

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The fake curl answers the token exchange and the manifest query as
// FAKE_TOKEN and FAKE_MANIFEST say; the fake helm writes a chart archive on
// `package`. Both record their argv and their stdin, which must carry the
// secret, so the test can prove the token never reaches argv. With
// FAKE_TOKEN=new-package the fake is ghcr before the first publish: it denies
// a token unless push is requested too.
const chartFakeCurl = `#!/usr/bin/env bash
printf 'curl %s\n' "$*" >> "$FAKE_LOG"
printf 'stdin %s\n' "$(cat)" >> "$FAKE_LOG"
case "$*" in
*/token*)
	case "$FAKE_TOKEN" in
	ok) printf '{"token":"pulltoken"}' ;;
	new-package)
		case "$*" in
		*:pull,push) printf '{"token":"pulltoken"}' ;;
		*) exit 22 ;;
		esac ;;
	empty) printf '{}' ;;
	*) exit 22 ;;
	esac ;;
*/manifests/*)
	[ "$FAKE_MANIFEST" = network ] && exit 7
	printf '%s' "$FAKE_MANIFEST" ;;
esac
`

const chartFakeHelm = `#!/usr/bin/env bash
printf 'helm %s\n' "$*" >> "$FAKE_LOG"
case "$1" in
package) : > "$4/golem-common-0.1.0.tgz" ;;
registry) printf 'stdin %s\n' "$(cat)" >> "$FAKE_LOG" ;;
esac
`

const (
	fakeSecret   = "s3cr3t-run-token"
	validChart   = "apiVersion: v2\nname: golem-common\ntype: library\nversion: 0.1.0\n"
	testOCIRepo  = "oci://ghcr.io/duplicateguid/golem/charts"
	helmPushVerb = "helm push "
	chartPath    = "duplicateguid/golem/charts/golem-common"
	tokenURL     = "https://ghcr.io/token?scope=repository:" + chartPath + ":pull,push"
	manifestURL  = "https://ghcr.io/v2/" + chartPath + "/manifests/0.1.0"
)

type chartScriptCase struct {
	name, chart, token, manifest, wantError string
	noCreds, wantPush                       bool
}

func TestPublishChartScript(t *testing.T) {
	for _, tc := range []chartScriptCase{
		{name: "absent version is pushed", chart: validChart, token: "ok", manifest: "404", wantPush: true},
		{name: "package that does not exist yet is pushed", chart: validChart, token: "new-package", manifest: "404", wantPush: true},
		{name: "existing version is skipped", chart: validChart, token: "ok", manifest: "200"},
		{name: "auth failure on token fails", chart: validChart, token: "fail", wantError: "could not get a registry token"},
		{name: "token response without token fails", chart: validChart, token: "empty", wantError: "carried no token"},
		{name: "unauthorized manifest fails", chart: validChart, token: "ok", manifest: "401", wantError: "HTTP 401"},
		{name: "forbidden manifest fails", chart: validChart, token: "ok", manifest: "403", wantError: "HTTP 403"},
		{name: "server error fails", chart: validChart, token: "ok", manifest: "503", wantError: "HTTP 503"},
		{name: "network error fails", chart: validChart, token: "ok", manifest: "network", wantError: "could not query"},
		{name: "missing credentials fail", chart: validChart, noCreds: true, wantError: "REGISTRY_USER and REGISTRY_TOKEN"},
		{name: "non-semver version fails", chart: strings.Replace(validChart, "0.1.0", "latest", 1), wantError: "not a semantic version"},
		{name: "duplicate version fails", chart: validChart + "version: 0.2.0\n", wantError: "exactly one top-level 'version:'"},
		{name: "missing chart fails", wantError: "no Chart.yaml"},
	} {
		t.Run(tc.name, func(t *testing.T) { runChartScriptCase(t, tc) })
	}
}

func runChartScriptCase(t *testing.T, tc chartScriptCase) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	chart := filepath.Join(dir, "chart")
	log := filepath.Join(dir, "calls.log")
	for _, d := range []string{bin, chart} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeExecutable(t, filepath.Join(bin, "curl"), chartFakeCurl)
	writeExecutable(t, filepath.Join(bin, "helm"), chartFakeHelm)
	if tc.chart != "" {
		if err := os.WriteFile(filepath.Join(chart, "Chart.yaml"), []byte(tc.chart), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	script := filepath.Join(repoRootForGuards(t), ".github", "scripts", publishChartScript)
	cmd := exec.Command("bash", script, chart, testOCIRepo)
	cmd.Env = []string{
		"PATH=" + bin + ":" + os.Getenv("PATH"), "FAKE_LOG=" + log,
		"FAKE_TOKEN=" + tc.token, "FAKE_MANIFEST=" + tc.manifest, "TMPDIR=" + dir,
	}
	if !tc.noCreds {
		cmd.Env = append(cmd.Env, "REGISTRY_USER=actor", "REGISTRY_TOKEN="+fakeSecret)
	}
	out, err := cmd.CombinedOutput()
	calls, _ := os.ReadFile(log)
	assertChartScriptOutcome(t, tc, string(out), string(calls), err)
	if tc.manifest != "" {
		assertChartRegistryRequests(t, string(calls))
	}
}

// assertChartRegistryRequests checks the token exchange and the manifest query:
// their URLs, the accepted manifest types, and that each credential goes in on
// stdin.
func assertChartRegistryRequests(t *testing.T, calls string) {
	t.Helper()
	lines := strings.Split(calls, "\n")
	for _, want := range []struct{ url, stdin string }{
		{tokenURL, `stdin user = "actor:` + fakeSecret + `"`},
		{manifestURL, `stdin header = "Authorization: Bearer pulltoken"`},
	} {
		i := slices.IndexFunc(lines, func(l string) bool {
			return strings.HasPrefix(l, "curl ") && strings.HasSuffix(l, " "+want.url)
		})
		if i < 0 || i+1 >= len(lines) {
			t.Fatalf("no request to %s:\n%s", want.url, calls)
		}
		if lines[i+1] != want.stdin {
			t.Errorf("request to %s reads %q on stdin, want %q", want.url, lines[i+1], want.stdin)
		}
	}
	for _, mediaType := range []string{
		"application/vnd.oci.image.manifest.v1+json",
		"application/vnd.oci.image.index.v1+json",
		"application/vnd.docker.distribution.manifest.v2+json",
	} {
		if !strings.Contains(calls, mediaType) {
			t.Errorf("the manifest query does not accept %s:\n%s", mediaType, calls)
		}
	}
}

func assertChartScriptOutcome(t *testing.T, tc chartScriptCase, out, calls string, err error) {
	t.Helper()
	if tc.wantError != "" {
		if err == nil || !strings.Contains(out, tc.wantError) {
			t.Fatalf("want failure containing %q, got err=%v\n%s", tc.wantError, err, out)
		}
	} else if err != nil {
		t.Fatalf("publish-chart.sh: %v\n%s", err, out)
	}
	if pushed := strings.Contains(calls, helmPushVerb); pushed != tc.wantPush {
		t.Fatalf("pushed = %t, want %t\n%s", pushed, tc.wantPush, calls)
	}
	for _, line := range strings.Split(calls, "\n") {
		if strings.Contains(line, fakeSecret) && !strings.HasPrefix(line, "stdin ") {
			t.Errorf("the token reached argv: %s", line)
		}
	}
	if tc.wantPush && !strings.Contains(calls, " "+testOCIRepo+"\n") {
		t.Errorf("push did not target %s:\n%s", testOCIRepo, calls)
	}
	if strings.Contains(out, fakeSecret) {
		t.Errorf("the token reached the output:\n%s", out)
	}
}
