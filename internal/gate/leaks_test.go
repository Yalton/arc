package gate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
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
			"Signed-off-by: dependabot[bot] <support"+"@github.com>",
			`c := "git@forge.com:owner/repo.git"`,
			`d := "(312) 555-0199"`,
			`d2 := "(555) 234-0101, 555.678.0199, +1 555-321-4321"`, // area code 555
			`e := "v1.312.867.5309"`,                                // version-like: a dot before the match
			`f := "13128675309123"`,                                 // digits run on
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
	// In a public repository warn_files does not soften: secrets in test
	// files block like anywhere else (arc-4ze).
	want := "error pkg/x_test.go:1 leaks:secret:github-pat\nerror pkg/x_test.go:2 leaks:email"
	if got := entries(rep); got != want {
		t.Fatalf("findings:\n%s\nwant:\n%s", got, want)
	}
	// Private repositories keep today's behaviour: the warning stays.
	ctx = leakCtx(false, nil, added("pkg/x_test.go", fakeGitHubToken))
	ctx.Now = leaksNow // after warn_until, so the rule would block but for warn_files
	rep = runLeaks(t, ctx)
	if rep.Errors != 0 || rep.Warnings != 1 {
		t.Fatalf("private test file: %d errors, %d warnings:\n%s", rep.Errors, rep.Warnings, entries(rep))
	}
	// --all still warns everywhere: the rule judges what a change adds.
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
	if cfg.Names == nil || cfg.Names.Env != "NO_LEAKS_NAMES" || len(cfg.Classes) != 6 {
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
	// The arc-4ze classes: private addresses and workstation paths, with
	// commit-message scanning on private-ip, lan and email, and the path
	// prefixes coming from the configuration and its environment variable.
	byID := map[string]leakClass{}
	for _, c := range cfg.Classes {
		byID[c.ID] = c
	}
	ip := byID["private-ip"]
	if ip.Public != leakBlock || ip.Private != leakAllow || !ip.Messages {
		t.Errorf("private-ip: %+v", ip)
	}
	hp := byID["host-path"]
	if hp.Public != leakBlock || hp.Private != leakAllow || hp.Env != "ARC_LEAKS_PATH_PREFIXES" ||
		len(hp.Prefixes) != 1 || hp.Prefixes[0] != "/data/" || hp.Messages {
		t.Errorf("host-path: %+v", hp)
	}
	for _, id := range []string{"lan", "email"} {
		if !byID[id].Messages {
			t.Errorf("%s class must judge commit messages", id)
		}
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
	r.commitAs(noreply, noreply, "leak")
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

// The arc-4ze fixture values, assembled the same way as the secrets above so
// this file itself carries no private address or workstation path for arc's
// own gate.
var (
	fakePrivateIP = "192.168." + "77.1"
	fakeULA       = "fd" + "7a:115c:a1e0::1"
	fakeWorkPath  = "/data/" + "fast/Projects/app"
	fakeHomePath  = "/home/" + "jroe/project"
	fakeWinPath   = `C:\Users\` + `someone\repo`
	fakeSrvPath   = "/srv/" + "team/data"
)

func TestLeaks_PublicBlocksPrivateIPsAndPaths(t *testing.T) {
	ctx := leakCtx(true, nil,
		added("docs/notes.md",
			"endpoint "+fakePrivateIP,
			"v6 "+fakeULA,
			"documentation ranges stay allowed: 192.0.2.1 and 203.0.113.9",
		),
		added("config/settings.json", `"path": "`+fakeWorkPath+`"`),
		added("config/settings.yaml", "home: "+fakeHomePath),
		added("cmd/app/main.go",
			`// serve on `+fakePrivateIP+` for the lab`,
			`root := "`+fakeWinPath+`"`,
		),
		added("pkg/x_test.go", "target "+fakeWorkPath),
		added(".env.example", "HOST="+fakePrivateIP),
	)
	rep := runLeaks(t, ctx)
	want := strings.Join([]string{
		"error docs/notes.md:1 leaks:private-ip:ipv4",
		"error docs/notes.md:2 leaks:private-ip:ipv6",
		"error config/settings.json:1 leaks:host-path:prefix",
		"error config/settings.yaml:1 leaks:host-path:home",
		"error cmd/app/main.go:1 leaks:private-ip:ipv4",
		"error cmd/app/main.go:2 leaks:host-path:home",
		"error pkg/x_test.go:1 leaks:host-path:prefix",
	}, "\n")
	if got := entries(rep); got != want {
		t.Fatalf("findings:\n%s\nwant:\n%s", got, want)
	}
	// No output may carry an address or a path.
	if js, _ := json.Marshal(rep); strings.Contains(string(js), fakePrivateIP) ||
		strings.Contains(string(js), fakeULA) || strings.Contains(string(js), fakeWorkPath) ||
		strings.Contains(string(js), fakeHomePath) || strings.Contains(string(js), fakeWinPath) {
		t.Fatalf("output carries a matched value:\n%s", js)
	}
}

