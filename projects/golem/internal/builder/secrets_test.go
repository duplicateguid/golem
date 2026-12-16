package builder

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeDockerfile writes content to a Dockerfile in a fresh temp dir and
// returns its path. Uses t.TempDir() so nothing is written outside the
// sandbox — CI runs read-only at /app/.
func writeDockerfile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "Dockerfile")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("writing Dockerfile: %v", err)
	}
	return path
}

// stubSecretEnv replaces the environment lookup with a fixed map.
func stubSecretEnv(t *testing.T, env map[string]string) {
	t.Helper()
	orig := secretEnvLookup
	t.Cleanup(func() { secretEnvLookup = orig })
	secretEnvLookup = func(k string) string { return env[k] }
}

// stubCI forces the CI verdict.
func stubCI(t *testing.T, ci bool) {
	t.Helper()
	orig := isCIFn
	t.Cleanup(func() { isCIFn = orig })
	isCIFn = func() bool { return ci }
}

func TestSecretEnvVar(t *testing.T) {
	tests := []struct {
		name string
		id   string
		want string
	}{
		{"simple", "token", "TOKEN"},
		{"underscores preserved", "aqua_github_token", "AQUA_GITHUB_TOKEN"},
		{"dashes become underscores", "aqua-github-token", "AQUA_GITHUB_TOKEN"},
		{"dots become underscores", "aqua.github.token", "AQUA_GITHUB_TOKEN"},
		{"mixed separators", "aqua-github.token", "AQUA_GITHUB_TOKEN"},
		{"already upper", "AQUA_GITHUB_TOKEN", "AQUA_GITHUB_TOKEN"},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SecretEnvVar(tt.id); got != tt.want {
				t.Errorf("SecretEnvVar(%q) = %q, want %q", tt.id, got, tt.want)
			}
		})
	}
}

func TestSecretIDFromMount(t *testing.T) {
	tests := []struct {
		name   string
		spec   string
		wantID string
		wantOK bool
	}{
		{"canonical", "type=secret,id=tok", "tok", true},
		{"id before type", "id=tok,type=secret", "tok", true},
		{"extra fields", "type=secret,id=tok,required=true,target=/x", "tok", true},
		{"uppercase type", "type=SECRET,id=tok", "tok", true},
		{"spaced fields", "type=secret, id=tok", "tok", true},
		{"anonymous secret has no forwardable id", "type=secret", "", false},
		{"cache mount is not a secret", "type=cache,target=/root/.cache", "", false},
		{"bind mount is not a secret", "type=bind,source=.,target=/src", "", false},
		{"empty spec", "", "", false},
		{"valueless fields ignored", "type=secret,required,id=tok", "tok", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotID, gotOK := secretIDFromMount(tt.spec)
			if gotID != tt.wantID || gotOK != tt.wantOK {
				t.Errorf("secretIDFromMount(%q) = (%q, %v), want (%q, %v)",
					tt.spec, gotID, gotOK, tt.wantID, tt.wantOK)
			}
		})
	}
}

