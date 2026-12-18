package analyzer

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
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

// A feature that adds a relative group under a parent group declared in
// another file is reached at the composed route: the parent group is a
// variable passed to the feature's Map method, or comes from a shared
// extension method (arc-ql7). Tests that build the URL by concatenation,
// from a string constant or through a helper still hit it; a feature no
// test reaches stays flagged.
func TestUntestedComposesRouteGroupsAcrossFiles(t *testing.T) {
	got := untestedIDs(t, map[string]string{
		"src/Shop.Api/Program.cs": "var app = builder.Build();\n" +
			"var shop = app.MapGroup(\"/shops/{shopId:guid}\")\n    .RequireAuthorization();\n" +
			"shop.MapCoupons();\nGiftEndpoints.MapGifts(shop);\napp.MapReturns();\n",
		"src/Shop.Api/Common/ShopRoutes.cs": "namespace Shop.Api.Common;\npublic static class ShopRoutes {\n" +
			"    public static RouteGroupBuilder MapShopGroup(this IEndpointRouteBuilder app) =>\n" +
			"        app.MapGroup(\"/shops/{shopId}\");\n}\n",
		"src/Shop.Api/Features/Coupons/CouponEndpoints.cs": "namespace Shop.Api.Features.Coupons;\n" +
			"public static class CouponEndpoints {\n" +
			"    public static RouteGroupBuilder MapCoupons(this RouteGroupBuilder group) {\n" +
			"        var coupons = group.MapGroup(\"coupons\").WithTags(\"Coupons\");\n" +
			"        coupons.MapGet(\"/\", List);\n        coupons.MapPost(\"{couponId}/redeem\", Redeem);\n" +
			"        return group;\n    }\n}\n",
		"src/Shop.Api/Features/Returns/ReturnEndpoints.cs": "namespace Shop.Api.Features.Returns;\n" +
			"public static class ReturnEndpoints {\n" +
			"    public static void MapReturns(this IEndpointRouteBuilder app) {\n" +
			"        var returns = app.MapShopGroup().MapGroup(\"/returns\");\n" +
			"        returns.MapGet(\"/{returnId}\", (Guid returnId) => { return Results.Ok(); });\n    }\n}\n",
		"src/Shop.Api/Features/Gifts/GiftEndpoints.cs": "namespace Shop.Api.Features.Gifts;\n" +
			"public static class GiftEndpoints {\n" +
			"    public static void MapGifts(RouteGroupBuilder group) {\n" +
			"        group.MapGroup(\"gifts\").MapGet(\"/\", List);\n    }\n}\n",
		"tests/Shop.IntegrationTests/ShopApiTests.cs": "using Xunit;\npublic class ShopApiTests {\n" +
			"    private const string ShopsBase = \"/shops/\";\n" +
			"    private static string ShopUrl => $\"/shops/{ShopId}\";\n" +
			"    private static string Url(string rest) => $\"/shops/{ShopId}/{rest}\";\n" +
			"    [Fact] public async Task Coupons() {\n" +
			"        await client.GetAsync(ShopsBase + shopId + \"/coupons\");\n" +
			"        await client.PostAsync(Url(\"coupons/7/redeem\"), null);\n" +
			"        await client.GetAsync($\"{ShopUrl}/returns/{returnId}\");\n    }\n}\n",
	}, []registry.Concept{
		concept("shell", "src/Shop.Api/Program.cs"),
		concept("common", "src/Shop.Api/Common/**"),
		concept("coupons", "src/Shop.Api/Features/Coupons/**"),
		concept("returns", "src/Shop.Api/Features/Returns/**"),
		concept("gifts", "src/Shop.Api/Features/Gifts/**"),
	})
	want := []string{"common", "gifts", "shell"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("untested = %q, want %q", got, want)
	}
}

// Each way of building a URL is enough on its own: concatenation with a
// constant, a helper with a literal argument, and an interpolated constant.
func TestUntestedRequestBuilders(t *testing.T) {
	code := map[string]string{
		"src/Coupons/routes.ts": "router.get('/shops/:shopId/coupons', list)\n",
	}
	for name, test := range map[string]string{
		"concat":   "const SHOPS = '/shops/'\nawait request(app).get(SHOPS + shop.id + '/coupons')\n",
		"helper":   "const url = (rest: string) => `/shops/${shopId}/${rest}`\nawait request(app).get(url('coupons'))\n",
		"constant": "const SHOP = `/shops/${shopId}`\nawait request(app).get(`${SHOP}/coupons`)\n",
	} {
		files := map[string]string{"tests/coupons.test.ts": test}
		for k, v := range code {
			files[k] = v
		}
		if got := untestedIDs(t, files, []registry.Concept{concept("coupons", "src/Coupons/**")}); len(got) != 0 {
			t.Errorf("%s: untested = %q, want none", name, got)
		}
	}
}

