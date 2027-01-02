package analyzer

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

// unusedDeps runs the unused-packages analyzer over a temp repo and returns
// the dependency names it flags.
func unusedDeps(t *testing.T, files map[string]string) []string {
	t.Helper()
	root := t.TempDir()
	var list []string
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		list = append(list, rel)
	}
	out, err := unusedPkgsAnalyzer{}.Run(Input{Root: root, Files: list})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range out {
		names = append(names, f.Message)
	}
	sort.Strings(names)
	return names
}

func flagged(dep, file string) string {
	return "declared dependency \"" + dep + "\" (in " + file + ") has 0 imports in code"
}

// slop-researcher (arc-j2z): bs4, DB drivers under SQLAlchemy, a
// "psycopg[binary]" extra that used to end the dependency list early.
func TestUnusedPackagesPythonImportNames(t *testing.T) {
	pyproject := `[project]
name = "x"
dependencies = [
  "beautifulsoup4>=4.13,<5",
  # a pin: arguments opentelemetry-api 1.46 removed
  "opentelemetry-api<1.46",
  "psycopg[binary]>=3.2,<4",
  "asyncpg>=0.29",
  "PyYAML>=6",
  "Pillow>=10",
  "opencv-python-headless>=4",
  "scikit-learn",
  "python-dateutil",
  "python-dotenv",
  "PyJWT[crypto]",
  "sqlalchemy>=2.0,<3",
  "never-imported>=1",
]

[project.optional-dependencies]
dev = ["pytest"]
`
	src := "from bs4 import BeautifulSoup\nimport yaml, cv2, jwt\nfrom PIL import Image\nfrom sklearn import svm\nfrom dateutil import parser\nimport dotenv\nfrom sqlalchemy import create_engine\n"
	got := unusedDeps(t, map[string]string{"pyproject.toml": pyproject, "src/app.py": src})
	want := []string{flagged("never-imported", "pyproject.toml"), flagged("opentelemetry-api", "pyproject.toml")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// Database drivers are not imported without SQLAlchemy.
func TestUnusedPackagesDriverNeedsSQLAlchemy(t *testing.T) {
	pyproject := "[project]\ndependencies = [\"psycopg>=3\", \"aiosqlite\"]\n"
	got := unusedDeps(t, map[string]string{"pyproject.toml": pyproject, "a.py": "import os\n"})
	if len(got) != 2 {
		t.Errorf("got %q, want both drivers flagged", got)
	}
}

// pageslop (arc-j2z): react-dom is Next.js's peer; tw-animate-css is only
// imported from CSS.
func TestUnusedPackagesNpmPeersAndCSSImports(t *testing.T) {
	pkg := `{"dependencies": {"next": "16", "react": "19", "react-dom": "19", "tw-animate-css": "1", "@fontsource/inter": "5", "left-pad": "1", "sass-lib": "1"}}`
	got := unusedDeps(t, map[string]string{
		"package.json":        pkg,
		"src/page.tsx":        "import Link from 'next/link'\nimport React from 'react'\n",
		"src/app/globals.css": "@import \"tailwindcss\";\n@import \"tw-animate-css\";\n@import url('@fontsource/inter/400.css');\n@import \"./local.css\";\n",
		"src/theme.scss":      "@use \"sass-lib/mixins\";\n",
	})
	want := []string{flagged("left-pad", "package.json")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestPyNeedles(t *testing.T) {
	for dep, want := range map[string]string{
		"beautifulsoup4": "bs4", "PyYAML": "yaml", "opencv-python-headless": "cv2",
		"python-dotenv": "dotenv", "Typing_Extensions": "typing_extensions", "slop-contracts": "slop_contracts",
		"opentelemetry-sdk": "opentelemetry", "zope.interface": "zope",
	} {
		found := false
		for _, n := range pyNeedles(dep) {
			found = found || n == want
		}
		if !found {
			t.Errorf("pyNeedles(%q) = %q, missing %q", dep, pyNeedles(dep), want)
		}
	}
}

// arc-9iu: packages of nested projects count, and one the code only reaches
// through another package's namespace is not called unused.
func TestUnusedPackagesNestedDotnetProjects(t *testing.T) {
	const proj = `<Project Sdk="Microsoft.NET.Sdk">
  <ItemGroup>
    <Using Include="Xunit" />
    <PackageReference Include="xunit" Version="2" />
    <PackageReference Include="xunit.runner.visualstudio" Version="2" />
    <PackageReference Include="Microsoft.NET.Test.Sdk" Version="17" />
    <PackageReference Include="Microsoft.EntityFrameworkCore.SqlServer" Version="8" />
    <PackageReference Include="GodotSharp" Version="4" />
    <PackageReference Include="Some.Generator" Version="1">
      <PrivateAssets>all</PrivateAssets>
    </PackageReference>
    <PackageReference Include="Newtonsoft.Json" Version="13" />
  </ItemGroup>
</Project>`
	got := unusedDeps(t, map[string]string{
		"App.sln":            "",
		"src/App/App.csproj": proj,
		"src/App/Db.cs":      "using Godot;\nusing Microsoft.EntityFrameworkCore;\nclass Db { void F(B b) => b.UseSqlServer(); }\n",
	})
	want := []string{flagged("Newtonsoft.Json", "src/App/App.csproj")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// arc-l9m: with the automatic JSX runtime no file imports react.
func TestUnusedPackagesReactJSXRuntime(t *testing.T) {
	const pkg = `{"dependencies": {"react": "19", "left-pad": "1"}}`
	leftPad := flagged("left-pad", "package.json")
	for file, want := range map[string][]string{
		"src/App.tsx": {leftPad},
		"src/app.ts":  {leftPad, flagged("react", "package.json")},
	} {
		if got := unusedDeps(t, map[string]string{"package.json": pkg, file: "export const a = 1\n"}); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", file, got, want)
		}
	}
}
