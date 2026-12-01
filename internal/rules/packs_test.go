package rules

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Yalton/arc/internal/gitx"
)

func TestDetectStack_GodotCSharpAndUnmappedDeps(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "project.godot"), []byte("[application]\n"), 0o644)
	_ = os.WriteFile(filepath.Join(root, "Game.csproj"), []byte(`<Project Sdk="Godot.NET.Sdk/4.3.0">
  <ItemGroup>
    <PackageReference Include="MessagePack" Version="2.5.140" />
  </ItemGroup>
</Project>`), 0o644)
	_ = os.WriteFile(filepath.Join(root, ".fleet.json"), []byte(`{"types":["game"]}`), 0o644)

	prof := DetectStack(root)
	has := map[string]bool{}
	for _, tag := range prof.Tags {
		has[tag] = true
	}
	for _, want := range []string{"base", "lang:csharp", "fw:godot-4", "type:game"} {
		if !has[want] {
			t.Errorf("missing tag %q in %v", want, prof.Tags)
		}
	}
	if len(prof.UnmappedDeps) != 1 || prof.UnmappedDeps[0] != "MessagePack@2.5.140" {
		t.Errorf("UnmappedDeps = %v, want [MessagePack@2.5.140]", prof.UnmappedDeps)
	}
}

func TestBuiltInPacks_GodotCSharpAndBaseModels(t *testing.T) {
	cs := &gitx.ChangeSet{
		Files: []gitx.FileChange{
			{
				Path:   "src/combat/Enemy.cs",
				Status: gitx.Modified,
				Added: []gitx.Line{
					{Num: 10, Text: `var bus = GetNode("/root/EventBus");`},
					{Num: 15, Text: `public async void OnHit() {}`},
					{Num: 20, Text: `const string m = "ornith-1.5-q4";`},
				},
			},
			{
				Path:   "src/autoload/Bootstrap.cs",
				Status: gitx.Modified,
				Added: []gitx.Line{
					{Num: 5, Text: `var bus = GetNode("/root/EventBus");`},
				},
			},
		},
	}

	vs := Evaluate(BuiltInPacks(), EvalOptions{
		Root:       t.TempDir(),
		Changes:    cs,
		ActiveTags: []string{"base", "lang:csharp", "fw:godot-4"},
	})

	hits := map[string]bool{}
	for _, v := range vs {
		hits[v.RuleID] = true
		if v.Path == "src/autoload/Bootstrap.cs" && v.RuleID == "godot4-cs:no-root-getnode" {
			t.Errorf("autoload path should be exempted by allowed_in")
		}
	}
	for _, want := range []string{"godot4-cs:no-root-getnode", "godot4-cs:no-async-void", "base:hardcoded-model-id"} {
		if !hits[want] {
			t.Errorf("expected rule %q to fire, got %+v", want, vs)
		}
	}
}
