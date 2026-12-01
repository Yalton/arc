package gate

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"

	"github.com/Yalton/arc/internal/gitx"
	"github.com/Yalton/arc/internal/symbols"
)

// checkSize fails changed files over limits.file_lines and changed functions
// over limits.function_lines across 120+ languages (via Universal Ctags JSON
// mode, falling back to Go AST when ctags is absent). When .arch/baseline.json
// baselines a legacy file, it applies a strict one-way ratchet: edits that stay
// at or below the baselined ceiling pass, while any growth hard-fails.
func checkSize(ctx *Context) ([]Finding, error) {
	lim := ctx.Reg.Limits
	if lim.FileLines <= 0 && lim.FunctionLines <= 0 {
		return nil, nil
	}
	base, _ := LoadBaseline(ctx.Root)
	var out []Finding
	for _, fc := range ctx.Changes.Files {
		if fc.Status == gitx.Deleted || ctx.Reg.IsIgnored(fc.Path) {
			continue
		}
		if _, ok := ctx.Reg.ModuleOf(fc.Path); ok {
			continue
		}
		data, ok, err := ctx.ReadFile(fc.Path)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if bytes.IndexByte(data, 0) >= 0 {
			continue // binary
		}
		fileLines := countLines(data)
		var funcFindings []Finding
		maxFunc := 0
		if lim.FunctionLines > 0 {
			funcFindings, maxFunc = checkLongFuncs(fc, data, lim.FunctionLines)
		}

		// If the file is baselined in .arch/baseline.json, enforce one-way ratchet.
		if base != nil && base.Files != nil {
			if fb, isBaselined := base.Files[fc.Path]; isBaselined {
				out = append(out, EvalFileRatchet(fc.Path, fb, FileBaseline{
					Lines:        fileLines,
					MaxFuncLines: maxFunc,
				}, lim.FileLines, lim.FunctionLines)...)
				continue
			}
		}

		if lim.FileLines > 0 && fileLines > lim.FileLines {
			out = append(out, Finding{Path: fc.Path, Entry: "limits.file_lines", Message: fmt.Sprintf(
				"%d lines, over the limit of %d. Split it along the concept's responsibilities.", fileLines, lim.FileLines)})
		}
		out = append(out, funcFindings...)
	}
	return out, nil
}

func checkLongFuncs(fc gitx.FileChange, data []byte, limit int) ([]Finding, int) {
	// Prefer Go AST for .go files (exact, zero subprocess overhead); use
	// Universal Ctags JSON mode for all other languages (Python, TS/JS, C#,
	// GDScript, Rust, C/C++, Lua, etc.).
	if strings.HasSuffix(fc.Path, ".go") {
		fs := longFuncs(fc, data, limit)
		maxL := 0
		fset := token.NewFileSet()
		if f, err := parser.ParseFile(fset, fc.Path, data, parser.SkipObjectResolution); err == nil {
			for _, d := range f.Decls {
				if fn, ok := d.(*ast.FuncDecl); ok && fn.Body != nil {
					n := fset.Position(fn.End()).Line - fset.Position(fn.Pos()).Line + 1
					if n > maxL {
						maxL = n
					}
				}
			}
		}
		return fs, maxL
	}
	spans, ok := symbols.CtagsFunctionSpans(fc.Path, data)
	if !ok {
		return nil, 0
	}
	var out []Finding
	maxL := 0
	for _, sp := range spans {
		if sp.Lines > maxL {
			maxL = sp.Lines
		}
		if sp.Lines <= limit || !touched(fc.Added, sp.StartLine, sp.EndLine) {
			continue
		}
		out = append(out, Finding{
			Path:  fc.Path,
			Line:  sp.StartLine,
			Entry: "limits.function_lines",
			Message: fmt.Sprintf("func %s is %d lines, over the limit of %d. Extract helpers.",
				sp.Name, sp.Lines, limit),
		})
	}
	return out, maxL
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

// longFuncs reports Go functions longer than limit (func keyword to closing
// brace) that contain an added line. Unparseable files are skipped.
func longFuncs(fc gitx.FileChange, data []byte, limit int) []Finding {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, fc.Path, data, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	var out []Finding
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		start := fset.Position(fn.Pos()).Line
		end := fset.Position(fn.End()).Line
		n := end - start + 1
		if n <= limit || !touched(fc.Added, start, end) {
			continue
		}
		out = append(out, Finding{Path: fc.Path, Line: start, Entry: "limits.function_lines", Message: fmt.Sprintf(
			"func %s is %d lines, over the limit of %d. Extract helpers.", funcName(fn), n, limit)})
	}
	return out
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
