package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The label comes from the flag, then from ARC_CI_RUNNER, and is one every
// host has without either: a fixed special label would leave the check
// waiting forever for a stranger (arc-071).
func TestInitCIRunner(t *testing.T) {
	for _, c := range []struct{ provider, env, flag, want string }{
		{"gitea", "", "", "ubuntu-latest"},
		{"gitea", "light", "", "light"},
		{"gitea", "light", "other", "other"},
		{"github", "light", "", "ubuntu-latest"},
	} {
		root := t.TempDir()
		if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
			t.Fatalf("git init: %v %s", err, out)
		}
		t.Chdir(root)
		t.Setenv("ARC_CI_RUNNER", c.env)
		args := []string{"init", "--no-detect", "--ci", c.provider}
		if c.flag != "" {
			args = append(args, "--ci-runner", c.flag)
		}
		if code, _, errOut := runArc(args...); code != exitOK {
			t.Fatalf("%v: code %d %s", args, code, errOut)
		}
		got, err := os.ReadFile(filepath.Join(root, "."+c.provider, "workflows", "arc.yml"))
		if err != nil || !strings.Contains(string(got), "    runs-on: "+c.want+"\n    timeout-minutes: 15\n") {
			t.Errorf("%+v: %v\n%s", c, err, got)
		}
	}
}

func TestInitCI(t *testing.T) {
	root := t.TempDir()
	cmd := exec.Command("git", "init", "-q", root)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	t.Chdir(root)

	code, out, errOut := runArc("init", "--ci", "github")
	if code != exitOK || !strings.Contains(out, "created .github/workflows/arc.yml") || !strings.Contains(out, "arc@latest") {
		t.Fatalf("init --ci github: code %d\nout %s\nerr %s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(root, ".github", "workflows", "arc.yml")); err != nil {
		t.Fatal(err)
	}

	if code, _, errOut := runArc("init", "--ci", "gitlab"); code != exitUsage || !strings.Contains(errOut, "github or gitea") {
		t.Fatalf("init --ci gitlab: code %d err %s", code, errOut)
	}

	os.MkdirAll(filepath.Join(root, ".gitea", "workflows"), 0o755)
	os.WriteFile(filepath.Join(root, ".gitea", "workflows", "arc.yml"), []byte("name: mine\n"), 0o644)
	if code, _, errOut := runArc("init", "--ci", "gitea"); code != exitUsage || !strings.Contains(errOut, "not managed by arc") {
		t.Fatalf("init --ci gitea over foreign file: code %d err %s", code, errOut)
	}
}
