package analyzer

import (
	"regexp"
	"sort"
	"strings"
)

// Route group composition for AUDIT-UNTESTED-COMPONENTS (arc-ql7). A
// feature often adds a relative group ("coupons") under a parent group
// declared in another file: a group variable passed into the feature's Map
// method (shop.MapCoupons(), MapGifts(shop)) or a shared extension method
// that returns a group (app.MapShopGroup()). The feature's own literal is
// relative, so the start-anchored match never reaches it; composing the
// prefixes gives the route a test requests (/shops/{id}/coupons).
//
// The composition reads statements, not syntax trees: x = y.MapGroup("a")
// chains, methods whose first parameter is a route builder, and their call
// sites. A prefix it cannot resolve is left out, so the relative route
// keeps today's anchored behaviour.

// groupCalls add a path segment to their receiver.
var groupCalls = map[string]bool{"MapGroup": true, "Group": true}

// verbCalls declare a route under their receiver.
var verbCalls = map[string]bool{
	"Map": true, "MapGet": true, "MapPost": true, "MapPut": true, "MapDelete": true, "MapPatch": true, "MapMethods": true,
	"get": true, "post": true, "put": true, "delete": true, "patch": true, "all": true,
	"GET": true, "POST": true, "PUT": true, "DELETE": true, "PATCH": true,
	"Get": true, "Post": true, "Put": true, "Delete": true, "Patch": true,
	"Handle": true, "HandleFunc": true,
}

var (
	// builderMethod declares a method whose first parameter is a route
	// builder: C# (this RouteGroupBuilder group), Go (g *gin.RouterGroup).
	builderMethod = regexp.MustCompile(`\b(\w+)\s*\(\s*(?:this\s+)?[\w.<>?*]*(?:RouteGroupBuilder|EndpointRouteBuilder|WebApplication|RouterGroup|Router)\w*\s+(\w+)\s*[,)]`)
	goBuilderFunc = regexp.MustCompile(`\bfunc\s+(\w+)\s*\(\s*(\w+)\s+\*?[\w.]*(?:RouterGroup|Router|Group)\b`)
	assignStmt    = regexp.MustCompile(`(?s)^(?:[\w<>?.\[\]]+\s+)*?(\w+)\s*:?=\s*([^=>].*)$`)
	identRe       = regexp.MustCompile(`^[A-Za-z_]\w*`)
)

// maxPrefixes bounds the prefixes one variable or method collects.
const maxPrefixes = 16

type builderSpan struct {
	name, param string
	start       int
}

type groupFile struct {
	id    string
	stmts []groupStmt
	spans []builderSpan
}

type groupStmt struct {
	text string
	pos  int
}

// groupComposer holds what the passes learn across files.
type groupComposer struct {
	files   []groupFile
	builder map[string]bool            // methods taking a route builder first
	returns map[string]map[string]bool // builder method -> suffixes the group it returns adds
	callers map[string]map[string]bool // builder method -> prefixes it is called with
}

func newGroupComposer() *groupComposer {
	return &groupComposer{builder: map[string]bool{}, returns: map[string]map[string]bool{}, callers: map[string]map[string]bool{}}
}

// addFile records a code file of component id that may declare groups.
func (g *groupComposer) addFile(id string, data []byte) {
	text := string(data)
	if !strings.Contains(text, "Group") && !strings.Contains(text, "Map") && !strings.Contains(text, "Router") {
		return
	}
	f := groupFile{id: id, stmts: splitStatements(text)}
	for _, re := range []*regexp.Regexp{builderMethod, goBuilderFunc} {
		for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
			name, param := text[m[2]:m[3]], text[m[4]:m[5]]
			f.spans = append(f.spans, builderSpan{name: name, param: param, start: m[0]})
			g.builder[name] = true
		}
	}
	sort.Slice(f.spans, func(i, j int) bool { return f.spans[i].start < f.spans[j].start })
	g.files = append(g.files, f)
}

// compose resolves the groups and adds every route declared under a known
// prefix to x, owned by the component of the file that declares it.
func (g *groupComposer) compose(x *routeIndex) {
	if len(g.files) == 0 {
		return
	}
	for pass := 0; pass < 6; pass++ {
		if !g.pass(nil) {
			break
		}
	}
	g.pass(x)
}

