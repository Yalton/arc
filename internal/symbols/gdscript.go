package symbols

import (
	"regexp"
	"strings"
)

var (
	gdClassNameDecl  = regexp.MustCompile(`^class_name[ \t]+([A-Za-z_][A-Za-z0-9_]*)`)
	gdInnerClassDecl = regexp.MustCompile(`^class[ \t]+([A-Za-z_][A-Za-z0-9_]*)`)
	gdFuncDecl       = regexp.MustCompile(`^(?:static[ \t]+)?func[ \t]+([A-Za-z_][A-Za-z0-9_]*)[ \t]*\(`)
	gdSignalDecl     = regexp.MustCompile(`^signal[ \t]+([A-Za-z_][A-Za-z0-9_]*)`)
	gdConstDecl      = regexp.MustCompile(`^const[ \t]+([A-Za-z_][A-Za-z0-9_]*)`)
	gdEnumDecl       = regexp.MustCompile(`^enum[ \t]+([A-Za-z_][A-Za-z0-9_]*)`)
	gdExportVarDecl  = regexp.MustCompile(`^@export(?:_[A-Za-z0-9_]+)?(?:\([^)]*\))?[ \t]+var[ \t]+([A-Za-z_][A-Za-z0-9_]*)`)
)

// gdscriptSymbols extracts class_name, inner classes, non-underscore top-level
// functions, signals, constants, named enums, and @export vars from a GDScript
// file, with '##' doc comments.
func gdscriptSymbols(file string, data []byte) []Symbol {
	lines := strings.Split(string(data), "\n")
	var (
		out      []Symbol
		docLines []string
	)
	flushDoc := func() string {
		if len(docLines) == 0 {
			return ""
		}
		d := firstSentence(strings.Join(docLines, " "))
		docLines = nil
		return d
	}

	for i, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "##") {
			docLines = append(docLines, strings.TrimSpace(strings.TrimPrefix(trimmed, "##")))
			continue
		}
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			if trimmed == "" {
				docLines = nil
			}
			continue
		}
		// Only inspect top-level (column 0) declarations.
		if raw[0] == ' ' || raw[0] == '\t' {
			docLines = nil
			continue
		}

		// Strip inline comments for matching.
		code := raw
		if idx := strings.Index(code, "#"); idx >= 0 {
			code = code[:idx]
		}

		switch {
		case gdClassNameDecl.MatchString(code):
			m := gdClassNameDecl.FindStringSubmatch(code)
			out = append(out, Symbol{Name: m[1], Kind: KindClass, Doc: flushDoc(), File: file, Line: i + 1})
		case gdInnerClassDecl.MatchString(code):
			m := gdInnerClassDecl.FindStringSubmatch(code)
			if m[1][0] != '_' {
				out = append(out, Symbol{Name: m[1], Kind: KindClass, Doc: flushDoc(), File: file, Line: i + 1})
			} else {
				docLines = nil
			}
		case gdFuncDecl.MatchString(code):
			m := gdFuncDecl.FindStringSubmatch(code)
			if m[1][0] != '_' {
				out = append(out, Symbol{Name: m[1], Kind: KindFunc, Doc: flushDoc(), File: file, Line: i + 1})
			} else {
				docLines = nil
			}
		case gdSignalDecl.MatchString(code):
			m := gdSignalDecl.FindStringSubmatch(code)
			out = append(out, Symbol{Name: m[1], Kind: KindSignal, Doc: flushDoc(), File: file, Line: i + 1})
		case gdConstDecl.MatchString(code):
			m := gdConstDecl.FindStringSubmatch(code)
			if m[1][0] != '_' {
				out = append(out, Symbol{Name: m[1], Kind: KindConst, Doc: flushDoc(), File: file, Line: i + 1})
			} else {
				docLines = nil
			}
		case gdEnumDecl.MatchString(code):
			m := gdEnumDecl.FindStringSubmatch(code)
			if m[1][0] != '_' {
				out = append(out, Symbol{Name: m[1], Kind: KindType, Doc: flushDoc(), File: file, Line: i + 1})
			} else {
				docLines = nil
			}
		case gdExportVarDecl.MatchString(code):
			m := gdExportVarDecl.FindStringSubmatch(code)
			if m[1][0] != '_' {
				out = append(out, Symbol{Name: m[1], Kind: KindVar, Doc: flushDoc(), File: file, Line: i + 1})
			} else {
				docLines = nil
			}
		default:
			docLines = nil
		}
	}
	return out
}
