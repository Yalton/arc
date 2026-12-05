package imports

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// csharpIndex is the repository's C# namespace index: the directories that
// declare each namespace, the files that declare it in each directory, and,
// read lazily, the type names each file declares per namespace.
type csharpIndex struct {
	root  string
	dirs  map[string][]string            // namespace -> sorted declaring dirs
	files map[string]map[string][]string // namespace -> dir -> declaring files
	types map[string]map[string][]string // file -> namespace -> declared names
}

var (
	// csTypeName matches a type declaration of any accessibility, including
	// `record class X` and `record struct X`.
	csTypeName = regexp.MustCompile(`\b(?:class|interface|struct|enum|record(?:[ \t]+(?:class|struct))?)[ \t]+([A-Za-z_][A-Za-z0-9_]*)`)
	// csDelegateName matches a delegate declaration.
	csDelegateName = regexp.MustCompile(`\bdelegate[ \t]+[A-Za-z_][A-Za-z0-9_.<>,\[\]? \t]*?[ \t]([A-Za-z_][A-Za-z0-9_]*)[ \t]*(?:<[^>]*>)?[ \t]*\(`)
	// csExtensionName matches an extension method (first parameter `this T`),
	// which callers name without naming its static class.
	csExtensionName = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)[ \t]*(?:<[^>]*>)?[ \t]*\([ \t]*this[ \t]`)
	csIdent         = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
)

// narrowCSharpUsing resolves a using whose namespace declNS is declared in
// several directories. Each directory other than the file's own is charged
// only when the file names a type, delegate or extension method that the
// directory declares in declNS; the import sits on the first such line and
// lists all of them in Lines, so a reference added under an old using is
// still on an added line. For `using static Ns.Type;` and `using A =
// Ns.Type;` (typeName set) the directories declaring that type are charged at
// the using line. A directory whose names the file never uses is not charged,
// nor is one for a name that other directories declare too (a partial type).
func narrowCSharpUsing(idx *csharpIndex, raw, declNS, typeName string, line int, fileDir string, dirs []string, refs map[string][]int) []Import {
	// A name declared in several directories is a partial type split across
	// them (a runtime class with a dev-only part): naming it does not say
	// which part the file needs, so it charges none of them.
	declaredIn := map[string]int{}
	names := map[string][]string{}
	for _, d := range dirs {
		seen := map[string]bool{}
		for _, n := range idx.declared(declNS, d) {
			if !seen[n] {
				seen[n] = true
				declaredIn[n]++
				names[d] = append(names[d], n)
			}
		}
	}
	var out []Import
	for _, d := range dirs {
		if d == fileDir {
			continue
		}
		if typeName != "" {
			for _, n := range names[d] {
				if n == typeName && declaredIn[n] == 1 {
					out = append(out, Import{Path: d, Raw: raw, Line: line})
					break
				}
			}
			continue
		}
		set := map[int]bool{}
		for _, n := range names[d] {
			if declaredIn[n] > 1 {
				continue
			}
			for _, l := range refs[n] {
				set[l] = true
			}
		}
		if len(set) == 0 {
			continue
		}
		lines := make([]int, 0, len(set))
		for l := range set {
			lines = append(lines, l)
		}
		sort.Ints(lines)
		out = append(out, Import{Path: d, Raw: raw, Line: lines[0], Lines: lines})
	}
	return out
}

// declared returns the names declared in namespace ns by the files of dir.
func (idx *csharpIndex) declared(ns, dir string) []string {
	var out []string
	for _, f := range idx.files[ns][dir] {
		out = append(out, idx.fileTypes(f)[ns]...)
	}
	return out
}

// fileTypes reads a C# file once and maps each namespace it declares to the
// names declared after that namespace declaration.
func (idx *csharpIndex) fileTypes(rel string) map[string][]string {
	if t, ok := idx.types[rel]; ok {
		return t
	}
	if idx.types == nil {
		idx.types = map[string]map[string][]string{}
	}
	out := map[string][]string{}
	idx.types[rel] = out
	data, err := os.ReadFile(filepath.Join(idx.root, filepath.FromSlash(rel)))
	if err != nil {
		return out
	}
	// Only types at the namespace's top level count: a nested type is named
	// through its outer type, and a private nested one (a harness's `enum
	// Stage`) cannot be named from outside at all. Extension methods sit one
	// level down, in a top-level static class.
	ns, depth, top := "", 0, 0
	for _, text := range strings.Split(stripCStyle(string(data)), "\n") {
		start := depth
		depth += strings.Count(text, "{") - strings.Count(text, "}")
		if strings.Contains(text, "namespace") {
			if m := csNamespace.FindStringSubmatch(text); m != nil {
				ns, top = m[1], start
				if !strings.Contains(text, ";") {
					top = start + 1 // block-scoped: types sit inside its braces
				}
				continue
			}
		}
		if ns == "" {
			continue
		}
		// The keyword tests skip the regexps on lines that cannot match.
		var res []*regexp.Regexp
		switch {
		case start == top && csHasTypeKeyword(text):
			res = []*regexp.Regexp{csTypeName}
			if strings.Contains(text, "delegate") {
				res = append(res, csDelegateName)
			}
		case start == top && strings.Contains(text, "delegate"):
			res = []*regexp.Regexp{csDelegateName}
		case start == top+1 && strings.Contains(text, "this"):
			res = []*regexp.Regexp{csExtensionName}
		}
		for _, re := range res {
			for _, m := range re.FindAllStringSubmatch(text, -1) {
				// A keyword is never a type name: `where T : class where U`.
				if !csKeywords[m[1]] {
					out[ns] = append(out[ns], m[1])
				}
			}
		}
	}
	return out
}

// csKeywords holds the C# keywords and contextual keywords that can follow a
// type-declaring keyword without being a name.
var csKeywords = map[string]bool{
	"class": true, "struct": true, "interface": true, "enum": true, "record": true,
	"where": true, "new": true, "unmanaged": true, "notnull": true, "default": true,
	"partial": true, "static": true, "public": true, "private": true, "internal": true,
	"protected": true, "sealed": true, "abstract": true, "readonly": true, "ref": true,
}

// csHasTypeKeyword reports whether a line mentions a type-declaring keyword.
func csHasTypeKeyword(text string) bool {
	for _, k := range []string{"class", "interface", "struct", "enum", "record"} {
		if strings.Contains(text, k) {
			return true
		}
	}
	return false
}

// csharpIdentifierLines maps every identifier in the comment- and
// string-stripped lines to the 1-based lines it appears on, skipping the
// using directives themselves.
func csharpIdentifierLines(lines []string, usingLines map[int]bool) map[string][]int {
	out := map[string][]int{}
	for i, text := range lines {
		if usingLines[i+1] {
			continue
		}
		seen := map[string]bool{}
		for _, id := range csIdent.FindAllString(text, -1) {
			if !seen[id] {
				seen[id] = true
				out[id] = append(out[id], i+1)
			}
		}
	}
	return out
}
