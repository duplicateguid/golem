package builder

import (
	"os"
	"slices"
	"testing"
)

func TestValidateEnvVars(t *testing.T) {
	tests := []struct {
		name    string
		env     []string
		wantErr bool
	}{
		{name: "empty slice", env: []string{}, wantErr: false},
		{name: "nil slice", env: nil, wantErr: false},
		{name: "valid key=value", env: []string{"KEY=value"}, wantErr: false},
		{name: "valid bare key", env: []string{"KEY"}, wantErr: false},
		{name: "valid key with underscore prefix", env: []string{"_KEY=value"}, wantErr: false},
		{name: "value containing equals is preserved, only first = splits", env: []string{"KEY=a=b=c"}, wantErr: false},
		{name: "multiple valid entries", env: []string{"KEY1=a", "KEY2"}, wantErr: false},
		{name: "key with leading digit is invalid", env: []string{"1KEY=value"}, wantErr: true},
		{name: "key containing a dash is invalid", env: []string{"MY-KEY=value"}, wantErr: true},
		{name: "empty key is invalid", env: []string{"=value"}, wantErr: true},
		{name: "empty string entry is invalid", env: []string{""}, wantErr: true},
		{name: "one invalid entry among valid ones fails", env: []string{"OK=1", "BAD-KEY=2"}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateEnvVars(tt.env)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateEnvVars(%v) error = %v, wantErr %v", tt.env, err, tt.wantErr)
			}
		})
	}
}

func TestDockerEnvArgs(t *testing.T) {
	tests := []struct {
		name string
		env  []string
		want []string
	}{
		{name: "nil input yields nil output", env: nil, want: nil},
		{name: "empty input yields nil output", env: []string{}, want: nil},
		{name: "single entry", env: []string{"KEY=value"}, want: []string{"-e", "KEY=value"}},
		{
			name: "multiple entries preserve ordering",
			env:  []string{"KEY1=a", "KEY2=b", "BARE"},
			want: []string{"-e", "KEY1=a", "-e", "KEY2=b", "-e", "BARE"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DockerEnvArgs(tt.env)
			if tt.want == nil {
				if got != nil {
					t.Errorf("DockerEnvArgs(%v) = %#v, want nil", tt.env, got)
				}
				return
			}
			if len(got) != len(tt.want) {
				t.Fatalf("DockerEnvArgs(%v) = %#v, want %#v", tt.env, got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("DockerEnvArgs(%v)[%d] = %q, want %q", tt.env, i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestResolveLocalEnv(t *testing.T) {
	t.Setenv("GOLEM_ENV_PRESENT", "from-host")
	_ = os.Unsetenv("GOLEM_ENV_ABSENT")

	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{name: "nil input", in: nil, want: nil},
		{name: "empty input", in: []string{}, want: nil},
		{name: "key value", in: []string{"NODE_ENV=production"}, want: []string{"NODE_ENV=production"}},
		{name: "value containing equals survives intact", in: []string{"GOFLAGS=-mod=mod"}, want: []string{"GOFLAGS=-mod=mod"}},
		{name: "value with comma", in: []string{"GOFLAGS=-mod=mod,-x"}, want: []string{"GOFLAGS=-mod=mod,-x"}},
		{name: "empty value kept", in: []string{"EMPTY="}, want: []string{"EMPTY="}},
		{name: "bare key present is inherited from host", in: []string{"GOLEM_ENV_PRESENT"}, want: []string{"GOLEM_ENV_PRESENT=from-host"}},
		{name: "bare key unset is skipped entirely, not emitted as KEY=", in: []string{"GOLEM_ENV_ABSENT"}, want: nil},
		{
			name: "mixed entries",
			in:   []string{"A=1", "GOLEM_ENV_ABSENT", "GOLEM_ENV_PRESENT"},
			want: []string{"A=1", "GOLEM_ENV_PRESENT=from-host"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveLocalEnv(tt.in)
			if !slices.Equal(got, tt.want) {
				t.Errorf("resolveLocalEnv(%v) = %#v, want %#v", tt.in, got, tt.want)
			}
		})
	}
}
