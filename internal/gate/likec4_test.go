package gate

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Yalton/arc/internal/registry"
)

// A block written by an arc from before arc-ego (with counts) still meets the
// gate of a newer arc in CI while repositories move over one at a time.
const (
	blockWithCounts = `// arc:likec4:begin
model {
  extend sys {
    core = component 'core' {
      technology '12 files, 40 symbols'
    }
  }
}
views {
  view sys_core of sys.core {
    description 'Focused view for core (12 files, 40 symbols)'
  }
}
// arc:likec4:end
`
	blockWithoutCounts = `// arc:likec4:begin
model {
  extend sys {
    core = component 'core' {
    }
  }
}
views {
  view sys_core of sys.core {
    description 'Focused view for core'
  }
}
// arc:likec4:end
`
)

func likeC4Findings(t *testing.T, onDisk, want string) []Finding {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "architecture"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "architecture", "sys.c4"), []byte(onDisk), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := &registry.Registry{}
	reg.System.Name = "sys"
	ctx := &Context{Root: root, Base: true, Reg: reg, ExpectedLikeC4: func() (string, string, error) {
		return "architecture/sys.c4", want, nil
	}}
	got, err := checkLikeC4(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestLikeC4GateIgnoresTheCountsOlderArcsWrote(t *testing.T) {
	for _, c := range []struct{ name, onDisk, want string }{
		{"old block, new gate", blockWithCounts, blockWithoutCounts},
		{"new block, gate that still counts", blockWithoutCounts, blockWithCounts},
		{"same", blockWithoutCounts, blockWithoutCounts},
	} {
		if f := likeC4Findings(t, c.onDisk, c.want); len(f) != 0 {
			t.Errorf("%s: got %v, want no finding", c.name, f)
		}
	}
}

func TestLikeC4GateStillCatchesAStaleMap(t *testing.T) {
	moved := `// arc:likec4:begin
model {
  extend sys {
    core = component 'core' {
      technology '12 files, 40 symbols'
    }
    core -> store
  }
}
// arc:likec4:end
`
	f := likeC4Findings(t, moved, blockWithoutCounts)
	if len(f) != 1 || f[0].Entry != "likec4.stale" {
		t.Fatalf("got %v, want one likec4.stale", f)
	}
}