func TestParseBuildSecrets(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    []string
	}{
		{
			name:    "no secrets",
			content: "FROM alpine\nRUN echo hi\n",
			want:    nil,
		},
		{
			name:    "single secret",
			content: "FROM alpine\nRUN --mount=type=secret,id=aqua_github_token \\\n    echo hi\n",
			want:    []string{"aqua_github_token"},
		},
		{
			name: "multiple distinct secrets",
			content: "FROM alpine\n" +
				"RUN --mount=type=secret,id=first echo a\n" +
				"RUN --mount=type=secret,id=second echo b\n",
			want: []string{"first", "second"},
		},
		{
			name: "duplicates collapse, order preserved",
			content: "FROM alpine\n" +
				"RUN --mount=type=secret,id=beta echo b\n" +
				"RUN --mount=type=secret,id=alpha echo a\n" +
				"RUN --mount=type=secret,id=beta echo b2\n",
			want: []string{"beta", "alpha"},
		},
		{
			name:    "two mounts on one line",
			content: "RUN --mount=type=secret,id=one --mount=type=cache,target=/c --mount=type=secret,id=two echo x\n",
			want:    []string{"one", "two"},
		},
		{
			name:    "non-secret mounts ignored",
			content: "RUN --mount=type=cache,target=/root/.cache echo hi\n",
			want:    nil,
		},
		{
			name:    "anonymous secret is not forwardable",
			content: "RUN --mount=type=secret echo hi\n",
			want:    nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseBuildSecrets(writeDockerfile(t, tt.content))
			if err != nil {
				t.Fatalf("ParseBuildSecrets: unexpected error %v", err)
			}
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Errorf("ParseBuildSecrets = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseBuildSecrets_MissingFileDeclaresNothing(t *testing.T) {
	got, err := ParseBuildSecrets(filepath.Join(t.TempDir(), "absent", "Dockerfile"))
	if err != nil {
		t.Fatalf("expected missing Dockerfile to be tolerated, got %v", err)
	}
	if got != nil {
		t.Errorf("expected no secrets, got %v", got)
	}
}

func TestParseRequiredSecrets(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    []string
	}{
		{"absent label", "FROM alpine\n", nil},
		{"empty label", "LABEL golem.required-secrets=\"\"\n", nil},
		{"single", "LABEL golem.required-secrets=\"aqua_github_token\"\n", []string{"aqua_github_token"}},
		{"unquoted", "LABEL golem.required-secrets=tok\n", []string{"tok"}},
		{"comma separated with spaces", "LABEL golem.required-secrets=\"a, b ,c\"\n", []string{"a", "b", "c"}},
		{"case insensitive instruction", "label golem.required-secrets=\"tok\"\n", []string{"tok"}},
		{"depends-on label is not confused for it", "LABEL golem.depends-on=\"golem\"\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseRequiredSecrets(writeDockerfile(t, tt.content))
			if err != nil {
				t.Fatalf("ParseRequiredSecrets: unexpected error %v", err)
			}
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Errorf("ParseRequiredSecrets = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseBuildSecrets_UnreadableDockerfileIsReported(t *testing.T) {
	// A directory opens successfully but cannot be read as a stream, which
	// exercises the scanner-error path.
	if _, err := ParseBuildSecrets(t.TempDir()); err == nil {
		t.Fatal("expected an error reading a directory as a Dockerfile, got nil")
	}
}

func TestParseRequiredSecrets_MissingFileDeclaresNothing(t *testing.T) {
	got, err := ParseRequiredSecrets(filepath.Join(t.TempDir(), "absent", "Dockerfile"))
	if err != nil {
		t.Fatalf("expected missing Dockerfile to be tolerated, got %v", err)
	}
	if got != nil {
		t.Errorf("expected no required secrets, got %v", got)
	}
}

// The shared label parser must not have changed golem.depends-on behavior.
func TestParseDependsOn_StillParsesAfterLabelRefactor(t *testing.T) {
	path := writeDockerfile(t, "FROM alpine\nLABEL golem.depends-on=\"api, worker\"\n")
	got, err := ParseDependsOn(path)
	if err != nil {
		t.Fatalf("ParseDependsOn: unexpected error %v", err)
	}
	if strings.Join(got, ",") != "api,worker" {
		t.Errorf("ParseDependsOn = %v, want [api worker]", got)
	}
}

func TestPlanSecrets(t *testing.T) {
	tests := []struct {
		name        string
		declared    []string
		required    map[string]bool
		env         map[string]string
		wantArgs    string
		wantMissing int
		wantSkipped int
	}{
		{
			name:     "present secret is forwarded",
			declared: []string{"aqua_github_token"},
			required: map[string]bool{"aqua_github_token": true},
			env:      map[string]string{"AQUA_GITHUB_TOKEN": "ghs_x"},
			wantArgs: "--secret id=aqua_github_token,env=AQUA_GITHUB_TOKEN",
		},
		{
			name:        "missing required is reported",
			declared:    []string{"aqua_github_token"},
			required:    map[string]bool{"aqua_github_token": true},
			env:         map[string]string{},
			wantMissing: 1,
		},
		{
			name:        "missing optional is skipped, not reported",
			declared:    []string{"optional_tok"},
			required:    map[string]bool{},
			env:         map[string]string{},
			wantSkipped: 1,
		},
		{
			name:        "empty value counts as missing",
			declared:    []string{"tok"},
			required:    map[string]bool{"tok": true},
			env:         map[string]string{"TOK": ""},
			wantMissing: 1,
		},
		{
			name:        "mixed",
			declared:    []string{"present", "absent_required", "absent_optional"},
			required:    map[string]bool{"present": true, "absent_required": true},
			env:         map[string]string{"PRESENT": "v"},
			wantArgs:    "--secret id=present,env=PRESENT",
			wantMissing: 1,
			wantSkipped: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubSecretEnv(t, tt.env)
			plan := planSecrets(tt.declared, tt.required)
			if got := strings.Join(plan.args, " "); got != tt.wantArgs {
				t.Errorf("args = %q, want %q", got, tt.wantArgs)
			}
			if len(plan.missingRequired) != tt.wantMissing {
				t.Errorf("missingRequired = %v, want %d entries", plan.missingRequired, tt.wantMissing)
			}
			if len(plan.skippedOptional) != tt.wantSkipped {
				t.Errorf("skippedOptional = %v, want %d entries", plan.skippedOptional, tt.wantSkipped)
			}
		})
	}
}

func TestValidateRequiredAreDeclared(t *testing.T) {
	tests := []struct {
		name     string
		declared []string
		required []string
		wantErr  bool
	}{
		{"all declared", []string{"a", "b"}, []string{"a"}, false},
		{"nothing required", []string{"a"}, nil, false},
		{"required but never mounted", []string{"a"}, []string{"b"}, true},
		{"required with no mounts at all", nil, []string{"a"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateRequiredAreDeclared("img", tt.declared, tt.required)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateRequiredAreDeclared error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestValidateRequiredAreDeclared_ErrorNamesTheProblem(t *testing.T) {
	err := validateRequiredAreDeclared("runner", []string{"a"}, []string{"typo"})
	if err == nil {
		t.Fatal("expected an error for an undeclared required secret")
	}
	for _, want := range []string{"runner", "typo", RequiredSecretsLabel} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err.Error(), want)
		}
	}
}

const dockerfileWithRequiredSecret = "FROM alpine\n" +
	"RUN --mount=type=secret,id=aqua_github_token echo hi\n" +
	"LABEL golem.required-secrets=\"aqua_github_token\"\n"

func TestBuildSecretArgs(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		env      map[string]string
		ci       bool
		wantArgs string
		wantErr  string
	}{
		{
			name:     "no secrets declared",
			content:  "FROM alpine\n",
			ci:       true,
			wantArgs: "",
		},
		{
			name:     "required secret present in CI is forwarded",
			content:  dockerfileWithRequiredSecret,
			env:      map[string]string{"AQUA_GITHUB_TOKEN": "ghs_x"},
			ci:       true,
			wantArgs: "--secret id=aqua_github_token,env=AQUA_GITHUB_TOKEN",
		},
		{
			name:    "required secret missing in CI is fatal",
			content: dockerfileWithRequiredSecret,
			env:     map[string]string{},
			ci:      true,
			wantErr: "required build secret(s) unavailable",
		},
		{
			name:     "required secret missing locally only warns",
			content:  dockerfileWithRequiredSecret,
			env:      map[string]string{},
			ci:       false,
			wantArgs: "",
		},
		{
			name:     "required secret present locally is still forwarded",
			content:  dockerfileWithRequiredSecret,
			env:      map[string]string{"AQUA_GITHUB_TOKEN": "ghs_x"},
			ci:       false,
			wantArgs: "--secret id=aqua_github_token,env=AQUA_GITHUB_TOKEN",
		},
		{
			name:     "optional secret missing in CI is not fatal",
			content:  "RUN --mount=type=secret,id=opt echo hi\n",
			env:      map[string]string{},
			ci:       true,
			wantArgs: "",
		},
		{
			name:    "required secret that is never mounted is fatal even outside CI",
			content: "FROM alpine\nLABEL golem.required-secrets=\"ghost\"\n",
			ci:      false,
			wantErr: "mounts no such BuildKit secret",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubSecretEnv(t, tt.env)
			stubCI(t, tt.ci)

			got, err := buildSecretArgs("img", writeDockerfile(t, tt.content))
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error %q does not contain %q", err.Error(), tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if joined := strings.Join(got, " "); joined != tt.wantArgs {
				t.Errorf("args = %q, want %q", joined, tt.wantArgs)
			}
		})
	}
}

// The CI error must be actionable: it is the message a pipeline engineer sees
// when the publishing job forgets the token that this defect was caused by.
func TestBuildSecretArgs_CIErrorIsActionable(t *testing.T) {
	stubSecretEnv(t, map[string]string{})
	stubCI(t, true)

	_, err := buildSecretArgs("golem-runner", writeDockerfile(t, dockerfileWithRequiredSecret))
	if err == nil {
		t.Fatal("expected an error when a required secret is missing in CI")
	}
	for _, want := range []string{"golem-runner", "aqua_github_token", "AQUA_GITHUB_TOKEN", RequiredSecretsLabel} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err.Error(), want)
		}
	}
}

