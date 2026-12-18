package initcmd

import (
	"reflect"
	"strings"
	"testing"
)

// TestScanSplitsFeatureFolders guards arc-e1s: feature folders inside a
// project (src/<Project>/Features/* in .NET, src/features/* in a React app)
// become one draft each, the project's draft keeps the rest without
// overlapping them, and folders holding no code are proposed as ignore
// entries rather than concepts.
func TestScanSplitsFeatureFolders(t *testing.T) {
	root := newRepo(t,
		"Shop.slnx",
		"src/Shop.Api/Program.cs",
		"src/Shop.Api/Shop.Api.csproj",
		"src/Shop.Api/Properties/launchSettings.json",
		"src/Shop.Api/Shared/Auth.cs",
		"src/Shop.Api/Features/FeatureMap.cs",
		"src/Shop.Api/Features/Orders/OrdersEndpoints.cs",
		"src/Shop.Api/Features/Customers/CustomersEndpoints.cs",
		"src/Shop.Api/Features/Billing/Invoice.cs",
		"src/Shop.Api/Features/Templates/report.html",
		"src/Shop.Domain/Order.cs",
		"src/assets/logo.png",
		"src/temp_db/seed.json",
		"web/index.html",
		"web/src/main.tsx",
		"web/src/assets/logo.svg",
		"web/src/features/cart/Cart.tsx",
		"web/src/features/catalog/Catalog.tsx",
	)
	res, err := Run(root, Options{Scan: true})
	if err != nil {
		t.Fatal(err)
	}
	reg := validate(t, root)
	var got []string
	for _, c := range reg.Concepts {
		got = append(got, c.ID+" "+strings.Join(c.Paths, ","))
	}
	want := []string{
		"shop-api src/Shop.Api/*,src/Shop.Api/Features/*,src/Shop.Api/Shared/**",
		"billing src/Shop.Api/Features/Billing/**",
		"customers src/Shop.Api/Features/Customers/**",
		"orders src/Shop.Api/Features/Orders/**",
		"shop-domain src/Shop.Domain/**",
		"web web/src/*",
		"cart web/src/features/cart/**",
		"catalog web/src/features/catalog/**",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("concepts:\n got %q\nwant %q", got, want)
	}
	wantIgnore := []string{
		"src/Shop.Api/Features/Templates/**",
		"src/Shop.Api/Properties/**",
		"src/assets/**",
		"src/temp_db/**",
		"web/*",
		"web/src/assets/**",
	}
	if !reflect.DeepEqual(reg.Ignore, wantIgnore) {
		t.Errorf("ignore:\n got %q\nwant %q", reg.Ignore, wantIgnore)
	}
	if !strings.Contains(strings.Join(res.Notices, "\n"), "proposed 6 folder(s) holding no code as ignore entries") {
		t.Errorf("notices = %v", res.Notices)
	}
}

// TestScanRootFeatureFolder: src/features/* at the repository root splits
// the same way, with loose files in src/features kept in their own draft.
func TestScanRootFeatureFolder(t *testing.T) {
	root := newRepo(t,
		"src/main.tsx",
		"src/features/index.ts",
		"src/features/cart/Cart.tsx",
		"src/features/catalog/Catalog.tsx",
		"src/features/catalog/data.json",
		"src/lib/http.ts",
	)
	if _, err := Run(root, Options{Scan: true}); err != nil {
		t.Fatal(err)
	}
	reg := validate(t, root)
	var got []string
	for _, c := range reg.Concepts {
		got = append(got, c.ID+" "+strings.Join(c.Paths, ","))
	}
	want := []string{
		"src src/*",
		"features src/features/*",
		"cart src/features/cart/**",
		"catalog src/features/catalog/**",
		"lib src/lib/**",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("concepts:\n got %q\nwant %q", got, want)
	}
}

// TestScanFeatureNeedsTwoFeatures: a lone subdirectory under a features
// folder is no container, so the project stays one draft.
func TestScanFeatureNeedsTwoFeatures(t *testing.T) {
	res := scan([]string{"proj/main.go", "proj/features/one/a.go"}, scanEnv{})
	if len(res.drafts) != 1 || !reflect.DeepEqual(res.drafts[0].paths, []string{"proj/**"}) {
		t.Errorf("drafts = %+v", res.drafts)
	}
}

// TestScanSplitHint: an unsplit draft with several large subdirectories is
// named in a notice, since that is the signal it holds several concepts.
func TestScanSplitHint(t *testing.T) {
	files := []string{"core/a/a.go", "core/b/b.go", "core/c/c.go", "core/d/d.go", "core/e/e.txt", "small/a/a.go"}
	lines := func(string) int { return hintMinLines }
	res := scan(files, scanEnv{lines: lines})
	if len(res.hints) != 1 || !strings.Contains(res.hints[0], "draft core (core/**) holds 4 subdirectories") ||
		!strings.Contains(res.hints[0], "(a, b, c, d)") {
		t.Errorf("hints = %q", res.hints)
	}
	if res = scan(files, scanEnv{lines: func(string) int { return hintMinLines - 1 }}); len(res.hints) != 0 {
		t.Errorf("small subdirectories must not hint: %q", res.hints)
	}
}
