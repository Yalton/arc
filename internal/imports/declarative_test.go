package imports

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDeclarativeImports_RustCppLua(t *testing.T) {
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

	// Rust
	mustWrite("src/physics.rs", "pub fn step() {}\n")
	mustWrite("src/main.rs", "use crate::physics::step;\n// use crate::ignored;\n")

	// C++
	mustWrite("include/vec.hpp", "#pragma once\n")
	mustWrite("src/app.cpp", "#include \"vec.hpp\"\n")

	// Lua
	mustWrite("lua/util.lua", "return {}\n")
	mustWrite("src/game.lua", "local util = require('util')\n")

	got, err := Imports(root, []string{"src/main.rs", "src/app.cpp", "src/game.lua"})
	if err != nil {
		t.Fatalf("Imports: %v", err)
	}

	check := func(file, wantPath string) {
		t.Helper()
		for _, imp := range got[file] {
			if imp.Path == wantPath {
				return
			}
		}
		t.Errorf("%s: expected import resolving to %q, got %+v", file, wantPath, got[file])
	}
	check("src/main.rs", "src/physics.rs")
	check("src/app.cpp", "include/vec.hpp")
	check("src/game.lua", "lua/util.lua")
}
