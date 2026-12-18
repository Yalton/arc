package analyzer

import (
	"path"
	"regexp"
	"strings"
)

// HTTP route matching for AUDIT-UNTESTED-COMPONENTS (arc-2o6). Integration
// tests in a separate test project reach an API feature over HTTP, not by
// import: the test names the route ("/shops/{id}/orders"), the feature
// declares it (MapGroup("/shops/{shopId}/orders")). A component whose
// declared route a test file's string literal hits counts as tested.

// routeMarkers are the call and attribute prefixes whose string literals
// declare routes: ASP.NET minimal APIs and attributes, Express/Fastify/Koa,
// Flask/FastAPI decorators, Django paths, Go net/http and routers, Spring.
var routeMarkers = []string{
	"Map(", "MapGet(", "MapPost(", "MapPut(", "MapDelete(", "MapPatch(", "MapMethods(", "MapGroup(",
	"[Route(", "[Http", "Route(",
	".get(", ".post(", ".put(", ".delete(", ".patch(", ".all(", ".route(", ".use(",
	".GET(", ".POST(", ".PUT(", ".DELETE(", ".PATCH(", ".Group(", ".Get(", ".Post(", ".Put(", ".Delete(", ".Patch(",
	"HandleFunc(", "Handle(", "path(", "re_path(", "Mapping(",
}

// routeExts are the code file extensions scanned for route declarations and
// for test-side request literals.
var routeExts = map[string]bool{
	".cs": true, ".go": true, ".py": true, ".js": true, ".jsx": true, ".ts": true, ".tsx": true,
	".mjs": true, ".cjs": true, ".java": true, ".kt": true, ".rb": true, ".php": true,
}

var (
	stringLit  = regexp.MustCompile("\"((?:[^\"\\\\\\n]|\\\\.)*)\"|'((?:[^'\\\\\\n]|\\\\.)*)'|`([^`]*)`")
	routeChars = regexp.MustCompile(`^[A-Za-z0-9_\-.~{}:*<>\[\]/$=+]+$`)
	versionSeg = regexp.MustCompile(`^v[0-9]+$`)

	controllerClass = regexp.MustCompile(`\bclass\s+(\w+?)Controller\b`)
	classDecl       = regexp.MustCompile(`(?:^|\s)class\s+\w`)
)

// route is one declared route, as path segments: a static segment in lower
// case, "*" for a parameter.
type route struct {
	segs   []string
	static int // static segments that identify the route (not api, v1)
}

// routeIndex maps normalised routes to the components that declare them.
type routeIndex struct {
	routes []route
	owners map[string]map[string]bool // route key -> component ids
}

func newRouteIndex() *routeIndex { return &routeIndex{owners: map[string]map[string]bool{}} }

// addFile records the routes a code file of component id declares. In an
// ASP.NET controller, [controller] is the class name and a method's
// relative attribute route sits under the class's [Route] template.
func (x *routeIndex) addFile(id string, data []byte) {
	text := string(data)
	controller := "[controller]"
	if m := controllerClass.FindStringSubmatch(text); m != nil {
		controller = strings.ToLower(m[1])
	}
	prefix, inClass := "", false
	for _, line := range strings.Split(text, "\n") {
		if classDecl.MatchString(line) {
			inClass = true
		}
		attr := strings.Contains(line, "[Route(") || strings.Contains(line, "[Http") || strings.Contains(line, ", Route(")
		if !attr && !hasRouteMarker(line) {
			continue
		}
		for _, lit := range literals(line) {
			if !routeChars.MatchString(lit) || !(strings.Contains(lit, "/") || attr) {
				continue
			}
			if attr {
				lit = strings.ReplaceAll(lit, "[controller]", controller)
				switch {
				case !inClass && strings.Contains(line, "Route("):
					prefix = lit
				case strings.HasPrefix(lit, "/") || strings.HasPrefix(lit, "~/"):
				case prefix != "":
					lit = prefix + "/" + lit
				}
			}
			x.add(id, routeSegments(lit))
		}
	}
}

func hasRouteMarker(line string) bool {
	for _, m := range routeMarkers {
		if strings.Contains(line, m) {
			return true
		}
	}
	return false
}

