package imports

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// slnProject matches a project line of a classic .sln file:
// Project("{GUID}") = "Name", "src\Name\Name.csproj", "{GUID}".
var slnProject = regexp.MustCompile(`(?m)^Project\("[^"]*"\)\s*=\s*"[^"]*",\s*"([^"]+\.(?:cs|fs|vb)proj)"`)

// slnxProject matches a <Project Path="..."/> element of an XML .slnx file.
var slnxProject = regexp.MustCompile(`<Project\s[^>]*Path="([^"]+\.(?:cs|fs|vb)proj)"`)

// dotnetBuildDirs hold build output and restored packages, never project
// sources.
var dotnetBuildDirs = map[string]bool{"bin": true, "obj": true, "node_modules": true, "packages": true}

// IsDotnetSolution reports whether a repo-relative path is a .NET solution
// file (.sln or the XML .slnx format).
func IsDotnetSolution(p string) bool {
	ext := strings.ToLower(path.Ext(p))
	return ext == ".sln" || ext == ".slnx"
}

// IsDotnetProject reports whether a repo-relative path is a .NET project
// file (.csproj, .fsproj or .vbproj) outside build output folders.
func IsDotnetProject(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".csproj", ".fsproj", ".vbproj":
	default:
		return false
	}
	for _, seg := range strings.Split(path.Dir(p), "/") {
		if dotnetBuildDirs[strings.ToLower(seg)] {
			return false
		}
	}
	return true
}

// DotnetProjects returns the repo-relative .NET project files of the
// repository at root, sorted: every project file in files (repository
// files, at any depth) plus the projects a solution file (.sln or .slnx)
// lists that exist on disk. A solution at the root with its projects under
// src/ is the usual .NET layout, so looking only at root-level *.csproj
// misses all of them (arc-7r5).
func DotnetProjects(root string, files []string) []string {
	seen := map[string]bool{}
	for _, f := range files {
		if IsDotnetProject(f) {
			seen[f] = true
		}
	}
	for _, f := range files {
		if !IsDotnetSolution(f) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			continue
		}
		re := slnProject
		if strings.EqualFold(path.Ext(f), ".slnx") {
			re = slnxProject
		}
		for _, m := range re.FindAllStringSubmatch(string(data), -1) {
			p := path.Clean(path.Join(path.Dir(f), strings.ReplaceAll(m[1], `\`, "/")))
			if strings.HasPrefix(p, "../") || !IsDotnetProject(p) {
				continue
			}
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(p))); err == nil {
				seen[p] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