func TestLeaks_PrivateKeepsAddressesAndPathsWithStandards(t *testing.T) {
	ctx := leakCtx(false, nil,
		added("docs/notes.md", "endpoint "+fakePrivateIP, "v6 "+fakeULA),
		added("config/settings.json", `"path": "`+fakeWorkPath+`"`),
		added("cmd/app/main.go", `// on `+fakePrivateIP),
	)
	if got := entries(runLeaks(t, ctx)); got != "" {
		t.Fatalf("private repository leaves addresses and paths to standards, got:\n%s", got)
	}
}

func TestLeaks_PathPrefixesFromEnvironment(t *testing.T) {
	// The environment's prefixes add to the configured /data/ one; a missing
	// trailing separator is added by the loader.
	env := map[string]string{"ARC_LEAKS_PATH_PREFIXES": "# workstation mounts\n/srv/team\n"}
	ctx := leakCtx(true, env, added("a.go", `p := "`+fakeSrvPath+`"`, `q := "`+fakeWorkPath+`"`))
	want := "error a.go:1 leaks:host-path:prefix\nerror a.go:2 leaks:host-path:prefix"
	if got := entries(runLeaks(t, ctx)); got != want {
		t.Fatalf("with the variable:\n%s\nwant:\n%s", got, want)
	}
	// Without it the configured prefixes still apply, and a path outside
	// them passes.
	ctx = leakCtx(true, nil, added("a.go", `p := "`+fakeSrvPath+`"`, `q := "`+fakeWorkPath+`"`, `r := "relative/data/path"`))
	want = "error a.go:2 leaks:host-path:prefix"
	if got := entries(runLeaks(t, ctx)); got != want {
		t.Fatalf("without the variable:\n%s\nwant:\n%s", got, want)
	}
}

// Through git: in a public repository the full message of every commit from
// the merge base to HEAD is judged; a private repository keeps not reading
// them. Findings name the commit's short hash and the rule, never the text.
func TestLeaks_CommitMessages(t *testing.T) {
	t.Setenv("NO_LEAKS_NAMES", "")
	t.Setenv(LeaksConfigEnv, "")
	msg := "deploy to " + fakePrivateIP + " via " + fakeLanHost + " cc " + fakeEmail
	for _, public := range []bool{true, false} {
		reg := baseRegistry
		if public {
			reg += "leaks:\n  visibility: public\n"
		}
		r := newRepo(t, reg)
		r.write("main.go", "package main\n")
		r.render()
		r.commitAll("base")
		r.git("branch", "base")
		r.write("main.go", "package main\n\n// ok\n")
		r.git("add", "-A")
		r.git("commit", "-q", "-m", msg)
		rep := r.gate("base", "leaks")
		got := entries(rep)
		if public {
			for _, want := range []string{"leaks:lan", "leaks:email", "leaks:private-ip:ipv4"} {
				if !strings.Contains(got, want) {
					t.Errorf("public: no finding for %q in:\n%s", want, got)
				}
			}
			if !regexp.MustCompile(`commit [0-9a-f]{8}`).MatchString(got) {
				t.Errorf("public: findings must name the commit's short hash:\n%s", got)
			}
			for _, v := range []string{fakePrivateIP, fakeLanHost, fakeEmail} {
				if strings.Contains(got, v) {
					t.Errorf("public: output carries the message text:\n%s", got)
				}
			}
			continue
		}
		if got != "" {
			t.Errorf("private: commit messages must not be read, got:\n%s", got)
		}
	}
}

// The reserved blocks as written in an SSRF guard's blocklist name no host,
// so a public repository may add them; hosts and other subnets in them still
// block (arc-z0r).
func TestLeaks_PublicAllowsReservedBlocks(t *testing.T) {
	subnet := "192.168." + "50.0/24"
	ctx := leakCtx(true, nil,
		added("src/lib/net/ssrf-guard.ts",
			`  '10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16', '169.254.0.0/16',`,
			`  'fc00::/7', 'fe80::/10',`,
			`const lab = '`+subnet+`'`,
			`const host = '`+fakePrivateIP+`'`,
			`const v6 = '`+fakeULA+`'`,
		),
	)
	want := strings.Join([]string{
		"error src/lib/net/ssrf-guard.ts:3 leaks:private-ip:ipv4",
		"error src/lib/net/ssrf-guard.ts:4 leaks:private-ip:ipv4",
		"error src/lib/net/ssrf-guard.ts:5 leaks:private-ip:ipv6",
	}, "\n")
	if got := entries(runLeaks(t, ctx)); got != want {
		t.Fatalf("findings:\n%s\nwant:\n%s", got, want)
	}
}

