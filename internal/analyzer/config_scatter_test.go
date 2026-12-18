package analyzer

import (
	"strings"
	"testing"

	"github.com/Yalton/arc/internal/registry"
)

// TestScatteredConfigSkipsStandardVars guards arc-knj: reads of only
// standard variables (CI, PATH, NODE_ENV) are not scattered config, a
// project variable later in the file or on the same line still is, and a
// read whose name is computed still counts.
func TestScatteredConfigSkipsStandardVars(t *testing.T) {
	files := map[string]string{
		"src/standard.ts": "export const prod = process.env.NODE_ENV === 'production'\nconst ci = process.env.CI\n",
		"src/later.ts":    "const ci = process.env.CI\nconst x = 1\nconst api = process.env.SHOP_API_URL\n",
		"src/mixed.ts":    "const both = [process.env.PATH, process.env.SHOP_TOKEN]\n",
		"src/dynamic.go":  "package src\n\nimport \"os\"\n\nfunc get(key string) string { return os.Getenv(key) }\n",
		"src/std.go":      "package src\n\nimport \"os\"\n\nvar home = os.Getenv(\"HOME\")\n",
		"src/std.py":      "import os\nhome = os.environ.get('HOME')\npath = os.environ['PATH']\n",
		"src/app.py":      "import os\nhome = os.getenv('HOME')\nport = os.getenv('SHOP_PORT')\n",
	}
	var paths []string
	for p := range files {
		paths = append(paths, p)
	}
	in := Input{
		Reg:   &registry.Registry{Version: 1, Concepts: []registry.Concept{{ID: "app", Paths: []string{"src/**"}}}},
		Files: paths,
		ReadFile: func(p string) ([]byte, bool, error) {
			s, ok := files[p]
			return []byte(s), ok, nil
		},
	}
	fs, err := configScatterAnalyzer{}.Run(in)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, f := range fs {
		got[f.Path] = f.Line
	}
	want := map[string]int{"src/later.ts": 3, "src/mixed.ts": 1, "src/dynamic.go": 5, "src/app.py": 3}
	if len(got) != len(want) {
		t.Fatalf("findings %v, want %v", got, want)
	}
	for p, line := range want {
		if got[p] != line {
			t.Errorf("%s: line %d, want %d (all: %v)", p, got[p], line, got)
		}
	}
	for _, f := range fs {
		if f.Path == "src/mixed.ts" && !strings.Contains(f.Message, "process.env.") {
			t.Errorf("message %q", f.Message)
		}
	}
}
