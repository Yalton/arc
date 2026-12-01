package symbols

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCSharpSymbols(t *testing.T) {
	root := t.TempDir()
	src := `namespace Sundering.Combat;

/// <summary>Core combat contract.</summary>
public interface ICombatSystem
{
    int ApplyDamage(int amount);
}

/// <summary>Calculates melee hits.</summary>
public sealed class DamageCalc : ICombatSystem
{
    public const int MaxCrit = 4;

    /// <summary>Computes final damage.</summary>
    public int ApplyDamage(int amount)
    {
        return amount;
    }

    private void Helper() {}
}
`
	p := filepath.Join(root, "DamageCalc.cs")
	if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Symbols(root, []string{"DamageCalc.cs"})
	if err != nil {
		t.Fatalf("Symbols: %v", err)
	}
	syms := got["DamageCalc.cs"]
	want := map[string]string{
		"ICombatSystem":             KindInterface,
		"ICombatSystem.ApplyDamage": KindMethod,
		"DamageCalc":                KindClass,
		"DamageCalc.MaxCrit":        KindConst,
		"DamageCalc.ApplyDamage":    KindMethod,
	}
	found := map[string]Symbol{}
	for _, s := range syms {
		found[s.Name] = s
	}
	for name, kind := range want {
		s, ok := found[name]
		if !ok {
			t.Errorf("missing symbol %q (got: %+v)", name, syms)
			continue
		}
		if s.Kind != kind {
			t.Errorf("symbol %q kind = %q, want %q", name, s.Kind, kind)
		}
	}
	if _, ok := found["DamageCalc.Helper"]; ok {
		t.Errorf("private method Helper should not be extracted")
	}
	if found["ICombatSystem"].Doc != "Core combat contract." {
		t.Errorf("ICombatSystem doc = %q", found["ICombatSystem"].Doc)
	}
}

func TestGDScriptSymbols(t *testing.T) {
	root := t.TempDir()
	src := `## Base combatant node.
class_name CombatUnit
extends Node2D

signal health_changed(new_hp: int)

const MAX_ARMOR = 100

enum Faction { PLAYER, ENEMY }

@export var max_hp: int = 100

## Applies incoming damage.
func take_damage(amount: int) -> void:
	pass

func _ready() -> void:
	pass
`
	p := filepath.Join(root, "combat_unit.gd")
	if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Symbols(root, []string{"combat_unit.gd"})
	if err != nil {
		t.Fatalf("Symbols: %v", err)
	}
	syms := got["combat_unit.gd"]
	want := map[string]string{
		"CombatUnit":     KindClass,
		"health_changed": KindSignal,
		"MAX_ARMOR":      KindConst,
		"Faction":        KindType,
		"max_hp":         KindVar,
		"take_damage":    KindFunc,
	}
	found := map[string]Symbol{}
	for _, s := range syms {
		found[s.Name] = s
	}
	for name, kind := range want {
		s, ok := found[name]
		if !ok {
			t.Errorf("missing symbol %q (got: %+v)", name, syms)
			continue
		}
		if s.Kind != kind {
			t.Errorf("symbol %q kind = %q, want %q", name, s.Kind, kind)
		}
	}
	if _, ok := found["_ready"]; ok {
		t.Errorf("_ready should not be exported")
	}
	if found["take_damage"].Doc != "Applies incoming damage." {
		t.Errorf("take_damage doc = %q", found["take_damage"].Doc)
	}
}
