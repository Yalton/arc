package registry

import (
	"strings"
	"testing"
)

// TestParseErrorExplains guards arc-x72: a registry YAML mistake names the
// source line and a likely cause.
func TestParseErrorExplains(t *testing.T) {
	base := "version: 1\nsystem: {name: x, summary: X.}\nconcepts:\n  - id: store\n    name: Store\n"
	cases := []struct{ tail, want string }{
		{"    summary: Holds data: rows\n    paths: [\"a/**\"]\n", "line 6:     summary: Holds data: rows\n  hint: a value contains ': '"},
		{"    summary: ok\n\tpaths: [\"a/**\"]\n", "hint: indentation uses a tab"},
		{"    summary: 'open\n    paths: [\"a/**\"]\n", "is never closed"},
		{"    summary: ok\n   paths: [\"a/**\"]\n", "indented differently"},
		{"    summary: ok\n    paths: [\"a/**\"\n", "list opened on this line is never closed"},
		{"    summary: ok\n    pahts: [\"a/**\"]\n", "line 7:     pahts: [\"a/**\"]\n  hint: unknown field \"pahts\"; did you mean \"paths\"?"},
		{"    summary: @x\n    paths: [\"a/**\"]\n", "quote it"},
	}
	for _, c := range cases {
		_, err := Parse([]byte(base + c.tail))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: got %v\nwant it to contain %q", c.tail, err, c.want)
		}
	}
}