// Six pull requests were stopped for values that name no real network or
// person: textbook example addresses, the gateways of Docker's default
// bridges, and a container image's home folder. Exactly these values pass;
// their neighbours still block.
func TestLeaks_PublicAllowsExampleValues(t *testing.T) {
	ten, docker, home := "10.", "172.", "/home/"
	for _, c := range []struct{ name, line string }{
		{"example host in an ssh target", "ssh deploy@" + ten + "0.0.5 and restart"},
		{"example gateway", `"http://` + ten + `0.0.1:8794"`},
		{"counting example", ten + "1.2.3"},
		{"link-local example", "[fe80" + "::1%eth0]:8794"},
		{"docker default bridge", "listen on " + docker + "17.0.1:8792"},
		{"docker default bridge, mapped", "[::ffff:" + docker + "17.0.1]:8794"},
		{"first docker network", docker + "18.0.1:8794"},
		{"container home", `go = "` + home + `worker/go"`},
		{"container home, hidden folder", `"CONFIG_DIR=` + home + `worker/.claude"`},
		{"placeholder home", `"` + home + `someone/.config/token"`},
		{"Jenkins agent image's home", "WORKDIR " + home + "jenkins/agent"},
		{"SSH cipher name", "Ciphers chacha20-poly1305" + "@openssh.com,aes256-ctr"},
		{"SSH key exchange name", "curve25519-sha256" + "@libssh.org"},
		{"placeholder token", "curl -H 'Authorization: " + "Bearer change-me' http://localhost:8090/"},
	} {
		if got := entries(runLeaks(t, leakCtx(true, nil, added("docs/a.md", c.line)))); got != "" {
			t.Errorf("%s: want no findings, got:\n%s", c.name, got)
		}
	}
	for _, c := range []struct{ name, line, want string }{
		{"longer last number", ten + "0.0.50", "private-ip:ipv4"},
		{"other host", ten + "0.0.7", "private-ip:ipv4"},
		{"example host with a subnet", ten + "0.0.5/24", "private-ip:ipv4"},
		{"container on the docker bridge", docker + "17.0.2", "private-ip:ipv4"},
		{"longer docker address", docker + "17.0.10", "private-ip:ipv4"},
		{"later docker network", docker + "19.0.1", "private-ip:ipv4"},
		{"other link-local host", "fe80" + "::1234", "private-ip:ipv6"},
		{"name starting like the container user", home + "workerbee/x", "host-path:home"},
		{"name starting like the Jenkins user", home + "jenkinson/x", "host-path:home"},
		{"host that only starts like the SSH project's", "jane" + "@openssh.company.com", "email"},
		{"token that only starts like the placeholder", "curl -H 'Authorization: " + "Bearer change-me-9f3Kq7Zx' http://localhost/", "secret:curl-auth-header"},
		{"real address after an example", ten + "0.0.5 " + fakePrivateIP, "private-ip:ipv4"},
		{"real home after the container's", home + "worker/a " + fakeHomePath, "host-path:home"},
	} {
		if got := entries(runLeaks(t, leakCtx(true, nil, added("docs/a.md", c.line)))); got != "error docs/a.md:1 leaks:"+c.want {
			t.Errorf("%s: want leaks:%s, got:\n%s", c.name, c.want, got)
		}
	}
}

func TestLeaks_MountedContainerTargetAndAssemblyVersion(t *testing.T) {
	ten, data := "10.", "/da"+"ta"
	for _, c := range []struct{ name, line string }{
		{"path under mounted container folder", "docker run -v ./local:" + data + " app --config " + data + "/app.yaml"},
		{"path under read-only mounted folder", "docker run -v myvol:" + data + ":ro app " + data + "/state.db"},
		{"dotnet assembly version", "System.Runtime, Version=" + ten + "0.0.0, Culture=neutral"},
	} {
		if got := entries(runLeaks(t, leakCtx(true, nil, added("docs/a.md", c.line)))); got != "" {
			t.Errorf("%s: want no findings, got:\n%s", c.name, got)
		}
	}
	for _, c := range []struct{ name, line, want string }{
		{"real path without mount", "read " + data + "/app.yaml on the host", "host-path:prefix"},
		{"mount of another folder with real path outside it", "docker run -v ./local:/srv/app app --config " + data + "/app.yaml", "host-path:prefix"},
		{"real workstation path as host mount source", "docker run -v " + data + "/host:" + data + " app --config " + data + "/app.yaml", "host-path:prefix"},
		{"same numbers without Version=", "connect to " + ten + "0.0.0 directly", "private-ip:ipv4"},
		{"assembly version plus real address on same line", "Version=" + ten + "0.0.0 host=" + fakePrivateIP, "private-ip:ipv4"},
	} {
		if got := entries(runLeaks(t, leakCtx(true, nil, added("docs/a.md", c.line)))); got != "error docs/a.md:1 leaks:"+c.want {
			t.Errorf("%s: want leaks:%s, got:\n%s", c.name, c.want, got)
		}
	}
}
