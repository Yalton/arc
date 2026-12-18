package analyzer

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/Yalton/arc/internal/registry"
)

// untestedIDs runs the untested-components analyzer over files and returns
// the flagged component ids. ignore mirrors the globs `arc init` writes, so
// the test files are hidden from placement as in a real enrolment.
func untestedIDs(t *testing.T, files map[string]string, concepts []registry.Concept) []string {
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
	reg := &registry.Registry{Version: 1, System: registry.System{Name: "demo"}, Concepts: concepts,
		Ignore: []string{"**/Tests/**", "**/*Tests.cs", "**/test_*.py", "**/*_test.go", "tests/**"}}
	out, err := untestedAnalyzer{}.Run(Input{Root: root, Reg: reg, Files: list})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, f := range out {
		ids = append(ids, f.Component)
	}
	sort.Strings(ids)
	return ids
}

func concept(id string, paths ...string) registry.Concept {
	return registry.Concept{ID: id, Name: id, Summary: id + ".", Paths: paths}
}

// A C# Tests/ project outside src/, hidden by the default ignore globs,
// still tests the components it names (arc-zhu: InNetwork).
func TestUntestedSeesIgnoredCSharpTestsProject(t *testing.T) {
	got := untestedIDs(t, map[string]string{
		"src/Domain/Money.cs":            "namespace Game.Domain;\n",
		"src/Net/Peer.cs":                "namespace Game.Net;\n",
		"src/Ui/Hud.cs":                  "namespace Game.Ui;\n",
		"Tests/Game.Tests/MoneyTests.cs": "using Game.Domain;\nusing Xunit;\n",
		"Tests/Game.Tests/PeerTests.cs":  "using Xunit;\npublic class PeerTests {}\n",
	}, []registry.Concept{concept("domain", "src/Domain/**"), concept("net", "src/Net/**"), concept("ui", "src/Ui/**")})
	if want := "ui"; len(got) != 1 || got[0] != want {
		t.Errorf("untested = %q, want only %q (domain by using, net by name stem)", got, want)
	}
}

// Rust sibling *_tests.rs files and inline #[cfg(test)] modules are tests.
func TestUntestedSeesRustSiblingAndInlineTests(t *testing.T) {
	got := untestedIDs(t, map[string]string{
		"src/worldgen/landscape.rs":       "pub fn land() {}\n",
		"src/worldgen/landscape_tests.rs": "use super::*;\n#[test] fn t() {}\n",
		"src/sim/save.rs":                 "pub fn save() {}\n#[cfg(test)]\nmod tests { #[test] fn t() {} }\n",
		"src/hydro/flow.rs":               "pub fn flow() {}\n",
	}, []registry.Concept{concept("worldgen", "src/worldgen/**"), concept("sim", "src/sim/**"), concept("hydro", "src/hydro/**")})
	if len(got) != 1 || got[0] != "hydro" {
		t.Errorf("untested = %q, want only hydro", got)
	}
}

// Python tests/ at the top level reach the package by import and by name.
func TestUntestedSeesTopLevelPythonTests(t *testing.T) {
	got := untestedIDs(t, map[string]string{
		"velma_dictate/client.py": "x = 1\n",
		"extension/main.js":       "var x\n",
		"tests/test_client.py":    "from velma_dictate import client\n",
	}, []registry.Concept{concept("velma-dictate", "velma_dictate/**"), concept("extension", "extension/**")})
	if len(got) != 1 || got[0] != "extension" {
		t.Errorf("untested = %q, want only extension", got)
	}
}

// Integration tests in a separate test project reach API features over
// HTTP and infrastructure through a namespace no concept is named after
// (arc-2o6). A route the tests request and a namespace they import both
// count; a feature no test reaches stays flagged.
func TestUntestedSeesRoutesAndNamespacesFromTestProject(t *testing.T) {
	got := untestedIDs(t, map[string]string{
		"src/Shop.Api/Features/Orders/OrderEndpoints.cs": "namespace Shop.Api.Features.Orders;\n" +
			"var g = app.MapGroup(\"/shops/{shopId:guid}/orders\");\ng.MapGet(\"/\", List);\n",
		"src/Shop.Api/Features/Billing/InvoiceEndpoints.cs": "namespace Shop.Api.Features.Billing;\n" +
			"app.MapGet(\"/shops/{shopId}/invoices/{invoiceId}\", Get);\n",
		"src/Shop.Api/Features/Reports/ReportEndpoints.cs": "namespace Shop.Api.Features.Reports;\n" +
			"app.MapGet(\"/shops/{shopId}/reports\", List);\n",
		"deploy/Shop.Deploy/StackBuilder.cs": "namespace Acme.Cloud.Stacks;\npublic class StackBuilder {}\n",
		"tests/Shop.IntegrationTests/OrderFlowTests.cs": "using Xunit;\n" +
			"await client.PostAsync($\"/shops/{shopId}/orders\", body);\n" +
			"await client.GetAsync($\"http://localhost/shops/{shopId}/invoices/{id}?expand=lines\");\n",
		"tests/Shop.IntegrationTests/SynthCheck.cs": "using Acme.Cloud.Stacks;\nnew StackBuilder();\n",
	}, []registry.Concept{
		concept("orders", "src/Shop.Api/Features/Orders/**"),
		concept("billing", "src/Shop.Api/Features/Billing/**"),
		concept("reports", "src/Shop.Api/Features/Reports/**"),
		concept("infra", "deploy/**"),
	})
	if len(got) != 1 || got[0] != "reports" {
		t.Errorf("untested = %q, want only reports", got)
	}
}

