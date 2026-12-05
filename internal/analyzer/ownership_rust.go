package analyzer

import "bytes"

// Rust lexing for stringLiterals. Rust differs from the C-like default in
// three ways that make a plain quote scanner pair quotes wrongly: raw strings
// (r"…", r#"…"#, br#"…"#) take no escapes and may hold quotes, a lone ' is a
// lifetime ('a, 'static) as often as a char literal, and block comments nest.

// rustRawString reports a raw string starting at i (an 'r' that does not
// continue an identifier). It returns the content and the index after the
// closing delimiter; ok is false when i does not start one.
func rustRawString(data []byte, i int) (content []byte, next int, ok bool) {
	n := len(data)
	if i > 0 && isWordByte(data[i-1]) && !(data[i-1] == 'b' && (i < 2 || !isWordByte(data[i-2]))) {
		return nil, 0, false
	}
	j, hashes := i+1, 0
	for j < n && data[j] == '#' {
		hashes++
		j++
	}
	if j >= n || data[j] != '"' {
		return nil, 0, false
	}
	j++
	closer := append([]byte{'"'}, bytes.Repeat([]byte{'#'}, hashes)...)
	end := bytes.Index(data[j:], closer)
	if end < 0 {
		return data[j:], n, true
	}
	return data[j : j+end], j + end + len(closer), true
}

// rustCharLiteral returns the index after a char literal ('x', '\n',
// '\u{1F600}', '"') starting at i, or -1 when the ' is a lifetime.
func rustCharLiteral(data []byte, i int) int {
	n := len(data)
	j := i + 1
	if j >= n || data[j] == '\n' {
		return -1
	}
	if data[j] == '\\' {
		for j++; j < n && j < i+14 && data[j] != '\n'; j++ {
			if data[j] == '\'' {
				return j + 1
			}
		}
		return -1
	}
	// One UTF-8 encoded rune, then the closing quote.
	j++
	for j < n && data[j]&0xC0 == 0x80 {
		j++
	}
	if j < n && data[j] == '\'' {
		return j + 1
	}
	return -1
}

// rustBlockCommentEnd returns the index after the (nesting) block comment
// that starts at i, or len(data) when it is unterminated.
func rustBlockCommentEnd(data []byte, i int) int {
	depth := 0
	for j := i; j+1 < len(data); {
		switch {
		case data[j] == '/' && data[j+1] == '*':
			depth++
			j += 2
		case data[j] == '*' && data[j+1] == '/':
			depth--
			j += 2
			if depth == 0 {
				return j
			}
		default:
			j++
		}
	}
	return len(data)
}
