package gate

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"

	"github.com/Yalton/arc/internal/gitx"
	"github.com/Yalton/arc/internal/registry"
	"github.com/Yalton/arc/internal/symbols"
)

// checkSize fails changed files over limits.file_lines and changed functions
// over limits.function_lines across 120+ languages (via Universal Ctags JSON
// mode, falling back to Go AST when ctags is absent).
//
// Growth is judged, not legacy size (arc-puk): a file or function that was
// already over its limit at the comparison commit passes while the change
// does not make it longer, so enrolling a repository with oversized legacy
// files does not fail every commit that touches one. A new file, a file or
// function that crosses the limit, and any growth past the old length fail.
// --all has no comparison commit and judges everything in full.
//
// When .arch/baseline.json baselines a legacy file, its stored ceilings are
// used instead (a strict one-way ratchet).
func checkSize(ctx *Context) ([]Finding, error) {
	lim := ctx.Reg.Limits
	if lim.FileLines <= 0 && lim.FunctionLines <= 0 {
		return nil, nil
	}
	base, _ := LoadBaseline(ctx.Root)
	var out []Finding
	for _, fc := range ctx.Changes.Files {
		if fc.Status == gitx.Deleted || ctx.Reg.IsIgnored(fc.Path) || registry.IsNotSource(fc.Path) {
			continue
		}
		fileLines, spans, ok, err := sizeMetrics(ctx, fc.Path)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}

		// If the file is baselined in .arch/baseline.json, enforce one-way ratchet.
		if base != nil && base.Files != nil && !ctx.rawFindings {
			if fb, isBaselined := base.Files[fc.Path]; isBaselined && (fb.Lines > 0 || fb.MaxFuncLines > 0) {
				out = append(out, EvalFileRatchet(fc.Path, fb, FileBaseline{
					Lines:        fileLines,
					MaxFuncLines: maxSpanLines(spans),
				}, lim.FileLines, lim.FunctionLines)...)
				continue
			}
		}

		prev := ctx.previousVersion(fc.Path, fc.OldPath)
		if lim.FileLines > 0 && fileLines > lim.FileLines {
			out = append(out, fileSizeFinding(fc.Path, fileLines, lim.FileLines, prev))
		}
		if lim.FunctionLines > 0 {
			out = append(out, longFuncFindings(fc, spans, lim.FunctionLines, prev)...)
		}
	}
	return out, nil
}

// sizeMetrics reads a file the size check judges and returns its line count
// and function spans; ok is false for modules, binaries, generated files
// (registry.SkipsGenerated) and missing files.
func sizeMetrics(ctx *Context, path string) (lines int, spans []funcSpan, ok bool, err error) {
	if _, inModule := ctx.Reg.ModuleOf(path); inModule {
		return 0, nil, false, nil
	}
	data, ok, err := ctx.ReadFile(path)
	if err != nil || !ok || bytes.IndexByte(data, 0) >= 0 {
		return 0, nil, false, err
	}
	if ctx.Reg.SkipsGenerated(path, data) {
		return 0, nil, false, nil
	}
	if ctx.Reg.Limits.FunctionLines > 0 {
		spans = functionSpans(path, data)
	}
	return countLines(data), spans, true, nil
}

// previous is a file as of the comparison commit, read on first use.
type previous struct {
	read  func() ([]byte, bool)
	data  []byte
	ok    bool
	done  bool
	spans map[string]int // function name -> longest span, lazily
}

func (p *previous) get() ([]byte, bool) {
	if !p.done {
		p.done = true
		if p.read != nil {
			p.data, p.ok = p.read()
		}
	}
	return p.data, p.ok
}

// previousVersion returns the file at the comparison commit; it reads as
// absent under --all and when there is no such commit. A renamed file is
// read from oldPath (empty when the file was not renamed).
func (ctx *Context) previousVersion(path, oldPath string) *previous {
	if ctx.All || ctx.BaseRev == "" {
		return &previous{}
	}
	if oldPath != "" {
		path = oldPath
	}
	return &previous{read: func() ([]byte, bool) {
		data, ok, err := gitx.FileAt(ctx.Root, ctx.BaseRev, path)
		return data, ok && err == nil
	}}
}

