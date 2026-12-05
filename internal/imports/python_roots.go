package imports

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// pyIndex finds the directories absolute Python imports resolve against
// besides the repository root and src/. It is built once per Imports call.
//
// Explicit roots come from the build and test config in the repository:
// pyproject.toml (`[tool.setuptools] package-dir`, `[tool.setuptools.packages.find]
// where`, `[tool.poetry] packages` `from`, `[tool.pytest.ini_options]
// pythonpath`) and setup.cfg (`[options] package_dir`, `[options.packages.find]
// where`); each applies to files under the directory holding the config.
//
// Implicit roots are the ancestor directories of the importing file that are
// not packages themselves: Python puts a script's directory on sys.path, so
// `from fleet import x` in controller/vapula/agents.py reaches controller/fleet.
// An implicit root is accepted only when the imported top-level name is a
// package (a directory with __init__.py) or a .py module directly under it,
// so stdlib and third-party names do not resolve to unrelated directories.
type pyIndex struct {
	root     string
	explicit []pyRoot
}

// pyRoot is a sys.path directory that applies to files under scope.
type pyRoot struct{ scope, dir string }

func newPyIndex(root string) *pyIndex {
	ix := &pyIndex{root: root}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if p != root && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "__pycache__" || name == "venv") {
				return filepath.SkipDir
			}
			return nil
		}
		if name != "pyproject.toml" && name != "setup.cfg" {
			return nil
		}
		rel, _ := filepath.Rel(root, filepath.Dir(p))
		scope := path.Clean(filepath.ToSlash(rel))
		data, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		var dirs []string
		if name == "pyproject.toml" {
			dirs = pyprojectRoots(string(data))
		} else {
			dirs = setupCfgRoots(string(data))
		}
		for _, d := range dirs {
			if r, ok := inRepo(path.Join(scope, d)); ok && r != "." {
				ix.explicit = append(ix.explicit, pyRoot{scope, r})
			}
		}
		return nil
	})
	return ix
}

// resolve returns the module file or package dir for slash path rest
// (a/b/c) imported from file, or "" when no extra root has its top-level name.
func (ix *pyIndex) resolve(file, rest string) string {
	if ix == nil || rest == "" {
		return ""
	}
	for _, r := range ix.explicit {
		if r.scope == "." || file == r.scope || strings.HasPrefix(file, r.scope+"/") {
			if p := pythonModule(ix.root, path.Join(r.dir, rest)); p != "" {
				return p
			}
		}
	}
	top, _, _ := strings.Cut(rest, "/")
	for dir := path.Dir(file); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if isFile(ix.root, dir+"/__init__.py") {
			continue // a package is not a sys.path entry
		}
		if isFile(ix.root, dir+"/"+top+"/__init__.py") || isFile(ix.root, dir+"/"+top+".py") {
			if p := pythonModule(ix.root, dir+"/"+rest); p != "" {
				return p
			}
		}
	}
	return ""
}

var (
	tomlStrRe    = regexp.MustCompile(`"([^"]*)"|'([^']*)'`)
	tomlTableRe  = regexp.MustCompile(`^\[\s*([^\[\]]+?)\s*\]`)
	tomlAssignRe = regexp.MustCompile(`^("[^"]*"|'[^']*'|[A-Za-z0-9_.-]+)\s*=\s*(.*)$`)
)

func tomlStrings(s string) []string {
	var out []string
	for _, m := range tomlStrRe.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1]+m[2])
	}
	return out
}

// pyprojectRoots reads the source roots a pyproject.toml declares. It is a
// line-based reader for the few keys above, not a TOML parser; multi-line
// arrays are joined until their brackets balance.
func pyprojectRoots(src string) []string {
	var out []string
	table := ""
	lines := strings.Split(src, "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(stripTOMLComment(lines[i]))
		if m := tomlTableRe.FindStringSubmatch(line); m != nil && !strings.HasPrefix(line, "[[") {
			table = strings.ReplaceAll(strings.ReplaceAll(m[1], `"`, ""), " ", "")
			continue
		}
		m := tomlAssignRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		key, val := strings.Trim(m[1], `"'`), m[2]
		for strings.Count(val, "[")+strings.Count(val, "{") > strings.Count(val, "]")+strings.Count(val, "}") && i+1 < len(lines) {
			i++
			val += " " + strings.TrimSpace(stripTOMLComment(lines[i]))
		}
		switch table + "|" + key {
		case "tool.setuptools.packages.find|where", "tool.pytest.ini_options|pythonpath":
			out = append(out, tomlStrings(val)...)
		case "tool.setuptools|package-dir":
			out = append(out, packageDirRoots(tomlStrings(val))...)
		case "tool.setuptools.package-dir|" + key:
			out = append(out, packageDirRoots([]string{key, firstOr(tomlStrings(val))})...)
		case "tool.poetry|packages":
			out = append(out, poetryFromRoots(val)...)
		}
	}
	return out
}

var poetryFromRe = regexp.MustCompile(`\bfrom\s*=\s*(?:"([^"]*)"|'([^']*)')`)

func poetryFromRoots(val string) []string {
	var out []string
	for _, m := range poetryFromRe.FindAllStringSubmatch(val, -1) {
		out = append(out, m[1]+m[2])
	}
	return out
}

func firstOr(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

// packageDirRoots turns package-dir pairs (name, dir, name, dir...) into
// roots: "" maps the root to dir; "pkg" maps pkg to dir, so the root is dir's
// parent when its last element is pkg.
func packageDirRoots(kv []string) []string {
	var out []string
	for i := 0; i+1 < len(kv); i += 2 {
		k, v := kv[i], kv[i+1]
		switch {
		case k == "":
			out = append(out, v)
		case path.Base(path.Clean(v)) == k:
			out = append(out, path.Dir(path.Clean(v)))
		}
	}
	return out
}

func stripTOMLComment(s string) string {
	var q byte
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case q != 0 && c == q:
			q = 0
		case q == 0 && (c == '"' || c == '\''):
			q = c
		case q == 0 && c == '#':
			return s[:i]
		}
	}
	return s
}

// setupCfgRoots reads `[options] package_dir` (`=src` or `pkg = path`
// lines) and `[options.packages.find] where` from a setup.cfg.
func setupCfgRoots(src string) []string {
	var out []string
	section, key := "", ""
	for _, raw := range strings.Split(src, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";"):
			continue
		case strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]"):
			section, key = strings.TrimSpace(line[1:len(line)-1]), ""
			continue
		}
		cont := raw != strings.TrimLeft(raw, " \t")
		if !cont {
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			key, line = strings.TrimSpace(k), strings.TrimSpace(v)
		}
		switch {
		case section == "options" && key == "package_dir" && line != "":
			k, v, ok := strings.Cut(line, "=")
			if ok {
				out = append(out, packageDirRoots([]string{strings.TrimSpace(k), strings.TrimSpace(v)})...)
			}
		case section == "options.packages.find" && key == "where" && line != "":
			out = append(out, line)
		}
	}
	return out
}
