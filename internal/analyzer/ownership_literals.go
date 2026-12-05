package analyzer

import (
	"bytes"
	"path"
	"strings"
)

// stringLiterals returns the contents of the string literals in a source
// file, skipping comments, so the data-ownership analyzer reads SQL only
// where a program can send it to a database. Prose in comments ("// Update a
// cell") and identifiers in code (`Delete(path)`) are not statements
// (arc-1ir). The scanner is lexical, not a parser: it knows the comment
// syntax of the file's language (Rust raw strings, lifetimes and nested block
// comments included), "…", '…' and `…` strings with backslash
// escapes, triple-quoted strings (Python, C# raw literals) and C# verbatim
// strings (@"…" with "" for a quote).
func stringLiterals(file string, data []byte) [][]byte {
	ext := strings.ToLower(path.Ext(file))
	hashComments := ext == ".py" || ext == ".gd"
	dashComments := ext == ".lua"
	slashComments := !hashComments && !dashComments
	backtick := ext == ".go" || ext == ".js" || ext == ".jsx" || ext == ".ts" || ext == ".tsx" ||
		ext == ".mjs" || ext == ".cjs"
	rust := ext == ".rs"
	var out [][]byte
	n := len(data)
	for i := 0; i < n; {
		c := data[i]
		switch {
		case slashComments && c == '/' && i+1 < n && data[i+1] == '/',
			hashComments && c == '#',
			dashComments && c == '-' && i+1 < n && data[i+1] == '-':
			for i < n && data[i] != '\n' {
				i++
			}
		case rust && c == '/' && i+1 < n && data[i+1] == '*':
			i = rustBlockCommentEnd(data, i)
		case slashComments && c == '/' && i+1 < n && data[i+1] == '*':
			end := strings.Index(string(data[i+2:]), "*/")
			if end < 0 {
				return out
			}
			i += end + 4
		case rust && c == 'r' || rust && c == 'b' && i+1 < n && data[i+1] == 'r':
			if c == 'b' {
				i++
			}
			lit, next, ok := rustRawString(data, i)
			if !ok {
				i++
				break
			}
			out = append(out, lit)
			i = next
		case rust && c == '\'':
			if next := rustCharLiteral(data, i); next > 0 {
				i = next
			} else {
				i++ // a lifetime
			}
		case (c == '"' || c == '\'') && i+2 < n && data[i+1] == c && data[i+2] == c:
			// Triple-quoted: Python strings, C# raw string literals.
			q := string([]byte{c, c, c})
			end := strings.Index(string(data[i+3:]), q)
			if end < 0 {
				return append(out, data[i+3:])
			}
			out = append(out, data[i+3:i+3+end])
			i += end + 6
		case c == '@' && i+1 < n && data[i+1] == '"' && ext == ".cs":
			start := i + 2
			j := start
			for j < n && (data[j] != '"' || j+1 < n && data[j+1] == '"') {
				if data[j] == '"' {
					j++ // "" is an escaped quote
				}
				j++
			}
			out = append(out, bytes.ReplaceAll(data[start:min(j, n)], []byte(`""`), []byte(`"`)))
			i = j + 1
		case c == '"' || c == '\'' || backtick && c == '`':
			start := i + 1
			j := start
			for j < n && data[j] != c {
				if data[j] == '\n' && c != '`' {
					break // unterminated: a stray quote, not a string
				}
				if data[j] == '\\' && c != '`' {
					j++ // skip the escaped byte
				}
				j++
			}
			out = append(out, data[start:min(j, n)])
			i = j + 1
		default:
			i++
		}
	}
	return out
}
