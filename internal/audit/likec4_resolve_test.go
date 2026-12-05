package audit

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Yalton/arc/internal/registry"
)

func TestResolveLikeC4(t *testing.T) {
	marked := likeC4Begin + "\nmodel {}\n" + likeC4End + "\n"
	hand := "model {\n  other = component 'x'\n}\n"
	tests := []struct {
		name       string
		files      map[string]string
		wantPath   string
		wantKind   string
		candidates []string
	}{
		{"none", nil, "architecture/Acme.c4", ResolveNew, nil},
		{"exact name", map[string]string{"Acme.c4": hand}, "architecture/Acme.c4", ResolveNamed, nil},
		{"lowercase name", map[string]string{"acme.c4": hand}, "architecture/acme.c4", ResolveNamed, nil},
		{"marked other name", map[string]string{"slop.c4": marked}, "architecture/slop.c4", ResolveMarked, nil},
		{"marked beats hand-written", map[string]string{"acme.c4": hand, "Acme.c4": marked}, "architecture/Acme.c4", ResolveMarked, nil},
		{"system id", map[string]string{"map.c4": "model {\n  acme = system 'Acme' {\n  }\n}\n"}, "architecture/map.c4", ResolveSystemID, nil},
		{"extend container", map[string]string{"map.c4": "model {\n  extend ops.hosts {\n    Acme = container 'A' {\n    }\n  }\n}\n"}, "architecture/map.c4", ResolveSystemID, nil},
		{"unrelated file", map[string]string{"other.c4": "model {\n  zzz = system 'Z'\n}\n"}, "architecture/Acme.c4", ResolveNew, nil},
		{"spec ignored", map[string]string{"_spec.c4": marked}, "architecture/Acme.c4", ResolveNew, nil},
		{"ambiguous", map[string]string{"acme.c4": hand, "map.c4": "acme = system 'A'\n"}, "architecture/Acme.c4", ResolveAmbiguous,
			[]string{"architecture/acme.c4", "architecture/map.c4"}},
		{"two marked", map[string]string{"a.c4": marked, "b.c4": marked}, "architecture/Acme.c4", ResolveAmbiguous,
			[]string{"architecture/a.c4", "architecture/b.c4"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, "architecture"), 0o755); err != nil {
				t.Fatal(err)
			}
			for n, c := range tc.files {
				if err := os.WriteFile(filepath.Join(root, "architecture", n), []byte(c), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			reg := &registry.Registry{}
			reg.System.Name = "Acme"
			got := ResolveLikeC4(root, reg)
			if got.Path != tc.wantPath || got.Kind != tc.wantKind || !reflect.DeepEqual(got.Candidates, tc.candidates) {
				t.Fatalf("got %+v, want path %s kind %s candidates %v", got, tc.wantPath, tc.wantKind, tc.candidates)
			}
		})
	}
}