func (x *routeIndex) add(id string, segs []string) {
	r := route{segs: segs}
	for _, s := range segs {
		if s != "*" && len(s) >= 3 && s != "api" && !versionSeg.MatchString(s) {
			r.static++
		}
	}
	if r.static == 0 {
		return
	}
	key := strings.Join(segs, "/")
	if x.owners[key] == nil {
		x.owners[key] = map[string]bool{}
		x.routes = append(x.routes, r)
	}
	x.owners[key][id] = true
}

// covered returns the components whose routes the string literals of test
// file data request, with URLs built from constants, concatenation and
// helpers put together by b. Each literal credits only its best match (the most
// identifying static segments, then the longest route), so a test of
// /shops/{id}/orders/{o}/items does not also prove /shops/{id}/orders; a
// route declared by several components credits none of them.
func (x *routeIndex) covered(data []byte, b *requestBuilder) []string {
	if len(x.routes) == 0 {
		return nil
	}
	var lits []string
	for _, line := range strings.Split(string(data), "\n") {
		if !isImportLine(strings.TrimSpace(line)) {
			lits = append(lits, b.requests(line)...)
		}
	}
	return x.match(lits)
}

// match returns the components whose routes the request strings hit, each
// string crediting only its best match.
func (x *routeIndex) match(lits []string) []string {
	var ids []string
	for _, lit := range lits {
		segs := requestSegments(lit)
		if len(segs) == 0 {
			continue
		}
		var best *route
		for i := range x.routes {
			r := &x.routes[i]
			if !matchesRoute(segs, r.segs) {
				continue
			}
			if best == nil || r.static > best.static || r.static == best.static && len(r.segs) > len(best.segs) {
				best = r
			}
		}
		if best == nil {
			continue
		}
		owners := x.owners[strings.Join(best.segs, "/")]
		if len(owners) != 1 {
			continue
		}
		for id := range owners {
			ids = append(ids, id)
		}
	}
	return ids
}

// literals returns the contents of the quoted strings in s.
func literals(s string) []string {
	var out []string
	for _, m := range stringLit.FindAllStringSubmatch(s, -1) {
		for _, g := range m[1:] {
			if g != "" {
				out = append(out, g)
			}
		}
	}
	return out
}

// routeSegments normalises a declared route: parameters ({id}, {id:int},
// {*rest}, :id, <int:id>, [controller], *) become "*".
func routeSegments(r string) []string {
	r = strings.TrimPrefix(strings.TrimPrefix(r, "^"), "~")
	var out []string
	for _, s := range strings.Split(strings.TrimSuffix(r, "$"), "/") {
		switch {
		case s == "":
		case strings.ContainsAny(s, "{}:<>[]*"):
			out = append(out, "*")
		default:
			out = append(out, strings.ToLower(s))
		}
	}
	return out
}

// requestSegments normalises a request path written in a test: the scheme,
// host, query and fragment are dropped and interpolated segments ({id},
// ${id}) become "*". Literals without a slash are not requests.
func requestSegments(lit string) []string {
	if !strings.Contains(lit, "/") || strings.ContainsAny(lit, " \t") || strings.HasPrefix(lit, ".") {
		return nil
	}
	if i := strings.Index(lit, "://"); i >= 0 {
		rest := lit[i+3:]
		j := strings.Index(rest, "/")
		if j < 0 {
			return nil
		}
		lit = rest[j:]
	}
	if i := strings.IndexAny(lit, "?#"); i >= 0 {
		lit = lit[:i]
	}
	if path.Ext(lit) != "" && !strings.Contains(path.Base(lit), "{") {
		// A file path (fixtures/order.json), not a request.
		return nil
	}
	var out []string
	for _, s := range strings.Split(lit, "/") {
		switch {
		case s == "":
		case strings.ContainsAny(s, "{}$"):
			out = append(out, "*")
		default:
			out = append(out, strings.ToLower(s))
		}
	}
	return out
}

// matchesRoute reports whether request segments s start with route
// segments r, after any leading generic segments (api, v1) a base path adds.
// A route parameter matches any segment; a static route segment matches
// only the same text, so a relative route (/{id}/items, search) never
// matches a request for another resource that merely ends the same way.
func matchesRoute(s, r []string) bool {
	for i := 0; i+len(r) <= len(s); i++ {
		ok := true
		for j, seg := range r {
			if seg != "*" && seg != s[i+j] {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
		if s[i] != "api" && !versionSeg.MatchString(s[i]) {
			return false
		}
	}
	return false
}
