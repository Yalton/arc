package main

import (
	"bytes"
	"encoding/json"
	"runtime/debug"
	"strings"
	"testing"
)

func runArc(args ...string) (code int, stdout, stderr string) {
	var o, e bytes.Buffer
	code = run(args, &o, &e)
	return code, o.String(), e.String()
}

func TestVersion(t *testing.T) {
	code, out, _ := runArc("version")
	if code != exitOK || !strings.HasPrefix(out, "arc ") {
		t.Fatalf("version: code %d, out %q", code, out)
	}
}

func TestResolveVersion(t *testing.T) {
	built := func(v string) *debug.BuildInfo {
		return &debug.BuildInfo{Main: debug.Module{Path: "github.com/Yalton/arc", Version: v}}
	}
	source := func(version, rev, modified string) *debug.BuildInfo {
		b := built(version)
		b.Settings = []debug.BuildSetting{{Key: "vcs.modified", Value: modified}, {Key: "vcs.revision", Value: rev}}
		return b
	}
	const rev = "0123456789abcdef0123456789abcdef01234567"
	for _, c := range []struct {
		stamped string
		info    *debug.BuildInfo
		ok      bool
		want    string
	}{
		{"v0.0.1", built("v9.9.9"), true, "v0.0.1"},
		{"", built("v1.2.3"), true, "v1.2.3"},
		{"", built("(devel)"), true, "dev"},
		{"", built(""), true, "dev"},
		{"", nil, false, "dev"},
		{"", source("(devel)", rev, "false"), true, "dev+0123456789ab"},
		{"", source("", rev, "true"), true, "dev+0123456789ab-dirty"},
		{"", source("(devel)", "", "true"), true, "dev"},
		{"v1.0.0", source("(devel)", rev, "true"), true, "v1.0.0"},
	} {
		if got := resolveVersion(c.stamped, c.info, c.ok); got != c.want {
			t.Errorf("resolveVersion(%q, %v) = %q, want %q", c.stamped, c.info, got, c.want)
		}
	}
}

func TestVersionJSON(t *testing.T) {
	for _, args := range [][]string{{"--json", "version"}, {"version", "--json"}} {
		code, out, _ := runArc(args...)
		var v struct{ Version string }
		if code != exitOK || json.Unmarshal([]byte(out), &v) != nil || v.Version == "" {
			t.Fatalf("%v: code %d, out %q", args, code, out)
		}
	}
}

func TestUnknownCommandExits2(t *testing.T) {
	code, _, errOut := runArc("bogus")
	if code != exitUsage || !strings.Contains(errOut, `unknown command "bogus"`) {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
}

func TestNoArgsExits2(t *testing.T) {
	if code, _, _ := runArc(); code != exitUsage {
		t.Fatalf("code %d", code)
	}
}

func TestUnimplementedExits2(t *testing.T) {
	for _, c := range commands {
		if _, ok := handlers[c]; ok {
			continue
		}
		code, _, errOut := runArc(c)
		if code != exitUsage || !strings.Contains(errOut, "not implemented") {
			t.Errorf("%s: code %d, stderr %q", c, code, errOut)
		}
	}
}

func TestUnknownCommandJSONError(t *testing.T) {
	code, out, _ := runArc("bogus", "--json")
	var v struct{ Error string }
	if code != exitUsage || json.Unmarshal([]byte(out), &v) != nil || v.Error == "" {
		t.Fatalf("code %d, out %q", code, out)
	}
}

func TestExtractJSONFlagStopsAtDoubleDash(t *testing.T) {
	args, found := extractJSONFlag([]string{"place", "--", "--json"})
	if found || len(args) != 3 {
		t.Fatalf("args %v, found %v", args, found)
	}
}

func TestHookUnsupportedHarnessNeverBlocks(t *testing.T) {
	for _, args := range [][]string{{"hook"}, {"hook", "bogus"}} {
		if code, _, errOut := runArc(args...); code != exitOK || !strings.Contains(errOut, "unsupported harness") {
			t.Errorf("%v: code %d stderr %q", args, code, errOut)
		}
	}
}

// TestHelpNeverPrintsSecrets guards arc-bfn: flag defaults appear in --help,
// so tokens and signing secrets must never be flag defaults.
func TestHelpNeverPrintsSecrets(t *testing.T) {
	const sentinel = "SENTINEL-SECRET-VALUE"
	for _, env := range []string{"ARC_AGENT_TOKEN", "ARC_SERVER_TOKEN", "ARC_ADMIN_TOKEN", "ARC_SIGNING_SECRET"} {
		t.Setenv(env, sentinel)
	}
	for _, cmd := range []string{"sync", "serve"} {
		_, out, errOut := runArc(cmd, "--help")
		if strings.Contains(out+errOut, sentinel) {
			t.Errorf("arc %s --help printed a secret:\n%s%s", cmd, out, errOut)
		}
		if !strings.Contains(errOut, "-token") {
			t.Errorf("arc %s --help printed no -token flag:\n%s", cmd, errOut)
		}
	}
}
