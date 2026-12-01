package beads

import (
	"strings"
	"testing"
)

func TestParseTileContract_InlineAndBullets(t *testing.T) {
	b := Bead{
		ID:    "sun-101",
		Title: "Tile 3: Combat damage formulas",
		Description: `Implement combat formulas.

allowed_paths: src/combat/**, tests/combat/**
read_only_interfaces:
- src/combat/ICombatSystem.cs
- ` + "`src/core/IEntity.cs`" + `
`,
	}
	tc := ParseTileContract(b)
	if tc == nil {
		t.Fatal("expected non-nil TileContract")
	}
	if tc.BeadID != "sun-101" {
		t.Fatalf("BeadID = %q, want sun-101", tc.BeadID)
	}
	wantAllowed := []string{"src/combat/**", "tests/combat/**"}
	if len(tc.AllowedPaths) != len(wantAllowed) {
		t.Fatalf("AllowedPaths = %v, want %v", tc.AllowedPaths, wantAllowed)
	}
	for i, w := range wantAllowed {
		if tc.AllowedPaths[i] != w {
			t.Errorf("AllowedPaths[%d] = %q, want %q", i, tc.AllowedPaths[i], w)
		}
	}
	wantRO := []string{"src/combat/ICombatSystem.cs", "src/core/IEntity.cs"}
	if len(tc.ReadOnlyInterfaces) != len(wantRO) {
		t.Fatalf("ReadOnlyInterfaces = %v, want %v", tc.ReadOnlyInterfaces, wantRO)
	}
	for i, w := range wantRO {
		if tc.ReadOnlyInterfaces[i] != w {
			t.Errorf("ReadOnlyInterfaces[%d] = %q, want %q", i, tc.ReadOnlyInterfaces[i], w)
		}
	}
}

func TestParseTileContract_JSONBracketAndHeadings(t *testing.T) {
	b := Bead{
		ID: "sun-102",
		Description: `## Allowed Paths
- scripts/ai/

**read_only_interfaces**: ["scripts/core/IBrain.cs", "scripts/core/IState.gd"]
`,
	}
	tc := ParseTileContract(b)
	if tc == nil {
		t.Fatal("expected non-nil TileContract")
	}
	if len(tc.AllowedPaths) != 1 || tc.AllowedPaths[0] != "scripts/ai/" {
		t.Fatalf("AllowedPaths = %v", tc.AllowedPaths)
	}
	if len(tc.ReadOnlyInterfaces) != 2 || tc.ReadOnlyInterfaces[0] != "scripts/core/IBrain.cs" {
		t.Fatalf("ReadOnlyInterfaces = %v", tc.ReadOnlyInterfaces)
	}
}

func TestParseTileContract_NoneWhenAbsent(t *testing.T) {
	b := Bead{ID: "arc-1", Title: "Normal bead", Description: "No tile contract here."}
	if tc := ParseTileContract(b); tc != nil {
		t.Fatalf("expected nil, got %+v", tc)
	}
}

func TestTileContract_CheckPath(t *testing.T) {
	tc := TileContract{
		BeadID:             "sun-101",
		AllowedPaths:       []string{"src/combat/**", "tests/combat"},
		ReadOnlyInterfaces: []string{"src/combat/ICombatSystem.cs", "src/core/interfaces/**"},
	}

	if v := tc.CheckPath("src/combat/DamageCalc.cs"); v != nil {
		t.Errorf("expected allowed path to pass, got %+v", v)
	}
	if v := tc.CheckPath("tests/combat/DamageTest.cs"); v != nil {
		t.Errorf("expected bare dir allowed path to pass, got %+v", v)
	}

	// Read-only interface inside allowed_paths must still be blocked.
	v := tc.CheckPath("src/combat/ICombatSystem.cs")
	if v == nil || v.Kind != "read_only_interface" {
		t.Fatalf("expected read_only_interface violation, got %+v", v)
	}
	if !strings.Contains(v.Message, "interface_change_needed") {
		t.Errorf("expected interface_change_needed guidance, got %q", v.Message)
	}

	// Path outside allowed_paths must be blocked.
	v = tc.CheckPath("src/ui/Hud.gd")
	if v == nil || v.Kind != "outside_allowed_paths" {
		t.Fatalf("expected outside_allowed_paths violation, got %+v", v)
	}
	if !strings.Contains(v.Message, "interface_change_needed") {
		t.Errorf("expected interface_change_needed guidance, got %q", v.Message)
	}
}

func TestCheckContracts_MultipleActiveTiles(t *testing.T) {
	contracts := []TileContract{
		{BeadID: "sun-1", AllowedPaths: []string{"src/combat/**"}, ReadOnlyInterfaces: []string{"src/core/IGame.cs"}},
		{BeadID: "sun-2", AllowedPaths: []string{"src/audio/**"}},
	}
	if v := CheckContracts(contracts, "src/combat/Hit.cs"); v != nil {
		t.Errorf("expected tile 1 path allowed, got %+v", v)
	}
	if v := CheckContracts(contracts, "src/audio/Sfx.gd"); v != nil {
		t.Errorf("expected tile 2 path allowed, got %+v", v)
	}
	if v := CheckContracts(contracts, "src/core/IGame.cs"); v == nil || v.Kind != "read_only_interface" {
		t.Errorf("expected read_only_interface violation, got %+v", v)
	}
	if v := CheckContracts(contracts, "src/ui/Menu.gd"); v == nil || v.Kind != "outside_allowed_paths" {
		t.Errorf("expected outside_allowed_paths violation, got %+v", v)
	}
}
