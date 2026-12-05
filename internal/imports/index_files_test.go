package imports

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// writeTree writes files (repo-relative path -> content) under root.
func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func gitInit(t *testing.T, root string) {
	t.Helper()
	cmd := exec.Command("git", "-C", root, "init", "-q")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
}

// A git repository's language indexes cover only the repository's own files:
// copies under a gitignored directory (such as nested agent worktrees) must
// not be read, and must not become resolution targets.
func TestIndexesSkipGitignoredCopies(t *testing.T) {
	root := t.TempDir()
	gitInit(t, root)
	writeTree(t, root, map[string]string{
		".gitignore":          ".claude/worktrees/\n",
		"project.godot":       "[application]\n",
		"src/Core/ICombat.cs": "namespace Sundering.Core;\npublic interface ICombat {}\n",
		"src/Combat/Dmg.cs":   "using Sundering.Core;\nnamespace Sundering.Combat;\npublic class Dmg {}\n",
		"scripts/unit.gd":     "class_name UnitBase\nextends Node2D\n",
		"scripts/enemy.gd":    "extends UnitBase\n",
		// A nested worktree: a full copy of the project, gitignored.
		".claude/worktrees/wt/.git":                "gitdir: /nowhere\n",
		".claude/worktrees/wt/project.godot":       "[application]\n",
		".claude/worktrees/wt/src/Core/ICombat.cs": "namespace Sundering.Core;\npublic interface ICombat {}\n",
		".claude/worktrees/wt/scripts/unit.gd":     "class_name UnitBase\nextends Node2D\n",
	})

	cs := buildCSharpNamespaceIndex(root)
	if got := cs.dirs["Sundering.Core"]; len(got) != 1 || got[0] != "src/Core" {
		t.Errorf("Sundering.Core dirs = %v, want [src/Core]", got)
	}
	classes, godotRoot := buildGDIndex(root)
	if godotRoot != "" {
		t.Errorf("godot root = %q, want repository root", godotRoot)
	}
	if got := classes["UnitBase"]; got != "scripts/unit.gd" {
		t.Errorf("UnitBase = %q, want scripts/unit.gd", got)
	}

	got, err := Imports(root, []string{"src/Combat/Dmg.cs", "scripts/enemy.gd"})
	if err != nil {
		t.Fatal(err)
	}
	check(t, got, "src/Combat/Dmg.cs", "1 Sundering.Core -> src/Core")
	check(t, got, "scripts/enemy.gd", "1 UnitBase -> scripts/unit.gd")
}

// Outside git the indexes walk the tree, but still skip nested checkouts
// (directories holding a .git file or directory).
func TestIndexesSkipNestedCheckoutsOutsideGit(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"src/Core/ICombat.cs":      "namespace Sundering.Core;\n",
		"copy/.git":                "gitdir: /nowhere\n",
		"copy/src/Core/ICombat.cs": "namespace Sundering.Core;\n",
		"copy/scripts/unit.gd":     "class_name UnitBase\n",
		"scripts/unit.gd":          "class_name UnitBase\n",
		"node_modules/x/Other.cs":  "namespace Other;\n",
	})
	cs := buildCSharpNamespaceIndex(root)
	if got := cs.dirs["Sundering.Core"]; len(got) != 1 || got[0] != "src/Core" {
		t.Errorf("Sundering.Core dirs = %v, want [src/Core]", got)
	}
	if _, ok := cs.dirs["Other"]; ok {
		t.Errorf("node_modules indexed: %v", cs.dirs["Other"])
	}
	classes, _ := buildGDIndex(root)
	if got := classes["UnitBase"]; got != "scripts/unit.gd" {
		t.Errorf("UnitBase = %q, want scripts/unit.gd", got)
	}
}
