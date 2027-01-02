package server

import (
	"bytes"
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// inlineHandler matches an HTML event-handler attribute such as onclick=.
var inlineHandler = regexp.MustCompile(`(?i)\son[a-z]+\s*=`)

// TestUIHasNoInlineHandlers keeps data out of JavaScript source: the page
// attaches every handler with addEventListener and passes values through
// data- attributes, so nothing rendered from the store is ever parsed as code.
func TestUIHasNoInlineHandlers(t *testing.T) {
	for i, line := range strings.Split(string(uiHTML), "\n") {
		if inlineHandler.MatchString(line) {
			t.Errorf("ui.html:%d has an inline event handler: %s", i+1, strings.TrimSpace(line))
		}
	}
}

// Harmless payloads: each one, if it ever ran as script, only sets a marker
// attribute on <body>. The quote ends a string literal in an inline handler.
const (
	hostileDep    = `left-pad@1.0.0');document.body.dataset.pwnedDep=('1`
	hostileRuleID = `rule-x');document.body.dataset.pwnedRule=('1`
	markupDep     = `<img src=x onerror="document.body.dataset.pwnedImg=1">`
)

// uiDriver runs inside the page after it loads. It opens the repository,
// clicks every "add rule" and "Approve" button the way an admin would, and
// reports what the pull-pack dialog received.
const uiDriver = `<script>
window.alert = msg => { document.body.dataset.alerts = (document.body.dataset.alerts || '') + msg + '\n'; };
(async () => {
  const sleep = ms => new Promise(r => setTimeout(r, ms));
  try {
    for (let i = 0; i < 100 && !document.querySelector('.repo'); i++) await sleep(50);
    await viewRepo('demo-repo');
    const labels = [];
    for (const b of document.querySelectorAll('#stack-pills button')) {
      b.click();
      labels.push(document.getElementById('pp-dep-label').textContent);
      document.getElementById('pull-pack-dlg').close();
    }
    document.body.dataset.ppLabels = JSON.stringify(labels);
    // The other converted handlers: tabs, settings, a mode change, a dialog.
    document.getElementById('tab-rules').click();
    const checks = [];
    checks.push(document.getElementById('panel-rules').style.display === 'block' ? 'tab' : 'no-tab');
    document.querySelector('[data-action="toggle-settings"]').click();
    checks.push(document.querySelector('[data-action="rule-mode"]') ? 'settings' : 'no-settings');
    document.querySelector('[data-action="rule-mode"][data-mode="warn"]').click();
    await sleep(300);
    const propose = document.querySelector('[data-dialog="new-rule-dlg"][data-action="show-dialog"]');
    propose.click();
    checks.push(document.getElementById('new-rule-dlg').open ? 'dialog-open' : 'no-dialog');
    document.querySelector('#new-rule-dlg [data-action="close-dialog"]').click();
    checks.push(document.getElementById('new-rule-dlg').open ? 'dialog-stuck' : 'dialog-closed');
    document.body.dataset.checks = checks.join(',');
    for (let i = 0; i < 100 && !document.querySelector('#candidates button.approve'); i++) await sleep(50);
    document.querySelectorAll('#candidates button.approve').forEach(b => b.click());
    await sleep(300);
  } catch (err) {
    document.body.dataset.driverError = String(err);
  }
  document.body.dataset.done = '1';
})();
</script>`

func findChrome() string {
	if p := os.Getenv("ARC_TEST_CHROME"); p != "" {
		return p
	}
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

// TestUIStoredValuesNeverRunAsScript loads the real page in headless Chromium
// with a dependency name and an agent-proposed rule id that each break out of
// a quoted JavaScript string, clicks the buttons built from them, and checks
// that no payload ran and that the handlers received the exact values.
func TestUIStoredValuesNeverRunAsScript(t *testing.T) {
	chrome := findChrome()
	if chrome == "" {
		if os.Getenv("ARC_TEST_BROWSER") == "require" {
			t.Fatal("ARC_TEST_BROWSER=require but no Chromium found; install it or set ARC_TEST_CHROME")
		}
		t.Skip("skipping the browser test: no Chromium found (looked for chromium, chromium-browser, google-chrome, google-chrome-stable); install one or set ARC_TEST_CHROME to its path")
	}
	store, err := OpenStore(":memory:")
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	defer store.Close()
	// No tokens: the page runs as local admin, so the admin buttons render.
	srv := New(Config{Store: store, Version: "test"})

	if err := store.UpsertRepo(RepoRecord{
		Name:         "demo-repo",
		ProjectType:  "agent-tool",
		HealthScore:  90,
		UnmappedDeps: []string{hostileDep, markupDep},
	}); err != nil {
		t.Fatalf("UpsertRepo: %v", err)
	}
	rule, err := store.ProposeRule(RuleRecord{Title: "Demo rule", Pattern: "x", Message: "demo"})
	if err != nil {
		t.Fatalf("ProposeRule: %v", err)
	}
	// The store refuses such an id now (arc-8il); a row from before must
	// still be harmless on the page.
	if _, err := store.db.Exec("UPDATE rules SET id = ? WHERE id = ?", hostileRuleID, rule.ID); err != nil {
		t.Fatalf("plant hostile rule id: %v", err)
	}

	page := bytes.Replace(uiHTML, []byte("</body>"), []byte(uiDriver+"</body>"), 1)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(page)
			return
		}
		srv.ServeHTTP(w, r)
	}))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, chrome,
		"--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
		"--user-data-dir="+t.TempDir(), "--virtual-time-budget=10000", "--dump-dom", ts.URL+"/")
	// Chromium refuses its sandbox as root (CI containers); the page is the
	// test's own local server, so run it unsandboxed only there.
	if os.Getuid() == 0 {
		cmd.Args = append(cmd.Args[:1], append([]string{"--no-sandbox"}, cmd.Args[1:]...)...)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("chromium: %v\n%s", err, stderr.String())
	}
	dom := string(out)
	body := regexp.MustCompile(`<body[^>]*>`).FindString(dom)
	if !strings.Contains(body, `data-done="1"`) {
		t.Fatalf("driver did not finish; body tag: %s", body)
	}
	for _, marker := range []string{"data-pwned-dep", "data-pwned-rule", "data-pwned-img"} {
		if strings.Contains(body, marker) {
			t.Errorf("stored value ran as script (%s set); body tag: %s", marker, body)
		}
	}
	if strings.Contains(body, "data-driver-error") {
		t.Fatalf("driver error; body tag: %s", body)
	}
	// The dialog must have received each dependency name exactly as stored.
	m := regexp.MustCompile(`data-pp-labels="([^"]*)"`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no pull-pack labels recorded; body tag: %s", body)
	}
	var labels []string
	if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &labels); err != nil {
		t.Fatalf("pull-pack labels: %v", err)
	}
	if want := []string{hostileDep, markupDep}; !slices.Equal(labels, want) {
		t.Errorf("pull-pack dialog received %q, want %q", labels, want)
	}
	if want := `data-checks="tab,settings,dialog-open,dialog-closed"`; !strings.Contains(body, want) {
		t.Errorf("converted handlers misbehaved: want %s; body tag: %s", want, body)
	}
	overrides, err := store.ListRepoRuleOverrides("demo-repo")
	if err != nil {
		t.Fatalf("ListRepoRuleOverrides: %v", err)
	}
	warned := false
	for _, ov := range overrides {
		warned = warned || ov.Mode == "warn"
	}
	if !warned {
		t.Errorf("mode button did not save a warn override; overrides: %+v", overrides)
	}
	// The Approve button must have sent the exact rule id.
	rules, err := store.ListRules("approved", "")
	if err != nil {
		t.Fatalf("ListRules: %v", err)
	}
	if len(rules) != 1 || rules[0].ID != hostileRuleID {
		t.Errorf("approve did not reach rule %q; approved: %+v", hostileRuleID, rules)
	}
}
