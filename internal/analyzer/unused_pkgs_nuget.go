package analyzer

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Yalton/arc/internal/imports"
)

// nugetRef is one PackageReference element with what it encloses.
var nugetRef = regexp.MustCompile(`(?is)<PackageReference\s+[^>]*?Include="([^"]+)"[^>]*?(?:/>|>.*?</PackageReference>)`)

// nugetPrivate marks a package that is used while building and never by the
// code: analyzers, source generators, publicizers.
var nugetPrivate = regexp.MustCompile(`(?is)PrivateAssets(?:="|>)\s*all`)

// projectUsing is a namespace a project file imports for all its sources.
var projectUsing = regexp.MustCompile(`(?i)<Using\s+[^>]*?Include="([^"]+)"`)

// nugetDeps maps the packages the .NET projects of the repository declare,
// at any depth, to their project file (arc-9iu). usings holds the namespaces
// those projects import for all sources.
func nugetDeps(root string, files []string) (deps map[string]string, usings string) {
	deps = map[string]string{}
	for _, p := range imports.DotnetProjects(root, files) {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
		if err != nil {
			continue
		}
		for _, m := range nugetRef.FindAllStringSubmatch(string(data), -1) {
			if _, seen := deps[m[1]]; !seen && !nugetPrivate.MatchString(m[0]) && !nugetTool(m[1]) {
				deps[m[1]] = p
			}
		}
		for _, m := range projectUsing.FindAllStringSubmatch(string(data), -1) {
			usings += strings.ToLower(m[1]) + "\n"
		}
	}
	return deps, usings
}

// nugetTool reports whether a package serves the build or the test runner.
func nugetTool(name string) bool {
	n := strings.ToLower(name)
	for _, s := range []string{"analyzers", "sourcegenerators", "testadapter", "referenceassemblies", "publicizer"} {
		if strings.HasSuffix(n, s) {
			return true
		}
	}
	return n == "microsoft.net.test.sdk" || strings.HasPrefix(n, "coverlet.") || strings.HasPrefix(n, "xunit.runner.")
}

// nugetGeneric are name parts that say nothing about the package's own API.
var nugetGeneric = map[string]bool{
	"microsoft": true, "system": true, "extensions": true, "aspnetcore": true, "net": true, "core": true,
	"runtime": true, "common": true, "abstractions": true, "sdk": true,
}

// nugetSpelling gives the word code uses for a package whose name does not
// appear in its API.
var nugetSpelling = map[string]string{
	"godotsharp": "godot", "swashbuckle": "swagger", "awssdk": "amazon", "mstest": "testtools",
}

// nugetUsed reports whether C# code (lower-cased) mentions a package. A
// package often puts its methods in a namespace of another one
// (UseSqlServer of Microsoft.EntityFrameworkCore.SqlServer), so one telling
// part of its name is enough: only a package the code never hints at is
// called unused.
func nugetUsed(dep, code string) bool {
	n := strings.ToLower(dep)
	if strings.Contains(code, n) {
		return true
	}
	for _, part := range strings.Split(n, ".") {
		if nugetGeneric[part] {
			continue
		}
		if s, ok := nugetSpelling[part]; ok {
			part = s
		}
		if strings.Contains(code, part) {
			return true
		}
	}
	return false
}

// isDotnetCode adds the .NET languages and page formats that isCodeFile,
// which the size and graph checks share, does not count.
func isDotnetCode(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".cs", ".fs", ".vb", ".razor", ".cshtml", ".xaml", ".axaml":
		return true
	}
	return false
}
