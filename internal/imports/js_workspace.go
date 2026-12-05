package imports

import (
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"gopkg.in/yaml.v3"
)

// jsIndex resolves TS/JS bare specifiers inside the repository: workspace
// packages (pnpm-workspace.yaml `packages`, package.json `workspaces`) and
// tsconfig.json `compilerOptions.paths`. It is built once per Imports call;
// tsconfig files are parsed on first use.
type jsIndex struct {
	root string
	pkgs []jsPackage // longest name first
	tsc  map[string]*tsconfig
}

type jsPackage struct{ name, dir string }

// tsconfig is the resolved view of one tsconfig.json after `extends`.
type tsconfig struct {
	base    string      // repo-relative dir that paths targets resolve against
	hasBase bool        // baseUrl is set: bare specifiers also resolve under base
	paths   []tsPathMap // longest literal prefix first
}

type tsPathMap struct {
	prefix, suffix string // pattern split at its single "*"; star false: exact
	star           bool
	targets        []string
}

func newJSIndex(root string) *jsIndex {
	ix := &jsIndex{root: root, tsc: map[string]*tsconfig{}}
	seen := map[string]bool{}
	for _, dir := range workspaceDirs(root) {
		var pj struct{ Name string }
		if readJSON(filepath.Join(root, filepath.FromSlash(dir), "package.json"), &pj) && pj.Name != "" && !seen[pj.Name] {
			seen[pj.Name] = true
			ix.pkgs = append(ix.pkgs, jsPackage{pj.Name, dir})
		}
	}
	sort.SliceStable(ix.pkgs, func(i, j int) bool { return len(ix.pkgs[i].name) > len(ix.pkgs[j].name) })
	return ix
}

// workspaceDirs lists the package directories the root's workspace config
// declares, repo-relative and sorted. Patterns starting with "!" exclude.
func workspaceDirs(root string) []string {
	var pats []string
	var pw struct{ Packages []string }
	if data, err := os.ReadFile(filepath.Join(root, "pnpm-workspace.yaml")); err == nil && yaml.Unmarshal(data, &pw) == nil {
		pats = append(pats, pw.Packages...)
	}
	var pj struct{ Workspaces json.RawMessage }
	if readJSON(filepath.Join(root, "package.json"), &pj) && len(pj.Workspaces) > 0 {
		var list []string
		var obj struct{ Packages []string }
		if json.Unmarshal(pj.Workspaces, &list) == nil {
			pats = append(pats, list...)
		} else if json.Unmarshal(pj.Workspaces, &obj) == nil {
			pats = append(pats, obj.Packages...)
		}
	}
	set := map[string]bool{}
	var neg []string
	for _, p := range pats {
		isNeg := strings.HasPrefix(p, "!")
		p = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(p, "!"), "./"), "/")
		if isNeg {
			neg = append(neg, p)
			continue
		}
		ms, err := doublestar.Glob(os.DirFS(root), p)
		if err != nil {
			continue
		}
		for _, m := range ms {
			if isDir(root, m) && isFile(root, m+"/package.json") && !strings.Contains("/"+m+"/", "/node_modules/") {
				set[m] = true
			}
		}
	}
	var out []string
	for d := range set {
		skip := false
		for _, n := range neg {
			if ok, _ := doublestar.Match(n, d); ok {
				skip = true
			}
		}
		if !skip {
			out = append(out, d)
		}
	}
	sort.Strings(out)
	return out
}

func readJSON(file string, v any) bool {
	data, err := os.ReadFile(file)
	return err == nil && json.Unmarshal(data, v) == nil
}

// resolveBare maps a bare specifier written in file to a repo path: a
// tsconfig `paths` target first, then a workspace package (its directory, or
// the file or directory of a subpath). "" when it is external.
func (ix *jsIndex) resolveBare(file, spec string) string {
	if ix == nil {
		return ""
	}
	if tc := ix.tsconfigFor(file); tc != nil {
		for _, m := range tc.paths {
			sub, ok := m.match(spec)
			if !ok {
				continue
			}
			for _, t := range m.targets {
				if p, ok := inRepo(path.Join(tc.base, strings.Replace(t, "*", sub, 1))); ok {
					if r := existingJS(ix.root, p); r != "" {
						return r
					}
				}
			}
		}
	}
	if tc := ix.tsconfigFor(file); tc != nil && tc.hasBase {
		if p, ok := inRepo(path.Join(tc.base, spec)); ok {
			if r := existingJS(ix.root, p); r != "" {
				return r
			}
		}
	}
	for _, pkg := range ix.pkgs {
		if spec == pkg.name {
			return pkg.dir
		}
		if strings.HasPrefix(spec, pkg.name+"/") {
			sub := spec[len(pkg.name)+1:]
			for _, base := range []string{pkg.dir, pkg.dir + "/src"} {
				if r := existingJS(ix.root, path.Join(base, sub)); r != "" {
					return r
				}
			}
			return pkg.dir
		}
	}
	return ""
}

