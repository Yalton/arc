package analyzer

import (
	"regexp"
	"strconv"
	"strings"
)

// Request URLs built in test code (arc-ql7). Tests rarely spell a request
// as one literal: they concatenate a base and an id ("/shops/" + id +
// "/coupons"), interpolate a constant ($"{ShopUrl}/returns"), or call a
// helper (Url("coupons")). requestBuilder turns those back into request
// strings, with unknown parts as parameters, so the route match sees the
// whole path. Constants and helpers are collected from every test file,
// since shared test helpers often live in their own file.

var (
	// constDecl matches NAME = "literal" and NAME => "literal" (C#
	// constants and expression-bodied properties, JS/TS/Python/Go
	// assignments), capturing the name and the literal.
	constDecl = regexp.MustCompile("(?m)\\b([A-Za-z_]\\w*)\\s*(?::=|=>|=)\\s*[$@]*(\"(?:[^\"\\\\\\n]|\\\\.)*\"|'(?:[^'\\\\\\n]|\\\\.)*'|`[^`]*`)\\s*(?:[;,)]|$)")
	// helperDecl matches a function or lambda that returns one string
	// built from its parameters: Url(string rest) => $"/x/{rest}",
	// const url = (rest) => `/x/${rest}`, function url(rest) { return ... }.
	helperDecl  = regexp.MustCompile("\\b([A-Za-z_]\\w*)\\s*(?:=\\s*(?:async\\s+)?)?(?:function\\s*)?\\(([^()]*)\\)\\s*(?::\\s*[\\w<>]+\\s*)?(?:=>|\\{\\s*return)\\s*[$@]*(\"(?:[^\"\\\\\\n]|\\\\.)*\"|'(?:[^'\\\\\\n]|\\\\.)*'|`[^`]*`)")
	helperFunc  = regexp.MustCompile(`\bfunction\s+([A-Za-z_]\w*)\s*\(([^()]*)\)\s*(?::\s*[\w<>]+\s*)?\{\s*return\s*[$@]*("(?:[^"\\\n]|\\.)*"|'(?:[^'\\\n]|\\.)*'|` + "`[^`]*`" + `)`)
	placeholder = regexp.MustCompile(`\$?\{\s*([A-Za-z_][\w.]*)\s*(?::[^{}]*)?\}`)
	concatRun   = regexp.MustCompile(`(?:\x00\d+\x00|[A-Za-z_][\w.]*(?:\([^()]*\))?)(?:\s*\+\s*(?:\x00\d+\x00|[A-Za-z_][\w.]*(?:\([^()]*\))?))+`)
	concatOp    = regexp.MustCompile(`\x00\d+\x00|[A-Za-z_][\w.]*(?:\([^()]*\))?`)
	litMarker   = regexp.MustCompile(`\x00(\d+)\x00`)
)

type urlHelper struct {
	params   []string
	template string
	call     *regexp.Regexp // a call of the helper, capturing its arguments
}

// requestBuilder holds the string constants and URL helpers of the test
// files.
type requestBuilder struct {
	consts  map[string]string // name -> value; "" when names disagree
	helpers map[string]urlHelper
}

func newRequestBuilder() *requestBuilder {
	return &requestBuilder{consts: map[string]string{}, helpers: map[string]urlHelper{}}
}

// learn records the constants and helpers test file data declares. A name
// declared with two different values is dropped.
func (b *requestBuilder) learn(data []byte) {
	text := string(data)
	for _, m := range constDecl.FindAllStringSubmatch(text, -1) {
		val := unquote(m[2])
		if !strings.Contains(val, "/") {
			continue
		}
		if old, ok := b.consts[m[1]]; ok && old != val {
			b.consts[m[1]] = ""
			continue
		}
		b.consts[m[1]] = val
	}
	for _, re := range []*regexp.Regexp{helperDecl, helperFunc} {
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			tmpl := unquote(m[3])
			if !strings.Contains(tmpl, "/") {
				continue
			}
			call := regexp.MustCompile(`\b` + regexp.QuoteMeta(m[1]) + `\s*\(([^()]*)\)`)
			b.helpers[m[1]] = urlHelper{params: paramNames(m[2]), template: tmpl, call: call}
		}
	}
}