// pass evaluates every statement once. It reports whether it learned a new
// return suffix or caller prefix; with x set it adds the composed routes.
func (g *groupComposer) pass(x *routeIndex) bool {
	changed := false
	for _, f := range g.files {
		vars := map[string]map[string]bool{}
		for _, st := range f.stmts {
			span := spanAt(f.spans, st.pos+len(st.text))
			text := strings.TrimSpace(st.text)
			target, ret := "", false
			if i := strings.Index(text, "=>"); i >= 0 && span != nil && isDeclHead(text[:i], span.name) {
				text, ret = strings.TrimSpace(text[i+2:]), true
			} else if rest, ok := strings.CutPrefix(text, "return "); ok {
				text, ret = strings.TrimSpace(rest), true
			} else if m := assignStmt.FindStringSubmatch(text); m != nil {
				target, text = m[1], strings.TrimSpace(m[2])
			}
			root := identRe.FindString(text)
			if root == "" {
				continue
			}
			base, fromParam := g.rootPrefixes(root, vars, span)
			arg := func(args string) map[string]bool {
				if a := identRe.FindString(strings.TrimSpace(args)); a != "" {
					if p, _ := g.rootPrefixes(a, vars, span); p != nil {
						return p
					}
				}
				return map[string]bool{"": true}
			}
			out := g.walk(text, base, arg, func(p string) {
				if x != nil && p != "" {
					x.add(f.id, routeSegments(p))
				}
			}, &changed)
			if target != "" {
				vars[target] = out
			}
			if ret && span != nil && fromParam {
				// The group a builder method returns, relative to its receiver.
				rel := g.walk(text, map[string]bool{"": true}, arg, func(string) {}, &changed)
				for p := range rel {
					changed = addCapped(g.returns, span.name, p) || changed
				}
			}
		}
	}
	return changed
}

// rootPrefixes returns the prefixes of an identifier: a group variable, the
// builder parameter of the enclosing method (its callers' prefixes, or ""
// while none are known), or nil when it is neither. fromParam reports the
// parameter case.
func (g *groupComposer) rootPrefixes(name string, vars map[string]map[string]bool, span *builderSpan) (prefixes map[string]bool, fromParam bool) {
	if v, ok := vars[name]; ok {
		return v, false
	}
	if span != nil && name == span.param {
		if c := g.callers[span.name]; len(c) > 0 {
			return c, true
		}
		return map[string]bool{"": true}, true
	}
	return nil, false
}

// walk follows a call chain (root.A("x").B().C(y)) whose root has the
// prefixes base. Group calls extend the prefixes, builder-method calls
// record their receiver and continue with the group they return, verb
// calls report the route through emit. A builder method called directly
// or through its class (MapGifts(shop), Endpoints.MapGifts(shop)) receives
// its first argument, resolved by arg. It returns the prefixes the chain
// ends with.
func (g *groupComposer) walk(text string, base map[string]bool, arg func(string) map[string]bool, emit func(string), changed *bool) map[string]bool {
	root := identRe.FindString(text)
	i := len(root)
	cur := base
	call := func(name, args string) {
		switch {
		case groupCalls[name]:
			lit := firstLiteral(args)
			if lit == "" {
				return
			}
			next := map[string]bool{}
			for p := range cur {
				next[joinRoute(p, lit)] = true
				if p != "" {
					emit(joinRoute(p, lit))
				}
			}
			cur = next
		case verbCalls[name]:
			if lit := firstLiteral(args); lit != "" {
				for p := range cur {
					if p != "" {
						emit(joinRoute(p, lit))
					}
				}
			}
		case g.builder[name]:
			for p := range cur {
				*changed = addCapped(g.callers, name, p) || *changed
			}
			if suf := g.returns[name]; len(suf) > 0 {
				next := map[string]bool{}
				for p := range cur {
					for s := range suf {
						next[joinRoute(p, s)] = true
					}
				}
				cur = next
			}
		}
	}
	first := true
	if j := skipSpace(text, i); j < len(text) && text[j] == '(' {
		args, end := callArgs(text, j)
		if g.builder[root] {
			cur = arg(args)
			call(root, args)
		}
		i, first = end, false
	}
	for {
		j := skipSpace(text, i)
		if j >= len(text) || text[j] != '.' {
			break
		}
		n := skipSpace(text, j+1)
		name := identRe.FindString(text[n:])
		if name == "" {
			break
		}
		k := skipSpace(text, n+len(name))
		if k < len(text) && text[k] == '<' {
			if e := strings.IndexByte(text[k:], '>'); e >= 0 {
				k = skipSpace(text, k+e+1)
			}
		}
		if k >= len(text) || text[k] != '(' {
			i = k
			continue
		}
		args, end := callArgs(text, k)
		if first && base == nil && g.builder[name] {
			cur = arg(args)
		}
		if cur == nil {
			cur = map[string]bool{"": true}
		}
		call(name, args)
		i, first = end, false
	}
	return cur
}

