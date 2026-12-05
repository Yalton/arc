package analyzer

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Yalton/arc/internal/registry"
)

// ownershipFindings runs the data-ownership analyzer over files in two
// components, lobby (src/lobby) and stats (src/stats).
func ownershipFindings(t *testing.T, files map[string]string) []Finding {
	t.Helper()
	root := t.TempDir()
	var list []string
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		list = append(list, rel)
	}
	reg := &registry.Registry{Version: 1, System: registry.System{Name: "demo"}, Concepts: []registry.Concept{
		{ID: "lobby", Name: "Lobby", Summary: "Lobby.", Paths: []string{"src/lobby/**"}},
		{ID: "stats", Name: "Stats", Summary: "Stats.", Paths: []string{"src/stats/**"}},
	}}
	out, err := ownershipAnalyzer{}.Run(Input{Root: root, Reg: reg, Files: list})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// C# code that updates, deletes and creates things without SQL is not a
// table write (arc-1ir: Sundering reported tables 'a', 'all', 'this',
// 'path', 'color').
func TestDataOwnershipIgnoresCSharpCodeAndComments(t *testing.T) {
	src := `using Godot;

namespace Game;

/// <summary>Update a lobby; delete all stale members.</summary>
public partial class Lobby : Node
{
    // Update all peers, then delete unknown ones.
    /* insert into this list later */
    public override void _Process(double delta) { Update(this); }
    private void Update(Node n) { DeleteFrom(path); n.Update(color); }
    private string msg = "Update the cache and delete from memory";
    private string verbatim = @"Created table of contents";
}
`
	got := ownershipFindings(t, map[string]string{
		"src/lobby/Lobby.cs": src,
		"src/stats/Stats.cs": src,
	})
	if len(got) != 0 {
		t.Fatalf("want no findings, got %+v", got)
	}
}

// SQL in string literals still counts, in C# regular, verbatim and raw
// strings alike.
func TestDataOwnershipCountsSQLInCSharpStrings(t *testing.T) {
	got := ownershipFindings(t, map[string]string{
		"src/lobby/Repo.cs":  "class Repo { string q = \"UPDATE orders SET paid = 1 WHERE id = @id\"; }\n",
		"src/stats/Repo.cs":  "class Repo { string q = @\"INSERT INTO \"\"orders\"\" (id) VALUES (1)\"; }\n",
		"src/stats/Other.cs": "class Other { string q = \"\"\"\n    DELETE FROM sessions\n    \"\"\"; }\n",
		"src/lobby/Ses.cs":   "class Ses { string q = \"create table if not exists sessions (id int)\"; }\n",
	})
	var tables []string
	for _, f := range got {
		tables = append(tables, strings.SplitN(f.Message, " is mutated", 2)[0])
	}
	want := []string{`table "orders"`, `table "sessions"`}
	if !reflect.DeepEqual(tables, want) {
		t.Fatalf("got %q, want %q", tables, want)
	}
}

func TestStringLiterals(t *testing.T) {
	cases := []struct {
		file, src string
		want      []string
	}{
		{"a.go", "x := `UPDATE t SET a` // \"not\"\ny := \"esc\\\"aped\"", []string{"UPDATE t SET a", "esc\\\"aped"}},
		{"a.py", "# 'comment'\nq = '''multi\nline''' + \"x\"", []string{"multi\nline", "x"}},
		{"a.cs", "var s = @\"a \"\"b\"\" c\"; // 'x'", []string{"a \"b\" c"}},
		{"a.lua", "-- 'c'\nlocal s = \"v\"", []string{"v"}},
		{"a.cs", "char c = '\"'; var s = \"ok\";", []string{"\"", "ok"}},
	}
	for _, c := range cases {
		var got []string
		for _, l := range stringLiterals(c.file, []byte(c.src)) {
			got = append(got, string(l))
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %q: got %q, want %q", c.file, c.src, got, c.want)
		}
	}
}
