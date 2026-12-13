package gate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Yalton/arc/internal/gitx"
	"github.com/Yalton/arc/internal/registry"
)

// Fixture values are assembled at run time so this file itself carries no
// secret, address or host name for any scanner (arc's own gate included).
var (
	fakeGitHubToken = "gh" + "p_" + strings.Repeat("a1B2", 9)
	fakeAWSKey      = "AK" + "IA" + "QWERTYUIOPASDFGH"
	fakeEmail       = "jane.roe" + "@" + "mailhost" + ".com"
	fakePhone       = "(312) " + "867" + "-5309"
	fakeLanHost     = "nas" + ".lan"
	fakeName        = "Zebulon Quux"
)

var leaksNow = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC) // after the built-in warn_until

func leakCtx(public bool, env map[string]string, files ...gitx.FileChange) *Context {
	reg := &registry.Registry{}
	if public {
		reg.Leaks = &registry.Leaks{Visibility: registry.VisibilityPublic}
	}
	return &Context{Reg: reg, Changes: &gitx.ChangeSet{Files: files}, Now: leaksNow,
		Getenv: func(k string) string { return env[k] }}
}

func added(path string, lines ...string) gitx.FileChange {
	fc := gitx.FileChange{Path: path, Status: gitx.Modified}
	for i, l := range lines {
		fc.Added = append(fc.Added, gitx.Line{Num: i + 1, Text: l})
	}
	return fc
}

