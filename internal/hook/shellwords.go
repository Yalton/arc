package hook

import "strings"

// shellCmd is one simple command from a shell line: its words (quotes
// removed) and the targets of its output redirections.
type shellCmd struct {
	words     []string
	redirects []string
}

// shellScanner splits a shell command line into simple commands. It is not
// a full shell parser: it understands quoting, the separators ; & | && ||
// and newlines, ( ) { } grouping, $( ) and backtick substitutions (also
// inside double quotes), output redirections, and here-documents, whose
// bodies are data and are skipped. That is enough to tell a command that
// writes a file from one that merely names it in quoted text (arc-07v).
type shellScanner struct {
	src     string
	i       int
	cmds    []shellCmd
	cur     shellCmd
	word    strings.Builder
	inWord  bool
	redir   bool     // next word is a redirect target
	heredoc []string // pending here-document delimiters
	nested  []string // command substitutions found inside double quotes
}

func parseShell(src string) []shellCmd {
	s := &shellScanner{src: src}
	s.scan()
	cmds := s.cmds
	for _, n := range s.nested {
		cmds = append(cmds, parseShell(n)...)
	}
	return cmds
}

func (s *shellScanner) scan() {
	for s.i < len(s.src) {
		c := s.src[s.i]
		switch {
		case c == '\'':
			s.single()
		case c == '"':
			s.double()
		case c == '\\':
			s.escape()
		case c == '\n':
			s.endCmd()
			s.i++
			s.skipHeredocs()
		case c == ' ' || c == '\t':
			s.endWord()
			s.i++
		case c == '$' && s.peek(1) == '(':
			s.endCmd()
			s.i += 2
		case strings.IndexByte(";&|(){}`", c) >= 0:
			s.endCmd()
			s.i++
		case c == '<':
			s.input()
		case c == '>':
			s.output()
		case c >= '0' && c <= '9' && !s.inWord && s.redirectAfterDigits():
			// "2>file": the fd number is part of the redirection, not a word.
		default:
			s.add(c)
			s.i++
		}
	}
	s.endCmd()
}

func (s *shellScanner) peek(n int) byte {
	if s.i+n < len(s.src) {
		return s.src[s.i+n]
	}
	return 0
}

func (s *shellScanner) add(c byte) {
	s.word.WriteByte(c)
	s.inWord = true
}

func (s *shellScanner) single() {
	end := strings.IndexByte(s.src[s.i+1:], '\'')
	if end < 0 {
		end = len(s.src) - s.i - 1
	}
	s.word.WriteString(s.src[s.i+1 : s.i+1+end])
	s.inWord = true
	s.i += end + 2
}

func (s *shellScanner) double() {
	s.inWord = true
	s.i++
	for s.i < len(s.src) && s.src[s.i] != '"' {
		c := s.src[s.i]
		switch {
		case c == '\\' && s.i+1 < len(s.src):
			s.word.WriteByte(s.src[s.i+1])
			s.i += 2
		case c == '$' && s.peek(1) == '(':
			s.nested = append(s.nested, s.until(s.i+2, ')'))
		case c == '`':
			s.nested = append(s.nested, s.until(s.i+1, '`'))
		default:
			s.word.WriteByte(c)
			s.i++
		}
	}
	s.i++
}

// until returns src from start up to the matching close byte (nesting
// parentheses for ')') and moves past it.
func (s *shellScanner) until(start int, close byte) string {
	depth := 0
	for j := start; j < len(s.src); j++ {
		switch s.src[j] {
		case '(':
			depth++
		case close:
			if close == ')' && depth > 0 {
				depth--
				continue
			}
			s.i = j + 1
			return s.src[start:j]
		}
	}
	s.i = len(s.src)
	return s.src[start:]
}

func (s *shellScanner) escape() {
	if s.i+1 < len(s.src) && s.src[s.i+1] != '\n' {
		s.add(s.src[s.i+1])
	}
	s.i += 2
}

func (s *shellScanner) input() {
	s.endWord()
	if strings.HasPrefix(s.src[s.i:], "<<<") {
		s.i += 3
		return
	}
	if strings.HasPrefix(s.src[s.i:], "<<") {
		s.i += 2
		if s.peek(0) == '-' {
			s.i++
		}
		s.heredoc = append(s.heredoc, s.readWord())
		return
	}
	s.i++
}

func (s *shellScanner) output() {
	s.endWord()
	s.i++
	if c := s.peek(0); c == '>' || c == '|' {
		s.i++
	}
	if s.peek(0) == '&' {
		// >&2 duplicates a descriptor; no file is written.
		s.i++
		for s.i < len(s.src) && (s.src[s.i] >= '0' && s.src[s.i] <= '9' || s.src[s.i] == '-') {
			s.i++
		}
		return
	}
	s.redir = true
}

// redirectAfterDigits handles "2>" and "&>" style prefixes: when digits are
// followed by '>' or '<', it skips the digits so the redirection is parsed.
func (s *shellScanner) redirectAfterDigits() bool {
	j := s.i
	for j < len(s.src) && s.src[j] >= '0' && s.src[j] <= '9' {
		j++
	}
	if j < len(s.src) && (s.src[j] == '>' || s.src[j] == '<') {
		s.i = j
		return true
	}
	return false
}

// readWord reads one here-document delimiter word, quotes removed.
func (s *shellScanner) readWord() string {
	for s.i < len(s.src) && (s.src[s.i] == ' ' || s.src[s.i] == '\t') {
		s.i++
	}
	var b strings.Builder
	for s.i < len(s.src) && strings.IndexByte(" \t\n;&|<>()", s.src[s.i]) < 0 {
		if c := s.src[s.i]; c != '\'' && c != '"' && c != '\\' {
			b.WriteByte(c)
		}
		s.i++
	}
	return b.String()
}

// skipHeredocs moves past the bodies of here-documents opened on the line
// that just ended.
func (s *shellScanner) skipHeredocs() {
	for _, delim := range s.heredoc {
		for s.i < len(s.src) {
			end := strings.IndexByte(s.src[s.i:], '\n')
			line := s.src[s.i:]
			if end >= 0 {
				line = s.src[s.i : s.i+end]
				s.i += end + 1
			} else {
				s.i = len(s.src)
			}
			if strings.TrimLeft(line, "\t") == delim {
				break
			}
		}
	}
	s.heredoc = nil
}

func (s *shellScanner) endWord() {
	if !s.inWord {
		return
	}
	w := s.word.String()
	s.word.Reset()
	s.inWord = false
	if s.redir {
		s.cur.redirects = append(s.cur.redirects, w)
		s.redir = false
		return
	}
	s.cur.words = append(s.cur.words, w)
}

func (s *shellScanner) endCmd() {
	s.endWord()
	s.redir = false
	if len(s.cur.words) > 0 || len(s.cur.redirects) > 0 {
		s.cmds = append(s.cmds, s.cur)
	}
	s.cur = shellCmd{}
}