func (m tsPathMap) match(spec string) (string, bool) {
	if !m.star {
		return "", spec == m.prefix
	}
	if len(spec) >= len(m.prefix)+len(m.suffix) && strings.HasPrefix(spec, m.prefix) && strings.HasSuffix(spec, m.suffix) {
		return spec[len(m.prefix) : len(spec)-len(m.suffix)], true
	}
	return "", false
}

// existingJS returns p as an existing file, p with a JS/TS extension, or an
// existing directory (with its index file when there is one); "" if none.
func existingJS(root, p string) string {
	if isFile(root, p) {
		return p
	}
	if isDir(root, p) {
		for _, ext := range jsExts {
			if isFile(root, path.Join(p, "index"+ext)) {
				return path.Join(p, "index"+ext)
			}
		}
		return p
	}
	for _, ext := range jsExts {
		if isFile(root, p+ext) {
			return p + ext
		}
	}
	return ""
}

// tsconfigFor returns the paths config of the nearest tsconfig.json above
// file that declares `paths` (itself or through `extends`), or nil.
func (ix *jsIndex) tsconfigFor(file string) *tsconfig {
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		if tc := ix.loadTSConfig(path.Join(dir, "tsconfig.json"), 0); tc != nil {
			return tc
		}
		if dir == "." || dir == "/" {
			return nil
		}
	}
}

var (
	jsTrailingComma = regexp.MustCompile(`,(\s*[}\]])`)
)

// loadTSConfig parses a tsconfig (JSON with comments and trailing commas)
// and follows relative `extends`. Cached; nil when absent or without paths.
func (ix *jsIndex) loadTSConfig(rel string, depth int) *tsconfig {
	if tc, ok := ix.tsc[rel]; ok {
		return tc
	}
	ix.tsc[rel] = nil
	data, err := os.ReadFile(filepath.Join(ix.root, filepath.FromSlash(rel)))
	if err != nil || depth > 5 {
		return nil
	}
	clean, _ := blankJSComments(string(data))
	var cfg struct {
		Extends         json.RawMessage
		CompilerOptions struct {
			BaseURL *string `json:"baseUrl"`
			Paths   map[string][]string
		}
	}
	if json.Unmarshal([]byte(jsTrailingComma.ReplaceAllString(clean, "$1")), &cfg) != nil {
		return nil
	}
	dir := path.Dir(rel)
	var tc *tsconfig
	var ext string
	if json.Unmarshal(cfg.Extends, &ext) == nil && strings.HasPrefix(ext, ".") {
		if !strings.HasSuffix(ext, ".json") {
			ext += ".json"
		}
		if p, ok := inRepo(path.Join(dir, ext)); ok {
			if parent := ix.loadTSConfig(p, depth+1); parent != nil {
				c := *parent
				tc = &c
			}
		}
	}
	co := cfg.CompilerOptions
	if co.Paths != nil {
		if tc == nil {
			tc = &tsconfig{base: dir}
		}
		if co.BaseURL == nil && !tc.hasBase {
			tc.base = dir // without baseUrl, paths resolve against this file
		}
		tc.paths = buildPathMaps(co.Paths)
	}
	if co.BaseURL != nil {
		if tc == nil {
			tc = &tsconfig{base: dir}
		}
		if b, ok := inRepo(path.Join(dir, *co.BaseURL)); ok {
			tc.base, tc.hasBase = b, true
		}
	}
	if tc == nil || len(tc.paths) == 0 && !tc.hasBase {
		return nil
	}
	ix.tsc[rel] = tc
	return tc
}

func buildPathMaps(paths map[string][]string) []tsPathMap {
	var out []tsPathMap
	for pat, targets := range paths {
		m := tsPathMap{prefix: pat, targets: targets}
		if i := strings.Index(pat, "*"); i >= 0 {
			m.prefix, m.suffix, m.star = pat[:i], pat[i+1:], true
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i].prefix) != len(out[j].prefix) {
			return len(out[i].prefix) > len(out[j].prefix)
		}
		return out[i].prefix+out[i].suffix < out[j].prefix+out[j].suffix
	})
	return out
}
