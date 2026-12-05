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
// inside double quotes), output redirections, and here-documents. A
// here-document body is data, except that a shell or interpreter reading it
// runs it, and an unquoted body expands $( ) and backticks. That is enough
// to tell a command that writes a file from one that merely names it in
// quoted text (arc-07v).
type shellScanner struct {
	src     string
	i       int
	cmds    []shellCmd
	cur     shellCmd
	word    strings.Builder
	inWord  bool
	redir   bool      // next word is a redirect target
	heredoc []heredoc // here-documents opened on the current line
	bodies  []heredoc // here-documents read so far, with their bodies
	nested  []string  // command substitutions found inside double quotes
}

type heredoc struct {
	delim  string
	quoted bool // a quoted delimiter turns off expansion in the body
	owner  int  // index in cmds of the command reading the body
	body   string
}

func parseShell(src string) []shellCmd {
	s := &shellScanner{src: src}
	s.scan()
	cmds := s.cmds
	for _, n := range s.nested {
		cmds = append(cmds, parseShell(n)...)
	}
	for _, h := range s.bodies {
		cmds = append(cmds, h.commands(cmds)...)
	}
	return cmds
}

// commands returns what a here-document body runs: the body itself when a
// shell or interpreter reads it (as if passed with -c), and otherwise the
// command substitutions an unquoted body expands.
func (h heredoc) commands(cmds []shellCmd) []shellCmd {
	if h.owner < len(cmds) {
		words := cmds[h.owner].words
		for len(words) > 0 && isAssignment(words[0]) {
			words = words[1:]
		}
		for len(words) > 0 && wrappers[lastPathElem(words[0])] {
			words = wrappedCommand(words)
		}
		if len(words) > 0 {
			if name := lastPathElem(words[0]); subShell[name] || inlineScript[name] || name == "perl" {
				return []shellCmd{{words: []string{name, "-c", h.body}}}
			}
		}
	}
	if h.quoted {
		return nil
	}
	sub := &shellScanner{src: h.body}
	var out []shellCmd
	for sub.i < len(sub.src) {
		switch {
		case sub.src[sub.i] == '$' && sub.peek(1) == '(':
			out = append(out, parseShell(sub.until(sub.i+2, ')'))...)
		case sub.src[sub.i] == '`':
			out = append(out, parseShell(sub.until(sub.i+1, '`'))...)
		default:
			sub.i++
		}
	}
	return out
}

func lastPathElem(w string) string {
	if i := strings.LastIndexByte(w, '/'); i >= 0 {
		return w[i+1:]
	}
	return w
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
			// An unquoted substitution's output is split into operands of
			// this command, so its text stays in the word: a protected path
			// named inside it is a path, not prose.
			inner := s.until(s.i+2, ')')
			s.nested = append(s.nested, inner)
			s.word.WriteString("$(" + inner + ")")
			s.inWord = true
		case c == '`':
			inner := s.until(s.i+1, '`')
			s.nested = append(s.nested, inner)
			s.word.WriteString("`" + inner + "`")
			s.inWord = true
		case strings.IndexByte(";&|(){}", c) >= 0:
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
			// A quoted substitution is one operand made from its output; the
			// placeholder marks the word as expanded without copying prose.
			s.nested = append(s.nested, s.until(s.i+2, ')'))
			s.word.WriteString("$()")
		case c == '`':
			s.nested = append(s.nested, s.until(s.i+1, '`'))
			s.word.WriteString("$()")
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
		delim, quoted := s.readWord()
		s.heredoc = append(s.heredoc, heredoc{delim: delim, quoted: quoted, owner: len(s.cmds)})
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
		s.i++
		if c := s.peek(0); c >= '0' && c <= '9' || c == '-' {
			// >&2 duplicates a descriptor; no file is written.
			for s.i < len(s.src) && (s.src[s.i] >= '0' && s.src[s.i] <= '9' || s.src[s.i] == '-') {
				s.i++
			}
			return
		}
		// >&file writes file (like &>file).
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

// readWord reads one here-document delimiter word, quotes removed, and
// reports whether any part of it was quoted.
func (s *shellScanner) readWord() (string, bool) {
	for s.i < len(s.src) && (s.src[s.i] == ' ' || s.src[s.i] == '\t') {
		s.i++
	}
	var b strings.Builder
	quoted := false
	for s.i < len(s.src) && strings.IndexByte(" \t\n;&|<>()", s.src[s.i]) < 0 {
		if c := s.src[s.i]; c != '\'' && c != '"' && c != '\\' {
			b.WriteByte(c)
		} else {
			quoted = true
		}
		s.i++
	}
	return b.String(), quoted
}

// skipHeredocs reads the bodies of here-documents opened on the line that
// just ended and moves past them.
func (s *shellScanner) skipHeredocs() {
	for _, h := range s.heredoc {
		var body strings.Builder
		for s.i < len(s.src) {
			end := strings.IndexByte(s.src[s.i:], '\n')
			line := s.src[s.i:]
			if end >= 0 {
				line = s.src[s.i : s.i+end]
				s.i += end + 1
			} else {
				s.i = len(s.src)
			}
			if strings.TrimLeft(line, "\t") == h.delim {
				break
			}
			body.WriteString(line + "\n")
		}
		h.body = body.String()
		s.bodies = append(s.bodies, h)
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
