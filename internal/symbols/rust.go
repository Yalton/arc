package symbols

import (
	"regexp"
	"strings"
)

var (
	// rustItem matches a pub or pub(crate) item declaration after its
	// qualifiers (const fn, async fn, unsafe fn, extern "C" fn).
	rustItem = regexp.MustCompile(`^pub(?:\(crate\))?\s+(?:(?:const|async|unsafe|default)\s+|extern\s+(?:"[^"]*"\s+)?)*(fn|struct|enum|union|trait|type|const|static|mod)\s+(?:mut\s+)?([A-Za-z_][A-Za-z0-9_]*)`)
	rustImpl = regexp.MustCompile(`^(?:unsafe\s+)?impl\b`)
	rustMod  = regexp.MustCompile(`^(?:pub(?:\([^)]*\))?\s+)?mod\s+[A-Za-z_]`)
	rustStr  = regexp.MustCompile(`"(?:\\.|[^"\\])*"`)
	rustChar = regexp.MustCompile(`'(?:\\.|[^'\\])'`)
)

// Rust block kinds on the brace stack.
const (
	rustBlockOther = iota
	rustBlockMod
	rustBlockImpl
)

type rustBlock struct {
	kind     int
	typeName string // inherent impl's type; "" for trait impls
}

// rustSymbols extracts the pub and pub(crate) items of a Rust file: functions,
// types (struct, enum, union, type alias), traits, consts and statics at
// module level (inline modules included) and pub methods of inherent impl
// blocks, named Type.method, with the first sentence of their /// doc.
// #[cfg(test)] modules are skipped. It is a line scanner that tracks braces
// with strings, char literals and comments removed, so it is best effort for
// unusual layouts.
func rustSymbols(file string, data []byte) []Symbol {
	var (
		out       []Symbol
		docLines  []string
		stack     []rustBlock
		pending   = rustBlock{kind: rustBlockOther}
		hasPend   bool
		testAttr  bool
		inComment bool
	)
	moduleLevel := func() bool {
		for _, b := range stack {
			if b.kind != rustBlockMod {
				return false
			}
		}
		return true
	}
	for i, raw := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(raw)
		if !inComment && strings.HasPrefix(trimmed, "///") {
			docLines = append(docLines, strings.TrimSpace(strings.TrimPrefix(trimmed, "///")))
			continue
		}
		code := rustCode(raw, &inComment)
		t := strings.TrimSpace(code)
		switch {
		case t == "":
			if trimmed == "" {
				docLines = nil
			}
		case strings.HasPrefix(t, "#[") || strings.HasPrefix(t, "#!["):
			if strings.Contains(strings.ReplaceAll(t, " ", ""), "cfg(test)") {
				testAttr = true
			}
		default:
			top := len(stack) == 0 || moduleLevel()
			inImpl := len(stack) > 0 && stack[len(stack)-1].kind == rustBlockImpl && moduleLevelBelow(stack)
			if m := rustItem.FindStringSubmatch(t); m != nil && (top || inImpl) && !testAttr {
				if s, ok := rustSymbol(m[1], m[2], file, i+1, inImpl, stack); ok {
					s.Doc = docOf(docLines)
					out = append(out, s)
				}
			}
			switch {
			case rustImpl.MatchString(t):
				pending, hasPend = rustBlock{kind: rustBlockImpl, typeName: rustImplType(t)}, true
			case rustMod.MatchString(t) && !testAttr:
				pending, hasPend = rustBlock{kind: rustBlockMod}, true
			case !hasPend:
				pending = rustBlock{kind: rustBlockOther}
			}
			testAttr = false
			docLines = nil
		}
		for _, c := range code {
			switch c {
			case '{':
				stack = append(stack, pending)
				pending, hasPend = rustBlock{kind: rustBlockOther}, false
			case '}':
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
				}
			case ';':
				if !hasPend || pending.kind != rustBlockImpl {
					pending, hasPend = rustBlock{kind: rustBlockOther}, false
				}
			}
		}
	}
	return out
}

func moduleLevelBelow(stack []rustBlock) bool {
	for _, b := range stack[:len(stack)-1] {
		if b.kind != rustBlockMod {
			return false
		}
	}
	return true
}

func rustSymbol(item, name, file string, line int, inImpl bool, stack []rustBlock) (Symbol, bool) {
	if inImpl {
		typ := stack[len(stack)-1].typeName
		if item != "fn" || typ == "" {
			if item == "const" && typ != "" {
				return Symbol{Name: typ + "." + name, Kind: KindConst, File: file, Line: line}, true
			}
			return Symbol{}, false
		}
		return Symbol{Name: typ + "." + name, Kind: KindMethod, File: file, Line: line}, true
	}
	kind := map[string]string{
		"fn": KindFunc, "struct": KindType, "enum": KindType, "union": KindType,
		"type": KindType, "trait": KindInterface, "const": KindConst, "static": KindVar,
	}[item]
	if kind == "" { // pub mod: a namespace, not a provided symbol
		return Symbol{}, false
	}
	return Symbol{Name: name, Kind: kind, File: file, Line: line}, true
}

// rustImplType returns the type an inherent impl block is for, without
// generics or path ("impl<T> foo::Bar<T> {" gives Bar), or "" for a trait
// impl ("impl Display for Bar").
func rustImplType(t string) string {
	rest := strings.TrimSpace(t[strings.Index(t, "impl")+len("impl"):])
	if strings.HasPrefix(rest, "<") {
		depth := 0
		for i, c := range rest {
			if c == '<' {
				depth++
			} else if c == '>' {
				depth--
				if depth == 0 {
					rest = rest[i+1:]
					break
				}
			}
		}
	}
	for _, stop := range []string{"{", " where ", "\twhere "} {
		if i := strings.Index(rest, stop); i >= 0 {
			rest = rest[:i]
		}
	}
	rest = strings.TrimSpace(rest)
	if strings.HasSuffix(rest, " where") {
		rest = strings.TrimSuffix(rest, " where")
	}
	if strings.Contains(rest, " for ") || rest == "" {
		return ""
	}
	if i := strings.Index(rest, "<"); i >= 0 {
		rest = rest[:i]
	}
	if i := strings.LastIndex(rest, "::"); i >= 0 {
		rest = rest[i+2:]
	}
	return strings.TrimLeft(strings.TrimSpace(rest), "&")
}

// rustCode returns the code of one line with string and char literals
// emptied and comments removed; inComment carries /* */ across lines.
func rustCode(line string, inComment *bool) string {
	line = rustStr.ReplaceAllString(line, `""`)
	line = rustChar.ReplaceAllString(line, `' '`)
	var b strings.Builder
	for i := 0; i < len(line); i++ {
		if *inComment {
			if strings.HasPrefix(line[i:], "*/") {
				*inComment = false
				i++
			}
			continue
		}
		if strings.HasPrefix(line[i:], "//") {
			break
		}
		if strings.HasPrefix(line[i:], "/*") {
			*inComment = true
			i++
			continue
		}
		b.WriteByte(line[i])
	}
	return b.String()
}

func docOf(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return firstSentence(strings.Join(lines, " "))
}
