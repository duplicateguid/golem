package hauler

import (
	"os/exec"
	"testing"
)

type cmdCapture struct {
	cmd *exec.Cmd
	err error
}

func stubRunner(r *Runner, returnErr error) *cmdCapture {
	capture := &cmdCapture{err: returnErr}
	r.runCmdFn = func(cmd *exec.Cmd) error {
		capture.cmd = cmd
		return returnErr
	}
	return capture
}

func hasArg(args []string, arg string) bool {
	for _, a := range args {
		if a == arg {
			return true
		}
	}
	return false
}

func newTestRunner() *Runner {
	return NewRunner("/tmp/store")
}

// --- AddImage ---

func TestAddImage_Args(t *testing.T) {
	r := newTestRunner()
	capture := stubRunner(r, nil)
	if err := r.AddImage("docker.io/nginx:1.25"); err != nil {
		t.Fatal(err)
	}
	args := capture.cmd.Args
	if args[0] != "hauler" {
		t.Errorf("expected binary hauler, got %q", args[0])
	}
	if !hasArg(args, "add") || !hasArg(args, "image") {
		t.Errorf("expected 'add image' in args, got %v", args)
	}
	if !hasArg(args, "docker.io/nginx:1.25") {
		t.Errorf("expected image ref in args, got %v", args)
	}
}

func TestAddImage_StoreDir(t *testing.T) {
	r := NewRunner("/my/store")
	capture := stubRunner(r, nil)
	if err := r.AddImage("img"); err != nil {
		t.Fatal(err)
	}
	if !hasArg(capture.cmd.Args, "--store") {
		t.Error("expected --store in args")
	}
	if !hasArg(capture.cmd.Args, "/my/store") {
		t.Errorf("expected store dir value in args, got %v", capture.cmd.Args)
	}
}

// --- AddChart ---

func TestAddChart_Args(t *testing.T) {
	r := newTestRunner()
	capture := stubRunner(r, nil)
	if err := r.AddChart("nginx", "https://charts.example.com", "1.0.0"); err != nil {
		t.Fatal(err)
	}
	args := capture.cmd.Args
	if !hasArg(args, "add") || !hasArg(args, "chart") {
		t.Errorf("expected 'add chart' in args, got %v", args)
	}
	if !hasArg(args, "nginx") {
		t.Error("expected chart name in args")
	}
	if !hasArg(args, "--repo") {
		t.Error("expected --repo in args")
	}
	if !hasArg(args, "https://charts.example.com") {
		t.Error("expected repo URL in args")
	}
	if !hasArg(args, "--version") {
		t.Error("expected --version in args")
	}
	if !hasArg(args, "1.0.0") {
		t.Error("expected version in args")
	}
}

func TestAddChart_StoreDir(t *testing.T) {
	r := NewRunner("/chart/store")
	capture := stubRunner(r, nil)
	if err := r.AddChart("c", "r", "v"); err != nil {
		t.Fatal(err)
	}
	if !hasArg(capture.cmd.Args, "--store") {
		t.Error("expected --store in args")
	}
	if !hasArg(capture.cmd.Args, "/chart/store") {
		t.Errorf("expected store dir in args, got %v", capture.cmd.Args)
	}
}

// --- AddFile ---

func TestAddFile_Args(t *testing.T) {
	r := newTestRunner()
	capture := stubRunner(r, nil)
	if err := r.AddFile("/path/to/manifest.yaml"); err != nil {
		t.Fatal(err)
	}
	args := capture.cmd.Args
	if !hasArg(args, "add") || !hasArg(args, "file") {
		t.Errorf("expected 'add file' in args, got %v", args)
	}
	if !hasArg(args, "/path/to/manifest.yaml") {
		t.Error("expected file path in args")
	}
}

func TestAddFile_StoreDir(t *testing.T) {
	r := NewRunner("/file/store")
	capture := stubRunner(r, nil)
	if err := r.AddFile("f"); err != nil {
		t.Fatal(err)
	}
	if !hasArg(capture.cmd.Args, "--store") {
		t.Error("expected --store in args")
	}
	if !hasArg(capture.cmd.Args, "/file/store") {
		t.Errorf("expected store dir in args, got %v", capture.cmd.Args)
	}
}

// --- SyncManifest ---

