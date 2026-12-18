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

// addFile records the routes code file f of component id declares.
func (x *routeIndex) addFile(id string, data []byte) {
	for _, line := range strings.Split(string(data), "\n") {
		attr := strings.Contains(line, "[Route(") || strings.Contains(line, "[Http")
		if !attr && !hasRouteMarker(line) {
			continue
		}
		for _, lit := range literals(line) {
			if !routeChars.MatchString(lit) || !(strings.Contains(lit, "/") || attr) {
				continue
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
// file data request. Each literal credits only its best match (the most
// identifying static segments, then the longest route), so a test of
// /shops/{id}/orders/{o}/items does not also prove /shops/{id}/orders; a
// route declared by several components credits none of them.
func (x *routeIndex) covered(data []byte) []string {
	if len(x.routes) == 0 {
		return nil
	}
	var ids []string
	for _, lit := range literals(string(data)) {
		segs := requestSegments(lit)
		if len(segs) == 0 {
			continue
		}
		var best *route
		for i := range x.routes {
			r := &x.routes[i]
			if !containsRun(segs, r.segs) {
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
	if !strings.Contains(lit, "/") || strings.ContainsAny(lit, " \t") {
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

// containsRun reports whether route segments r occur as a contiguous run in
// request segments s. A route parameter matches any segment; a static route
// segment matches only the same text.
func containsRun(s, r []string) bool {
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
	}
	return false
}
