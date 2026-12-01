package gate

import (
	"strings"
	"testing"

	"github.com/Yalton/arc/internal/beads"
	"github.com/Yalton/arc/internal/gitx"
	"github.com/Yalton/arc/internal/registry"
)

func TestCheckTile(t *testing.T) {
	ctx := &Context{
		Root: t.TempDir(),
		Reg:  &registry.Registry{},
		Changes: &gitx.ChangeSet{
			Files: []gitx.FileChange{
				{Path: "src/combat/Damage.cs", Status: gitx.Modified},
				{Path: "src/combat/ICombat.cs", Status: gitx.Modified},
				{Path: "src/ui/Hud.gd", Status: gitx.Added},
			},
		},
		TileContracts: []beads.TileContract{
			{
				BeadID:             "sun-42",
				AllowedPaths:       []string{"src/combat/**"},
				ReadOnlyInterfaces: []string{"src/combat/ICombat.cs"},
			},
		},
	}

	rep, err := Run(ctx, []string{"tile"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Errors != 2 {
		t.Fatalf("Errors = %d, want 2 (findings: %+v)", rep.Errors, rep.Findings)
	}
	if rep.Findings[0].Path != "src/combat/ICombat.cs" || !strings.Contains(rep.Findings[0].Message, "interface_change_needed") {
		t.Errorf("unexpected finding 0: %+v", rep.Findings[0])
	}
	if rep.Findings[1].Path != "src/ui/Hud.gd" || !strings.Contains(rep.Findings[1].Message, "allowed_paths") {
		t.Errorf("unexpected finding 1: %+v", rep.Findings[1])
	}
}