// Composed routes are owned by the file that declares the leaf; a builder
// parameter whose callers are unknown adds no route, so its relative
// literal keeps the anchored match.
func TestRouteGroupComposition(t *testing.T) {
	g := newGroupComposer()
	g.addFile("shell", []byte("var shop = app.MapGroup(\"/shops/{shopId}\");\nGiftEndpoints.MapGifts(shop);\nMapCoupons(shop);\n"))
	g.addFile("gifts", []byte("public static void MapGifts(RouteGroupBuilder group) {\n    group.MapGroup(\"gifts\").MapGet(\"{giftId}\", Get);\n}\n"))
	g.addFile("coupons", []byte("static void MapCoupons(RouteGroupBuilder g) { g.MapPost(\"coupons/{id}/redeem\", R); }\n"))
	g.addFile("orphan", []byte("static void MapStock(this RouteGroupBuilder g) { g.MapGet(\"stock\", L); }\n"))
	g.addFile("goapi", []byte("func registerOrders(rg *gin.RouterGroup) {\n\torders := rg.Group(\"/orders\")\n\torders.GET(\"/:id\", get)\n}\n"+
		"func main() {\n\tv1 := r.Group(\"/v1/shops/:shopId\")\n\tregisterOrders(v1)\n}\n"))
	x := newRouteIndex()
	g.compose(x)
	want := map[string]string{
		"shops/*/gifts": "gifts", "shops/*/gifts/*": "gifts", "shops/*/coupons/*/redeem": "coupons",
		"v1/shops/*/orders": "goapi", "v1/shops/*/orders/*": "goapi",
	}
	for key, id := range want {
		if !x.owners[key][id] {
			t.Errorf("route %s not owned by %s; routes: %v", key, id, x.owners)
		}
	}
	for key := range x.owners {
		if x.owners[key]["orphan"] {
			t.Errorf("unresolved builder added route %s", key)
		}
	}
}

// Browser end-to-end tests navigate by page URL and import no feature
// code (arc-cj2). Client-side routes (React Router objects and <Route>
// elements, nested under their parents) link a navigation to the concept
// owning the page component the route renders, not to the router file. A
// page route and an HTTP route with the same path do not cancel each
// other, and an HTTP route is not credited by a navigation.
func TestUntestedLinksE2ENavigationToPages(t *testing.T) {
	got := untestedIDs(t, map[string]string{
		"tsconfig.json": `{"compilerOptions": {"baseUrl": ".", "paths": {"@/*": ["src/*"]}}}`,
		"src/app/router.tsx": "import { createBrowserRouter } from 'react-router-dom'\n" +
			"import { Layout } from './Layout'\nimport { CartPage } from '../features/cart/CartPage'\n" +
			"import CatalogPage from '@/features/catalog'\n" +
			"const OrdersPage = lazy(() => import('../features/orders/OrdersPage'))\n" +
			"export const router = createBrowserRouter([\n  {\n    path: '/',\n    element: <Layout />,\n    children: [\n" +
			"      { path: 'cart', element: <CartPage /> },\n" +
			"      { path: 'catalog/:slug', element: <CatalogPage /> },\n" +
			"      { path: 'orders', element: <OrdersPage /> },\n" +
			"      { path: 'wishlist', lazy: () => import('../features/wishlist/route') },\n" +
			"    ],\n  },\n])\n",
		"src/app/Layout.tsx": "export function Layout() { return null }\n",
		"src/app/AdminRoutes.tsx": "import { ReportsPage } from '../features/reports/ReportsPage'\n" +
			"export const AdminRoutes = () => (\n  <Routes>\n    <Route path=\"/admin\" element={<AdminLayout />}>\n" +
			"      <Route path=\"reports\" element={<ReportsPage />} />\n    </Route>\n  </Routes>\n)\n",
		"src/features/cart/CartPage.tsx":       "export function CartPage() { return null }\n",
		"src/features/catalog/index.ts":        "export { default } from './CatalogPage'\n",
		"src/features/catalog/CatalogPage.tsx": "export default function CatalogPage() { return null }\n",
		"src/features/orders/OrdersPage.tsx":   "export default function OrdersPage() { return null }\n",
		"src/features/wishlist/route.tsx":      "export function Component() { return null }\n",
		"src/features/reports/ReportsPage.tsx": "export function ReportsPage() { return null }\n",
		"server/routes.ts":                     "router.get('/orders', listOrders)\n",
		"e2e/shop.spec.ts": "import { test } from '@playwright/test'\n" +
			"test('shop', async ({ page, baseURL }) => {\n  await page.goto('/cart')\n" +
			"  await page.goto(`/catalog/${slug}`)\n  await page.goto(`${baseURL}/orders?tab=open`)\n" +
			"  await page.goto('/admin/reports')\n  await page.getByRole('link', { name: 'Wishlist' }).click()\n})\n",
	}, []registry.Concept{
		concept("shell", "src/app/**"),
		concept("cart", "src/features/cart/**"),
		concept("catalog", "src/features/catalog/**"),
		concept("orders", "src/features/orders/**"),
		concept("wishlist", "src/features/wishlist/**"),
		concept("reports", "src/features/reports/**"),
		concept("api", "server/**"),
	})
	want := []string{"api", "shell", "wishlist"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("untested = %q, want %q", got, want)
	}
}

// File-based routes (Next.js app and pages routers, route folders) are
// page routes too.
func TestUntestedLinksE2ENavigationToFileRoutes(t *testing.T) {
	got := untestedIDs(t, map[string]string{
		"app/orders/[orderId]/page.tsx": "export default function Page() { return null }\n",
		"app/(shop)/blog/page.tsx":      "export default function Page() { return null }\n",
		"pages/help/faq.tsx":            "export default function Faq() { return null }\n",
		"cypress/e2e/orders.cy.ts":      "cy.visit('/orders/12')\ncy.visit('/help/faq')\n",
	}, []registry.Concept{
		concept("orders", "app/orders/**"), concept("blog", "app/(shop)/**"), concept("help", "pages/**"),
	})
	if strings.Join(got, ",") != "blog" {
		t.Errorf("untested = %q, want only blog", got)
	}
}
