package symbols

import (
	"regexp"
	"strings"
)

var (
	// csTypeDecl matches public class/interface/struct/record/enum declarations.
	csTypeDecl = regexp.MustCompile(`^[ \t]*(?:public|protected[ \t]+internal)[ \t]+(?:(?:abstract|sealed|static|partial|readonly|ref|new|unsafe)[ \t]+)*(class|interface|struct|record(?:[ \t]+(?:class|struct))?|enum)[ \t]+([A-Za-z_][A-Za-z0-9_]*)`)
	// csDelegateDecl matches public delegate declarations.
	csDelegateDecl = regexp.MustCompile(`^[ \t]*(?:public|protected[ \t]+internal)[ \t]+delegate[ \t]+[^;(]+[ \t]+([A-Za-z_][A-Za-z0-9_]*)[ \t]*(?:<[^>]+>)?[ \t]*\(`)
	// csConstDecl matches public const declarations inside a type.
	csConstDecl = regexp.MustCompile(`^[ \t]*(?:public|protected[ \t]+internal)[ \t]+const[ \t]+[^=;]+[ \t]+([A-Za-z_][A-Za-z0-9_]*)[ \t]*=`)
	// csMethodDecl matches public methods inside a class/struct/record.
	csMethodDecl = regexp.MustCompile(`^[ \t]*(?:public|protected[ \t]+internal)[ \t]+(?:(?:static|virtual|override|abstract|async|extern|new|sealed|unsafe|partial)[ \t]+)*(?:[A-Za-z_][A-Za-z0-9_.<>,\[\]? \t]*?[ \t]+)([A-Za-z_][A-Za-z0-9_]*)[ \t]*(?:<[^>]+>)?[ \t]*\(`)
	// csIfaceMethod matches implicitly public methods inside an interface.
	csIfaceMethod = regexp.MustCompile(`^[ \t]*(?:(?:public|static|virtual|abstract|async|new)[ \t]+)*(?:[A-Za-z_][A-Za-z0-9_.<>,\[\]? \t]*?[ \t]+)([A-Za-z_][A-Za-z0-9_]*)[ \t]*(?:<[^>]+>)?[ \t]*\(`)
	// csXMLTag strips XML doc tags like <summary> and </summary>.
	csXMLTag = regexp.MustCompile(`<[^>]+>`)
)

type csScope struct {
	name      string
	isIface   bool
	bodyDepth int // brace depth of the type's body
	pending   bool
}

