package symbols

import (
	"strings"
	"testing"
)

const rustSrc = `//! Crate docs.
use std::fmt;

/// Terrain heights for one chunk. Second sentence.
pub struct Heightmap<T> {
    data: Vec<T>,
}

pub(crate) enum Biome { Grass, Sand }
pub(super) fn hidden() {}
fn private() { let s = "pub fn not_real() {"; }
pub const MAX: u32 = 4;
pub static mut COUNTER: u32 = 0;
pub type Cells = Vec<u8>;
pub trait Mesher { fn mesh(&self); }
pub async fn load() {}
pub unsafe extern "C" fn shim() {}

impl<T: Clone> Heightmap<T>
where
    T: Copy,
{
    /// Sample a cell.
    pub fn sample(&self, c: char) -> T {
        let _ = '{';
        self.data[0]
    }
    pub const SIZE: usize = 64;
    fn internal(&self) {}
}

impl fmt::Display for Heightmap<u8> {
    fn fmt(&self, f: &mut fmt::Formatter) -> fmt::Result { Ok(()) }
}

/* pub fn commented() {} */
pub mod lod {
    pub fn level() -> u8 { 0 }
    impl super::Heightmap<u8> {
        pub fn lod(&self) {}
    }
}

#[cfg(test)]
mod tests {
    pub fn helper() {}
}

pub fn after_tests() {}
`

func TestRustSymbols(t *testing.T) {
	var got []string
	for _, s := range rustSymbols("src/a.rs", []byte(rustSrc)) {
		got = append(got, s.Kind+" "+s.Name)
		if s.Name == "Heightmap" && s.Doc != "Terrain heights for one chunk." {
			t.Errorf("doc = %q", s.Doc)
		}
		if s.Name == "Heightmap.sample" && s.Doc != "Sample a cell." {
			t.Errorf("method doc = %q", s.Doc)
		}
	}
	want := []string{
		"type Heightmap", "type Biome", "const MAX", "var COUNTER", "type Cells",
		"interface Mesher", "func load", "func shim",
		"method Heightmap.sample", "const Heightmap.SIZE",
		"func level", "method Heightmap.lod", "func after_tests",
	}
	if strings.Join(got, ", ") != strings.Join(want, ", ") {
		t.Errorf("symbols:\n got %s\nwant %s", strings.Join(got, ", "), strings.Join(want, ", "))
	}
}

func TestRustTestFilesHaveNoExtractor(t *testing.T) {
	for _, f := range []string{"src/foo_tests.rs", "src/tests.rs", "tests/it.rs"} {
		if extractor(f) != nil {
			t.Errorf("%s is test code", f)
		}
	}
	if extractor("src/lib.rs") == nil {
		t.Error("src/lib.rs needs the Rust extractor")
	}
}