// A request is charged to the most specific route it hits: a test of a
// nested route does not prove the shorter parent route of another feature.
func TestUntestedRouteCreditsMostSpecific(t *testing.T) {
	got := untestedIDs(t, map[string]string{
		"src/Orders/Api.ts": "router.get('/orders', list)\n",
		"src/Items/Api.ts":  "router.get('/orders/:orderId/items', items)\n",
		"tests/items.ts":    "await request(app).get(`/orders/${id}/items`)\n",
	}, []registry.Concept{concept("orders", "src/Orders/**"), concept("items", "src/Items/**")})
	if len(got) != 1 || got[0] != "orders" {
		t.Errorf("untested = %q, want only orders", got)
	}
}

// A route two components declare proves neither; non-code test files
// (recorded responses, API snapshots) and parameter-only routes prove
// nothing.
func TestUntestedRouteNegatives(t *testing.T) {
	got := untestedIDs(t, map[string]string{
		"src/A/a.py":                 "@app.get('/catalog/{id}')\ndef a(): pass\n",
		"src/B/b.py":                 "@app.get('/catalog/{id}')\ndef b(): pass\n",
		"src/C/c.go":                 "package c\nfunc init() { http.HandleFunc(\"/{id}\", h) }\n",
		"src/D/d.go":                 "package d\nfunc init() { http.HandleFunc(\"/ledger\", h) }\n",
		"tests/api_check.py":         "client.get('/catalog/7')\nclient.get('/x/1')\n",
		"tests/recorded/ledger.json": "{\"url\": \"/ledger\"}\n",
	}, []registry.Concept{concept("a", "src/A/**"), concept("b", "src/B/**"), concept("c", "src/C/**"), concept("d", "src/D/**")})
	want := []string{"a", "b", "c", "d"}
	if len(got) != len(want) {
		t.Fatalf("untested = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("untested = %q, want %q", got, want)
		}
	}
}

// A concept's tests globs map test files to it when nothing else links them.
func TestUntestedHonoursDeclaredTests(t *testing.T) {
	c := concept("jobs", "src/Jobs/**")
	c.Tests = []string{"qa/**/*.feature"}
	got := untestedIDs(t, map[string]string{
		"src/Jobs/Runner.cs":       "namespace Shop.Jobs;\n",
		"src/Mail/Sender.cs":       "namespace Shop.Mail;\n",
		"qa/specs/nightly.feature": "Feature: nightly\n",
	}, []registry.Concept{c, concept("mail", "src/Mail/**")})
	if len(got) != 1 || got[0] != "mail" {
		t.Errorf("untested = %q, want only mail", got)
	}
}

// Controller attribute routes sit under the class's [Route] template, with
// [controller] as the class name. A relative route never matches a request
// for another resource that only ends the same way, and import specifiers
// are not requests.
func TestUntestedAttributeRoutesAndRelativeRoutes(t *testing.T) {
	got := untestedIDs(t, map[string]string{
		"src/Api/Controllers/CatalogController.cs": "namespace Shop.Api.Controllers;\n" +
			"[ApiController]\n[Route(\"api/[controller]\")]\npublic class CatalogController {\n" +
			"    [HttpGet(\"search\")] public void Search() {}\n}\n",
		"src/Api/Controllers/StockController.cs": "namespace Shop.Api.Controllers.Stock;\n" +
			"[Route(\"api/[controller]\")]\npublic class StockController {\n" +
			"    [HttpGet(\"levels\")] public void Levels() {}\n}\n",
		"src/Lists/routes.ts":       "router.get('/wishlists', list)\n",
		"src/Wish/routes.ts":        "group.get('/{id}/wishlists', items)\n",
		"tests/catalog.spec.ts":     "await client.get('/api/catalog/search?q=x')\nawait client.get('/reviews/levels')\n",
		"tests/imports.spec.ts":     "import { x } from '../lib/wishlists'\nawait client.get('/users/7/wishlists')\n",
		"tests/fixtures/notes.json": "{}\n",
	}, []registry.Concept{
		concept("catalog", "src/Api/Controllers/CatalogController.cs"),
		concept("stock", "src/Api/Controllers/StockController.cs"),
		concept("lists", "src/Lists/**"),
		concept("wish", "src/Wish/**"),
	})
	want := []string{"lists", "stock", "wish"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("untested = %q, want %q", got, want)
	}
}
