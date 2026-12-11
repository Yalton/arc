package registry

import (
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
)

// A registry broken by one YAML mistake stops every arc command, so the
// parse error shows the source line yaml.v3 reports and what usually causes
// that message (arc-x72).

var (
	yamlLineRe    = regexp.MustCompile(`line (\d+): (.+)`)
	unknownFieldR = regexp.MustCompile(`field (\w+) not found in type registry\.(\w+)`)
)

// syntaxHints maps a fragment of a yaml.v3 message to a likely cause.
var syntaxHints = []struct{ msg, hint string }{
	{"mapping values are not allowed", "a value contains ': '; quote it, e.g. summary: 'Holds data: rows'"},
	{"tab character", "indentation uses a tab; YAML indents with spaces only"},
	{"cannot start any token", "a value starts with a reserved character (@ ` % |); quote it"},
	{"unexpected end of stream", "a quote or bracket opened on this line is never closed"},
	{"did not find expected '-' indicator", "a line below this one is indented differently from its siblings; align it"},
	{"did not find expected key", "a line below this one is indented differently from its siblings; align it"},
	{"did not find expected ',' or ']'", "a [ ... ] list opened on this line is never closed"},
	{"could not find expected ':'", "a key is missing its ':' or a quote is never closed"},
	{"found duplicate key", "this key appears twice in the same entry; keep one"},
}

// explainParseError returns extra lines for a registry parse error: the
// reported source line(s) and a hint for each message arc recognises.
func explainParseError(data []byte, err error) string {
	lines := strings.Split(string(data), "\n")
	var b strings.Builder
	for _, m := range yamlLineRe.FindAllStringSubmatch(err.Error(), -1) {
		n, _ := strconv.Atoi(m[1])
		if n >= 1 && n <= len(lines) {
			fmt.Fprintf(&b, "\n  line %d: %s", n, strings.TrimRight(lines[n-1], "\r"))
		}
		if f := unknownFieldR.FindStringSubmatch(m[2]); f != nil {
			if s := closestField(f[2], f[1]); s != "" {
				fmt.Fprintf(&b, "\n  hint: unknown field %q; did you mean %q?", f[1], s)
			}
			continue
		}
		for _, h := range syntaxHints {
			if strings.Contains(m[2], h.msg) {
				b.WriteString("\n  hint: " + h.hint)
				break
			}
		}
	}
	return b.String()
}

// closestField returns the YAML field of registry type typeName nearest to
// name by edit distance (at most 2), or "".
func closestField(typeName, name string) string {
	t, ok := registryTypes()[typeName]
	if !ok {
		return ""
	}
	best, bestD := "", 3
	for i := 0; i < t.NumField(); i++ {
		f := yamlName(t.Field(i))
		if f == "" || f == "-" {
			continue
		}
		if d := editDistance(name, f); d < bestD {
			best, bestD = f, d
		}
	}
	return best
}

// registryTypes collects the struct types reachable from Registry by name.
func registryTypes() map[string]reflect.Type {
	out := map[string]reflect.Type{}
	var walk func(reflect.Type)
	walk = func(t reflect.Type) {
		for t.Kind() == reflect.Slice || t.Kind() == reflect.Pointer || t.Kind() == reflect.Map {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct || out[t.Name()] != nil || t.PkgPath() != reflect.TypeOf(Registry{}).PkgPath() {
			return
		}
		out[t.Name()] = t
		for i := 0; i < t.NumField(); i++ {
			walk(t.Field(i).Type)
		}
	}
	walk(reflect.TypeOf(Registry{}))
	return out
}

func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := []int{i}
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur = append(cur, min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost))
		}
		prev = cur
	}
	return prev[len(b)]
}
