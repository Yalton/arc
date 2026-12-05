package imports

import "testing"

// Game.Net is declared in runtime and test directories (arc-0tb); each using
// is charged only to the directories whose names the file uses.
func TestCSharpSharedNamespaceNarrowing(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"src/Net/Client.cs": "namespace Game.Net;\n\npublic class Client {}\n" +
			"public static class ClientExt\n{\n    public static void Ping(this Client c) {}\n}\n",
		// Allman braces: the namespace's { is on the next line.
		"tests/Net/FakeClient.cs": "namespace Game.Net\n{\n    internal sealed class FakeClient {}\n    public delegate void OnFake(int n);\n}\n",
		"src/App/UsesRuntime.cs":  "using Game.Net;\nclass A { Client c; void F() { c.Ping(); } }\n",
		"src/App/UsesTest.cs":     "using Game.Net;\n// FakeClient in a comment\nclass B {\n  string s = \"FakeClient\";\n  FakeClient f;\n  OnFake h;\n}\n",
		"src/App/UsesNothing.cs":  "using Game.Net;\nclass C {}\n",
		"src/App/Static.cs":       "using static Game.Net.FakeClient;\nusing Alias = Game.Net.Client;\nclass D {}\n",
	})
	got, err := Imports(root, []string{"src/App/UsesRuntime.cs", "src/App/UsesTest.cs", "src/App/UsesNothing.cs", "src/App/Static.cs"})
	if err != nil {
		t.Fatal(err)
	}
	check(t, got, "src/App/UsesRuntime.cs", "2 Game.Net -> src/Net")
	check(t, got, "src/App/UsesTest.cs", "5 Game.Net -> tests/Net")
	if imp := got["src/App/UsesTest.cs"][0]; len(imp.Lines) != 2 || imp.Lines[0] != 5 || imp.Lines[1] != 6 {
		t.Errorf("UsesTest Lines = %v, want [5 6]", imp.Lines)
	}
	check(t, got, "src/App/UsesNothing.cs")
	check(t, got, "src/App/Static.cs",
		"1 Game.Net.FakeClient -> tests/Net",
		"2 Game.Net.Client -> src/Net")
}

// A nested type cannot be named through the namespace alone, so a private
// nested enum in a test harness does not tie runtime code to the tests.
func TestCSharpNestedTypesDoNotNarrow(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"src/Net/Feature.cs":   "namespace Game.Net;\npublic enum Stage { A }\n",
		"tests/Net/Harness.cs": "namespace Game.Net\n{\n    public class Harness\n    {\n        private enum Stage { Peer }\n        class Inner {}\n    }\n}\n",
		"src/App/Uses.cs":      "using Game.Net;\nclass A { Stage s; Inner i; }\n",
	})
	got, err := Imports(root, []string{"src/App/Uses.cs"})
	if err != nil {
		t.Fatal(err)
	}
	check(t, got, "src/App/Uses.cs", "2 Game.Net -> src/Net")
}

// Record types are indexed by name, a constraint keyword is never a type,
// and a CRLF file with an Allman-style namespace is still indexed.
func TestCSharpTypeIndexShapes(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"src/Net/Point.cs": "namespace Game.Net;\npublic record struct Point(int X);\n",
		"tests/Net/Box.cs": "namespace Game.Net\r\n{\r\n    public record class Box<T, U>(T Item) where T : class where U : struct;\r\n}\r\n",
		"src/App/A.cs":     "using Game.Net;\nclass A<T> where T : class { Point p; }\n",
		"src/App/B.cs":     "using Game.Net;\nclass B { Box<int, int> b; }\n",
	})
	got, err := Imports(root, []string{"src/App/A.cs", "src/App/B.cs"})
	if err != nil {
		t.Fatal(err)
	}
	check(t, got, "src/App/A.cs", "2 Game.Net -> src/Net")
	check(t, got, "src/App/B.cs", "2 Game.Net -> tests/Net")
}

// A partial type split across a runtime and a dev directory charges neither:
// naming it does not show which part the file needs.
func TestCSharpPartialTypeAcrossDirsChargesNone(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"src/Map/TileMap.cs":       "namespace Game.Map;\npublic partial class TileMap {}\npublic class Only {}\n",
		"dev/Map/TileMap.Bench.cs": "namespace Game.Map;\npublic partial class TileMap {}\npublic static partial class Rig {}\n",
		"src/Map/Rig.cs":           "namespace Game.Map;\npublic static partial class Rig {}\n",
		"src/App/A.cs":             "using Game.Map;\nusing static Game.Map.Rig;\nclass A { TileMap m; }\n",
	})
	got, err := Imports(root, []string{"src/App/A.cs"})
	if err != nil {
		t.Fatal(err)
	}
	check(t, got, "src/App/A.cs")
}

// Files in a namespace see its types, and its parents' types, without a
// using; a reference to a type declared only in another directory is
// charged there (arc-gqs).
func TestCSharpSameNamespaceReferences(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"src/Net/Transport.cs":  "namespace Game.Net;\npublic class Transport {}\n",
		"src/Steam/SteamApi.cs": "namespace Game.Net;\npublic class SteamApi {}\n",
		"src/Core/Clock.cs":     "namespace Game;\npublic class Clock {}\n",
		"src/Net/UsesSteam.cs":  "namespace Game.Net;\n\nclass A\n{\n    Transport t;\n    SteamApi s;\n    Clock c;\n}\n",
		"src/Net/LocalOnly.cs":  "namespace Game.Net\n{\n    class B { Transport t; }\n}\n",
	})
	got, err := Imports(root, []string{"src/Net/UsesSteam.cs", "src/Net/LocalOnly.cs"})
	if err != nil {
		t.Fatal(err)
	}
	check(t, got, "src/Net/UsesSteam.cs",
		"6 Game.Net -> src/Steam",
		"7 Game -> src/Core")
	check(t, got, "src/Net/LocalOnly.cs")
}
