package initcmd

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// ciMarker is the first line of every workflow 'arc init --ci' writes. A
// file with it is arc's to refresh; a file without it is never touched.
const ciMarker = "# Managed by 'arc init --ci"

// ciPaths maps each --ci provider to its default workflow file. For gitea,
// ciPath picks the directory the host actually reads.
var ciPaths = map[string]string{
	"github": ".github/workflows/arc.yml",
	"gitea":  ".gitea/workflows/arc.yml",
}

// giteaWorkflowDirs are the directories Forgejo reads workflows from, in
// order. It runs only the first one that exists (Gitea does the same with
// the last two), so a file in a later directory never runs.
var giteaWorkflowDirs = []string{".forgejo/workflows", ".gitea/workflows", ".github/workflows"}

// ciPath returns the workflow file for provider in root. For gitea it is
// arc.yml in the first existing directory of giteaWorkflowDirs, or
// .gitea/workflows when none exists (read by both Gitea and Forgejo).
func ciPath(root, provider string) string {
	if provider == "gitea" {
		for _, d := range giteaWorkflowDirs {
			if fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(d))); err == nil && fi.IsDir() {
				return d + "/arc.yml"
			}
		}
	}
	return ciPaths[provider]
}

// removeSkippedCI deletes arc-managed gitea workflows in directories the
// host skips because rel's directory comes first, so a moved workflow does
// not linger as dead code. Files without ciMarker are left alone.
func removeSkippedCI(root, rel string, res *Result) error {
	for _, d := range giteaWorkflowDirs {
		old := d + "/arc.yml"
		if old == rel {
			continue
		}
		full := filepath.Join(root, filepath.FromSlash(old))
		data, err := os.ReadFile(full)
		if err != nil || !strings.HasPrefix(string(data), ciMarker+" gitea'") {
			continue
		}
		if err := os.Remove(full); err != nil {
			return err
		}
		_ = os.Remove(filepath.Dir(full)) // only succeeds when now empty
		res.notice("removed %s: the host reads %s instead", old, path.Dir(rel))
	}
	return nil
}

// checkCI rejects an unknown --ci provider before anything is written.
func checkCI(provider string) error {
	if _, ok := ciPaths[provider]; provider != "" && !ok {
		return fmt.Errorf("--ci must be github or gitea, not %q", provider)
	}
	return nil
}

// ArcVersion is the version of the running arc. cmd/arc sets it; the
// workflow installs that version, or latest when it is not a release.
var ArcVersion = "dev"

// releaseVersion matches release tags 'go install' can fetch: vX.Y.Z with an
// optional dash-free prerelease. Pseudo-versions and "+dirty" builds fail it.
var releaseVersion = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$`)

// installVersion is the version the workflow pins, and whether it is a
// release (false means "latest").
func installVersion() (string, bool) {
	if releaseVersion.MatchString(ArcVersion) {
		return ArcVersion, true
	}
	return "latest", false
}

// ciModule is the package the workflow installs.
const ciModule = "github.com/Yalton/arc/cmd/arc"

// ciRunners is the default runs-on label per provider. On gitea it is the
// fast-lane label 'gate', so the gate job does not queue behind long test
// jobs (arc-0s6); --ci-runner overrides it for hosts without such a runner.
var ciRunners = map[string]string{
	"github": "ubuntu-latest",
	"gitea":  "gate",
}

// ciWorkflow is the workflow text. %[1]s is the provider, %[2]s the module
// path, %[3]s the version to install and %[4]s the runs-on label.
const ciWorkflow = ciMarker + ` %[1]s'; rerunning it overwrites this file.
# Delete the line above to take ownership of the file.
#
# Installs the arc that wrote this file; rerun 'arc init --ci %[1]s' after
# upgrading arc to move the pin.
name: arc
on:
  pull_request:
    # labeled/unlabeled rerun the gate when a maintainer adds or removes
    # arch-approved, which approves structural registry changes.
    types: [opened, synchronize, reopened, labeled, unlabeled]

jobs:
  gate:
    runs-on: %[4]s
    timeout-minutes: 15
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0 # arc gate --base needs the base branch history
      - uses: actions/setup-go@v5
        with:
          go-version: stable
          cache: false
      - name: Install arc
        run: go install %[2]s@%[3]s
      - name: arc gate (pull request)
        env:
          BASE_REF: ${{ github.base_ref }}
          ARC_APPROVED: ${{ contains(github.event.pull_request.labels.*.name, 'arch-approved') && '1' || '0' }}
          # The owner's personal names for the leaks check; never committed.
          # A secret set for the repository, organization or user wins; the
          # instance-wide Actions variable of the same name is the fallback.
          NO_LEAKS_NAMES: ${{ secrets.NO_LEAKS_NAMES || vars.NO_LEAKS_NAMES }}
          # Extra workstation path prefixes for the leaks check, one per
          # line, beyond the built-in home directories and /data/ (the
          # variable itself is not a secret; arc never prints it).
          ARC_LEAKS_PATH_PREFIXES: ${{ secrets.ARC_LEAKS_PATH_PREFIXES || vars.ARC_LEAKS_PATH_PREFIXES }}
        run: |
          # Variables are not masked in job logs; mask each name before
          # anything can print it (arc itself never prints the names). read
          # trims surrounding white space and # lines are skipped, as in arc.
          printf '%%s\n' "$NO_LEAKS_NAMES" | tr -d '\r' | while read -r name; do
            case "$name" in ''|'#'*) continue ;; esac
            echo "::add-mask::$name"
          done
          arc gate --base "origin/$BASE_REF"
`

// ensureCI writes or refreshes the workflow for provider; runner is the
// gate job's runs-on label ("" picks the provider default). An existing file
// without ciMarker is someone else's and makes init fail without touching it.
func ensureCI(root, provider, runner string, res *Result) error {
	rel := ciPath(root, provider)
	full := filepath.Join(root, filepath.FromSlash(rel))
	pin, release := installVersion()
	if runner == "" {
		runner = ciRunners[provider]
	}
	want := fmt.Sprintf(ciWorkflow, provider, ciModule, pin, runner)

	data, err := os.ReadFile(full)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, []byte(want), 0o644); err != nil {
			return err
		}
		res.created(rel)
	case err != nil:
		return err
	case !strings.HasPrefix(string(data), ciMarker):
		return fmt.Errorf("%s exists and is not managed by arc; move it aside or add the arc gate steps by hand", rel)
	case string(data) != want:
		if err := os.WriteFile(full, []byte(want), 0o644); err != nil {
			return err
		}
		res.updated(rel)
	}
	if !release {
		res.notice("%s installs arc@latest because this arc (%s) is not a release build; rerun init with a released arc to pin it", rel, ArcVersion)
	}
	if provider == "gitea" {
		return removeSkippedCI(root, rel, res)
	}
	return nil
}
