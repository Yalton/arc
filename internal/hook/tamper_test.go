package hook

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTamperLock_PreShellAndPreWrite(t *testing.T) {
	root := t.TempDir()
	if out, err := exec.Command("git", "init", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	mustWrite := func(rel, content string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(content), 0o644)
	}
	mustWrite(".arch/registry.yaml", `version: 1
system:
  name: demo
  summary: demo
concepts:
  - id: app
    name: App
    summary: App code
    paths: ["src/**"]
    reason: Core
`)
	mustWrite("src/main.go", "package main\n")

	t.Setenv(approvedEnv, "")
	now := time.Now()

	// 1. PreShell blocks git commit --no-verify and -n.
	for _, cmd := range []string{
		"git commit --no-verify -m 'bypass'",
		"git commit -n -m 'bypass'",
		"echo '{}' > .arch/baseline.json",
		"rm -f .git/hooks/pre-commit",
		"sed -i 's/block/off/' .arch/cache/policy.json",
	} {
		d := Decide(Event{Kind: PreShell, Cwd: root, Command: cmd}, now)
		if !d.Deny {
			t.Errorf("expected PreShell deny for %q, got %+v", cmd, d)
		}
	}

	// Normal git commit is allowed.
	if d := Decide(Event{Kind: PreShell, Cwd: root, Command: "git commit -m 'normal'"}, now); d.Deny {
		t.Errorf("normal git commit should be allowed, got %+v", d)
	}

	// 2. PreWrite blocks direct edits to governance control files, analyzers: overrides, and arc:allow without ARC_APPROVED=1.
	for _, rel := range []string{".arch/baseline.json", ".arch/cache/policy.json", ".git/hooks/pre-commit", ".git/arc-cache/policy.json", ".git/arc-cache/rules-bundle.json"} {
		d := Decide(Event{Kind: PreWrite, Cwd: root, Paths: []string{rel}}, now)
		if !d.Deny {
			t.Errorf("expected PreWrite deny for %q, got %+v", rel, d)
		}
	}
	// Editing concepts in .arch/registry.yaml is allowed locally, while injecting 'analyzers:' overrides is blocked.
	if d := Decide(Event{Kind: PreWrite, Cwd: root, Paths: []string{".arch/registry.yaml"}, Content: "version: 1\nsystem:\n  name: demo\n"}, now); d.Deny {
		t.Errorf("expected concept edit in .arch/registry.yaml to be allowed, got %+v", d)
	}
	if d := Decide(Event{Kind: PreWrite, Cwd: root, Paths: []string{".arch/registry.yaml"}, Content: "version: 1\nanalyzers:\n  cycles:\n    mode: off\n"}, now); !d.Deny {
		t.Errorf("expected PreWrite deny for analyzers: override in .arch/registry.yaml")
	}
	d := Decide(Event{Kind: PreWrite, Cwd: root, Paths: []string{"src/main.go"}, Content: `const ip = "192.168.1.1" // arc:allow`}, now)
	if !d.Deny || !strings.Contains(d.Reason, "arc:allow") {
		t.Errorf("expected PreWrite deny for unapproved arc:allow, got %+v", d)
	}

	// 3. With ARC_APPROVED=1, human-approved overrides are permitted.
	t.Setenv(approvedEnv, "1")
	if d := Decide(Event{Kind: PreShell, Cwd: root, Command: "git commit --no-verify -m 'human'"}, now); d.Deny {
		t.Errorf("expected ARC_APPROVED=1 to allow command, got %+v", d)
	}
	if d := Decide(Event{Kind: PreWrite, Cwd: root, Paths: []string{"src/main.go"}, Content: `const ip = "192.168.1.1" // arc:allow`}, now); d.Deny {
		t.Errorf("expected ARC_APPROVED=1 to allow arc:allow, got %+v", d)
	}
}

