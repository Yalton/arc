package gate

import (
	"testing"

	"github.com/Yalton/arc/internal/gitx"
	"github.com/Yalton/arc/internal/registry"
	"github.com/Yalton/arc/internal/server"
)

func TestCheckCachedRules(t *testing.T) {
	root := t.TempDir()
	err := server.WriteCachedRuleBundle(root, server.RuleBundle{
		Version: 1,
		Rules: []server.RuleRecord{
			{
				ID:       "r-1",
				Title:    "No hardcoded IP",
				Kind:     "regex",
				Pattern:  `192\.168\.[0-9]+\.[0-9]+`,
				Message:  "Do not hardcode LAN IPs",
				Severity: "error",
				Status:   "approved",
			},
			{
				ID:       "r-2",
				Title:    "Unapproved draft",
				Kind:     "regex",
				Pattern:  `TODO`,
				Severity: "error",
				Status:   "candidate",
			},
		},
	})
	if err != nil {
		t.Fatalf("WriteCachedRuleBundle: %v", err)
	}

	ctx := &Context{
		Root: root,
		Reg:  &registry.Registry{},
		Changes: &gitx.ChangeSet{
			Files: []gitx.FileChange{
				{
					Path:   "src/net.go",
					Status: gitx.Added,
					Added: []gitx.Line{
						{Num: 1, Text: "// TODO: clean up"},
						{Num: 2, Text: `const host = "192.168.50.10"`},
					},
				},
			},
		},
	}

	rep, err := Run(ctx, []string{"rules"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Errors != 1 {
		t.Fatalf("Errors = %d, want 1 (findings: %+v)", rep.Errors, rep.Findings)
	}
	if rep.Findings[0].Entry != "rule:r-1" || rep.Findings[0].Line != 2 {
		t.Errorf("unexpected finding: %+v", rep.Findings[0])
	}
}
