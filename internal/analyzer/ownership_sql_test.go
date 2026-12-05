package analyzer

import (
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// TestSQLWritesMatchesWholeFileRegexp checks that sqlWrites finds what
// running the unanchored regexp over the whole text finds.
func TestSQLWritesMatchesWholeFileRegexp(t *testing.T) {
	whole := regexp.MustCompile(`(?i)\b` + strings.TrimPrefix(sqlWriteRe.String(), `(?i)^`))
	cases := []string{
		"INSERT INTO users (id) VALUES (1);",
		"db.Exec(`update  \"orders\" SET x = 1`)\ndelete from [Items] where 1",
		"CREATE TABLE IF NOT EXISTS t1 (a int); ALTER TABLE t1 ADD b",
		"create\ttable\nlogs(x)",
		"void Update() { UpdateAll(); preupdate t; _update x; }",
		"insertion into x; INSERT INTO; insert into update",
		"CREATE TABLE update SET; UPDATE values SET a=1",
		"",
		"no sql here at all",
	}
	for _, c := range cases {
		var want []string
		for _, m := range whole.FindAllStringSubmatch(c, -1) {
			want = append(want, m[1])
		}
		if got := sqlWrites([]byte(c)); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %q, want %q", c, got, want)
		}
	}
}
