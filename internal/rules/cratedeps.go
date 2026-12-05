package rules

import (
	"path"
	"regexp"
	"strings"
)

// crateDeps answers, per Rust file, which crates its own Cargo.toml depends
// on. The manifest is the nearest Cargo.toml above the file; it is read once
// per directory through EvalOptions.ReadFile, so staged runs see the index.
type crateDeps struct {
	read     func(string) ([]byte, bool, error)
	manifest map[string]string          // dir -> manifest path ("" when none)
	deps     map[string]map[string]bool // manifest path -> dependency names
}

func newCrateDeps(read func(string) ([]byte, bool, error)) *crateDeps {
	return &crateDeps{read: read, manifest: map[string]string{}, deps: map[string]map[string]bool{}}
}

// allows reports whether rule r applies to file p: always when r names no
// crate_deps, otherwise only when p's crate depends on one of them, either by
// that exact name or as a sub-crate (bevy also matches bevy_ecs).
func (c *crateDeps) allows(r Rule, p string) bool {
	if len(r.CrateDeps) == 0 {
		return true
	}
	if c == nil || c.read == nil {
		return false
	}
	have := c.depsOf(p)
	for name := range have {
		for _, want := range r.CrateDeps {
			if name == want || strings.HasPrefix(name, want+"_") || strings.HasPrefix(name, want+"-") {
				return true
			}
		}
	}
	return false
}

func (c *crateDeps) depsOf(p string) map[string]bool {
	m := c.manifestFor(path.Dir(p))
	if m == "" {
		return nil
	}
	if d, ok := c.deps[m]; ok {
		return d
	}
	var d map[string]bool
	if data, ok, err := c.read(m); err == nil && ok {
		d = cargoDependencyNames(string(data))
	}
	c.deps[m] = d
	return d
}

func (c *crateDeps) manifestFor(dir string) string {
	if m, ok := c.manifest[dir]; ok {
		return m
	}
	var m string
	cand := path.Join(dir, "Cargo.toml")
	if _, ok, err := c.read(cand); err == nil && ok {
		m = cand
	} else if dir != "." && dir != "/" && dir != "" {
		m = c.manifestFor(path.Dir(dir))
	}
	c.manifest[dir] = m
	return m
}

var (
	tomlHeader = regexp.MustCompile(`^\s*\[\s*([^\]]+?)\s*\]`)
	tomlKey    = regexp.MustCompile(`^\s*"?([A-Za-z0-9_-]+)"?\s*(?:\.\s*[A-Za-z_]+\s*)?=`)
)

// cargoDependencyNames lists the crates a Cargo.toml depends on in
// [dependencies], [dev-dependencies], [build-dependencies], their
// [target.'cfg'.*] forms, including the [dependencies.name] table form and
// name.workspace = true keys. [workspace.dependencies] only declares versions
// for members, so it does not count: a member that uses a crate names it in
// its own manifest.
func cargoDependencyNames(toml string) map[string]bool {
	out := map[string]bool{}
	inDeps := false
	for _, line := range strings.Split(toml, "\n") {
		if m := tomlHeader.FindStringSubmatch(line); m != nil && !strings.HasPrefix(strings.TrimSpace(line), "[[") {
			h := strings.ReplaceAll(m[1], " ", "")
			inDeps = isDepSection(h)
			// [dependencies.bevy] declares one dependency as a table.
			if i := strings.LastIndex(h, "."); !inDeps && i >= 0 && isDepSection(h[:i]) {
				out[strings.Trim(h[i+1:], `"'`)] = true
			}
			continue
		}
		if !inDeps {
			continue
		}
		if m := tomlKey.FindStringSubmatch(line); m != nil {
			out[m[1]] = true
		}
	}
	return out
}

func isDepSection(h string) bool {
	if strings.HasPrefix(h, "workspace.") {
		return false
	}
	switch h[strings.LastIndex(h, ".")+1:] {
	case "dependencies", "dev-dependencies", "build-dependencies":
		return true
	}
	return false
}
