package imports

import (
	_ "embed"
	"path"
	"regexp"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

//go:embed languages.yaml
var languagesYAML []byte

type langConfig struct {
	Languages []langSpec `yaml:"languages"`
}

type langSpec struct {
	Name          string   `yaml:"name"`
	Extensions    []string `yaml:"extensions"`
	CommentPrefix string   `yaml:"comment_prefix"`
	Patterns      []string `yaml:"patterns"`
	Separator     string   `yaml:"separator"`
	ResolveRoots  []string `yaml:"resolve_roots"`
	ResolveExts   []string `yaml:"resolve_exts"`

	compiled []*regexp.Regexp
}

var (
	declOnce  sync.Once
	declByExt map[string]*langSpec
)

func loadDeclarativeLanguages() map[string]*langSpec {
	declOnce.Do(func() {
		declByExt = map[string]*langSpec{}
		var cfg langConfig
		if err := yaml.Unmarshal(languagesYAML, &cfg); err != nil {
			return
		}
		for i := range cfg.Languages {
			spec := &cfg.Languages[i]
			for _, pat := range spec.Patterns {
				if re, err := regexp.Compile(pat); err == nil {
					spec.compiled = append(spec.compiled, re)
				}
			}
			for _, ext := range spec.Extensions {
				declByExt[strings.ToLower(ext)] = spec
			}
		}
	})
	return declByExt
}

// declarativeImports parses imports for any language declared in languages.yaml.
func declarativeImports(root, file string, data []byte, spec *langSpec) []Import {
	src := stripLineComment(string(data), spec.CommentPrefix)
	out := []Import{}
	seen := map[string]bool{}
	for _, re := range spec.compiled {
		for _, m := range re.FindAllStringSubmatchIndex(src, -1) {
			if len(m) < 4 || m[2] < 0 {
				continue
			}
			raw := src[m[2]:m[3]]
			line := lineAt(src, m[2])
			resolved := resolveDeclarative(root, file, raw, spec)
			key := raw + "\x00" + resolved
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, Import{Path: resolved, Raw: raw, Line: line})
		}
	}
	return out
}

func resolveDeclarative(root, file, raw string, spec *langSpec) string {
	relPath := raw
	if spec.Separator != "" && spec.Separator != "/" {
		relPath = strings.ReplaceAll(relPath, spec.Separator, "/")
	}
	// Strip trailing ::* or ::{...} style suffixes if any.
	relPath = strings.TrimRight(relPath, "/")

	// Try relative to importing file's directory first.
	fileDir := path.Dir(file)
	var candidates []string
	if fileDir != "." {
		candidates = append(candidates, path.Join(fileDir, relPath))
	}
	for _, r := range spec.ResolveRoots {
		if r == "" {
			candidates = append(candidates, relPath)
		} else {
			candidates = append(candidates, path.Join(r, relPath))
		}
	}

	// Also try parent module path for Rust `use crate::foo::Bar` where Bar is a symbol inside foo.rs.
	if idx := strings.LastIndex(relPath, "/"); idx > 0 {
		parent := relPath[:idx]
		for _, r := range spec.ResolveRoots {
			if r == "" {
				candidates = append(candidates, parent)
			} else {
				candidates = append(candidates, path.Join(r, parent))
			}
		}
	}

	exts := spec.ResolveExts
	if len(exts) == 0 {
		exts = []string{""}
	}
	for _, cand := range candidates {
		for _, ext := range exts {
			target := cand + ext
			if clean, ok := inRepo(target); ok && clean != file {
				if isFile(root, clean) || isDir(root, clean) {
					return clean
				}
			}
		}
	}
	return ""
}

func stripLineComment(src, prefix string) string {
	if prefix == "" {
		return src
	}
	lines := strings.Split(src, "\n")
	for i, l := range lines {
		if idx := strings.Index(l, prefix); idx >= 0 {
			lines[i] = l[:idx]
		}
	}
	return strings.Join(lines, "\n")
}
