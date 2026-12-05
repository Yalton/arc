package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yalton/arc/internal/registry"
)

// TestSyncLeavesHandWrittenMapAlone guards arc-t6d: architecture/<name>.c4
// without arc's markers is the owner's hand-written map. 'arc sync --stage'
// must leave it byte-identical and unstaged, say so, and the CI staleness
// check must not demand it be regenerated.
func TestSyncLeavesHandWrittenMapAlone(t *testing.T) {
	t.Setenv("ARC_NO_USER_CONFIG", "1")
	t.Setenv("ARC_SERVER_URL", "")
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q", "-b", "main")
	git("config", "user.name", "test")
	git("config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if code, _, errOut := runArc("init", "--no-detect"); code != exitOK {
		t.Fatalf("init: code %d: %s", code, errOut)
	}
	reg, err := registry.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	name := reg.System.Name
	mapPath := filepath.Join(dir, "architecture", name+".c4")
	hand := "model {\n  extend ops.projects {\n    component hand 'Hand-written' \n  }\n}\n"
	if err := os.MkdirAll(filepath.Dir(mapPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mapPath, []byte(hand), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("-c", "core.hooksPath=/dev/null", "commit", "-qm", "init")

	code, out, errOut := runArc("sync", "--push=false", "--stage")
	if code != exitOK {
		t.Fatalf("sync --stage: code %d: %s", code, errOut)
	}
	if got, _ := os.ReadFile(mapPath); string(got) != hand {
		t.Fatalf("hand-written map was rewritten:\n%s", got)
	}
	if staged := git("diff", "--cached", "--name-only"); strings.Contains(staged, name+".c4") {
		t.Fatalf("hand-written map staged:\n%s", staged)
	}
	if !strings.Contains(out+errOut, "no arc markers") {
		t.Errorf("sync did not say it left the map alone:\n%s%s", out, errOut)
	}

	git("-c", "core.hooksPath=/dev/null", "commit", "-qam", "sync", "--allow-empty")
	git("checkout", "-qb", "feature")
	if code, out, errOut := runArc("gate", "--base", "main", "--only", "likec4"); code != exitOK {
		t.Fatalf("gate --base flagged the hand-written map: code %d\n%s%s", code, out, errOut)
	}
}
