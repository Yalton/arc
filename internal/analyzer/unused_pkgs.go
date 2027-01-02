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
	goModReqRe = regexp.MustCompile(`(?m)^[ \t]+([A-Za-z0-9._/-]+)[ \t]+v[0-9]`)
	pyDepRe    = regexp.MustCompile(`"([A-Za-z0-9._-]+)(?:[<>=!~;\[]|")`)
)

func (unusedPkgsAnalyzer) Run(in Input) ([]Finding, error) {
	declared := collectDeclaredDeps(in.Root)
	nuget, usings := nugetDeps(in.Root, in.Files)
	for dep, project := range nuget {
		if _, ok := declared[dep]; !ok {
			declared[dep] = project
		}
	}
	if len(declared) == 0 {
		return nil, nil
	}

	// Build a single lowercase corpus of all code file contents for fast O(n) check.
	// .NET code also gets its own, for the looser match of NuGet names.
	var corpus, dotnet strings.Builder
	jsx := false
	for _, f := range in.Files {
		isDotnet := len(nuget) > 0 && isDotnetCode(f)
		if !isCodeFile(f) && !isDotnet {
			continue
		}
		data, ok := readFile(in, f)
		if !ok {
			continue
		}
		low := strings.ToLower(string(data))
		if isDotnet {
			dotnet.WriteString(low + "\n")
		}
		corpus.WriteString(low + "\n")
		ext := strings.ToLower(filepath.Ext(f))
		jsx = jsx || ext == ".jsx" || ext == ".tsx"
	}
	haystack, dotnetCode := corpus.String(), dotnet.String()
	if haystack == "" {
		return nil, nil
	}

	css := cssPackages(in.Files, func(f string) ([]byte, bool) { return readFile(in, f) })
	var names []string
	for dep := range declared {
		names = append(names, dep)
	}
	sort.Strings(names)

	used := func(dep string) bool {
		if css[strings.ToLower(dep)] {
			return true
		}
		// The automatic JSX runtime needs react without an import (arc-l9m).
		if dep == "react" && jsx {
			return true
		}
		if _, ok := nuget[dep]; ok && (dotnetCode == "" || nugetUsed(dep, usings+dotnetCode)) {
			return true
		}
		for _, n := range pyNeedles(dep) {
			if strings.Contains(haystack, n) {
				return true
			}
		}
		return false
	}
	isUsed := func(dep string) bool { return used(dep) || hostUsed(dep, declared, used) }

	var out []Finding
	for _, dep := range names {
		if isNonImportedToolPkg(dep) {
			continue
		}
		if !isUsed(dep) {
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
		for _, name := range pyprojectDeps(string(data)) {
			deps[name] = "pyproject.toml"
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
