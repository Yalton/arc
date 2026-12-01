package imports

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCSharpImports(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("src/Core/ICombat.cs", `namespace Sundering.Core;
public interface ICombat {}
`)
	mustWrite("src/Combat/DamageCalc.cs", `using System;
using Godot;
// using Sundering.Fake;
using Sundering.Core;
using Alias = Sundering.Core;

namespace Sundering.Combat {
    public class DamageCalc {}
}
`)

	got, err := Imports(root, []string{"src/Combat/DamageCalc.cs"})
	if err != nil {
		t.Fatalf("Imports: %v", err)
	}
	imps := got["src/Combat/DamageCalc.cs"]
	var coreResolved, sysExternal, fakeFound bool
	for _, imp := range imps {
		if imp.Raw == "Sundering.Core" && imp.Path == "src/Core" {
			coreResolved = true
		}
		if imp.Raw == "System" && imp.Path == "" {
			sysExternal = true
		}
		if imp.Raw == "Sundering.Fake" {
			fakeFound = true
		}
	}
	if !coreResolved {
		t.Errorf("expected Sundering.Core -> src/Core, got %+v", imps)
	}
	if !sysExternal {
		t.Errorf("expected System external import, got %+v", imps)
	}
	if fakeFound {
		t.Errorf("commented-out using should be ignored, got %+v", imps)
	}
}

func TestGDScriptImports(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("project.godot", "[application]\nconfig/name=\"Sundering\"\n")
	mustWrite("scripts/core/unit_base.gd", "class_name UnitBase\nextends Node2D\n")
	mustWrite("scripts/combat/hitbox.gd", "extends Area2D\n")
	mustWrite("scripts/combat/enemy.gd", `extends UnitBase
# preload("res://scripts/ignored.gd")
const Hitbox = preload("res://scripts/combat/hitbox.gd")
`)

	got, err := Imports(root, []string{"scripts/combat/enemy.gd"})
	if err != nil {
		t.Fatalf("Imports: %v", err)
	}
	imps := got["scripts/combat/enemy.gd"]
	var gotBase, gotHitbox, gotIgnored bool
	for _, imp := range imps {
		if imp.Raw == "UnitBase" && imp.Path == "scripts/core/unit_base.gd" {
			gotBase = true
		}
		if imp.Raw == "res://scripts/combat/hitbox.gd" && imp.Path == "scripts/combat/hitbox.gd" {
			gotHitbox = true
		}
		if imp.Raw == "res://scripts/ignored.gd" {
			gotIgnored = true
		}
	}
	if !gotBase {
		t.Errorf("expected UnitBase -> scripts/core/unit_base.gd, got %+v", imps)
	}
	if !gotHitbox {
		t.Errorf("expected preload hitbox -> scripts/combat/hitbox.gd, got %+v", imps)
	}
	if gotIgnored {
		t.Errorf("commented preload should be ignored, got %+v", imps)
	}
}