// spanAt returns the builder method whose declaration last starts before
// end, the end of a statement.
func spanAt(spans []builderSpan, end int) *builderSpan {
	var s *builderSpan
	for i := range spans {
		if spans[i].start < end {
			s = &spans[i]
		}
	}
	return s
}

// isDeclHead reports whether text before "=>" is the declaration of the
// method name (an expression-bodied builder method).
func isDeclHead(head, name string) bool {
	return strings.Contains(head, name+"(") || strings.Contains(head, name+" (")
}

func addCapped(m map[string]map[string]bool, key, val string) bool {
	if m[key] == nil {
		m[key] = map[string]bool{}
	}
	if m[key][val] || len(m[key]) >= maxPrefixes {
		return false
	}
	m[key][val] = true
	return true
}

func joinRoute(prefix, lit string) string {
	lit = strings.TrimPrefix(lit, "~")
	if prefix == "" {
		return lit
	}
	return strings.TrimRight(prefix, "/") + "/" + strings.TrimLeft(lit, "/")
}

func firstLiteral(args string) string {
	if l := literals(args); len(l) > 0 && routeChars.MatchString(l[0]) {
		return l[0]
	}
	return ""
}

func skipSpace(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i++
	}
	return i
}

// callArgs returns the text between the parenthesis at s[open] and its
// match, and the index after the match. String literals are skipped.
func callArgs(s string, open int) (string, int) {
	depth := 0
	for i := open; i < len(s); i++ {
		switch c := s[i]; c {
		case '"', '\'', '`':
			i = skipString(s, i)
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return s[open+1 : i], i + 1
			}
		}
	}
	return s[open+1:], len(s)
}

// skipString returns the index of the quote closing the literal opened at
// s[i].
func skipString(s string, i int) int {
	q := s[i]
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			if q != '`' {
				j++
			}
		case q:
			return j
		case '\n':
			if q != '`' {
				return j
			}
		}
	}
	return len(s) - 1
}

// splitStatements splits source at ; { and } outside string literals, and
// at line ends outside parentheses unless the statement continues (the
// next line starts with '.', or the line ends with an operator, '(' or
// ','), keeping each statement's offset.
func splitStatements(s string) []groupStmt {
	var out []groupStmt
	start, depth := 0, 0
	cut := func(i int) {
		if t := s[start:i]; strings.TrimSpace(t) != "" {
			out = append(out, groupStmt{text: t, pos: start})
		}
		start = i + 1
	}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"', '\'', '`':
			i = skipString(s, i)
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ';', '{', '}':
			depth = 0
			cut(i)
		case '\n':
			if depth == 0 && !continues(s[start:i], s[i+1:]) {
				cut(i)
			}
		}
	}
	cut(len(s))
	return out
}

// continues reports whether a statement goes on past the end of line
// before, given the text after.
func continues(before, after string) bool {
	b := strings.TrimRight(before, " \t\r")
	if b == "" {
		return false
	}
	if strings.ContainsAny(b[len(b)-1:], "=>(,+.&|?:") {
		return true
	}
	return strings.HasPrefix(strings.TrimLeft(after, " \t\r\n"), ".")
}
