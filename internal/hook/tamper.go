package hook

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const approvedEnv = "ARC_APPROVED"

var (
	// Matches `git ... commit ... (--no-verify|-n)` anywhere in a shell command.
	reGitNoVerify = regexp.MustCompile(`\bgit\b[^;&|\n]*\bcommit\b[^;&|\n]*(?:--no-verify|\s-n(?:\s|$|['";&|]))`)
	// Matches shell redirection or mutating commands targeting protected Arc/git control paths.
	reProtectedShellTarget = regexp.MustCompile(`(?:\.arch/(?:registry\.yaml|baseline\.json|cache/policy\.json)|\.git/hooks/)`)
	reShellWriteOp         = regexp.MustCompile(`(?:>>?|tee\b|cp\b|mv\b|rm\b|chmod\b|sed\s+-i|perl\s+-i|python[3]?\s+-c|truncate\b|cat\s*>)`)
)

// isHumanApproved reports whether ARC_APPROVED=1 is set in the environment.
func isHumanApproved() bool {
	return os.Getenv(approvedEnv) == "1"
}

// isProtectedControlPath reports whether repo-relative path rel is an Arc or
// git-hook control file that agents may not tamper with without ARC_APPROVED=1.
func isProtectedControlPath(rel string) bool {
	rel = filepath.ToSlash(strings.TrimPrefix(rel, "./"))
	switch rel {
	case ".arch/registry.yaml", ".arch/baseline.json", ".arch/cache/policy.json":
		return true
	}
	return strings.HasPrefix(rel, ".git/hooks/")
}

// checkPreShellTamper blocks bypass/tamper shell commands unless ARC_APPROVED=1.
func checkPreShellTamper(cmd string) string {
	if isHumanApproved() || strings.TrimSpace(cmd) == "" {
		return ""
	}
	if reGitNoVerify.MatchString(cmd) {
		return "arc: 'git commit --no-verify' / '-n' is blocked so pre-commit architecture gates cannot be bypassed (set ARC_APPROVED=1 only with explicit human approval)"
	}
	if reProtectedShellTarget.MatchString(cmd) && reShellWriteOp.MatchString(cmd) {
		return "arc: shell mutation of protected control files (.arch/registry.yaml, .arch/baseline.json, .arch/cache/policy.json, .git/hooks/*) is blocked without ARC_APPROVED=1"
	}
	return ""
}

// checkPreWriteTamper blocks direct writes to protected control files or
// unapproved 'arc:allow' suppression comments.
func checkPreWriteTamper(rel, content string) string {
	if isHumanApproved() {
		return ""
	}
	if isProtectedControlPath(rel) {
		return "arc: direct agent edits to " + rel + " are blocked; ask a human operator to update governance files or set ARC_APPROVED=1"
	}
	if content != "" && strings.Contains(content, "arc:allow") {
		return "arc: inserting 'arc:allow' suppression comments is blocked without human ARC_APPROVED=1"
	}
	return ""
}