// fileSizeFinding reports a file over the limit: an error unless it was
// already over at the comparison commit and did not grow, which is noted.
func fileSizeFinding(path string, lines, limit int, prev *previous) Finding {
	if old, ok := prev.get(); ok {
		if n := countLines(old); n > limit {
			if lines <= n {
				return Finding{Severity: Info, Path: path, Entry: "limits.file_lines", Message: fmt.Sprintf(
					"%d lines, over the limit of %d before this change too; it passes because it did not grow (was %d). Split it when you next work here.", lines, limit, n)}
			}
			return Finding{Path: path, Entry: "limits.file_lines", Message: fmt.Sprintf(
				"grew from %d to %d lines; it was already over the limit of %d. Keep it at %d or fewer, or split it along the concept's responsibilities.", n, lines, limit, n)}
		}
	}
	return Finding{Path: path, Entry: "limits.file_lines", Message: fmt.Sprintf(
		"%d lines, over the limit of %d. Split it along the concept's responsibilities.", lines, limit)}
}

// longFuncFindings reports touched functions over the limit. A function
// already over the limit at the comparison commit (matched by name) passes
// while it does not grow.
func longFuncFindings(fc gitx.FileChange, spans []funcSpan, limit int, prev *previous) []Finding {
	var out []Finding
	for _, sp := range spans {
		if sp.lines <= limit || !touched(fc.Added, sp.start, sp.end) {
			continue
		}
		if was := prev.funcLines(fc.Path, sp.name); was > limit {
			if sp.lines <= was {
				continue
			}
			out = append(out, Finding{Path: fc.Path, Line: sp.start, Entry: "limits.function_lines", Message: fmt.Sprintf(
				"func %s grew from %d to %d lines; it was already over the limit of %d. Extract helpers instead of growing it.", sp.name, was, sp.lines, limit)})
			continue
		}
		out = append(out, Finding{Path: fc.Path, Line: sp.start, Entry: "limits.function_lines", Message: fmt.Sprintf(
			"func %s is %d lines, over the limit of %d. Extract helpers.", sp.name, sp.lines, limit)})
	}
	return out
}

// funcLines returns the length of the longest function named name in the
// previous version, or 0.
func (p *previous) funcLines(path, name string) int {
	if p.spans == nil {
		p.spans = map[string]int{}
		if old, ok := p.get(); ok {
			for _, sp := range functionSpans(path, old) {
				if sp.lines > p.spans[sp.name] {
					p.spans[sp.name] = sp.lines
				}
			}
		}
	}
	return p.spans[name]
}

// funcSpan is one function: its name and first and last line.
type funcSpan struct {
	name              string
	start, end, lines int
}

// functionSpans lists the functions in a file: exactly through the Go
// parser for .go files, through Universal Ctags for other languages (none
// when ctags is missing or the Go file does not parse).
func functionSpans(path string, data []byte) []funcSpan {
	if strings.HasSuffix(path, ".go") {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, data, parser.SkipObjectResolution)
		if err != nil {
			return nil
		}
		var out []funcSpan
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			start, end := fset.Position(fn.Pos()).Line, fset.Position(fn.End()).Line
			out = append(out, funcSpan{name: funcName(fn), start: start, end: end, lines: end - start + 1})
		}
		return out
	}
	spans, ok := symbols.CtagsFunctionSpans(path, data)
	if !ok {
		return nil
	}
	out := make([]funcSpan, 0, len(spans))
	for _, sp := range spans {
		out = append(out, funcSpan{name: sp.Name, start: sp.StartLine, end: sp.EndLine, lines: sp.Lines})
	}
	return out
}

func maxSpanLines(spans []funcSpan) int {
	m := 0
	for _, sp := range spans {
		m = max(m, sp.lines)
	}
	return m
}

func countLines(data []byte) int {
	if len(data) == 0 {
		return 0
	}
	n := bytes.Count(data, []byte{'\n'})
	if data[len(data)-1] != '\n' {
		n++
	}
	return n
}

func touched(added []gitx.Line, start, end int) bool {
	for _, l := range added {
		if l.Num >= start && l.Num <= end {
			return true
		}
	}
	return false
}

func funcName(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	t := fn.Recv.List[0].Type
	if s, ok := t.(*ast.StarExpr); ok {
		t = s.X
	}
	if g, ok := t.(*ast.IndexExpr); ok {
		t = g.X
	}
	if g, ok := t.(*ast.IndexListExpr); ok {
		t = g.X
	}
	if id, ok := t.(*ast.Ident); ok {
		return "(" + id.Name + ")." + fn.Name.Name
	}
	return fn.Name.Name
}
