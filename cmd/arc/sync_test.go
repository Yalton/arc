package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
)

// TestSyncRendersArchitectureAfterRegistryEdit guards arc-b9a: after a
// registry edit, 'arc sync' alone must leave 'arc gate' passing.
func TestSyncRendersArchitectureAfterRegistryEdit(t *testing.T) {
	t.Setenv("ARC_NO_USER_CONFIG", "1")
	t.Setenv("ARC_SERVER_URL", "")
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.name", "test"},
		{"config", "user.email", "test@example.com"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "main.go"}, {"commit", "-qm", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	t.Chdir(dir)
	if code, _, errOut := runArc("init", "--no-detect"); code != exitOK {
		t.Fatalf("init: code %d: %s", code, errOut)
	}
	regPath := filepath.Join(dir, ".arch", "registry.yaml")
	raw, err := os.ReadFile(regPath)
	if err != nil {
		t.Fatal(err)
	}
	edited := regexp.MustCompile(`(?m)^  summary:.*\n(    .*\n)*`).ReplaceAll(raw, []byte("  summary: Edited summary.\n"))
	if err := os.WriteFile(regPath, edited, 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := runArc("gate"); code == exitOK {
		t.Fatal("gate passed before sync; the test no longer reproduces a stale ARCHITECTURE.md")
	}
	if code, _, errOut := runArc("sync", "--push=false"); code != exitOK {
		t.Fatalf("sync: code %d: %s", code, errOut)
	}
	if code, out, errOut := runArc("gate"); code != exitOK {
		t.Fatalf("gate after sync: code %d:\n%s%s", code, out, errOut)
	}
}
