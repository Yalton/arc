package registry

import (
	"path"
	"strings"
)

// testDirs are directory names whose contents count as tests (compared
// case-insensitively, so C# Tests/ folders count). e2e/ and cypress/ hold
// browser end-to-end specs and their helpers (arc-azp).
var testDirs = map[string]bool{"test": true, "tests": true, "testdata": true, "__tests__": true, "e2e": true, "cypress": true}

// testRunnerConfigs are the stems of test-runner configuration files
// (playwright.config.ts, vitest.workspace.mts, karma.conf.js): test setup,
// not the system's structure (arc-azp).
var testRunnerConfigs = map[string]bool{
	"playwright.config": true, "playwright-ct.config": true, "vitest.config": true, "vitest.workspace": true,
	"jest.config": true, "cypress.config": true, "karma.conf": true, "wdio.conf": true,
}

// IsTest reports whether a repo-relative path is test code or test data,
// by common naming conventions (Go, Python, JS/TS, Rust, C#, GDScript) and
// test directories. The gate's built-in rules use it too, so there is one
// definition of a test file.
func IsTest(p string) bool {
	dir, base := path.Split(p)
	for _, seg := range strings.Split(strings.Trim(dir, "/"), "/") {
		if testDirs[strings.ToLower(seg)] {
			return true
		}
	}
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	switch ext {
	case ".go":
		return strings.HasSuffix(stem, "_test")
	case ".py", ".gd":
		return strings.HasPrefix(stem, "test_") || strings.HasSuffix(stem, "_test")
	case ".rs":
		return strings.HasSuffix(stem, "_test") || strings.HasSuffix(stem, "_tests") || stem == "tests" || stem == "test"
	case ".cs":
		return strings.HasSuffix(stem, "Test") || strings.HasSuffix(stem, "Tests")
	case ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".mts", ".cts":
		return strings.HasSuffix(stem, ".test") || strings.HasSuffix(stem, ".spec") || strings.HasSuffix(stem, ".cy") ||
			testRunnerConfigs[strings.ToLower(stem)]
	}
	return false
}
