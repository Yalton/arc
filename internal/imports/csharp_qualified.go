package imports

import (
	"regexp"
	"sort"
	"strings"
)

// csQualified matches a dotted name such as Game.UI.PauseMenu or
// global::Game.UI.PauseMenu.Open.
var csQualified = regexp.MustCompile(`(?:global::)?[A-Za-z_][A-Za-z0-9_]*(?:[ \t]*\.[ \t]*[A-Za-z_][A-Za-z0-9_]*)+`)

// csharpQualifiedImports charges the types a file names in full, without a
// using (Game.UI.PauseMenu.Open()), so writing a name out does not hide a
// boundary crossing (arc-qqx). For each dotted name on a code line, the
// longest prefix that is a namespace in the index is taken, first as written
// (global:: removed) and then relative to each namespace the file declares,
// as the compiler resolves it. The segment after it is the type: the
// directories that declare it in that namespace are charged at the lines
// that name it. A type declared in several directories (a partial type)
// charges none; when no directory is known to declare it, a namespace
// declared in one directory is charged as a using would be.
func csharpQualifiedImports(idx *csharpIndex, lines []string, skip map[int]bool, declared []string, fileDir string) []Import {
	type key struct{ raw, dir string }
	hits := map[key][]int{}
	for i, text := range lines {
		if skip[i+1] || !strings.Contains(text, ".") {
			continue
		}
		for _, m := range csQualified.FindAllString(text, -1) {
			ns, typ := idx.qualifiedNamespace(m, declared)
			if ns == "" {
				continue
			}
			for _, d := range idx.typeDirs(ns, typ) {
				if d != fileDir {
					k := key{ns + "." + typ, d}
					hits[k] = append(hits[k], i+1)
				}
			}
		}
	}
	out := make([]Import, 0, len(hits))
	for k, ls := range hits {
		ls = uniqueSorted(ls)
		out = append(out, Import{Path: k.dir, Raw: k.raw, Line: ls[0], Lines: ls})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Line != out[j].Line {
			return out[i].Line < out[j].Line
		}
		return out[i].Raw+out[i].Path < out[j].Raw+out[j].Path
	})
	return out
}

// qualifiedNamespace splits a dotted name into the longest indexed namespace
// it starts with and the type segment after it, trying the name as written
// and then relative to each enclosing namespace, innermost first.
func (idx *csharpIndex) qualifiedNamespace(name string, enclosing []string) (ns, typ string) {
	name = strings.TrimPrefix(name, "global::")
	var segs []string
	for _, s := range strings.Split(name, ".") {
		segs = append(segs, strings.TrimSpace(s))
	}
	try := func(prefix string) bool {
		for n := len(segs) - 1; n >= 1; n-- {
			cand := strings.Join(segs[:n], ".")
			if prefix != "" {
				cand = prefix + "." + cand
			}
			if len(idx.dirs[cand]) > 0 {
				ns, typ = cand, segs[n]
				return true
			}
		}
		return false
	}
	if try("") {
		return ns, typ
	}
	for _, e := range enclosing {
		if try(e) {
			return ns, typ
		}
	}
	return "", ""
}

// typeDirs returns the directories that declare typ in namespace ns, nothing
// when several do (a partial type), or the namespace's only directory when
// none is known to declare it.
func (idx *csharpIndex) typeDirs(ns, typ string) []string {
	dirs := idx.dirs[ns]
	var with []string
	for _, d := range dirs {
		for _, n := range idx.declared(ns, d) {
			if n == typ {
				with = append(with, d)
				break
			}
		}
	}
	switch {
	case len(with) == 1:
		return with
	case len(with) == 0 && len(dirs) == 1:
		return dirs
	}
	return nil
}

func uniqueSorted(ls []int) []int {
	sort.Ints(ls)
	out := ls[:0]
	for i, l := range ls {
		if i == 0 || l != ls[i-1] {
			out = append(out, l)
		}
	}
	return out
}
