package initcmd

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var update = flag.Bool("update", false, "rewrite golden files in testdata/ci")

// pinVersion makes the workflow pin v for the rest of the test.
func pinVersion(t *testing.T, v string) {
	old := ArcVersion
	ArcVersion = v
	t.Cleanup(func() { ArcVersion = old })
}

func TestCIWorkflowGolden(t *testing.T) {
	pinVersion(t, "v1.2.3")
	for provider, rel := range ciPaths {
		t.Run(provider, func(t *testing.T) {
			root := newRepo(t, "main.go")
			res, err := Run(root, Options{CI: provider})
			if err != nil {
				t.Fatal(err)
			}
			if !contains(res.Created, rel) {
				t.Fatalf("created = %v, want %s", res.Created, rel)
			}
			got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
			if err != nil {
				t.Fatal(err)
			}
			golden := filepath.Join("..", "..", "testdata", "ci", provider+".yml")
			if *update {
				if err := os.WriteFile(golden, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(want) {
				t.Errorf("%s mismatch (run with -update to accept):\n%s", rel, got)
			}
			var parsed map[string]any
			if err := yaml.Unmarshal(got, &parsed); err != nil || parsed["jobs"] == nil {
				t.Fatalf("workflow is not valid YAML: %v", err)
			}
			if len(res.Notices) != 0 {
				t.Errorf("notices = %v, want none", res.Notices)
			}
		})
	}
}

func TestCIInstallVersion(t *testing.T) {
	for _, c := range []struct{ arc, want string }{
		{"v1.2.3", "@v1.2.3"},
		{"v2.0.0-rc.1", "@v2.0.0-rc.1"},
		{"dev", "@latest"},
		{"v0.0.0-20261024120000-abcdef123456", "@latest"},
		{"v1.2.3+dirty", "@latest"},
	} {
		t.Run(c.arc, func(t *testing.T) {
			pinVersion(t, c.arc)
			root := newRepo(t, "main.go")
			res, err := Run(root, Options{CI: "github"})
			if err != nil {
				t.Fatal(err)
			}
			data, _ := os.ReadFile(filepath.Join(root, ".github", "workflows", "arc.yml"))
			if !strings.Contains(string(data), "run: go install "+ciModule+c.want+"\n") {
				t.Fatalf("workflow does not install %s:\n%s", c.want, data)
			}
			if latest := c.want == "@latest"; anyContains(res.Notices, "arc@latest") != latest {
				t.Errorf("latest notice = %v, want %v: %v", !latest, latest, res.Notices)
			}
		})
	}
}

func TestCIIdempotentAndRefreshesStale(t *testing.T) {
	root := newRepo(t, "main.go")
	if _, err := Run(root, Options{CI: "github"}); err != nil {
		t.Fatal(err)
	}
	full := filepath.Join(root, ".github", "workflows", "arc.yml")
	first, _ := os.ReadFile(full)

	res, err := Run(root, Options{CI: "github"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Created)+len(res.Updated) != 0 {
		t.Fatalf("rerun changed %v %v", res.Created, res.Updated)
	}

	write(t, root, ".github/workflows/arc.yml", ciMarker+" github'; old\nname: stale\n")
	res, err = Run(root, Options{CI: "github"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Updated, []string{".github/workflows/arc.yml"}) {
		t.Fatalf("updated = %v", res.Updated)
	}
	if again, _ := os.ReadFile(full); string(again) != string(first) {
		t.Fatal("stale workflow not refreshed")
	}
}

func TestCIRefusesForeignFile(t *testing.T) {
	root := newRepo(t, "main.go")
	foreign := "name: mine\non: push\n"
	write(t, root, ".gitea/workflows/arc.yml", foreign)
	_, err := Run(root, Options{CI: "gitea"})
	if err == nil || !strings.Contains(err.Error(), "not managed by arc") {
		t.Fatalf("err = %v", err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, ".gitea", "workflows", "arc.yml")); string(data) != foreign {
		t.Fatal("foreign workflow was modified")
	}
}

func TestCIRejectsUnknownProviderBeforeWriting(t *testing.T) {
	root := newRepo(t, "main.go")
	if _, err := Run(root, Options{CI: "gitlab"}); err == nil || !strings.Contains(err.Error(), "github or gitea") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".arch")); !os.IsNotExist(err) {
		t.Fatal("init wrote files despite a bad --ci value")
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func anyContains(list []string, sub string) bool {
	for _, x := range list {
		if strings.Contains(x, sub) {
			return true
		}
	}
	return false
}

// TestCIWorkflowApproval pins how the arch-approved label reaches arc gate:
// label events rerun the workflow, push does not trigger it, and ARC_APPROVED
// comes from the label through env on the pull request step.
func TestCIWorkflowApproval(t *testing.T) {
	for provider := range ciPaths {
		var wf struct {
			On struct {
				Push        any `yaml:"push"`
				PullRequest struct {
					Types []string `yaml:"types"`
				} `yaml:"pull_request"`
			} `yaml:"on"`
			Jobs map[string]struct {
				Steps []struct {
					Name string            `yaml:"name"`
					Env  map[string]string `yaml:"env"`
				} `yaml:"steps"`
			} `yaml:"jobs"`
		}
		text := fmt.Sprintf(ciWorkflow, provider, ciModule, "v1.2.3", ciRunners[provider])
		if err := yaml.Unmarshal([]byte(text), &wf); err != nil {
			t.Fatalf("%s: %v", provider, err)
		}
		if wf.On.Push != nil {
			t.Errorf("%s: workflow must not trigger on push: %v", provider, wf.On.Push)
		}
		if want := []string{"opened", "synchronize", "reopened", "labeled", "unlabeled"}; !reflect.DeepEqual(wf.On.PullRequest.Types, want) {
			t.Errorf("%s: pull_request types = %v, want %v", provider, wf.On.PullRequest.Types, want)
		}
		var steps []string
		for _, s := range wf.Jobs["gate"].Steps {
			if v, ok := s.Env["ARC_APPROVED"]; ok {
				steps = append(steps, s.Name)
				if !strings.Contains(v, "contains(github.event.pull_request.labels.*.name, 'arch-approved')") {
					t.Errorf("%s: ARC_APPROVED = %q", provider, v)
				}
			}
		}
		if !reflect.DeepEqual(steps, []string{"arc gate (pull request)"}) {
			t.Errorf("%s: ARC_APPROVED set on steps %v", provider, steps)
		}
	}
}

// Forgejo and Gitea run workflows only from the first of .forgejo/workflows,
// .gitea/workflows and .github/workflows that exists, so the gitea workflow
// goes into the directory the host will read, and an arc-managed workflow
// left in a directory the host now skips is removed.
func TestCIGiteaUsesDirectoryTheHostReads(t *testing.T) {
	pinVersion(t, "v1.2.3")
	for _, tc := range []struct {
		name, existing, want string
	}{
		{"none", "", ".gitea/workflows/arc.yml"},
		{"forgejo", ".forgejo/workflows/ci.yml", ".forgejo/workflows/arc.yml"},
		{"gitea", ".gitea/workflows/ci.yml", ".gitea/workflows/arc.yml"},
		{"github only", ".github/workflows/ci.yml", ".github/workflows/arc.yml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := newRepo(t, "main.go")
			if tc.existing != "" {
				write(t, root, tc.existing, "name: ci\non: push\n")
			}
			res, err := Run(root, Options{CI: "gitea"})
			if err != nil {
				t.Fatal(err)
			}
			if !contains(res.Created, tc.want) {
				t.Fatalf("created = %v, want %s", res.Created, tc.want)
			}
		})
	}

	// A repository that gained .forgejo/workflows after arc wrote .gitea/.
	root := newRepo(t, "main.go")
	if _, err := Run(root, Options{CI: "gitea"}); err != nil {
		t.Fatal(err)
	}
	write(t, root, ".forgejo/workflows/ci.yml", "name: ci\non: push\n")
	res, err := Run(root, Options{CI: "gitea"})
	if err != nil {
		t.Fatal(err)
	}
	if !contains(res.Created, ".forgejo/workflows/arc.yml") {
		t.Fatalf("created = %v", res.Created)
	}
	if _, err := os.Stat(filepath.Join(root, ".gitea", "workflows", "arc.yml")); !os.IsNotExist(err) {
		t.Errorf("stale .gitea/workflows/arc.yml kept: %v", err)
	}
}

// TestCIRunnerOverride guards arc-0s6: --ci-runner replaces the provider's
// default runs-on label.
func TestCIRunnerOverride(t *testing.T) {
	pinVersion(t, "v1.2.3")
	root := newRepo(t, "main.go")
	if _, err := Run(root, Options{CI: "gitea", CIRunner: "ubuntu-latest"}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, ".gitea", "workflows", "arc.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "    runs-on: ubuntu-latest\n") || strings.Contains(string(got), "runs-on: gate") {
		t.Errorf("runner not overridden:\n%s", got)
	}
}