func TestAntigravityAdapter_SilentSessionStartAndBlock(t *testing.T) {
	t.Setenv(approvedEnv, "")
	t.Setenv("ARC_SERVER_URL", "")
	now := time.Now()

	// 1. SessionStart emits 0 bytes on stdout ("Silent Until Relevant").
	var stdout, stderr bytes.Buffer
	code := Antigravity(strings.NewReader(`{"hook_event_name":"SessionStart","cwd":"/tmp"}`), &stdout, &stderr, now)
	if code != 0 || stdout.Len() != 0 {
		t.Fatalf("SessionStart must exit 0 with 0 stdout bytes, got code=%d stdout=%q", code, stdout.String())
	}

	// 2. PreToolUse run_command with --no-verify returns {"decision":"block",...}.
	stdout.Reset()
	payload := `{"hook_event_name":"PreToolUse","tool_name":"run_command","cwd":"/tmp","tool_input":{"CommandLine":"git commit --no-verify -m x"}}`
	code = Antigravity(strings.NewReader(payload), &stdout, &stderr, now)
	if code != 0 || !strings.Contains(stdout.String(), `"decision":"block"`) {
		t.Fatalf("expected Antigravity block response, got code=%d stdout=%q", code, stdout.String())
	}
}

// TestPreShellGitNoVerify guards arc-56l: real git commit calls that skip
// hooks are refused, while here-documents, quoted text and commit messages
// that merely mention the flag are allowed.
func TestPreShellGitNoVerify(t *testing.T) {
	t.Setenv(approvedEnv, "")
	root := t.TempDir()

	refused := []string{
		"git commit --no-verify -m 'bypass'",
		"git commit -n -m 'bypass'",
		"git commit -an -m 'bypass'",
		"git commit -nm 'bypass'",
		"git commit -S -n -m 'bypass'",
		"git commit -m 'bypass' --no-verify",
		"git -C repo commit --no-verify -m 'bypass'",
		"git -C repo commit -n -m 'bypass'",
		"git -c user.name=a commit --no-verify -m 'bypass'",
		"FOO=1 git commit --no-verify -m 'bypass'",
		"GIT_AUTHOR_NAME=a GIT_COMMITTER_NAME=b git commit -n -m 'bypass'",
		"git add -A && git commit --no-verify -m 'bypass'",
		"git add -A && git commit -n -m 'bypass'",
		"sh -c 'git commit --no-verify -m bypass'",
		"sh -c 'git commit -n -m bypass'",
		"bash -c 'git commit --no-verify -m bypass'",
		"bash -c 'git commit -n -m bypass'",
		"bash <<EOF\ngit commit --no-verify -m bypass\nEOF\n",
		"cat <<EOF\n$(git commit --no-verify -m bypass)\nEOF\n",
	}
	allowed := []string{
		"cat <<'EOF'\ngit commit --no-verify -m 'example'\nEOF\n",
		"cat > note.md <<'EOF'\nNever run git commit --no-verify or git commit -n.\nEOF\n",
		"cat <<EOF\ngit commit --no-verify -m 'example'\nEOF\n",
		"echo 'git commit --no-verify -m x'",
		`echo "git commit -n -m x"`,
		`bd create "refuse git commit --no-verify and git commit -n" -p 2`,
		`grep -n "git commit --no-verify" internal/hook/tamper.go`,
		`git commit -m "refuse git commit --no-verify in hook"`,
		`git commit -m "--no-verify"`,
		`git commit -m "-n"`,
		`git commit -am "fix -n handling"`,
		`git commit -m"rename"`,
		`git commit -uno -m "normal"`,
		`git commit --message --no-verify`,
		"git commit -m \"$(cat <<'EOF'\nFix git commit --no-verify false refusal\nEOF\n)\"",
		"git commit -m 'normal' -- --no-verify",
		`sh -c 'echo "git commit --no-verify"'`,
		"bash -c 'cat <<EOF\ngit commit --no-verify\nEOF\n'",
	}

	for _, cmd := range refused {
		if reason := checkPreShellTamper(cmd, root); reason == "" {
			t.Errorf("expected refusal for %q, got allowed", cmd)
		}
	}
	for _, cmd := range allowed {
		if reason := checkPreShellTamper(cmd, root); reason != "" {
			t.Errorf("expected allow for %q, got %q", cmd, reason)
		}
	}
}
