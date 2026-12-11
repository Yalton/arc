package analyzer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLikeC4Readability_All5Invariants(t *testing.T) {
	root := t.TempDir()
	badC4 := `model {
  app = system 'app' {
    n1 = component 'N1'
    n2 = component 'N2'
    n3 = component 'N3'
    n4 = component 'N4'
    n5 = component 'N5'
    n6 = component 'N6'
    n7 = component 'N7'
    n8 = component 'N8'
    n9 = component 'N9'
    n10 = component 'N10'
    n11 = component 'N11'
  }
  app.n1 -> app.n2
  app.n1 -> app.n3
  app.n1 -> app.n4
  app.n1 -> app.n5
  app.n1 -> app.n6
  app.n1 -> app.n7
  app.n1 -> app.n8
  app.n2 -> app.n3
  app.n2 -> app.n4
  app.n2 -> app.n5
  app.n2 -> app.n6
  app.n2 -> app.n7
  app.n2 -> app.n8
  app.n3 -> app.n4
  app.n3 -> app.n5
  app.n3 -> app.n6
  app.n3 -> app.n7
}
views {
  view messy {
    include *
    include app.n1.*
  }
}
`
	rel := "architecture/app.c4"
	p := filepath.Join(root, filepath.FromSlash(rel))
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	_ = os.WriteFile(p, []byte(badC4), 0o644)

	fs, err := Default.RunAll(Input{Root: root, Files: []string{rel}}, nil, []string{"likec4-readability"})
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	codes := map[string]bool{}
	for _, f := range fs {
		codes[f.Code] = true
	}
	for _, want := range []string{
		"ARCH-READABILITY:R-NODES",
		"ARCH-READABILITY:R-EDGES",
		"ARCH-READABILITY:R-HUB",
		"ARCH-READABILITY:R-LEVELS",
		"ARCH-READABILITY:R-LAYOUT",
	} {
		if !codes[want] {
			t.Errorf("missing readability violation %s (got: %+v)", want, fs)
		}
	}
}

// runReadability runs the readability analyzer on one .c4 source.
func runReadability(t *testing.T, src string) []Finding {
	t.Helper()
	root := t.TempDir()
	rel := "architecture/worker.c4"
	p := filepath.Join(root, filepath.FromSlash(rel))
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	_ = os.WriteFile(p, []byte(src), 0o644)
	fs, err := Default.RunAll(Input{Root: root, Files: []string{rel}}, nil, []string{"likec4-readability"})
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	return fs
}

// TestReadabilityLeafDetailView guards arc-5o1: a detail view of a leaf
// component draws one box, so its model relations do not count toward
// R-HUB; a view that draws the hub's neighbours still does.
func TestReadabilityLeafDetailView(t *testing.T) {
	model := `model {
  extend ancillabox.beelze {
    worker = container 'Worker' {
      acquisition = component 'Acquisition' { description 'a {b}' }
      a1 = component 'A1'
      a2 = component 'A2'
      a3 = component 'A3'
      a4 = component 'A4'
      a5 = component 'A5'
      a6 = component 'A6'
      a7 = component 'A7'
    }
  }
  ancillabox.beelze.worker.acquisition -> ancillabox.beelze.worker.a1
  ancillabox.beelze.worker.acquisition -> ancillabox.beelze.worker.a2
  ancillabox.beelze.worker.acquisition -> ancillabox.beelze.worker.a3
  ancillabox.beelze.worker.acquisition -> ancillabox.beelze.worker.a4
  ancillabox.beelze.worker.acquisition -> ancillabox.beelze.worker.a5
  ancillabox.beelze.worker.acquisition -> ancillabox.beelze.worker.a6
  ancillabox.beelze.worker.acquisition -> ancillabox.beelze.worker.a7
}
`
	leaf := model + `views {
  view worker_acquisition_detail of ancillabox.beelze.worker.acquisition {
    description 'Acquisition detail'
    include ancillabox.beelze.worker.acquisition, ancillabox.beelze.worker.acquisition.*
    autoLayout TopBottom
  }
  view acquisition_scoped of ancillabox.beelze.worker.acquisition {
    description 'Scoped star'
    include *
    autoLayout TopBottom
  }
}
`
	for _, f := range runReadability(t, leaf) {
		if f.Code == "ARCH-READABILITY:R-HUB" {
			t.Errorf("leaf detail view flagged: %s", f.Message)
		}
	}
	whole := model + `views {
  view worker_all of ancillabox.beelze.worker {
    description 'Worker'
    include ancillabox.beelze.worker.*
    autoLayout TopBottom
  }
}
`
	hub := false
	for _, f := range runReadability(t, whole) {
		if f.Code == "ARCH-READABILITY:R-HUB" && f.Component == "acquisition" && f.Metric == 7 {
			hub = true
		}
	}
	if !hub {
		t.Error("a view drawing all 7 neighbours should flag R-HUB for acquisition")
	}
}

func TestC4TreeExpand(t *testing.T) {
	tr := parseC4Tree(`model {
  s = system 'S' {
    a = container 'A' {
      x = component 'X'
      y = component 'Y' {
        z = component 'Z'
      }
    }
  }
}
views {
  view v of s.a {
    include *
  }
}
`)
	cases := []struct {
		inc, of string
		want    []string
		ok      bool
	}{
		{"s.a.*", "", []string{"s.a.x", "s.a.y"}, true},
		{"a.**", "", []string{"s.a.x", "s.a.y", "s.a.y.z"}, true},
		{"*", "s.a", []string{"s.a", "s.a.x", "s.a.y"}, true},
		{"*", "", nil, false},
		{"s.a.x.*", "", nil, true},
		{"nope.*", "", nil, false},
		{"s.*.x", "", nil, false},
	}
	for _, c := range cases {
		got, ok := tr.expand(c.inc, c.of)
		if ok != c.ok || strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("expand(%q, %q) = %v, %v; want %v, %v", c.inc, c.of, got, ok, c.want, c.ok)
		}
	}
}
