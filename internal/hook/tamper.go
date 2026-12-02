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
	reProtectedShellTarget = regexp.MustCompile(`(?:\.arch/(?:baseline\.json|cache/(?:policy|rules-bundle)\.json)|\.git/hooks/)`)
	reShellWriteOp         = regexp.MustCompile(`(?:>>?|tee\b|cp\b|mv\b|rm\b|chmod\b|sed\s+-i|perl\s+-i|python[3]?\s+-c|truncate\b|cat\s*>)`)
	reRegistryRuleOverride = regexp.MustCompile(`(?m)^analyzers\s*:`)
)

// isHumanApproved reports whether ARC_APPROVED=1 is set in the environment.
func isHumanApproved() bool {
	return os.Getenv(approvedEnv) == "1"
}

// isProtectedControlPath reports whether repo-relative path rel is an Arc or
// git-hook governance file that agents may never tamper with without ARC_APPROVED=1.
// Note: .arch/registry.yaml concepts/boundaries may be edited locally (CI
// checkApproval gates structural loosening), except agents cannot inject
// 'analyzers:' rule-mode overrides.
func isProtectedControlPath(rel string) bool {
	rel = filepath.ToSlash(strings.TrimPrefix(rel, "./"))
	switch rel {
	case ".arch/baseline.json", ".arch/cache/policy.json", ".arch/cache/rules-bundle.json":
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
		return "arc: shell mutation of protected governance files (.arch/baseline.json, .arch/cache/policy.json, .git/hooks/*) is blocked without ARC_APPROVED=1"
	}
	return ""
}

// checkPreWriteTamper blocks direct writes to protected control files,
// rule-mode overrides in .arch/registry.yaml, or unapproved 'arc:allow' comments.
func checkPreWriteTamper(rel, content string) string {
	if isHumanApproved() {
		return ""
	}
	if isProtectedControlPath(rel) {
		return "arc: direct agent edits to " + rel + " are blocked; ask a human operator to update governance files or set ARC_APPROVED=1"
	}
	cleanRel := filepath.ToSlash(strings.TrimPrefix(rel, "./"))
	if cleanRel == ".arch/registry.yaml" && content != "" && reRegistryRuleOverride.MatchString(content) {
		return "arc: agents cannot set 'analyzers:' rule overrides in .arch/registry.yaml; toggle rules in the Arc Admin Web UI instead"
	}
	if content != "" && strings.Contains(content, "arc:allow") {
		return "arc: inserting 'arc:allow' suppression comments is blocked without human ARC_APPROVED=1"
	}
	return ""
}
