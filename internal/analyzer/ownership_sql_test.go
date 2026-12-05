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

// TestStringLiteralsRust checks the Rust lexing rules (arc-wwd): lifetimes
// and char literals do not open strings, raw strings keep quotes and
// backslashes, block comments nest, and doc comments hold no SQL.
func TestStringLiteralsRust(t *testing.T) {
	src := "//! insert into the world, update that\n" +
		"/// delete from that; insert that in\n" +
		"/* outer /* insert into nested */ insert into outer2 */\n" +
		"fn f<'a>(x: &'a str, y: &'static str) -> char { let c = '\"'; let d = '\\''; 'z' }\n" +
		"const A: &str = r\"C:\\\";\n" +
		"const B: &str = r#\"INSERT INTO raw_tbl (a) VALUES (\"x\")\"#;\n" +
		"const C: &[u8] = br##\"DELETE FROM bytes_tbl\"##;\n" +
		"const D: &str = \"update that in\\nrefused\";\n" +
		"fn g<'a>(s: &str) { run(\"INSERT INTO lifetime_tbl (a)\"); }\n" +
		"const E: &str = r\"\\\"; fn h() { run(\"DELETE FROM after_raw\"); }\n" +
		"let user_r = 1; let bar = \"UPDATE t SET a=1\";\n"
	var got []string
	for _, lit := range stringLiterals("src/lib.rs", []byte(src)) {
		got = append(got, sqlWrites(lit)...)
	}
	want := []string{"raw_tbl", "bytes_tbl", "lifetime_tbl", "after_raw", "t"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestSQLStopwords checks that prose words are rejected as table names.
func TestSQLStopwords(t *testing.T) {
	for _, w := range []string{"in", "refused", "that", "set", "values"} {
		if !sqlStopwords[w] {
			t.Errorf("%q should be a stopword", w)
		}
	}
	if sqlStopwords["users"] {
		t.Error("users is a table name")
	}
}

// A Rust repo with no SQL reports no shared tables (arc-wwd: UntitledSim
// reported 'in', 'refused' and 'that').
func TestDataOwnershipIgnoresRustProse(t *testing.T) {
	src := "//! Insert that in the log.\n" +
		"/// Update that, delete from that; insert into in.\n" +
		"pub fn run<'a>(s: &'a str) -> Result<(), String> {\n" +
		"    let c = '\\'';\n" +
		"    Err(\"insert that in\\nrefused\".into())\n" +
		"}\n"
	got := ownershipFindings(t, map[string]string{
		"src/lobby/lib.rs": src,
		"src/stats/lib.rs": src,
	})
	if len(got) != 0 {
		t.Errorf("want no findings, got %+v", got)
	}
}
