package analyzer

import (
	"path"
	"regexp"
	"strings"

	"github.com/Yalton/arc/internal/imports"
)

// Page routes for AUDIT-UNTESTED-COMPONENTS (arc-cj2). Browser end-to-end
// tests import no feature code: they navigate by page URL
// (page.goto("/orders"), cy.visit("/orders")). A frontend declares its
// pages as client-side routes, usually in one router file, so a route is
// charged to the concept owning the page component it renders, resolved
// through the router file's imports; file-based routes (Next.js app and
// pages routers, route folders) are charged to their own file. Page
// routes are kept apart from HTTP routes and matched only against
// navigation calls, so a page /orders and an API /orders neither cancel
// each other nor credit each other.

var pageExts = map[string]bool{
	".js": true, ".jsx": true, ".ts": true, ".tsx": true, ".mjs": true, ".cjs": true, ".mts": true, ".cts": true,
	".vue": true, ".svelte": true,
}

var (
	// navCall marks a line that navigates a browser or client router.
	navCall = regexp.MustCompile(`\b(?:goto|visit|navigate|waitForURL|toHaveURL)\s*\(|\b(?:router|history|navigation)\.(?:push|replace)\s*\(`)
	// leadingBase is an interpolated origin at the start of a navigation
	// URL (${baseURL}/orders).
	leadingBase = regexp.MustCompile(`^\$?\{[^{}]*\}/`)

	routeTag     = regexp.MustCompile(`^<Route\b`)
	importStmt   = regexp.MustCompile(`(?s)\bimport\s+(?:type\s+)?(?:([A-Za-z_$][\w$]*)\s*,?\s*)?(?:\{([^}]*)\})?\s*(?:\*\s*as\s+\w+\s*)?from\s*['"]([^'"]+)['"]`)
	lazyDecl     = regexp.MustCompile(`\b(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=\s*[\w.]*\(\s*(?:async\s*)?\(\s*\)\s*=>\s*import\(\s*['"]([^'"]+)['"]`)
	dynImport    = regexp.MustCompile(`\bimport\(\s*['"]([^'"]+)['"]`)
	jsxComponent = regexp.MustCompile(`^\s*<\s*([A-Z][\w$.]*)`)
	identStart   = regexp.MustCompile(`^\s*([A-Z][\w$.]*)`)
	tagAttr      = regexp.MustCompile(`\b(path|element|Component|component)\s*=\s*(?:\{\s*)?(?:"([^"]*)"|'([^']*)'|` + "`([^`]*)`" + `|<\s*([A-Z][\w$.]*)|([A-Z][\w$.]*))`)
)

// clientRoute is one client-side route a router file declares: its full
// path and the page it renders, as a component name or a lazily imported
// module.
type clientRoute struct {
	path, comp, spec string
}

// routeFrame is an object literal or <Route> element being read.
type routeFrame struct {
	jsx                    bool
	path, comp, spec       string
	hasPath, index, closed bool
}

// clientRoutes returns the routes a router file declares: route objects
// ({ path: 'orders', element: <OrdersPage /> }, Component, lazy imports)
// and <Route path element> elements, children composed under their
// parents. A route renders nothing arc can name is left out.
func clientRoutes(text string) []clientRoute {
	if !strings.Contains(text, "path") {
		return nil
	}
	var out []clientRoute
	var stack []*routeFrame
	emit := func(f *routeFrame) {
		if (f.comp == "" && f.spec == "") || (!f.hasPath && !f.index) {
			return
		}
		full := ""
		for _, g := range stack {
			if g.hasPath {
				full = composePage(full, g.path)
			}
		}
		if f.hasPath {
			full = composePage(full, f.path)
		}
		out = append(out, clientRoute{path: full, comp: f.comp, spec: f.spec})
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c == '"' || c == '\'' || c == '`':
			i = skipString(text, i)
		case c == '/' && i+1 < len(text) && text[i+1] == '/':
			if j := strings.IndexByte(text[i:], '\n'); j >= 0 {
				i += j
			} else {
				i = len(text)
			}
		case c == '/' && i+1 < len(text) && text[i+1] == '*':
			if j := strings.Index(text[i+2:], "*/"); j >= 0 {
				i += j + 3
			} else {
				i = len(text)
			}
		case c == '{':
			stack = append(stack, &routeFrame{})
		case c == '}':
			if n := len(stack); n > 0 && !stack[n-1].jsx {
				f := stack[n-1]
				stack = stack[:n-1]
				emit(f)
			}
		case c == '<' && routeTag.MatchString(text[i:]):
			end, self := tagEnd(text, i)
			f := &routeFrame{jsx: true}
			readTag(text[i:end], f)
			if self {
				emit(f)
			} else {
				stack = append(stack, f)
			}
			i = end - 1
		case c == '<' && strings.HasPrefix(text[i:], "</Route>"):
			for n := len(stack) - 1; n >= 0; n-- {
				if stack[n].jsx {
					f := stack[n]
					stack = stack[:n]
					emit(f)
					break
				}
			}
			i += len("</Route>") - 1
		case isIdentStart(c) && (i == 0 || !isIdentByte(text[i-1]) && text[i-1] != '.'):
			j := i
			for j < len(text) && isIdentByte(text[j]) {
				j++
			}
			key := text[i:j]
			k := skipSpace(text, j)
			if n := len(stack); n > 0 && !stack[n-1].jsx && k < len(text) && text[k] == ':' {
				readKey(stack[n-1], key, text[k+1:])
			}
			i = j - 1
		}
	}
	return out
}

