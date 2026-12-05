package rules

import (
	"bytes"
	"regexp"
	"unicode/utf8"
)

// rustTestAttr matches the attribute lines that mark the next Rust item as
// test code: #[cfg(test)], #[test] and runner attributes such as
// #[tokio::test] or #[tokio::test(flavor = "multi_thread")].
var rustTestAttr = regexp.MustCompile(`^\s*#\[\s*(cfg\(test\)|test|[A-Za-z_][\w]*(::[A-Za-z_]\w*)*::test(\(.*\))?)\s*\]`)

// rustInnerTestAttr marks the whole file as test code.
var rustInnerTestAttr = regexp.MustCompile(`^\s*#!\[\s*cfg\(test\)\s*\]`)

// rustTestLines returns the 1-based lines of a Rust source file that are
// test code: the item (module, fn, impl) that follows a test attribute,
// through its closing brace, or the whole file for #![cfg(test)]. It is a
// lexical scan (strings, comments and char literals are skipped when
// matching braces), not a parser, so it is best effort.
func rustTestLines(src []byte) map[int]bool {
	lines := bytes.Split(src, []byte("\n"))
	starts := make([]int, len(lines)) // byte offset of each line
	off := 0
	for i, l := range lines {
		starts[i] = off
		off += len(l) + 1
	}
	out := map[int]bool{}
	for i := 0; i < len(lines); i++ {
		switch {
		case rustInnerTestAttr.Match(lines[i]):
			for n := 1; n <= len(lines); n++ {
				out[n] = true
			}
			return out
		case rustTestAttr.Match(lines[i]):
			end := rustItemEnd(src, starts[i]+len(lines[i]))
			last := i
			for last+1 < len(lines) && starts[last+1] <= end {
				last++
			}
			for n := i; n <= last; n++ {
				out[n+1] = true
			}
			i = last
		}
	}
	return out
}

// rustItemEnd returns the offset just after the item that starts at pos
// (after its attributes): the matching close of its first top-level brace,
// or its terminating semicolon.
func rustItemEnd(src []byte, pos int) int {
	depth := 0
	for pos < len(src) {
		next, skipped := rustSkipLiteral(src, pos)
		if skipped {
			pos = next
			continue
		}
		switch src[pos] {
		case '{':
			depth++
		case '}':
			depth--
			if depth <= 0 {
				return pos + 1
			}
		case ';':
			if depth == 0 {
				return pos + 1
			}
		}
		pos++
	}
	return len(src)
}

// rustSkipLiteral skips a comment, string, raw string or char literal that
// starts at pos and returns the offset after it.
func rustSkipLiteral(src []byte, pos int) (int, bool) {
	c := src[pos]
	switch {
	case c == '/' && pos+1 < len(src) && src[pos+1] == '/':
		if n := bytes.IndexByte(src[pos:], '\n'); n >= 0 {
			return pos + n, true
		}
		return len(src), true
	case c == '/' && pos+1 < len(src) && src[pos+1] == '*':
		depth := 0
		for i := pos; i+1 < len(src); i++ {
			switch {
			case src[i] == '/' && src[i+1] == '*':
				depth++
				i++
			case src[i] == '*' && src[i+1] == '/':
				depth--
				i++
				if depth == 0 {
					return i + 1, true
				}
			}
		}
		return len(src), true
	case c == '"':
		return rustSkipString(src, pos+1), true
	case c == 'r' && (pos == 0 || !isIdentByte(src[pos-1])):
		if n, ok := rustSkipRaw(src, pos); ok {
			return n, true
		}
	case c == '\'':
		return rustSkipChar(src, pos), true
	}
	return pos, false
}

func rustSkipString(src []byte, pos int) int {
	for pos < len(src) {
		switch src[pos] {
		case '\\':
			pos++
		case '"':
			return pos + 1
		}
		pos++
	}
	return len(src)
}

// rustSkipRaw skips r"..." and r#"..."# strings.
func rustSkipRaw(src []byte, pos int) (int, bool) {
	i := pos + 1
	hashes := 0
	for i < len(src) && src[i] == '#' {
		hashes++
		i++
	}
	if i >= len(src) || src[i] != '"' {
		return pos, false
	}
	closer := append([]byte{'"'}, bytes.Repeat([]byte{'#'}, hashes)...)
	if n := bytes.Index(src[i+1:], closer); n >= 0 {
		return i + 1 + n + len(closer), true
	}
	return len(src), true
}

// rustSkipChar skips a char literal ('x', '\n', '{'); a lifetime ('a) skips
// only the quote.
func rustSkipChar(src []byte, pos int) int {
	if pos+1 >= len(src) {
		return pos + 1
	}
	if src[pos+1] == '\\' {
		if n := bytes.IndexByte(src[pos+2:], '\''); n >= 0 {
			return pos + 2 + n + 1
		}
		return pos + 1
	}
	_, size := utf8.DecodeRune(src[pos+1:])
	if pos+1+size < len(src) && src[pos+1+size] == '\'' {
		return pos + 1 + size + 1
	}
	return pos + 1
}

func isIdentByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}
