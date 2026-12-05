package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Yalton/arc/internal/registry"
)

// syncRepo makes an enrolled git repository and returns its path, system
// name and a git helper. architecture/ holds the given files, committed on
// main.
func syncRepo(t *testing.T, files map[string]string) (dir, name string, git func(...string) string) {
	t.Helper()
	t.Setenv("ARC_NO_USER_CONFIG", "1")
	t.Setenv("ARC_SERVER_URL", "")
	dir = t.TempDir()
	git = func(args ...string) string {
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
	// The temp folder name is digits; give the system a realistic name.
	regPath := filepath.Join(dir, ".arch", "registry.yaml")
	raw, err := os.ReadFile(regPath)
	if err != nil {
		t.Fatal(err)
	}
	raw = regexp.MustCompile(`(?m)^(\s+name:).*$`).ReplaceAll(raw, []byte("${1} Acme"))
	if err := os.WriteFile(regPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	reg, err := registry.Load(dir)
	if err != nil || reg.System.Name != "Acme" {
		t.Fatalf("registry name %q: %v", reg.System.Name, err)
	}
	name = reg.System.Name
	if err := os.MkdirAll(filepath.Join(dir, "architecture"), 0o755); err != nil {
		t.Fatal(err)
	}
	for n, c := range files {
		c = strings.ReplaceAll(c, "SYSTEM", name)
		if err := os.WriteFile(filepath.Join(dir, "architecture", n), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "-A")
	git("-c", "core.hooksPath=/dev/null", "commit", "-qm", "init")
	return dir, name, git
}

func c4Files(t *testing.T, dir string) []string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(dir, "architecture", "*.c4"))
	var names []string
	for _, f := range m {
		if b := filepath.Base(f); b != "_spec.c4" {
			names = append(names, b)
		}
	}
	return names
}

// TestSyncUpdatesDifferentlyNamedMarkedMap guards arc-p71: a map whose name
// differs from architecture/<system>.c4 but carries arc's markers is the
// one sync updates; no second file appears.
func TestSyncUpdatesDifferentlyNamedMarkedMap(t *testing.T) {
	marked := "// my notes\n// arc:likec4:begin\nold\n// arc:likec4:end\n"
	dir, name, _ := syncRepo(t, map[string]string{"slop-" + "infra.c4": marked})
	code, out, errOut := runArc("sync", "--push=false", "--json")
	if code != exitOK {
		t.Fatalf("sync: code %d: %s", code, errOut)
	}
	if got := c4Files(t, dir); len(got) != 1 || got[0] != "slop-infra.c4" {
		t.Fatalf("c4 files %v (system %s), want only slop-infra.c4", got, name)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "architecture", "slop-infra.c4"))
	if !strings.HasPrefix(string(b), "// my notes\n// arc:likec4:begin\n") || strings.Contains(string(b), "\nold\n") {
		t.Fatalf("map not refreshed in place:\n%s", b)
	}
	var res map[string]any
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	if res["likec4_path"] != "architecture/slop-infra.c4" || res["likec4_match"] != "marked" {
		t.Errorf("json: %v %v", res["likec4_path"], res["likec4_match"])
	}
}

// TestSyncLeavesCaseDifferentHandMapAlone: a hand-written map whose name
// differs only by case is left alone, with no sibling file written, and the
// gate's staleness check judges nothing.
func TestSyncLeavesCaseDifferentHandMapAlone(t *testing.T) {
	hand := "model {\n  extend ops.projects {\n    component hand 'Hand'\n  }\n}\n"
	dir, name, git := syncRepo(t, nil)
	lower := strings.ToLower(name)
	if err := os.WriteFile(filepath.Join(dir, "architecture", lower+".c4"), []byte(hand), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("-c", "core.hooksPath=/dev/null", "commit", "-qm", "map")
	code, _, errOut := runArc("sync", "--push=false")
	if code != exitOK {
		t.Fatalf("sync: code %d: %s", code, errOut)
	}
	if got := c4Files(t, dir); len(got) != 1 || got[0] != lower+".c4" {
		t.Fatalf("c4 files %v, want only %s.c4", got, lower)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "architecture", lower+".c4")); string(b) != hand {
		t.Fatalf("hand-written map changed:\n%s", b)
	}
	if !strings.Contains(errOut, "no arc markers") {
		t.Errorf("no notice about leaving the map alone: %q", errOut)
	}
	git("checkout", "-qb", "feature")
	if code, out, errOut := runArc("gate", "--base", "main", "--only", "likec4"); code != exitOK {
		t.Fatalf("gate: code %d\n%s%s", code, out, errOut)
	}
}

// TestSyncSkipsAmbiguousMaps: two candidate files, no arc markers: sync
// names them, writes nothing, exits 0 and says so in JSON.
func TestSyncSkipsAmbiguousMaps(t *testing.T) {
	dir, name, _ := syncRepo(t, map[string]string{
		"one.c4": "model {\n  " + "SYSTEM" + " = system 'A'\n}\n",
		"two.c4": "model {\n  extend ops.x {\n    " + "SYSTEM" + " = container 'A'\n  }\n}\n",
	})
	before := c4Files(t, dir)
	code, out, errOut := runArc("sync", "--push=false", "--json")
	if code != exitOK {
		t.Fatalf("sync: code %d: %s", code, errOut)
	}
	if got := c4Files(t, dir); strings.Join(got, ",") != strings.Join(before, ",") {
		t.Fatalf("c4 files changed: %v -> %v (system %s)", before, got, name)
	}
	if !strings.Contains(errOut, "architecture/one.c4") || !strings.Contains(errOut, "architecture/two.c4") {
		t.Errorf("notice does not name the candidates: %q", errOut)
	}
	var res map[string]any
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	if res["likec4_skipped"] != true || res["written"] != false || res["likec4_match"] != "ambiguous" {
		t.Errorf("json: %v", res)
	}
}

// TestGateJudgesResolvedMap: the staleness check reads the same file sync
// writes, so a stale marked map under another name is flagged.
func TestGateJudgesResolvedMap(t *testing.T) {
	marked := "// arc:likec4:begin\nstale\n// arc:likec4:end\n"
	_, _, git := syncRepo(t, map[string]string{"other-name.c4": marked})
	git("checkout", "-qb", "feature")
	code, out, _ := runArc("gate", "--base", "main", "--only", "likec4")
	if code == exitOK || !strings.Contains(out, "architecture/other-name.c4") {
		t.Fatalf("gate did not flag the stale resolved map: code %d\n%s", code, out)
	}
}
