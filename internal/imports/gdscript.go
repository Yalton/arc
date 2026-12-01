package imports

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	gdPreload      = regexp.MustCompile(`\b(?:preload|load)[ \t]*\([ \t]*["']([^"']+)["'][ \t]*\)`)
	gdExtendsPath  = regexp.MustCompile(`(?m)^[ \t]*extends[ \t]+["']([^"']+)["']`)
	gdExtendsClass = regexp.MustCompile(`(?m)^[ \t]*extends[ \t]+([A-Za-z_][A-Za-z0-9_]*)`)
	gdClassName    = regexp.MustCompile(`(?m)^[ \t]*class_name[ \t]+([A-Za-z_][A-Za-z0-9_]*)`)
)

// gdscriptImports extracts preload/load and extends references from a GDScript
// file and resolves res:// paths, relative paths, and class_name references to
// repository-relative paths.
func gdscriptImports(root, file string, data []byte, classIndex map[string]string, godotRoot string) []Import {
	stripped := stripGDComments(string(data))
	out := []Import{}
	seen := map[string]bool{}
	add := func(raw, resolved string, line int) {
		if resolved == file {
			return
		}
		key := raw + "\x00" + resolved
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, Import{Path: resolved, Raw: raw, Line: line})
	}

	for _, m := range gdPreload.FindAllStringSubmatchIndex(stripped, -1) {
		raw := stripped[m[2]:m[3]]
		line := lineAt(stripped, m[2])
		add(raw, resolveGDPath(root, godotRoot, file, raw), line)
	}
	for _, m := range gdExtendsPath.FindAllStringSubmatchIndex(stripped, -1) {
		raw := stripped[m[2]:m[3]]
		line := lineAt(stripped, m[2])
		add(raw, resolveGDPath(root, godotRoot, file, raw), line)
	}
	for _, m := range gdExtendsClass.FindAllStringSubmatchIndex(stripped, -1) {
		cls := stripped[m[2]:m[3]]
		line := lineAt(stripped, m[2])
		if target, ok := classIndex[cls]; ok {
			add(cls, target, line)
		}
	}
	return out
}

// buildGDIndex walks root once to map GDScript `class_name` declarations to
// repo-relative file paths and detect the Godot project root (directory
// containing project.godot, if any).
func buildGDIndex(root string) (classIndex map[string]string, godotRoot string) {
	classIndex = map[string]string{}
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
		if d.Name() == "project.godot" && godotRoot == "" {
			if rel, err := filepath.Rel(root, filepath.Dir(p)); err == nil {
				rel = filepath.ToSlash(rel)
				if rel != "." {
					godotRoot = rel
				}
			}
			return nil
		}
		if !strings.EqualFold(filepath.Ext(d.Name()), ".gd") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		f, err := os.Open(p)
		if err != nil {
			return nil
		}
		buf := make([]byte, 4096)
		n, _ := f.Read(buf)
		_ = f.Close()
		if n == 0 {
			return nil
		}
		src := stripGDComments(string(buf[:n]))
		if m := gdClassName.FindStringSubmatch(src); m != nil {
			if _, exists := classIndex[m[1]]; !exists {
				classIndex[m[1]] = rel
			}
		}
		return nil
	})
	return classIndex, godotRoot
}

func resolveGDPath(root, godotRoot, file, raw string) string {
	if strings.HasPrefix(raw, "res://") {
		p := strings.TrimPrefix(raw, "res://")
		candidates := []string{p}
		if godotRoot != "" {
			candidates = append([]string{path.Join(godotRoot, p)}, candidates...)
		}
		for _, c := range candidates {
			if clean, ok := inRepo(c); ok && isFile(root, clean) {
				return clean
			}
		}
		return ""
	}
	if clean, ok := inRepo(path.Join(path.Dir(file), raw)); ok && isFile(root, clean) {
		return clean
	}
	return ""
}

// stripGDComments blanks '#' comments outside string literals while preserving
// newlines so line numbers stay exact.
func stripGDComments(src string) string {
	b := []byte(src)
	n := len(b)
	for i := 0; i < n; i++ {
		switch b[i] {
		case '"', '\'':
			q := b[i]
			i++
			for i < n && b[i] != q && b[i] != '\n' {
				if b[i] == '\\' && i+1 < n {
					i++
				}
				i++
			}
		case '#':
			for i < n && b[i] != '\n' {
				b[i] = ' '
				i++
			}
		}
	}
	return string(b)
}
