package analyzer

import (
	"bytes"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

func init() { MustRegister(ownershipAnalyzer{}) }

type ownershipAnalyzer struct{}

func (ownershipAnalyzer) Meta() Meta {
	return Meta{
		ID:    "data-ownership",
		Title: "Shared Table / Data-Ownership Conflicts",

		Summary:     "Finds database tables written by more than one component.",
		Scope:       "component",
		DefaultMode: ModeBlock,
	}
}

// sqlWriteRe matches a statement that writes a table; group 1 or 2 is the
// table. UPDATE counts only with its SET clause, so prose such as "update
// the cache" inside a message string is not a statement.
var sqlWriteRe = regexp.MustCompile(`(?i)^(?:(?:INSERT\s+INTO|DELETE\s+FROM|CREATE\s+TABLE(?:\s+IF\s+NOT\s+EXISTS)?|ALTER\s+TABLE)\s+` + sqlName + `|UPDATE\s+` + sqlName + `\s+SET\b)`)

// sqlName is a table name, optionally quoted with backticks, quotes or brackets.
const sqlName = "[`\"\\[]?([A-Za-z_][A-Za-z0-9_]*)[`\"\\]]?"

// sqlStopwords are words that follow a statement keyword in prose or in a
// clause ("insert into the", "alter table set") but are never table names. A
// second line of defence behind reading only string literals that start a
// statement (arc-wwd).
var sqlStopwords = map[string]bool{
	"set": true, "values": true, "select": true, "if": true, "not": true, "exists": true,
	"in": true, "into": true, "from": true, "that": true, "this": true, "the": true, "a": true,
	"an": true, "it": true, "is": true, "of": true, "to": true, "on": true, "at": true, "as": true,
	"or": true, "and": true, "all": true, "any": true, "each": true, "every": true, "no": true,
	"refused": true, "with": true, "for": true, "by": true, "when": true, "then": true, "else": true,
	"existing": true, "new": true, "old": true, "row": true, "rows": true, "entry": true, "entries": true,
}

func (ownershipAnalyzer) Run(in Input) ([]Finding, error) {
	if in.Reg == nil {
		return nil, nil
	}
	tableWriters := map[string]map[string]bool{}
	for _, f := range in.Files {
		if in.Reg.IsIgnored(f) || isTestFile(f) || !isCodeFile(f) {
			continue
		}
		c := in.Reg.Owner(f)
		if c == nil {
			continue
		}
		data, ok := readFile(in, f)
		if !ok {
			continue
		}
		var tbls []string
		for _, lit := range stringLiterals(f, data) {
			tbls = append(tbls, sqlWrites(lit)...)
		}
		for _, tbl := range tbls {
			tbl = strings.ToLower(tbl)
			if tbl == "" || sqlStopwords[tbl] {
				continue
			}
			if tableWriters[tbl] == nil {
				tableWriters[tbl] = map[string]bool{}
			}
			tableWriters[tbl][c.ID] = true
		}
	}

	var tables []string
	for t := range tableWriters {
		tables = append(tables, t)
	}
	sort.Strings(tables)

	var out []Finding
	for _, t := range tables {
		if len(tableWriters[t]) <= 1 {
			continue
		}
		comps := make([]string, 0, len(tableWriters[t]))
		for c := range tableWriters[t] {
			comps = append(comps, c)
		}
		sort.Strings(comps)
		out = append(out, Finding{
			Code:      "AUDIT-DATA-OWNERSHIP",
			Component: comps[0],
			Path:      comps[0],
			Metric:    float64(len(comps)),
			Message:   fmt.Sprintf("table %q is mutated by %d components (%s); assign single-component data ownership", t, len(comps), strings.Join(comps, ", ")),
		})
	}
	return out, nil
}

// sqlWriteWords are the first words of the statements sqlWriteRe matches.
var sqlWriteWords = [][]byte{[]byte("insert"), []byte("update"), []byte("delete"), []byte("create"), []byte("alter")}

// sqlWrites returns the table names of the SQL writes in data (the text of
// one string literal), in order.
// Running sqlWriteRe over whole files was the slowest part of a staged
// gate in large repositories (arc-8fu), so it runs only at statement-start
// occurrences of a statement's first word, left to right, skipping
// positions inside an earlier match.
func sqlWrites(data []byte) []string {
	lower := asciiLower(data)
	var starts []int
	for _, w := range sqlWriteWords {
		for off := 0; ; {
			i := bytes.Index(lower[off:], w)
			if i < 0 {
				break
			}
			i += off
			if statementStart(data, i) {
				starts = append(starts, i)
			}
			off = i + len(w)
		}
	}
	sort.Ints(starts)
	var out []string
	end := 0
	for _, i := range starts {
		if i < end {
			continue
		}
		m := sqlWriteRe.FindSubmatchIndex(data[i:])
		if m == nil {
			continue
		}
		g := 2
		if m[g] < 0 {
			g = 4
		}
		out = append(out, string(data[i+m[g]:i+m[g+1]]))
		end = i + m[1]
	}
	return out
}

// statementStart reports whether a statement can begin at i: only blanks
// lie between it and the start of the literal, a line start, a ';' or a
// '('. SQL sent to a database starts its string; a message such as "Update
// the cache and delete from memory" names the same words mid-sentence.
func statementStart(data []byte, i int) bool {
	for j := i - 1; j >= 0; j-- {
		switch data[j] {
		case ' ', '\t', '\r':
			continue
		case '\n', ';', '(':
			return true
		}
		return false
	}
	return true
}

// asciiLower lower-cases ASCII letters only, so offsets match data.
func asciiLower(data []byte) []byte {
	out := make([]byte, len(data))
	for i, b := range data {
		if 'A' <= b && b <= 'Z' {
			b += 'a' - 'A'
		}
		out[i] = b
	}
	return out
}

func isWordByte(b byte) bool {
	return b == '_' || '0' <= b && b <= '9' || 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z'
}
