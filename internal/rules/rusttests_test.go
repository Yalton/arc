package rules

import (
	"strings"
	"testing"

	"github.com/Yalton/arc/internal/gitx"
)

const rustSrc = `use bevy::prelude::*;

fn prod(x: Option<u8>) -> u8 {
    x.unwrap()
}

#[cfg(test)]
mod tests {
    use super::*;
    const IP: &str = "192.168.50.10";

    #[test]
    fn t() {
        let s = "}{ not a brace";
        prod(Some(1)).unwrap();
    }
}

#[test]
fn lone() {
    let c = '{';
    Some(1).unwrap();
}

fn prod2(x: Option<u8>) -> u8 {
    x.unwrap()
}
`

func TestRustTestLines(t *testing.T) {
	got := rustTestLines([]byte(rustSrc))
	in := func(n int) bool { return got[n] }
	for _, n := range []int{7, 8, 10, 15, 17, 19, 20, 21, 22, 23} {
		if !in(n) {
			t.Errorf("line %d should be test code", n)
		}
	}
	for _, n := range []int{1, 3, 4, 5, 18, 24, 25, 26, 27} {
		if in(n) {
			t.Errorf("line %d should be production code", n)
		}
	}
}

func rustChange(path string, lines ...int) *gitx.ChangeSet {
	fc := gitx.FileChange{Path: path, Status: gitx.Modified}
	for _, n := range lines {
		fc.Added = append(fc.Added, gitx.Line{Num: n, Text: "x.unwrap()"})
	}
	return &gitx.ChangeSet{Files: []gitx.FileChange{fc}}
}

func TestEvaluateSkipsRustTestCode(t *testing.T) {
	read := func(p string) ([]byte, bool, error) {
		if p == "Cargo.toml" {
			return []byte("[dependencies]\nbevy = \"0.14\"\n"), true, nil
		}
		if strings.HasSuffix(p, "/Cargo.toml") {
			return nil, false, nil
		}
		return []byte(rustSrc), true, nil
	}
	opts := func(path string, lines ...int) EvalOptions {
		return EvalOptions{Root: t.TempDir(), Changes: rustChange(path, lines...),
			ActiveTags: []string{"lang:rust", "fw:bevy"}, ReadFile: read}
	}
	// unwrap on production line 4, in a cfg(test) mod (15) and a #[test] fn (22)
	vs := Evaluate(BuiltInPacks(), opts("src/lib.rs", 4, 15, 22, 26))
	if len(vs) != 2 || vs[0].Line != 4 || vs[1].Line != 26 {
		t.Fatalf("only production lines may fire: %+v", vs)
	}
	for _, p := range []string{"src/foo_tests.rs", "src/foo_test.rs", "src/tests.rs", "crates/x/tests/it.rs", "Tests/a.rs"} {
		if vs := Evaluate(BuiltInPacks(), opts(p, 4)); len(vs) != 0 {
			t.Errorf("%s is test code: %+v", p, vs)
		}
	}
}