func TestBuildImage_ForwardsDeclaredSecret(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	t.Cleanup(cleanup)
	stubSecretEnv(t, map[string]string{"AQUA_GITHUB_TOKEN": "ghs_x"})
	stubCI(t, true)

	img := DockerImage{
		Name:           "golem-runner",
		Dir:            t.TempDir(),
		DockerfilePath: writeDockerfile(t, dockerfileWithRequiredSecret),
	}

	if err := BuildImage(img, "1.0.0", "1.0.0", "", ImageLabels{}); err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if len(fake.Args) != 1 {
		t.Fatalf("expected 1 arg slice, got %d", len(fake.Args))
	}
	joined := strings.Join(fake.Args[0], " ")
	if !strings.Contains(joined, "--secret id=aqua_github_token,env=AQUA_GITHUB_TOKEN") {
		t.Errorf("expected docker build args to forward the secret, got: %s", joined)
	}
	// The token value itself must never reach the command line — that is the
	// entire reason a BuildKit secret is used instead of a --build-arg.
	if strings.Contains(joined, "ghs_x") {
		t.Errorf("token value leaked into docker build args: %s", joined)
	}
}

func TestBuildImage_RefusesToBuildWithoutRequiredSecretInCI(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	t.Cleanup(cleanup)
	stubSecretEnv(t, map[string]string{})
	stubCI(t, true)

	img := DockerImage{
		Name:           "golem-runner",
		Dir:            t.TempDir(),
		DockerfilePath: writeDockerfile(t, dockerfileWithRequiredSecret),
	}

	err := BuildImage(img, "1.0.0", "1.0.0", "", ImageLabels{})
	if err == nil {
		t.Fatal("expected BuildImage to refuse the build, got nil error")
	}
	if len(fake.Commands) != 0 {
		t.Errorf("expected docker never to be invoked, got commands: %v", fake.Commands)
	}
}

// The runner image's own Dockerfile must keep declaring the secret as required.
// If someone drops the mount or the label, the publishing pipeline silently
// stops baking mintaka again — the defect this whole change exists to close.
func TestRunnerDockerfileRequiresTheMintakaSecret(t *testing.T) {
	const secretID = "aqua_github_token"
	path := filepath.Join("..", "..", "..", "..", "containers", "golem-runner", "Dockerfile")
	if _, err := os.Stat(path); err != nil {
		t.Skipf("runner Dockerfile not reachable from this test root: %v", err)
	}

	declared, err := ParseBuildSecrets(path)
	if err != nil {
		t.Fatalf("ParseBuildSecrets: %v", err)
	}
	if !contains(declared, secretID) {
		t.Fatalf("runner Dockerfile no longer mounts the %q secret (declared: %v)", secretID, declared)
	}

	required, err := ParseRequiredSecrets(path)
	if err != nil {
		t.Fatalf("ParseRequiredSecrets: %v", err)
	}
	if !contains(required, secretID) {
		t.Fatalf("runner Dockerfile no longer marks %q required via %s (required: %v)",
			secretID, RequiredSecretsLabel, required)
	}
}