// readKey records a route object's key: path, index, element, Component,
// component or lazy.
func readKey(f *routeFrame, key, rest string) {
	switch key {
	case "path":
		if v := strings.TrimSpace(firstLine(rest)); v != "" && strings.ContainsRune("\"'`", rune(v[0])) {
			if l := literals(v); len(l) > 0 {
				f.path, f.hasPath = l[0], true
			} else {
				f.path, f.hasPath = "", true // path: '' (an index route)
			}
		}
	case "index":
		f.index = strings.HasPrefix(strings.TrimSpace(rest), "true")
	case "element":
		if m := jsxComponent.FindStringSubmatch(rest); m != nil {
			f.comp = m[1]
		}
	case "Component", "component":
		if m := identStart.FindStringSubmatch(rest); m != nil {
			f.comp = m[1]
		}
	case "lazy":
		w := rest
		if len(w) > 300 {
			w = w[:300]
		}
		if j := strings.Index(w, "path"); j >= 0 {
			w = w[:j]
		}
		if m := dynImport.FindStringSubmatch(w); m != nil {
			f.spec = m[1]
		}
	}
}

// readTag records the path and page of a <Route ...> tag.
func readTag(tag string, f *routeFrame) {
	for _, m := range tagAttr.FindAllStringSubmatch(tag, -1) {
		val := firstNonEmpty(m[2:])
		switch m[1] {
		case "path":
			if m[5] == "" && m[6] == "" {
				f.path, f.hasPath = val, true
			}
		case "element", "Component", "component":
			if m[5] != "" || m[6] != "" {
				f.comp = val
			}
		}
	}
	if strings.Contains(tag, " index") {
		f.index = true
	}
}

// tagEnd returns the index after the '>' closing the tag at s[open] and
// whether it is self-closing; braces and strings inside are skipped.
func tagEnd(s string, open int) (int, bool) {
	depth := 0
	for i := open + 1; i < len(s); i++ {
		switch s[i] {
		case '"', '\'', '`':
			i = skipString(s, i)
		case '{':
			depth++
		case '}':
			depth--
		case '>':
			if depth == 0 {
				return i + 1, s[i-1] == '/'
			}
		}
	}
	return len(s), true
}

// composePage joins a child route path to its parent's: an absolute child
// path stands alone.
func composePage(parent, child string) string {
	if strings.HasPrefix(child, "/") || parent == "" {
		return child
	}
	return strings.TrimRight(parent, "/") + "/" + child
}