// requests returns the request strings a line of test code holds: its
// literals with known constants filled in, its concatenations joined, and
// its helper calls expanded.
func (b *requestBuilder) requests(line string) []string {
	lits := literals(line)
	var out []string
	for _, l := range lits {
		out = append(out, b.fill(l, 0))
	}
	masked, parts := maskLiterals(line)
	for _, run := range concatRun.FindAllString(masked, -1) {
		if !strings.Contains(run, "\x00") {
			continue
		}
		var sb strings.Builder
		for _, op := range concatOp.FindAllString(run, -1) {
			sb.WriteString(b.operand(op, parts))
		}
		out = append(out, sb.String())
	}
	for _, h := range b.helpers {
		for _, m := range h.call.FindAllStringSubmatch(masked, -1) {
			out = append(out, b.expand(h, splitArgs(m[1]), parts))
		}
	}
	return out
}

// operand returns the text one operand of a concatenation stands for.
func (b *requestBuilder) operand(op string, parts []string) string {
	if m := litMarker.FindStringSubmatch(op); m != nil {
		return b.fill(parts[mustAtoi(m[1])], 0)
	}
	if i := strings.IndexByte(op, '('); i >= 0 {
		if h, ok := b.helpers[lastIdent(op[:i])]; ok {
			return b.expand(h, splitArgs(op[i+1:len(op)-1]), parts)
		}
		return "{x}"
	}
	if v := b.consts[lastIdent(op)]; v != "" {
		return b.fill(v, 1)
	}
	return "{x}"
}

// expand fills a helper's template with its call arguments.
func (b *requestBuilder) expand(h urlHelper, args []string, parts []string) string {
	vals := map[string]string{}
	for i, p := range h.params {
		if i < len(args) {
			vals[p] = b.operand(strings.TrimSpace(args[i]), parts)
		}
	}
	s := placeholder.ReplaceAllStringFunc(h.template, func(ph string) string {
		name := placeholder.FindStringSubmatch(ph)[1]
		if v, ok := vals[name]; ok {
			return v
		}
		return ph
	})
	return b.fill(s, 0)
}

// fill replaces placeholders naming known constants ({ShopUrl},
// ${SHOP}, {Routes.Shop}) with their values.
func (b *requestBuilder) fill(s string, depth int) string {
	if depth > 2 || !strings.Contains(s, "{") {
		return s
	}
	return placeholder.ReplaceAllStringFunc(s, func(ph string) string {
		if v := b.consts[lastIdent(placeholder.FindStringSubmatch(ph)[1])]; v != "" {
			return b.fill(v, depth+1)
		}
		return ph
	})
}

// maskLiterals replaces each string literal in line with \x00N\x00 and
// returns the literals' contents by N.
func maskLiterals(line string) (string, []string) {
	var parts []string
	masked := stringLit.ReplaceAllStringFunc(line, func(l string) string {
		parts = append(parts, unquote(l))
		return "\x00" + strconv.Itoa(len(parts)-1) + "\x00"
	})
	// A $ or @ prefix of a C# literal is not an operand.
	masked = strings.NewReplacer("$\x00", "\x00", "@\x00", "\x00").Replace(masked)
	return masked, parts
}

func unquote(l string) string {
	if len(l) >= 2 {
		return l[1 : len(l)-1]
	}
	return l
}

// paramNames returns the parameter names of a parameter list in C# (string
// rest), TS (rest: string) or JS/Python (rest) style.
func paramNames(list string) []string {
	var out []string
	for _, p := range strings.Split(list, ",") {
		p = strings.TrimSpace(p)
		if i := strings.IndexAny(p, ":="); i >= 0 {
			p = strings.TrimSpace(p[:i])
		}
		if f := strings.Fields(p); len(f) > 0 {
			out = append(out, strings.TrimLeft(f[len(f)-1], "?"))
		}
	}
	return out
}

func splitArgs(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return strings.Split(s, ",")
}

func lastIdent(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		return s[i+1:]
	}
	return s
}

func mustAtoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
