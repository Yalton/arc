package imports

import "testing"

// A type written out in full crosses into its namespace's directory without a
// using; it is charged at the line that names it (arc-qqx).
func TestCSharpQualifiedReferences(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"Scripts/UI/PersonalUI/PauseMenu.cs": "namespace Game.UI.PersonalUI;\npublic class PauseMenu { public static void Open() {} }\n",
		"Scripts/UI/Hud.cs":                  "namespace Game.UI;\npublic partial class Hud {}\n",
		"Scripts/UI/Dev/Hud.cs":              "namespace Game.UI;\npublic partial class Hud {}\n",
		"Scripts/UI/Theme.cs":                "namespace Game.UI;\npublic class Theme {}\n",
		"Scripts/Gameplay/Player.cs": "namespace Game.Gameplay;\n" +
			"// Game.UI.Theme in a comment\n" +
			"public class Player {\n" +
			"    string s = \"Game.UI.Theme\";\n" +
			"    void Die() { Game.UI.PersonalUI.PauseMenu.Open(); }\n" +
			"    global::Game.UI.Theme theme;\n" +
			"    Game.UI.Hud hud; // partial across two dirs: no charge\n" +
			"    void Again() { UI.PersonalUI.PauseMenu.Open(); }\n" +
			"    int n = transform.position.x;\n" +
			"}\n",
	})
	got, err := Imports(root, []string{"Scripts/Gameplay/Player.cs"})
	if err != nil {
		t.Fatal(err)
	}
	check(t, got, "Scripts/Gameplay/Player.cs",
		"5 Game.UI.PersonalUI.PauseMenu -> Scripts/UI/PersonalUI",
		"6 Game.UI.Theme -> Scripts/UI")
	for _, imp := range got["Scripts/Gameplay/Player.cs"] {
		if imp.Raw == "Game.UI.PersonalUI.PauseMenu" && (len(imp.Lines) != 2 || imp.Lines[1] != 8) {
			t.Errorf("relative name on line 8 must be charged too: Lines = %v", imp.Lines)
		}
	}
}
