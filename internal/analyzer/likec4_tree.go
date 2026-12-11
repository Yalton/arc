package analyzer

import (
	"regexp"
	"strings"
)

// c4Tree is the element nesting of a LikeC4 file's model blocks, by fully
// qualified name, so view wildcards can be resolved to the elements a view
// draws (arc-5o1).
type c4Tree struct {
	children map[string][]string // fqn -> direct children fqns ("" is the root)
	known    map[string]bool
}

var (
	c4ElemDeclRe = regexp.MustCompile(`^\s*([A-Za-z_][A-Za-z0-9_]*)\s*=\s*[A-Za-z_][A-Za-z0-9_-]*`)
	c4ExtendRe   = regexp.MustCompile(`^\s*extend\s+([A-Za-z_][A-Za-z0-9_.]*)`)
	c4ModelRe    = regexp.MustCompile(`^\s*model\b`)
)

// parseC4Tree reads element declarations inside model blocks, including
// those nested under 'extend a.b { ... }'. It works line by line with
// string literals and // comments removed, tracking braces.
func parseC4Tree(src string) c4Tree {
	t := c4Tree{children: map[string][]string{}, known: map[string]bool{}}
	type frame struct {
		fqn   string
		model bool
	}
	stack := []frame{{}}
	for _, line := range strings.Split(src, "\n") {
		line = stripC4Line(line)
		top := stack[len(stack)-1]
		next := top // what the line's first '{' opens
		if m := c4ExtendRe.FindStringSubmatch(line); m != nil && top.model {
			next = frame{fqn: m[1], model: true}
			t.known[m[1]] = true
		} else if m := c4ElemDeclRe.FindStringSubmatch(line); m != nil && top.model {
			fqn := m[1]
			if top.fqn != "" {
				fqn = top.fqn + "." + m[1]
			}
			if !t.known[fqn] {
				t.known[fqn] = true
				t.children[top.fqn] = append(t.children[top.fqn], fqn)
			}
			next = frame{fqn: fqn, model: true}
		} else if c4ModelRe.MatchString(line) && !top.model {
			next = frame{model: true}
		}
		first := true
		for _, ch := range line {
			switch ch {
			case '{':
				if first {
					stack = append(stack, next)
					first = false
				} else {
					stack = append(stack, stack[len(stack)-1])
				}
			case '}':
				if len(stack) > 1 {
					stack = stack[:len(stack)-1]
				}
			}
		}
	}
	return t
}

// stripC4Line removes quoted strings and a trailing // comment.
func stripC4Line(line string) string {
	var b strings.Builder
	var quote rune
	escaped := false
	rs := []rune(line)
	for i := 0; i < len(rs); i++ {
		ch := rs[i]
		if quote != 0 {
			switch {
			case escaped:
				escaped = false
			case ch == '\\':
				escaped = true
			case ch == quote:
				quote = 0
			}
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			continue
		}
		if ch == '/' && i+1 < len(rs) && rs[i+1] == '/' {
			break
		}
		b.WriteRune(ch)
	}
	return b.String()
}

// resolve finds an element by fully qualified name, or by a unique dotted
// suffix (views may name elements declared under an extend prefix).
func (t c4Tree) resolve(name string) (string, bool) {
	if t.known[name] {
		return name, true
	}
	found := ""
	for fqn := range t.known {
		if strings.HasSuffix(fqn, "."+name) {
			if found != "" {
				return "", false
			}
			found = fqn
		}
	}
	return found, found != ""
}

// expand resolves an include wildcard: 'a.*' to a's direct children,
// 'a.**' to all its descendants, and '*' in a view scoped 'of a' to a and
// its direct children. ok is false for anything else, and for an element
// the model does not declare.
func (t c4Tree) expand(inc, of string) (names []string, ok bool) {
	var base string
	deep := false
	switch {
	case inc == "*":
		if of == "" {
			return nil, false
		}
		fqn, found := t.resolve(of)
		if !found {
			return nil, false
		}
		return append([]string{fqn}, t.children[fqn]...), true
	case strings.HasSuffix(inc, ".**"):
		base, deep = strings.TrimSuffix(inc, ".**"), true
	case strings.HasSuffix(inc, ".*"):
		base = strings.TrimSuffix(inc, ".*")
	default:
		return nil, false
	}
	if strings.Contains(base, "*") {
		return nil, false
	}
	fqn, found := t.resolve(base)
	if !found {
		return nil, false
	}
	var walk func(string)
	walk = func(p string) {
		for _, c := range t.children[p] {
			names = append(names, c)
			if deep {
				walk(c)
			}
		}
	}
	walk(fqn)
	return names, true
}
