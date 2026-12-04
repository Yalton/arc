package analyzer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

func init() { MustRegister(unusedPkgsAnalyzer{}) }

type unusedPkgsAnalyzer struct{}

func (unusedPkgsAnalyzer) Meta() Meta {
	return Meta{
		ID:    "unused-packages",
		Title: "Unused Declared Dependencies",

		Summary:     "Finds declared dependencies the code never imports.",
		Scope:       "repo",
		DefaultMode: ModeBlock,
	}
}

var (
	goModReqRe  = regexp.MustCompile(`(?m)^[ \t]+([A-Za-z0-9._/-]+)[ \t]+v[0-9]`)
	csprojPkgRe = regexp.MustCompile(`<PackageReference\s+Include="([^"]+)"`)
	pyDepRe     = regexp.MustCompile(`"([A-Za-z0-9._-]+)(?:[<>=!~;\[]|")`)
)

func (unusedPkgsAnalyzer) Run(in Input) ([]Finding, error) {
	declared := collectDeclaredDeps(in.Root)
	if len(declared) == 0 {
		return nil, nil
	}

	// Build a single lowercase corpus of all code file contents for fast O(n) check.
	var corpus strings.Builder
	for _, f := range in.Files {
		if !isCodeFile(f) {
			continue
		}
		if data, ok := readFile(in, f); ok {
			corpus.WriteString(strings.ToLower(string(data)))
			corpus.WriteByte('\n')
		}
	}
	haystack := corpus.String()
	if haystack == "" {
		return nil, nil
	}

	var names []string
	for dep := range declared {
		names = append(names, dep)
	}
	sort.Strings(names)

	var out []Finding
	for _, dep := range names {
		if isNonImportedToolPkg(dep) {
			continue
		}
		needle := strings.ToLower(dep)
		alt := strings.ReplaceAll(needle, "-", "_")
		if !strings.Contains(haystack, needle) && !strings.Contains(haystack, alt) {
			out = append(out, Finding{
				Code:    "AUDIT-UNUSED-PACKAGES",
				Path:    declared[dep],
				Message: fmt.Sprintf("declared dependency %q (in %s) has 0 imports in code", dep, declared[dep]),
			})
		}
	}
	return out, nil
}

func collectDeclaredDeps(root string) map[string]string {
	deps := map[string]string{}

	// 1. go.mod (direct requires only — skip '// indirect').
	if data, err := os.ReadFile(filepath.Join(root, "go.mod")); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, "// indirect") {
				continue
			}
			if m := goModReqRe.FindStringSubmatch(line); m != nil {
				deps[m[1]] = "go.mod"
			}
		}
	}

	// 2. package.json (dependencies only, not devDependencies).
	if data, err := os.ReadFile(filepath.Join(root, "package.json")); err == nil {
		var pkg struct {
			Dependencies map[string]string `json:"dependencies"`
		}
		if json.Unmarshal(data, &pkg) == nil {
			for k := range pkg.Dependencies {
				deps[k] = "package.json"
			}
		}
	}

	// 3. pyproject.toml (dependencies = [...]).
	if data, err := os.ReadFile(filepath.Join(root, "pyproject.toml")); err == nil {
		s := string(data)
		if idx := strings.Index(s, "dependencies"); idx >= 0 {
			end := idx + 1000
			if end > len(s) {
				end = len(s)
			}
			block := s[idx:end]
			if rb := strings.Index(block, "]"); rb > 0 {
				for _, m := range pyDepRe.FindAllStringSubmatch(block[:rb], -1) {
					deps[m[1]] = "pyproject.toml"
				}
			}
		}
	}

	// 4. *.csproj
	if matches, _ := filepath.Glob(filepath.Join(root, "*.csproj")); len(matches) > 0 {
		for _, p := range matches {
			if data, err := os.ReadFile(p); err == nil {
				for _, m := range csprojPkgRe.FindAllStringSubmatch(string(data), -1) {
					deps[m[1]] = filepath.Base(p)
				}
			}
		}
	}
	return deps
}

func isNonImportedToolPkg(name string) bool {
	lower := strings.ToLower(name)
	if strings.HasPrefix(lower, "@types/") {
		return true
	}
	switch lower {
	case "pytest", "ruff", "mypy", "black", "isort", "flake8", "eslint", "prettier", "typescript", "vite", "uvicorn", "gunicorn":
		return true
	}
	return false
}
