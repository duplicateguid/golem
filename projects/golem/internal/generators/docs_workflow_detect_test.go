package generators

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDocsWorkflowDetection(t *testing.T) {
	const (
		reusable = "jobs:\n  docs:\n    uses: duplicateguid/golem/.github/workflows/golem-docs.yaml@v1\n"
		local    = "jobs:\n  docs:\n    uses: ./.github/workflows/golem-docs.yaml\n"
		deploy   = "jobs:\n  pages:\n    steps:\n      - uses: actions/deploy-pages@abc123 # v4\n"
		upload   = "jobs:\n  pages:\n    steps:\n      - run: hugo\n      - uses: actions/upload-pages-artifact@v3\n"
		other    = "jobs:\n  test:\n    uses: o/r/.github/workflows/golem-ci.yaml@v1\n    steps:\n      - uses: actions/checkout@v7\n"
		comment  = "# uses: actions/deploy-pages@v4\njobs: {}\n"
		invalid  = "jobs: [\n"
	)
	const wf = ".github/workflows/"
	tests := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{name: "no workflows"},
		{name: "reusable docs workflow", files: map[string]string{wf + "docs.yaml": reusable}, want: "docs.yaml"},
		{name: "local reusable call", files: map[string]string{wf + "docs.yml": local}, want: "docs.yml"},
		{name: "deploys pages", files: map[string]string{wf + "site.yaml": deploy}, want: "site.yaml"},
		{name: "uploads pages artifact", files: map[string]string{wf + "site.yaml": upload}, want: "site.yaml"},
		{name: "unrelated", files: map[string]string{wf + "ci.yaml": other}},
		{name: "commented out", files: map[string]string{wf + "ci.yaml": comment}},
		{name: "unparseable", files: map[string]string{wf + "ci.yaml": invalid}},
		{name: "golem's own workflow stays managed", files: map[string]string{
			wf + docsWorkflowFile: reusable, wf + "docs.yaml": reusable,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := writeRepoFiles(t, tt.files)
			if got := ownDocsWorkflow(root); got != tt.want {
				t.Fatalf("ownDocsWorkflow() = %q, want %q", got, tt.want)
			}

			g := NewGHPagesWorkflowGenerator(nil)
			files, err := g.Render(root)
			if err != nil {
				t.Fatal(err)
			}
			if rendered := len(files) == 1; rendered != (tt.want == "") {
				t.Errorf("Render() planned %d files with own workflow %q", len(files), tt.want)
			}

			g.SetConfirmed(true)
			if err := g.Generate(root); err != nil {
				t.Fatal(err)
			}
			written := FileExists(filepath.Join(root, ghWorkflowsDir, docsWorkflowFile))
			if written != (tt.want == "") {
				t.Errorf("documentation.yaml written = %v with own workflow %q", written, tt.want)
			}
			if !NewWizardContext(root).Existing[g.Name()] {
				t.Error("docs workflow not detected as existing")
			}
		})
	}
}

func TestPublishesDocs_Unreadable(t *testing.T) {
	if publishesDocs(filepath.Join(t.TempDir(), "absent"+string(os.PathSeparator)+"docs.yaml")) {
		t.Error("publishesDocs() = true for a missing file")
	}
}