// fileRoute returns the page route of a file-based router file:
// app/<segments>/page.tsx (Next.js app router), pages/<segments>.tsx and
// routes/<segments>.tsx (Next.js pages router, Remix, SvelteKit,
// TanStack). Groups ((shop)) and pathless parts (_auth) are dropped,
// dynamic parts ([id], $id) are parameters, index and layout files give
// the folder's route or none. "" for any other file.
func fileRoute(f string) string {
	if !pageExts[strings.ToLower(path.Ext(f))] {
		return ""
	}
	segs := strings.Split(f, "/")
	stem := strings.TrimSuffix(segs[len(segs)-1], path.Ext(f))
	at, kind := -1, ""
	for i := len(segs) - 2; i >= 0; i-- {
		if s := segs[i]; s == "pages" || s == "routes" || s == "app" {
			at, kind = i, s
			break
		}
	}
	if at < 0 {
		return ""
	}
	switch kind {
	case "app":
		if stem != "page" && stem != "route" {
			return ""
		}
	default:
		if strings.Contains(stem, "layout") || (strings.HasPrefix(stem, "_") && stem != "_index") || strings.HasPrefix(stem, "+") && stem != "+page" && stem != "+server" {
			return ""
		}
	}
	parts := append([]string{}, segs[at+1:len(segs)-1]...)
	if kind == "routes" {
		parts = append(parts, strings.Split(stem, ".")...)
	} else {
		parts = append(parts, stem)
	}
	var out []string
	for _, p := range parts {
		switch {
		case p == "" || p == "index" || p == "_index" || p == "page" || p == "route" || p == "+page" || p == "+server":
		case strings.HasPrefix(p, "(") && strings.HasSuffix(p, ")"):
		case strings.HasPrefix(p, "_"):
		case strings.HasPrefix(p, "[") || strings.HasPrefix(p, "$") || strings.HasPrefix(p, ":"):
			out = append(out, "{p}")
		default:
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return "/" + strings.Join(out, "/")
}

// navigations returns the URLs test file data navigates to, built as
// request strings are, with a leading interpolated origin and a hash
// router's '#' dropped.
func navigations(data []byte, b *requestBuilder) []string {
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		if !navCall.MatchString(line) || isImportLine(strings.TrimSpace(line)) {
			continue
		}
		for _, r := range b.requests(line) {
			if i := strings.Index(r, "#/"); i >= 0 {
				r = r[i+1:]
			}
			out = append(out, leadingBase.ReplaceAllString(r, "/"))
		}
	}
	return out
}

// pageIndex builds the page routes of the repository's frontend code.
func pageIndex(in Input) *routeIndex {
	x := newRouteIndex()
	var routers []string
	texts := map[string]string{}
	for _, f := range in.Files {
		if isTestFile(f) || in.Reg.IsIgnored(f) || !pageExts[strings.ToLower(path.Ext(f))] {
			continue
		}
		c := in.Reg.Owner(f)
		if c == nil {
			continue
		}
		if r := fileRoute(f); r != "" {
			x.add(c.ID, routeSegments(r))
		}
		if !routeExts[strings.ToLower(path.Ext(f))] {
			continue
		}
		data, ok := readFile(in, f)
		if !ok || !strings.Contains(string(data), "path") {
			continue
		}
		routers = append(routers, f)
		texts[f] = string(data)
	}
	if len(routers) == 0 {
		return x
	}
	read := in.ReadFile
	if read == nil {
		read = defaultReadFile(in.Root)
	}
	imps, err := imports.ImportsWith(in.Root, routers, imports.ReadFunc(read))
	if err != nil {
		imps = nil
	}
	for _, f := range routers {
		routes := clientRoutes(texts[f])
		if len(routes) == 0 {
			continue
		}
		resolved := map[string]string{} // specifier -> repo path
		for _, imp := range imps[f] {
			resolved[imp.Raw] = imp.Path
		}
		names := importedNames(texts[f])
		owner := in.Reg.Owner(f).ID
		for _, r := range routes {
			spec := r.spec
			if spec == "" {
				spec = names[strings.SplitN(r.comp, ".", 2)[0]]
			}
			id := owner
			if spec != "" {
				if p := resolved[spec]; p != "" {
					if c := resolveConcept(in.Reg, p); c != "" {
						id = c
					}
				} else {
					continue // an external page component
				}
			}
			x.add(id, routeSegments(r.path))
		}
	}
	return x
}

// importedNames maps the names a JS/TS file imports, statically or through
// lazy(() => import(...)), to their module specifiers.
func importedNames(text string) map[string]string {
	out := map[string]string{}
	for _, m := range importStmt.FindAllStringSubmatch(text, -1) {
		if m[1] != "" {
			out[m[1]] = m[3]
		}
		for _, n := range strings.Split(m[2], ",") {
			n = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(n), "type "))
			if i := strings.Index(n, " as "); i >= 0 {
				n = strings.TrimSpace(n[i+4:])
			}
			if n != "" {
				out[n] = m[3]
			}
		}
	}
	for _, m := range lazyDecl.FindAllStringSubmatch(text, -1) {
		out[m[1]] = m[2]
	}
	return out
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func firstNonEmpty(ss []string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

func isIdentStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '$'
}

func isIdentByte(c byte) bool {
	return isIdentStart(c) || c >= '0' && c <= '9'
}
