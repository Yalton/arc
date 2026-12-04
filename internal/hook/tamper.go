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
	reGitNoVerify          = regexp.MustCompile(`\bgit\b[^;&|\n]*\bcommit\b[^;&|\n]*(?:--no-verify|\s-n(?:\s|$|['";&|]))`)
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
	return isProtectedAbsPath("/" + rel)
}

// isProtectedAbsPath reports whether a slash-separated absolute path is a
// governance file: the baseline, a hook, or arc's signed policy or rule
// bundle in the cache, wherever the cache lives (.arch/cache outside git,
// .git/arc-cache, or .git/worktrees/<id>/arc-cache).
func isProtectedAbsPath(slash string) bool {
	if strings.Contains(slash, "/.git/hooks/") || strings.HasSuffix(slash, "/.arch/baseline.json") {
		return true
	}
	for _, f := range []string{"policy.json", "rules-bundle.json"} {
		if strings.HasSuffix(slash, "/.arch/cache/"+f) ||
			strings.Contains(slash, "/.git/") && strings.HasSuffix(slash, "/arc-cache/"+f) {
			return true
		}
	}
	return false
}

// checkPreShellTamper blocks bypass/tamper shell commands unless ARC_APPROVED=1.
func checkPreShellTamper(cmd, cwd string) string {
	if isHumanApproved() || strings.TrimSpace(cmd) == "" {
		return ""
	}
	if reGitNoVerify.MatchString(cmd) {
		return "arc: 'git commit --no-verify' / '-n' is blocked so pre-commit architecture gates cannot be bypassed (set ARC_APPROVED=1 only with explicit human approval)"
	}
	if shellWritesProtectedIn(cmd, cwd) {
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
