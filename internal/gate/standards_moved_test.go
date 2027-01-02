package gate

import (
	"fmt"
	"strings"
	"testing"
)

// movedRepo has old/net.py with two findings of the standards check and a
// test file whose addresses the check does not judge.
func movedRepo(t *testing.T) *testRepo {
	t.Helper()
	r := newRepo(t, `version: 1
system: {name: demo, summary: Demo.}
ignore: [".arch/**", "ARCHITECTURE.md"]
concepts:
  - {id: old, name: Old, summary: Old., paths: ["old/**"]}
  - {id: new, name: New, summary: New., paths: ["new/**"]}
`)
	r.write("old/net.py", netPy("import a", addr(10), addr(11)))
	r.write("old/test_net.py", netPy("import a", addr(20)))
	r.render()
	r.commitAll("base")
	r.git("branch", "target")
	return r
}

func addr(n int) string { return fmt.Sprintf("host%d = '192.168."+"1.%d'", n, n) }

// netPy pads the lines so an edit of a few keeps the file a rename for git.
func netPy(lines ...string) string {
	return strings.Join(lines, "\n") + "\n" + strings.Repeat("x = 1\n", 30)
}

// A commit that only moves code passes, in the hook and in CI; what the move
// edits, adds or brings into a stricter place still fails (arc-bdo).
func TestStandards_Move(t *testing.T) {
	for _, c := range []struct {
		name string
		move func(r *testRepo)
		want []string
	}{
		{"pure move", func(r *testRepo) {}, nil},
		{"move with an edited import", func(r *testRepo) {
			r.write("new/net.py", netPy("import b", addr(10), addr(11)))
		}, nil},
		{"move that adds an address", func(r *testRepo) {
			r.write("new/net.py", netPy("import a", addr(10), addr(11), addr(12)))
		}, []string{"new/net.py:4:"}},
		{"move that changes an address", func(r *testRepo) {
			r.write("new/net.py", netPy("import a", addr(10), addr(13)))
		}, []string{"new/net.py:3:"}},
		{"move that repeats an old line", func(r *testRepo) {
			r.write("new/net.py", netPy("import a", addr(10), addr(10), addr(11)))
		}, []string{"new/net.py:3:"}},
		{"test file moved to production code", func(r *testRepo) {
			r.git("mv", "old/test_net.py", "new/hosts.py")
		}, []string{"new/hosts.py:2:"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := movedRepo(t)
			r.write("new/keep.py", "x = 1\n")
			r.git("add", "-A")
			r.git("mv", "old/net.py", "new/net.py")
			c.move(r)
			r.git("add", "-A")
			check := func(mode string) {
				got := failing(r.gate(mode, "standards"))
				if strings.Count(got, "[standards]") != len(c.want) {
					t.Errorf("%s: want %d findings, got:\n%s", mode, len(c.want), got)
				}
				for _, w := range c.want {
					if !strings.Contains(got, w) {
						t.Errorf("%s: want a finding at %s, got:\n%s", mode, w, got)
					}
				}
			}
			check("staged")
			r.git("commit", "-q", "-m", "move")
			check("target")
		})
	}
}
