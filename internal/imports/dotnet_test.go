package imports

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// TestDotnetProjects: project files at any depth, plus those a classic .sln
// lists with backslash paths, but not build output or paths outside root.
func TestDotnetProjects(t *testing.T) {
	root := t.TempDir()
	for rel, body := range map[string]string{
		"App.sln": "Project(\"{FAE04EC0-301F-11D3-BF4B-00C04F79EFBC}\") = \"Lib\", \"lib\\Lib\\Lib.csproj\", \"{1}\"\n" +
			"Project(\"{FAE04EC0-301F-11D3-BF4B-00C04F79EFBC}\") = \"Out\", \"..\\Out\\Out.csproj\", \"{2}\"\n",
		"lib/Lib/Lib.csproj":       "<Project/>",
		"src/Web/Web.csproj":       "<Project/>",
		"src/Web/obj/Web.csproj":   "<Project/>",
		"tests/Web.Tests/T.fsproj": "<Project/>",
	} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// lib/Lib/Lib.csproj is left out of files: the solution names it.
	files := []string{"App.sln", "src/Web/Web.csproj", "src/Web/obj/Web.csproj", "tests/Web.Tests/T.fsproj"}
	got := DotnetProjects(root, files)
	want := []string{"lib/Lib/Lib.csproj", "src/Web/Web.csproj", "tests/Web.Tests/T.fsproj"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DotnetProjects = %q, want %q", got, want)
	}
}
