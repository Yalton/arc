package imports

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// csUsing matches `using Foo.Bar;`, `global using Foo.Bar;`,
// `using static Foo.Bar.Baz;`, and `using Alias = Foo.Bar;`.
var csUsing = regexp.MustCompile(`(?m)^[ \t]*(?:global[ \t]+)?using[ \t]+(?:static[ \t]+)?(?:[A-Za-z_][A-Za-z0-9_]*[ \t]*=[ \t]*)?([A-Za-z_][A-Za-z0-9_.]*)[ \t]*;`)

// csNamespace matches block-scoped and file-scoped namespace declarations.
var csNamespace = regexp.MustCompile(`(?m)^[ \t]*namespace[ \t]+([A-Za-z_][A-Za-z0-9_.]*)[ \t]*[;{]`)

// csharpImports extracts `using` directives from a C# source file and resolves
// them to repository directories using nsIndex (namespace -> dirs) with a
// directory-path fallback.
func csharpImports(root, file string, data []byte, nsIndex map[string][]string) []Import {
	stripped := stripCStyle(string(data))
	fileDir := path.Dir(file)
	out := []Import{}
	seen := map[string]bool{}
	for _, m := range csUsing.FindAllStringSubmatchIndex(stripped, -1) {
		ns := stripped[m[2]:m[3]]
		line := lineAt(stripped, m[2])
		dirs := resolveCSharpNamespace(root, ns, nsIndex)
		if len(dirs) == 0 {
			key := ns + "\x00"
			if !seen[key] {
				seen[key] = true
				out = append(out, Import{Raw: ns, Line: line})
			}
			continue
		}
		for _, d := range dirs {
			if d == fileDir {
				continue
			}
			key := ns + "\x00" + d
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, Import{Path: d, Raw: ns, Line: line})
		}
	}
	return out
}

// buildCSharpNamespaceIndex walks root once and maps every declared C#
// namespace to the sorted list of repo-relative directories containing files
// in that namespace.
func buildCSharpNamespaceIndex(root string) map[string][]string {
	idx := map[string]map[string]bool{}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == ".godot" || name == "bin" || name == "obj" || name == "node_modules" || name == ".beads" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.EqualFold(filepath.Ext(d.Name()), ".cs") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		// Read first 8 KiB — namespace declarations sit near the top of the file.
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		buf := make([]byte, 8192)
		n, _ := f.Read(buf)
		_ = f.Close()
		if n == 0 {
			return nil
		}
		src := stripCStyle(string(buf[:n]))
		dir := path.Dir(rel)
		for _, m := range csNamespace.FindAllStringSubmatch(src, -1) {
			ns := m[1]
			if idx[ns] == nil {
				idx[ns] = map[string]bool{}
			}
			idx[ns][dir] = true
		}
		return nil
	})
	out := make(map[string][]string, len(idx))
	for ns, dirs := range idx {
		list := make([]string, 0, len(dirs))
		for d := range dirs {
			list = append(list, d)
		}
		sort.Strings(list)
		out[ns] = list
	}
	return out
}

func resolveCSharpNamespace(root, ns string, nsIndex map[string][]string) []string {
	if dirs := nsIndex[ns]; len(dirs) > 0 {
		return dirs
	}
	// For `using static Namespace.TypeName;`, try stripping the final type segment.
	if i := strings.LastIndex(ns, "."); i > 0 {
		if dirs := nsIndex[ns[:i]]; len(dirs) > 0 {
			return dirs
		}
	}
	// Fallback: check directory paths matching namespace segments.
	segs := strings.Split(ns, ".")
	candidates := []string{strings.Join(segs, "/")}
	if len(segs) > 1 {
		tail := strings.Join(segs[1:], "/")
		candidates = append(candidates,
			tail,
			"src/"+tail,
			"Src/"+tail,
			"scripts/"+tail,
			"Scripts/"+tail,
		)
	}
	for _, c := range candidates {
		if clean, ok := inRepo(c); ok {
			if isDir(root, clean) {
				return []string{clean}
			}
			if isFile(root, clean+".cs") {
				return []string{clean + ".cs"}
			}
		}
	}
	return nil
}

// stripCStyle blanks C-style comments (// and /* */) and string literals while
// preserving newlines so lineAt offsets stay exact.
func stripCStyle(src string) string {
	b := []byte(src)
	n := len(b)
	for i := 0; i < n; i++ {
		switch {
		case b[i] == '/' && i+1 < n && b[i+1] == '/':
			for i < n && b[i] != '\n' {
				b[i] = ' '
				i++
			}
		case b[i] == '/' && i+1 < n && b[i+1] == '*':
			b[i], b[i+1] = ' ', ' '
			i += 2
			for i < n {
				if b[i] == '*' && i+1 < n && b[i+1] == '/' {
					b[i], b[i+1] = ' ', ' '
					i++
					break
				}
				if b[i] != '\n' {
					b[i] = ' '
				}
				i++
			}
		case b[i] == '"' || b[i] == '\'':
			q := b[i]
			b[i] = ' '
			i++
			for i < n && b[i] != q {
				if b[i] == '\\' && i+1 < n {
					if b[i] != '\n' {
						b[i] = ' '
					}
					i++
				}
				if b[i] != '\n' {
					b[i] = ' '
				}
				i++
			}
			if i < n {
				b[i] = ' '
			}
		}
	}
	return string(b)
}
