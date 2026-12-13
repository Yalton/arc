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
	fakeGitHubToken = "gh" + "p_" + mix(36, alnum)
	fakeAWSKey      = "AK" + "IA" + mix(16, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567")
	fakeEmail       = "jane.roe" + "@" + "mailhost" + ".com"
	fakePhone       = "(312) " + "867" + "-5309"
	fakeLanHost     = "nas" + ".lan"
	fakeName        = "Zebulon Quux"
)

const (
	alnum = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	hexLo = "0123456789abcdef"
)

// mix returns n deterministic, high-entropy characters from alphabet.
func mix(n int, alphabet string) string {
	b := make([]byte, n)
	x := uint32(2463534242)
	for i := range b {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		b[i] = alphabet[x%uint32(len(alphabet))]
	}
	return string(b)
}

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
			`i := "https://user:tok@forge.com/x/y"`,
			`j := "ops@build.example.net"`,
			`usage: --bounced a@x.net,b@y.net`,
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
	ids := map[string]bool{}
	for _, c := range cfg.Classes {
		for _, p := range c.Patterns {
			if ids[c.ID+":"+p.ID] {
				t.Errorf("pattern %s:%s repeated", c.ID, p.ID)
			}
			ids[c.ID+":"+p.ID] = true
		}
	}
	if n := len(cfg.Classes[3].Patterns); n < 200 {
		t.Errorf("secret class has %d patterns; want the gitleaks set (over 200)", n)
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

// One positive per hand-checked secret rule, so a pattern that silently
// matches nothing shows up. Every pattern must also compile and parse.
func TestLeaks_SecretRulePositives(t *testing.T) {
	cases := map[string]string{
		"private-key":             "-----BEGIN RSA " + "PRIVATE KEY-----",
		"aws-access-token":        `key = "` + fakeAWSKey + `"`,
		"github-pat":              `t := "` + fakeGitHubToken + `"`,
		"github-fine-grained-pat": "github" + "_pat_" + mix(82, alnum),
		"github-oauth":            "gh" + "o_" + mix(36, alnum),
		"github-app-token":        "gh" + "s_" + mix(36, alnum),
		"gitlab-pat":              "gl" + "pat-" + mix(20, alnum),
		"slack-bot-token":         "xo" + "xb-" + "1234567890123-1234567890123-" + mix(24, alnum),
		"stripe-access-token":     `k = "` + "sk" + "_live_" + mix(24, alnum) + `"`,
		"gcp-api-key":             `k = "` + "AI" + "za" + mix(35, alnum) + `"`,
		"openai-api-key":          `k = "` + "sk-" + mix(20, alnum) + "T3Blbk" + "FJ" + mix(20, alnum) + `"`,
		"anthropic-api-key":       `k = "` + "sk-ant-" + "api03-" + mix(93, alnum) + "AA" + `"`,
		"npm-access-token":        `k = "` + "np" + "m_" + mix(36, "abcdefghijklmnopqrstuvwxyz0123456789") + `"`,
		"digitalocean-pat":        `k = "` + "do" + "p_v1_" + mix(64, hexLo) + `"`,
		"jwt":                     `k = "` + "ey" + "J" + mix(20, alnum) + ".ey" + "J" + mix(20, alnum) + "." + mix(20, alnum) + `"`,
		"slack-webhook-url":       "https://hooks." + "slack.com/services/" + mix(44, alnum),
	}
	for id, line := range cases {
		rep := runLeaks(t, leakCtx(true, nil, added("src/app.py", line)))
		got := entries(rep)
		if !strings.Contains(got, "leaks:secret:"+id) {
			t.Errorf("%s: no finding for its positive; got %q", id, got)
		}
		if js, _ := json.Marshal(rep); strings.Contains(string(js), line) {
			t.Errorf("%s: output carries the line", id)
		}
	}
	// Low-entropy placeholders and the global allowlist pass.
	for _, line := range []string{
		"gh" + "p_" + strings.Repeat("a", 36),
		"AK" + "IA" + "IOSFODNN7EXAMPLE",
	} {
		if got := entries(runLeaks(t, leakCtx(true, nil, added("src/app.py", line)))); got != "" {
			t.Errorf("placeholder %q flagged: %s", line[:6], got)
		}
	}
}