// csharpSymbols extracts public types, interfaces, delegates, constants, and
// methods from a C# source file, along with XML doc summaries.
func csharpSymbols(file string, data []byte) []Symbol {
	lines := strings.Split(string(data), "\n")
	var (
		out      []Symbol
		scopes   []csScope
		depth    int
		inBlock  bool
		docLines []string
	)

	flushDoc := func() string {
		if len(docLines) == 0 {
			return ""
		}
		raw := strings.Join(docLines, " ")
		docLines = nil
		raw = csXMLTag.ReplaceAllString(raw, " ")
		return firstSentence(raw)
	}

	for i, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if !inBlock && strings.HasPrefix(trimmed, "///") {
			docLines = append(docLines, strings.TrimSpace(strings.TrimPrefix(trimmed, "///")))
			continue
		}
		if !inBlock && (strings.HasPrefix(trimmed, "[") || trimmed == "") {
			// Attributes above a declaration preserve docLines; blank line resets them.
			if trimmed == "" {
				docLines = nil
			}
			continue
		}

		code, stillBlock := csStripLine(raw, inBlock)
		inBlock = stillBlock
		openB, closeB := countBraces(code)

		// If a pending type scope opened its brace on this line, record bodyDepth.
		if len(scopes) > 0 && scopes[len(scopes)-1].pending && openB > 0 {
			scopes[len(scopes)-1].bodyDepth = depth + 1
			scopes[len(scopes)-1].pending = false
		}

		cur := (*csScope)(nil)
		if len(scopes) > 0 && !scopes[len(scopes)-1].pending && depth == scopes[len(scopes)-1].bodyDepth {
			cur = &scopes[len(scopes)-1]
		}

		matched := false
		if m := csTypeDecl.FindStringSubmatch(code); m != nil {
			kindWord, name := m[1], m[2]
			kind := KindType
			isIface := false
			switch {
			case kindWord == "class":
				kind = KindClass
			case kindWord == "interface":
				kind = KindInterface
				isIface = true
			}
			fullName := name
			if cur != nil {
				fullName = cur.name + "." + name
			}
			out = append(out, Symbol{
				Name: fullName,
				Kind: kind,
				Doc:  flushDoc(),
				File: file,
				Line: i + 1,
			})
			sc := csScope{name: fullName, isIface: isIface}
			if openB > 0 {
				sc.bodyDepth = depth + 1
			} else if !strings.Contains(code, ";") {
				sc.pending = true
			}
			if openB > 0 || sc.pending {
				scopes = append(scopes, sc)
			}
			matched = true
		} else if m := csDelegateDecl.FindStringSubmatch(code); m != nil {
			name := m[1]
			if cur != nil {
				name = cur.name + "." + name
			}
			out = append(out, Symbol{
				Name: name,
				Kind: KindType,
				Doc:  flushDoc(),
				File: file,
				Line: i + 1,
			})
			matched = true
		} else if cur != nil {
			if m := csConstDecl.FindStringSubmatch(code); m != nil {
				out = append(out, Symbol{
					Name: cur.name + "." + m[1],
					Kind: KindConst,
					Doc:  flushDoc(),
					File: file,
					Line: i + 1,
				})
				matched = true
			} else if m := csMethodDecl.FindStringSubmatch(code); m != nil && !csKeyword(m[1]) {
				out = append(out, Symbol{
					Name: cur.name + "." + m[1],
					Kind: KindMethod,
					Doc:  flushDoc(),
					File: file,
					Line: i + 1,
				})
				matched = true
			} else if cur.isIface {
				if m := csIfaceMethod.FindStringSubmatch(code); m != nil && !csKeyword(m[1]) {
					out = append(out, Symbol{
						Name: cur.name + "." + m[1],
						Kind: KindMethod,
						Doc:  flushDoc(),
						File: file,
						Line: i + 1,
					})
					matched = true
				}
			}
		}

		if !matched && strings.TrimSpace(code) != "" {
			docLines = nil
		}

		depth += openB - closeB
		if depth < 0 {
			depth = 0
		}
		for len(scopes) > 0 && !scopes[len(scopes)-1].pending && depth < scopes[len(scopes)-1].bodyDepth {
			scopes = scopes[:len(scopes)-1]
		}
	}
	return out
}

func csKeyword(name string) bool {
	switch name {
	case "if", "for", "foreach", "while", "switch", "catch", "using", "lock", "return", "new", "nameof", "typeof":
		return true
	}
	return false
}

func csStripLine(line string, inBlock bool) (string, bool) {
	var b strings.Builder
	n := len(line)
	for i := 0; i < n; i++ {
		if inBlock {
			if line[i] == '*' && i+1 < n && line[i+1] == '/' {
				inBlock = false
				i++
			}
			continue
		}
		switch {
		case line[i] == '/' && i+1 < n && line[i+1] == '/':
			return b.String(), false
		case line[i] == '/' && i+1 < n && line[i+1] == '*':
			inBlock = true
			i++
		case line[i] == '"' || line[i] == '\'':
			q := line[i]
			b.WriteByte(' ')
			i++
			for i < n && line[i] != q {
				if line[i] == '\\' && i+1 < n {
					i++
				}
				i++
			}
		default:
			b.WriteByte(line[i])
		}
	}
	return b.String(), inBlock
}

func countBraces(s string) (open, close int) {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{':
			open++
		case '}':
			close++
		}
	}
	return open, close
}
