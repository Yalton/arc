package imports

import (
	"path"
	"regexp"
	"sort"
	"strings"
)

// csUsing matches `using Foo.Bar;`, `global using Foo.Bar;`,
// `using static Foo.Bar.Baz;`, and `using Alias = Foo.Bar;`.
var csUsing = regexp.MustCompile(`(?m)^[ \t]*(?:global[ \t]+)?using[ \t]+(?:static[ \t]+)?(?:[A-Za-z_][A-Za-z0-9_]*[ \t]*=[ \t]*)?([A-Za-z_][A-Za-z0-9_.]*)[ \t]*;`)

// csNamespace matches block-scoped and file-scoped namespace declarations.
var csNamespace = regexp.MustCompile(`(?m)^[ \t]*namespace[ \t]+([A-Za-z_][A-Za-z0-9_.]*)[ \t\r]*(?:[;{]|$)`)

// csharpImports extracts `using` directives from a C# source file and resolves
// them to repository directories using the namespace index, with a
// directory-path fallback. A namespace declared in one directory is charged
// at the using line. A namespace declared in several directories is charged
// only to the directories whose types the file names (see narrowCSharpUsing),
// so a namespace shared by runtime and test code does not tie every user to
// the tests. The namespaces the file declares (and their parents) are
// charged the same way, since their types need no using. Types written out
// in full are charged at their lines (csharpQualifiedImports).
func csharpImports(root, file string, data []byte, idx *csharpIndex) []Import {
	stripped := stripCStyle(string(data))
	fileDir := path.Dir(file)
	lines := strings.Split(stripped, "\n")
	out := []Import{}
	seen := map[string]bool{}
	type using struct {
		ns   string
		line int
	}
	var usings []using
	usingLines := map[int]bool{}
	// csUsing is anchored at a line start and cannot cross a newline, so
	// matching line by line, only on lines that mention "using", finds the
	// same directives without running the regexp over whole large files.
	for i, text := range lines {
		if !strings.Contains(text, "using") {
			continue
		}
		if m := csUsing.FindStringSubmatch(text); m != nil {
			usings = append(usings, using{m[1], i + 1})
			usingLines[i+1] = true
		}
	}
	// A file sees the types of the namespaces it declares, and of their
	// parents, without a using (arc-gqs); they are charged like a using of a
	// shared namespace, by the names the file references.
	var declared []string
	for i, text := range lines {
		if !strings.Contains(text, "namespace") {
			continue
		}
		if m := csNamespace.FindStringSubmatch(text); m != nil {
			usingLines[i+1] = true // its segments are not references
			for ns := m[1]; ns != ""; {
				declared = append(declared, ns)
				j := strings.LastIndex(ns, ".")
				if j < 0 {
					break
				}
				ns = ns[:j]
			}
		}
	}
	var refs map[string][]int // identifier -> lines, built on first need
	for _, ns := range declared {
		dirs := idx.dirs[ns]
		if len(dirs) == 0 || len(dirs) == 1 && dirs[0] == fileDir {
			continue
		}
		if refs == nil {
			refs = csharpIdentifierLines(lines, usingLines)
		}
		for _, imp := range narrowCSharpUsing(idx, ns, ns, "", 0, fileDir, dirs, refs) {
			key := ns + "\x00" + imp.Path
			if !seen[key] {
				seen[key] = true
				out = append(out, imp)
			}
		}
	}
	for _, imp := range csharpQualifiedImports(idx, lines, usingLines, declared, fileDir) {
		key := imp.Raw + "\x00" + imp.Path
		if !seen[key] {
			seen[key] = true
			out = append(out, imp)
		}
	}
	for _, u := range usings {
		ns, line := u.ns, u.line
		dirs, declNS, typeName := resolveCSharpNamespace(root, ns, idx.dirs)
		if len(dirs) == 0 {
			key := ns + "\x00"
			if !seen[key] {
				seen[key] = true
				out = append(out, Import{Raw: ns, Line: line})
			}
			continue
		}
		if len(dirs) > 1 {
			if refs == nil {
				refs = csharpIdentifierLines(lines, usingLines)
			}
			for _, imp := range narrowCSharpUsing(idx, ns, declNS, typeName, line, fileDir, dirs, refs) {
				key := ns + "\x00" + imp.Path
				if !seen[key] {
					seen[key] = true
					out = append(out, imp)
				}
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

// buildCSharpNamespaceIndex maps every C# namespace declared in the
// repository's files (indexFiles) to the sorted list of repo-relative
// directories containing files in that namespace, and remembers which files
// declare it in each directory for the type lookups of narrowCSharpUsing.
func buildCSharpNamespaceIndex(root string) *csharpIndex {
	idx := map[string]map[string]bool{}
	files := map[string]map[string][]string{}
	for _, rel := range indexFiles(root, ".cs") {
		// Namespace declarations sit near the top of the file.
		head := readHead(root, rel, 8192)
		if len(head) == 0 {
			continue
		}
		dir := path.Dir(rel)
		// csNamespace cannot cross a newline, so matching only the lines
		// that mention "namespace" finds the same declarations.
		for _, text := range strings.Split(stripCStyle(string(head)), "\n") {
			if !strings.Contains(text, "namespace") {
				continue
			}
			m := csNamespace.FindStringSubmatch(text)
			if m == nil {
				continue
			}
			ns := m[1]
			if idx[ns] == nil {
				idx[ns] = map[string]bool{}
				files[ns] = map[string][]string{}
			}
			idx[ns][dir] = true
			if fs := files[ns][dir]; len(fs) == 0 || fs[len(fs)-1] != rel {
				files[ns][dir] = append(fs, rel)
			}
		}
	}
	out := make(map[string][]string, len(idx))
	for ns, dirs := range idx {
		list := make([]string, 0, len(dirs))
		for d := range dirs {
			list = append(list, d)
		}
		sort.Strings(list)
		out[ns] = list
	}
	return &csharpIndex{root: root, dirs: out, files: files}
}

// resolveCSharpNamespace returns the directories a using of ns refers to.
// declNS is the namespace found in the index and typeName the type segment
// stripped to find it (`using static Ns.Type;`, `using A = Ns.Type;`); both
// are empty when the directories come from the path fallback.
func resolveCSharpNamespace(root, ns string, nsIndex map[string][]string) (dirs []string, declNS, typeName string) {
	if dirs := nsIndex[ns]; len(dirs) > 0 {
		return dirs, ns, ""
	}
	// For `using static Namespace.TypeName;`, try stripping the final type segment.
	if i := strings.LastIndex(ns, "."); i > 0 {
		if dirs := nsIndex[ns[:i]]; len(dirs) > 0 {
			return dirs, ns[:i], ns[i+1:]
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
				return []string{clean}, "", ""
			}
			if isFile(root, clean+".cs") {
				return []string{clean + ".cs"}, "", ""
			}
		}
	}
	return nil, "", ""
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
