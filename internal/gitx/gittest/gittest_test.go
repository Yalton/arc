package gittest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A commit must start no background maintenance, or it races the cleanup of
// the test's temp directory (arc-4mc).
func TestCommitStartsNoMaintenance(t *testing.T) {
	root := t.TempDir()
	trace := filepath.Join(t.TempDir(), "trace")
	for _, args := range [][]string{
		{"init", "-q"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "x"},
	} {
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_TRACE="+trace)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	data, err := os.ReadFile(trace)
	if err != nil || !strings.Contains(string(data), "commit") {
		t.Fatalf("no git trace: %v", err)
	}
	if strings.Contains(string(data), "maintenance run") {
		t.Errorf("git commit started maintenance:\n%s", data)
	}
}