func TestSyncManifest_Args(t *testing.T) {
	r := newTestRunner()
	capture := stubRunner(r, nil)
	if err := r.SyncManifest("/path/to/spark-kubernetes-operator.component.yaml"); err != nil {
		t.Fatal(err)
	}
	args := capture.cmd.Args
	if args[0] != "hauler" {
		t.Errorf("expected binary hauler, got %q", args[0])
	}
	if !hasArg(args, "store") || !hasArg(args, "sync") {
		t.Errorf("expected 'store sync' in args, got %v", args)
	}
	if !hasArg(args, "-f") {
		t.Error("expected -f flag in args")
	}
	if !hasArg(args, "/path/to/spark-kubernetes-operator.component.yaml") {
		t.Errorf("expected manifest path in args, got %v", args)
	}
}

func TestSyncManifest_StoreDir(t *testing.T) {
	r := NewRunner("/sync/store")
	capture := stubRunner(r, nil)
	if err := r.SyncManifest("manifest.yaml"); err != nil {
		t.Fatal(err)
	}
	if !hasArg(capture.cmd.Args, "--store") {
		t.Error("expected --store in args")
	}
	if !hasArg(capture.cmd.Args, "/sync/store") {
		t.Errorf("expected store dir in args, got %v", capture.cmd.Args)
	}
}

// --- Save ---

func TestSave_Args(t *testing.T) {
	r := newTestRunner()
	capture := stubRunner(r, nil)
	if err := r.Save("/output/bundle.tar.zst"); err != nil {
		t.Fatal(err)
	}
	args := capture.cmd.Args
	if !hasArg(args, "save") {
		t.Error("expected 'save' in args")
	}
	if !hasArg(args, "--filename") {
		t.Error("expected --filename in args")
	}
	if !hasArg(args, "/output/bundle.tar.zst") {
		t.Error("expected bundle filename in args")
	}
}

func TestSave_StoreDir(t *testing.T) {
	r := NewRunner("/save/store")
	capture := stubRunner(r, nil)
	if err := r.Save("bundle.tar.zst"); err != nil {
		t.Fatal(err)
	}
	if !hasArg(capture.cmd.Args, "--store") {
		t.Error("expected --store in args")
	}
	if !hasArg(capture.cmd.Args, "/save/store") {
		t.Errorf("expected store dir in args, got %v", capture.cmd.Args)
	}
}

// --- Error propagation ---

func TestPropagatesError(t *testing.T) {
	tests := []struct {
		name    string
		wantMsg string
		call    func(r *Runner) error
	}{
		{
			name:    "AddImage",
			wantMsg: "add image failed",
			call:    func(r *Runner) error { return r.AddImage("img") },
		},
		{
			name:    "AddChart",
			wantMsg: "add chart failed",
			call:    func(r *Runner) error { return r.AddChart("c", "r", "v") },
		},
		{
			name:    "AddFile",
			wantMsg: "add file failed",
			call:    func(r *Runner) error { return r.AddFile("f") },
		},
		{
			name:    "SyncManifest",
			wantMsg: "sync manifest failed",
			call:    func(r *Runner) error { return r.SyncManifest("m.yaml") },
		},
		{
			name:    "Save",
			wantMsg: "save failed",
			call:    func(r *Runner) error { return r.Save("dest") },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newTestRunner()
			_ = stubRunner(r, errTest(tt.wantMsg))
			err := tt.call(r)
			if err == nil {
				t.Fatalf("expected error %q, got nil", tt.wantMsg)
			}
			if err.Error() != tt.wantMsg {
				t.Errorf("error = %q, want %q", err.Error(), tt.wantMsg)
			}
		})
	}
}

// --- NewRunner ---

func TestNewRunner_Fields(t *testing.T) {
	r := NewRunner("/store/path")
	if r.StoreDir != "/store/path" {
		t.Errorf("StoreDir = %q, want %q", r.StoreDir, "/store/path")
	}
	if r.runCmdFn == nil {
		t.Error("runCmdFn should be set after NewRunner")
	}
}

// --- defaultExecCmd ---

func TestDefaultExecCmd(t *testing.T) {
	tests := []struct {
		name    string
		cmd     *exec.Cmd
		wantErr bool
	}{
		{
			name:    "success",
			cmd:     exec.Command("true"),
			wantErr: false,
		},
		{
			name:    "error",
			cmd:     exec.Command("false"),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := defaultExecCmd(tt.cmd)
			if (err != nil) != tt.wantErr {
				t.Errorf("defaultExecCmd() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

type errTest string

func (e errTest) Error() string { return string(e) }