func runLeaks(t *testing.T, ctx *Context) *Report {
	t.Helper()
	rep, err := Run(ctx, []string{"leaks"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return rep
}

// entries lists severity, place and rule of each finding, never its text.
func entries(rep *Report) string {
	var s []string
	for _, f := range rep.Findings {
		if f.Severity == Info {
			continue
		}
		s = append(s, string(f.Severity)+" "+f.Path+":"+itoa(f.Line)+" "+f.Entry)
	}
	return strings.Join(s, "\n")
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestLeaks_PublicBlocksEveryClass(t *testing.T) {
	ctx := leakCtx(true, map[string]string{"NO_LEAKS_NAMES": "# owner list\n\n" + fakeName + "\n"},
		added("cmd/app/main.go",
			`token := "`+fakeGitHubToken+`"`,
			`// contact `+fakeEmail,
			`call `+fakePhone,
			`url := "http://`+fakeLanHost+`:8080"`,
			`// written by zebulon   quux`,
			`key = "`+fakeAWSKey+`"`,
			`nothing to see here`,
		),
		added("docs/notes.md", "mail "+fakeEmail),
	)
	rep := runLeaks(t, ctx)
	want := strings.Join([]string{
		"error cmd/app/main.go:1 leaks:secret:github-pat",
		"error cmd/app/main.go:2 leaks:email",
		"error cmd/app/main.go:3 leaks:phone",
		"error cmd/app/main.go:4 leaks:lan",
		"error cmd/app/main.go:5 leaks:name",
		"error cmd/app/main.go:6 leaks:secret:aws-access-token",
		"error docs/notes.md:1 leaks:email",
	}, "\n")
	if got := entries(rep); got != want {
		t.Fatalf("findings:\n%s\nwant:\n%s", got, want)
	}
	// Neither the text output nor --json may carry a matched value.
	js, _ := json.Marshal(rep)
	for _, secret := range []string{fakeGitHubToken, fakeAWSKey, fakeEmail, fakePhone, fakeLanHost, "Zebulon", "zebulon"} {
		if strings.Contains(findings(rep), secret) || strings.Contains(string(js), secret) {
			t.Fatalf("output carries a matched value %q:\n%s", secret, js)
		}
	}
}

func TestLeaks_PrivateRepo(t *testing.T) {
	lines := []string{fakeEmail, "http://" + fakeLanHost, fakeGitHubToken}
	// After warn_until: email and secrets block, .lan names are allowed.
	rep := runLeaks(t, leakCtx(false, nil, added("a.py", lines...)))
	want := "error a.py:1 leaks:email\nerror a.py:3 leaks:secret:github-pat"
	if got := entries(rep); got != want {
		t.Fatalf("findings:\n%s\nwant:\n%s", got, want)
	}
	// Before warn_until the rule only warns.
	ctx := leakCtx(false, nil, added("a.py", lines...))
	ctx.Now = time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	rep = runLeaks(t, ctx)
	if rep.Errors != 0 || rep.Warnings != 2 {
		t.Fatalf("before warn_until: %d errors, %d warnings:\n%s", rep.Errors, rep.Warnings, entries(rep))
	}
}

func TestLeaks_AllowListsAndBoundaries(t *testing.T) {
	ctx := leakCtx(true, nil,
		added("src/x.go",
			`a := "someone@example.com"`,
			`b := "noreply@forge.org"`,
			`c := "git@forge.com:owner/repo.git"`,
			`d := "(312) 555-0199"`,
			`e := "v1.312.867.5309"`, // version-like: a dot before the match
			`f := "13128675309123"`,  // digits run on
			`g := "printer.example.lan"`,
			`h := "plan"`,
		),
		added(".env.example", "MAIL="+fakeEmail),
		added("package-lock.json", `"url": "http://`+fakeLanHost+`"`),
	)
	rep := runLeaks(t, ctx)
	if got := entries(rep); got != "" {
		t.Fatalf("want no findings, got:\n%s", got)
	}
}

func TestLeaks_TestFilesAndAllModeWarn(t *testing.T) {
	ctx := leakCtx(true, nil, added("pkg/x_test.go", fakeGitHubToken, fakeEmail))
	rep := runLeaks(t, ctx)
	// warn_files soften secrets in tests; email has no warn_files and blocks.
	want := "warning pkg/x_test.go:1 leaks:secret:github-pat\nerror pkg/x_test.go:2 leaks:email"
	if got := entries(rep); got != want {
		t.Fatalf("findings:\n%s\nwant:\n%s", got, want)
	}
	ctx = leakCtx(true, nil, added("pkg/x.go", fakeGitHubToken))
	ctx.All = true
	rep = runLeaks(t, ctx)
	if rep.Errors != 0 || rep.Warnings != 1 {
		t.Fatalf("--all: %d errors, %d warnings", rep.Errors, rep.Warnings)
	}
}

func TestLeaks_NamesUnsetIsReportedNotSilent(t *testing.T) {
	rep := runLeaks(t, leakCtx(true, nil, added("a.go", "x := 1")))
	if len(rep.Findings) != 1 || rep.Findings[0].Severity != Info ||
		!strings.Contains(rep.Findings[0].Message, "NO_LEAKS_NAMES is unset or empty") {
		t.Fatalf("want one info line about the names list, got:\n%s", findings(rep))
	}
	if rep.Errors+rep.Warnings != 0 {
		t.Fatal("the info line must not count")
	}
}

func TestLeaks_ConfigFromEnv(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "leaks.yaml")
	if err := os.WriteFile(good, []byte(`classes:
  - id: ticket
    says: internal ticket id
    fix: drop it
    public: block
    private: block
    patterns: [{id: ticket, pattern: 'TKT-\d+'}]
`), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := runLeaks(t, leakCtx(false, map[string]string{LeaksConfigEnv: good}, added("a.go", "see TKT-42", fakeEmail)))
	if got := entries(rep); got != "error a.go:1 leaks:ticket" {
		t.Fatalf("custom config: %s", got)
	}

	for name, body := range map[string]string{
		"bad-regex":  "classes: [{id: x, public: block, private: block, patterns: [{id: x, pattern: '(?<!a)b'}]}]",
		"bad-action": "classes: [{id: x, public: stop, private: block, patterns: [{id: x, pattern: 'b'}]}]",
		"unknown":    "colour: blue",
	} {
		p := filepath.Join(dir, name+".yaml")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Run(leakCtx(false, map[string]string{LeaksConfigEnv: p}, added("a.go", "b")), []string{"leaks"}); err == nil {
			t.Errorf("%s: a broken config must fail the gate, not pass", name)
		}
	}
}

func TestLeaks_DefaultConfigParses(t *testing.T) {
	cfg, err := parseLeaksConfig(defaultLeaksConfig)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Names == nil || cfg.Names.Env != "NO_LEAKS_NAMES" || len(cfg.Classes) != 4 {
		t.Fatalf("unexpected default config: %+v", cfg)
	}
}

// Through git: a pull request adding a secret in a public repository blocks,
// and lowering the visibility needs approval.
func TestLeaks_BaseModeAndApproval(t *testing.T) {
	t.Setenv("NO_LEAKS_NAMES", "")
	t.Setenv(LeaksConfigEnv, "")
	r := newRepo(t, baseRegistry+"leaks:\n  visibility: public\n")
	r.write("main.go", "package main\n")
	r.render()
	r.commitAll("base")
	r.git("branch", "base")
	r.write("main.go", "package main\n\nconst token = \""+fakeGitHubToken+"\"\n")
	r.commitAll("leak")
	rep := r.gate("base", "leaks")
	if got := entries(rep); got != "error main.go:3 leaks:secret:github-pat" {
		t.Fatalf("base mode: %s", got)
	}
	r.write(registry.Path, baseRegistry+"leaks:\n  visibility: private\n")
	r.render()
	r.commitAll("lower")
	rep = r.gate("base", "approval")
	if !strings.Contains(findings(rep), "leaks visibility lowered from public") {
		t.Fatalf("approval: %s", findings(rep))
	}
}
