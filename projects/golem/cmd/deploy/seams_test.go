package deploy

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestConfigGetClusterHasExactlyOneSeam guards a single seam: every package-level
// variable initialised to config.GetCluster is a separate test seam, and a
// test that stubs one while the command path reaches another reads real
// configuration while looking hermetic. The package must declare exactly one.
func TestConfigGetClusterHasExactlyOneSeam(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("listing package files: %v", err)
	}

	var seams []string
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("reading %s: %v", name, err)
		}
		file, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatalf("parsing %s: %v", name, err)
		}
		seams = append(seams, getClusterSeams(file)...)
	}

	if len(seams) != 1 || seams[0] != "configGetCluster" {
		t.Fatalf("package vars aliasing config.GetCluster = %v, want exactly [configGetCluster]", seams)
	}
}

// getClusterSeams returns the names of package-level vars in file whose
// initialiser is the selector config.GetCluster.
func getClusterSeams(file *ast.File) []string {
	var names []string
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			names = append(names, aliasesOf(spec.(*ast.ValueSpec), "config", "GetCluster")...)
		}
	}
	return names
}

// aliasesOf returns the names in spec initialised to pkg.fn.
func aliasesOf(spec *ast.ValueSpec, pkg, fn string) []string {
	var names []string
	for i, value := range spec.Values {
		sel, ok := value.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != fn {
			continue
		}
		if ident, ok := sel.X.(*ast.Ident); ok && ident.Name == pkg && i < len(spec.Names) {
			names = append(names, spec.Names[i].Name)
		}
	}
	return names
}
