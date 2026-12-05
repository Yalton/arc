package analyzer

import (
	"reflect"
	"testing"
)

// TestSQLWrites checks which tables sqlWrites finds in the text of one
// string literal: statements start the literal, a line, or follow ';' or
// '('; UPDATE needs its SET clause.
func TestSQLWrites(t *testing.T) {
	cases := []struct {
		text string
		want []string
	}{
		{"INSERT INTO users (id) VALUES (1);", []string{"users"}},
		{"update  \"orders\" SET x = 1;\ndelete from [Items] where 1", []string{"orders", "Items"}},
		{"CREATE TABLE IF NOT EXISTS t1 (a int); ALTER TABLE t1 ADD b", []string{"t1", "t1"}},
		{"create\ttable\nlogs(x)", []string{"logs"}},
		{"  \n    DELETE FROM sessions\n", []string{"sessions"}},
		{"SELECT * FROM (INSERT INTO audit VALUES (1))", []string{"audit"}},
		{"CREATE TABLE update SET; UPDATE values SET a=1", []string{"update", "values"}},
		{"Update the cache and delete from memory", nil},
		{"update all peers", nil},
		{"insertion into x; INSERT INTO; insert into update", []string{"update"}},
		{"", nil},
		{"no sql here at all", nil},
	}
	for _, c := range cases {
		if got := sqlWrites([]byte(c.text)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: got %q, want %q", c.text, got, c.want)
		}
	}
}
