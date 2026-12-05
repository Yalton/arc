package analyzer

import (
	"bytes"
	"path"
	"strings"
)

// testTargets finds which components a test file covers, without relying on
// the file being owned or un-ignored: init's default ignore globs
// (**/Tests/**, test_*.py, *_test.go) hide the very files that prove a
// component is tested (arc-zhu). A test covers the owner of its path, the
// owner of a same-named code file (FooTests.cs, test_foo.py, foo_tests.rs
// test foo.*), and the components its import lines name.
type testTargets struct {
	in      Input
	byStem  map[string][]string // code file stem (lower case) -> component ids
	aliases map[string][]string // component id -> normalised names it is imported by
}

func newTestTargets(in Input, codeStems map[string][]string) *testTargets {
	t := &testTargets{in: in, byStem: codeStems, aliases: map[string][]string{}}
	uses := map[string]int{}
	for _, c := range in.Reg.Concepts {
		seen := map[string]bool{}
		for _, n := range append([]string{c.ID}, pathNames(c.Paths)...) {
			if n = normName(n); n != "" && !seen[n] {
				seen[n] = true
				uses[n]++
				t.aliases[c.ID] = append(t.aliases[c.ID], n)
			}
		}
	}
	// A name shared by several concepts (src, internal) names none of them.
	for id, names := range t.aliases {
		var own []string
		for _, n := range names {
			if uses[n] == 1 {
				own = append(own, n)
			}
		}
		t.aliases[id] = own
	}
	return t
}

// pathNames returns the static directory names in a concept's path globs
// (src/velma_dictate/** gives src and velma_dictate).
func pathNames(globs []string) []string {
	var out []string
	for _, g := range globs {
		for _, seg := range strings.Split(g, "/") {
			if seg != "" && !strings.ContainsAny(seg, "*?[{") && !strings.Contains(seg, ".") {
				out = append(out, seg)
			}
		}
	}
	return out
}

// normName lower-cases s and turns separators into single spaces, so
// velma-dictate, velma_dictate and VelmaDictate.Core compare by words.
func normName(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	}), " ")
}

// covered returns the ids of the components test file f exercises.
func (t *testTargets) covered(f string) []string {
	var ids []string
	if c := t.in.Reg.Owner(f); c != nil {
		ids = append(ids, c.ID)
	}
	if c := t.in.Reg.Owner(path.Dir(f) + "/_code.go"); c != nil {
		ids = append(ids, c.ID)
	}
	ids = append(ids, t.byStem[testSubject(f)]...)
	if data, ok := readFile(t.in, f); ok {
		ids = append(ids, t.imported(data)...)
	}
	return ids
}

// testSubject returns the lower-case stem of the code file a test file is
// named after: FooTests.cs, foo_test.go, test_foo.py, foo.spec.ts and
// foo_tests.rs all give "foo".
func testSubject(f string) string {
	stem := strings.ToLower(strings.TrimSuffix(path.Base(f), path.Ext(f)))
	stem = strings.TrimPrefix(stem, "test_")
	for _, suf := range []string{"_tests", "_test", ".test", ".spec", "tests", "test"} {
		if strings.HasSuffix(stem, suf) && len(stem) > len(suf) {
			return strings.TrimSuffix(stem, suf)
		}
	}
	return stem
}

// importPrefixes start the lines whose names count as references.
var importPrefixes = []string{"import ", "from ", "using ", "use ", "mod ", "extern crate ", "#include", "require", "package "}

// imported returns the components whose name appears, word for word, on an
// import-like line of a test file.
func (t *testTargets) imported(data []byte) []string {
	var ids []string
	for _, line := range bytes.Split(data, []byte("\n")) {
		l := strings.TrimSpace(string(line))
		if !isImportLine(l) {
			continue
		}
		words := " " + normName(l) + " "
		for id, names := range t.aliases {
			for _, n := range names {
				if strings.Contains(words, " "+n+" ") {
					ids = append(ids, id)
					break
				}
			}
		}
	}
	return ids
}

func isImportLine(l string) bool {
	for _, p := range importPrefixes {
		if strings.HasPrefix(l, p) {
			return true
		}
	}
	return strings.Contains(l, "import(") || strings.Contains(l, "require(") || strings.Contains(l, "import (")
}

// hasInlineRustTests reports whether a Rust code file holds a #[cfg(test)]
// module.
func hasInlineRustTests(data []byte) bool {
	return bytes.Contains(data, []byte("#[cfg(test)]")) || bytes.Contains(data, []byte("#![cfg(test)]"))
}
