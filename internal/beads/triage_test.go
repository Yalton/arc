package beads

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Yalton/arc/internal/registry"
	"github.com/Yalton/arc/internal/symbols"
)

var now = time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)

const triageRegistry = `version: 1
system: {name: demo, summary: Demo system.}
non_goals:
  - id: no-web-ui
    text: No browser UI.
    keywords: [web ui, dashboard]
  - id: no-alerts
    text: Sends no phone alerts.
    keywords: [alert]
concepts:
  - id: goal
    name: Goal
    summary: Operator goals.
    paths: ["internal/goal/**"]
    aliases: [objective]
    rules: [Goals are work nodes.]
  - id: sched
    name: Scheduler
    summary: Runs jobs.
    paths: ["internal/sched/**"]
`

func testRegistry(t *testing.T) *registry.Registry {
	t.Helper()
	reg, err := registry.Parse([]byte(triageRegistry))
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

const goodDesc = `Export goals as CSV.

## Replaces / removes
none

**Concepts touched:** goal

Closest existing thing: internal/goal/export.go
`

func TestAnalyzeOK(t *testing.T) {
	r := Analyze(testRegistry(t), nil, Bead{ID: "t-1", Title: "Goal export", Description: goodDesc}, now)
	if r.Held || len(r.Reasons) != 0 || !reflect.DeepEqual(r.Concepts, []string{"goal"}) {
		t.Fatalf("got %+v", r)
	}
	if !strings.HasPrefix(r.Note, noteBegin+"\narc brief:\nSystem: demo") ||
		!strings.Contains(r.Note, "Goals are work nodes.") || !strings.HasSuffix(r.Note, noteEnd) {
		t.Fatalf("note %q", r.Note)
	}
}

func TestAnalyzeMissingFields(t *testing.T) {
	r := Analyze(testRegistry(t), nil, Bead{ID: "t-1", Description: "Improve the objective handling.\nConcepts touched: goal"}, now)
	if r.Held || !reflect.DeepEqual(r.MissingFields, []string{"Replaces / removes", "Closest existing thing"}) {
		t.Fatalf("got %+v", r)
	}
	if !strings.Contains(r.Note, "- missing template field: Closest existing thing") {
		t.Fatalf("note %q", r.Note)
	}
}

func TestAnalyzeNonGoal(t *testing.T) {
	t.Setenv("ARC_NO_USER_CONFIG", "1")
	t.Setenv("ARC_HOLD_LABEL", "")
	reg := testRegistry(t)
	// Title matches non-goal keyword -> held with default label.
	r := Analyze(reg, nil, Bead{ID: "t-1", Title: "Add a Web  UI for goals", Description: goodDesc}, now)
	if !r.Held || r.HoldLabel != DefaultHoldLabel || len(r.NonGoals) != 1 || r.NonGoals[0] != (NonGoalHit{"no-web-ui", "web ui", "No browser UI."}) {
		t.Fatalf("got %+v", r)
	}
	if msg := r.HeldMessage(); !strings.Contains(msg, "No browser UI.") || !strings.Contains(msg, DefaultHoldLabel) || !strings.Contains(msg, "Do not remove") {
		t.Fatalf("held msg %q", msg)
	}
	// Keyword only in description does NOT match.
	r = Analyze(reg, nil, Bead{ID: "t-2", Title: "Goal export", Description: goodDesc + "\nAlso add a dashboard.\n"}, now)
	if r.Held || len(r.NonGoals) != 0 {
		t.Fatalf("description-only must not match: %+v", r)
	}
	// Whole words only: "dashboards" is not the keyword "dashboard".
	r = Analyze(reg, nil, Bead{ID: "t-3", Title: "Fix dashboards", Description: goodDesc}, now)
	if r.Held || len(r.NonGoals) != 0 {
		t.Fatalf("got %+v", r.NonGoals)
	}
	// Bug type is skipped.
	r = Analyze(reg, nil, Bead{ID: "t-4", Title: "Dashboard crashes on startup", IssueType: "bug", Description: goodDesc}, now)
	if r.Held || len(r.NonGoals) != 0 {
		t.Fatalf("bug must be skipped: %+v", r)
	}
	// Removal / retirement / move titles are skipped.
	for _, title := range []string{
		"Remove dashboard page",
		"Retire legacy web ui",
		"Move dashboard out to separate repo",
		"Migrate alert sender to another service",
		"Extract dashboard into standalone tool",
		"Delete unused dashboard code",
	} {
		r = Analyze(reg, nil, Bead{ID: "t-rm", Title: title, Description: goodDesc}, now)
		if r.Held || len(r.NonGoals) != 0 {
			t.Errorf("removal title %q must be skipped: %+v", title, r)
		}
	}
	// Custom hold label via ARC_HOLD_LABEL.
	t.Setenv("ARC_HOLD_LABEL", "custom:held")
	r = Analyze(reg, nil, Bead{ID: "t-5", Title: "Add dashboard", Description: goodDesc}, now)
	if !r.Held || r.HoldLabel != "custom:held" {
		t.Fatalf("custom hold label: %+v", r)
	}
}

func TestAnalyzeUnknownConcept(t *testing.T) {
	desc := strings.Replace(goodDesc, "**Concepts touched:** goal", "Concepts touched:\n- goal (export)\n- exporter", 1)
	r := Analyze(testRegistry(t), nil, Bead{ID: "t-1", Description: desc}, now)
	if r.Held || !reflect.DeepEqual(r.UnknownConcepts, []string{"exporter"}) ||
		!reflect.DeepEqual(r.Concepts, []string{"goal"}) {
		t.Fatalf("got %+v", r)
	}
	if !strings.Contains(r.Note, "list registry concept ids separated by commas") {
		t.Fatalf("note %q", r.Note)
	}
}

func TestAnalyzeNoConcept(t *testing.T) {
	desc := "Replaces / removes: none\nConcepts touched: none\nClosest existing thing: nothing"
	r := Analyze(testRegistry(t), nil, Bead{ID: "t-1", Description: desc}, now)
	if r.Held || len(r.Concepts) != 0 || !strings.Contains(r.Summary(), "no registry concept resolved") {
		t.Fatalf("got %+v", r)
	}
	if strings.Contains(r.Note, "arc brief:") {
		t.Fatalf("no brief without concepts: %q", r.Note)
	}
}

func TestResolveConcepts(t *testing.T) {
	reg := testRegistry(t)
	for text, want := range map[string][]string{
		"touches internal/sched/run.go":         {"sched"},
		"see internal/sched/ and the OBJECTIVE": {"goal", "sched"},
		"internal/sched/** globs":               {"sched"},
		"goals and schedules":                   nil,
	} {
		if got := ResolveConcepts(reg, text); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %v want %v", text, got, want)
		}
	}
}

func TestTextDropsArcNotes(t *testing.T) {
	r := Analyze(testRegistry(t), nil, Bead{ID: "t-1", Description: goodDesc}, now)
	// A previous arc note lists non-goal text; it must not count as a hit.
	b := Bead{ID: "t-1", Description: goodDesc, Notes: "human note\n" + strings.Replace(r.Note, "arc brief:", "dashboard web ui", 1)}
	if r2 := Analyze(testRegistry(t), nil, b, now); r2.Held || len(r2.Reasons) != 0 || !strings.Contains(Text(b), "human note") {
		t.Fatalf("got %+v", r2)
	}
}

func TestTriageWritesOnce(t *testing.T) {
	c, state := fakeBd(t)
	reg := testRegistry(t)
	b := Bead{ID: "t-1", Description: goodDesc}
	r, err := Triage(c, reg, nil, b, now, false)
	if err != nil || !r.NoteAdded || r.LabelAdded {
		t.Fatalf("got %+v %v", r, err)
	}
	if calls := readState(t, state, "calls"); strings.Count(calls, "update t-1 ") != 1 ||
		!strings.HasPrefix(calls, "update t-1 --append-notes=") || strings.Contains(calls, "--add-label=") {
		t.Fatalf("calls %q", calls)
	}
	// Already triaged with the same outcome: nothing to write.
	b.Notes = "earlier\n" + r.Note
	if r, err = Triage(c, reg, nil, b, now, false); err != nil || r.NoteAdded || r.LabelAdded {
		t.Fatalf("got %+v %v", r, err)
	}
	if calls := readState(t, state, "calls"); strings.Count(calls, "update t-1 ") != 1 {
		t.Fatalf("calls %q", calls)
	}
}

func TestTriageSkipsNoteWithSameDecision(t *testing.T) {
	c, state := fakeBd(t)
	reg := testRegistry(t)
	b := Bead{ID: "t-1", Description: goodDesc}
	r := Analyze(reg, nil, b, now)
	// The brief in an earlier note differs (written on another day): the
	// decision is the same, so no duplicate note.
	old := strings.Replace(r.Note, noteBrief, noteBrief+"brief from yesterday\n", 1)
	b.Notes = old
	if r, err := Triage(c, reg, nil, b, now.Add(48*time.Hour), false); err != nil || r.NoteAdded {
		t.Fatalf("got %+v %v", r, err)
	}
	if calls := readState(t, state, "calls"); calls != "" {
		t.Fatalf("calls %q", calls)
	}
	// Only the most recent note counts: a later note with reasons means the
	// decision changed back, so a new note is written.
	review := Analyze(reg, nil, Bead{ID: "t-1", Description: "no template"}, now).Note
	b.Notes = old + "\n" + review
	if r, err := Triage(c, reg, nil, b, now, false); err != nil || !r.NoteAdded {
		t.Fatalf("got %+v %v", r, err)
	}
}

func TestTriageHoldLetThroughAndReHoldNewArea(t *testing.T) {
	t.Setenv("ARC_NO_USER_CONFIG", "1")
	t.Setenv("ARC_HOLD_LABEL", "custom:held")
	c, state := fakeBd(t)
	reg := testRegistry(t)
	// First run: title matches no-web-ui -> held, note written, label added.
	b := Bead{ID: "t-1", Title: "Add a dashboard", Description: goodDesc}
	r, err := Triage(c, reg, nil, b, now, false)
	if err != nil || !r.Held || !r.LabelAdded || !r.NoteAdded {
		t.Fatalf("first: %+v %v", r, err)
	}
	if calls := readState(t, state, "calls"); !strings.Contains(calls, "--add-label=custom:held") || strings.Contains(calls, "--remove-label") {
		t.Fatalf("calls %q", calls)
	}
	// Let through: label removed, arc note remains -> second run must NOT re-hold.
	b.Notes = r.Note
	b.Labels = nil
	r2, err := Triage(c, reg, nil, b, now, false)
	if err != nil || r2.Held || r2.LabelAdded || r2.NoteAdded {
		t.Fatalf("after let-through: %+v %v", r2, err)
	}
	if calls := readState(t, state, "calls"); strings.Count(calls, "update t-1 ") != 1 {
		t.Fatalf("expected no second update, calls %q", calls)
	}
	// Title later edited to match another non-goal (no-alerts) -> held again!
	b.Title = "Send an alert for goals"
	r3, err := Triage(c, reg, nil, b, now, false)
	if err != nil || !r3.Held || !r3.LabelAdded || !r3.NoteAdded {
		t.Fatalf("new non-goal area: %+v %v", r3, err)
	}
	if calls := readState(t, state, "calls"); strings.Count(calls, "--add-label=custom:held") != 2 {
		t.Fatalf("expected second hold label, calls %q", calls)
	}
}

func TestTriageDryRun(t *testing.T) {
	c, state := fakeBd(t)
	r, err := Triage(c, testRegistry(t), nil, Bead{ID: "t-1", Description: goodDesc}, now, true)
	if err != nil || r.Held || len(r.Reasons) != 0 || r.NoteAdded || r.LabelAdded || r.Note == "" {
		t.Fatalf("got %+v %v", r, err)
	}
	if calls := readState(t, state, "calls"); calls != "" {
		t.Fatalf("dry run ran bd: %q", calls)
	}
}

func TestAnalyzeExistingCodeMayCover(t *testing.T) {
	provides := map[string][]symbols.Symbol{"goal": {
		{Name: "ExportGoals", Kind: symbols.KindFunc, File: "internal/goal/export.go", Line: 7},
		// "removes" appears only as the template field name.
		{Name: "RemoveGoals", Kind: symbols.KindFunc, File: "internal/goal/remove.go", Line: 3},
	}}
	desc := "Write goals to a file.\nReplaces / removes: none\nConcepts touched: goal\nClosest existing thing: none\n"
	r := Analyze(testRegistry(t), provides, Bead{ID: "t-1", Title: "Export goals", Description: desc}, now)
	want := "existing code may already cover this: internal/goal/export.go:7 ExportGoals; extend it or say why not under 'Closest existing thing'"
	if r.Held || !reflect.DeepEqual(r.Reasons, []string{want}) {
		t.Fatalf("got %+v", r)
	}
	// Naming the closest existing thing answers the question.
	r = Analyze(testRegistry(t), provides, Bead{ID: "t-1", Title: "Export goals", Description: goodDesc}, now)
	if len(r.Reasons) != 0 {
		t.Fatalf("got %+v", r)
	}
}

const moduleRegistry = triageRegistry + `modules:
  - id: kit
    summary: Mouse cursor helpers.
    paths: ["addons/Kit/**"]
    covers: [mouse cursor stack]
    entry: [CursorKit.set_cursor]
`

func TestAnalyzeModuleCovers(t *testing.T) {
	reg, err := registry.Parse([]byte(moduleRegistry))
	if err != nil {
		t.Fatal(err)
	}
	b := Bead{ID: "t-1", Title: "Add a mouse cursor stack", Description: goodDesc}
	r := Analyze(reg, nil, b, now)
	if r.Held || !reflect.DeepEqual(r.Reasons, []string{"module kit covers this"}) {
		t.Fatalf("got %+v", r)
	}
	b.Description = strings.Replace(goodDesc, "internal/goal/export.go", "kit", 1)
	if r := Analyze(reg, nil, b, now); len(r.Reasons) != 0 {
		t.Fatalf("closest names the module: %+v", r)
	}
	// Naming an entry wires the module; only covers match (SPEC "triage").
	b = Bead{ID: "t-2", Title: "Call CursorKit.set_cursor from the menu", Description: goodDesc}
	if r := Analyze(reg, nil, b, now); len(r.Reasons) != 0 {
		t.Fatalf("entry is not covers: %+v", r)
	}
}

func TestRunSkipsRepoScanWhenClosestNamed(t *testing.T) {
	c, state := fakeBd(t)
	reg := testRegistry(t)
	writeState(t, state, "show-t-1.json", `[{"id":"t-1","title":"Add","description":"Replaces / removes: none\nConcepts touched: goal\nClosest existing thing: internal/goal/export.go"}]`)
	writeState(t, state, "show-t-2.json", `[{"id":"t-2","title":"Add","description":"Replaces / removes: none\nConcepts touched: goal\nClosest existing thing: none"}]`)
	scans := 0
	orig := loadProvides
	loadProvides = func(r *registry.Registry, root string) map[string][]symbols.Symbol {
		scans++
		return nil
	}
	t.Cleanup(func() { loadProvides = orig })

	if _, err := Run(c, reg, []string{"t-1"}, time.Time{}, now, true); err != nil {
		t.Fatal(err)
	}
	if scans != 0 {
		t.Fatalf("scanned repo %d times when Closest existing thing was named", scans)
	}
	if _, err := Run(c, reg, []string{"t-1", "t-2"}, time.Time{}, now, true); err != nil {
		t.Fatal(err)
	}
	if scans != 1 {
		t.Fatalf("want 1 repo scan when a bead lacks Closest existing thing, got %d", scans)
	}
}

func TestRunBatchShowAndPartialError(t *testing.T) {
	c, state := fakeBd(t)
	reg := testRegistry(t)
	desc := `Replaces / removes: none\nConcepts touched: goal\nClosest existing thing: internal/goal/export.go`
	writeState(t, state, "show-t-1.json", `[{"id":"t-1","title":"One","description":"`+desc+`"}]`)
	writeState(t, state, "show-t-2.json", `[{"id":"t-2","title":"Two","description":"`+desc+`"}]`)
	writeState(t, state, "show-t-3.json", `[{"id":"t-3","title":"Three","description":"`+desc+`"}]`)

	res, err := Run(c, reg, []string{"t-1", "t-2", "t-3"}, time.Time{}, now, false)
	if err != nil || len(res) != 3 {
		t.Fatalf("got %+v %v", res, err)
	}
	calls := readState(t, state, "calls")
	if !strings.Contains(calls, "show t-1 t-2 t-3 --json\n") {
		t.Fatalf("want single batched show, got:\n%s", calls)
	}
	// Missing middle id: both when batch show errors and when it exits 0 with
	// only the found beads (as real bd does), valid ones succeed once and the
	// missing one is reported once.
	for _, partial := range []bool{false, true} {
		if partial {
			writeState(t, state, "show-partial", "")
		}
		res, err = Run(c, reg, []string{"t-1", "t-missing", "t-3"}, time.Time{}, now, true)
		if err != nil || len(res) != 3 {
			t.Fatalf("partial=%v got %+v %v", partial, res, err)
		}
		seen := map[string]int{}
		var gotErr string
		for _, r := range res {
			seen[r.ID]++
			if r.ID == "t-missing" {
				gotErr = r.Error
			} else if len(r.Reasons) != 0 || r.Error != "" {
				t.Fatalf("partial=%v unexpected result %+v", partial, r)
			}
		}
		if seen["t-1"] != 1 || seen["t-3"] != 1 || seen["t-missing"] != 1 || !strings.Contains(gotErr, "t-missing") {
			t.Fatalf("partial=%v want each id once + error for t-missing, got %+v", partial, res)
		}
	}
}

func TestTriageUpdateErrorNamesBeadAndReason(t *testing.T) {
	c, state := fakeBd(t)
	reg := testRegistry(t)
	writeState(t, state, "fail-update-t-9", "database locked\n")
	r, err := Triage(c, reg, nil, Bead{ID: "t-9", Description: goodDesc}, now, false)
	if err == nil || !strings.Contains(err.Error(), "t-9") || !strings.Contains(err.Error(), "database locked") {
		t.Fatalf("want error naming t-9 and reason, got %v", err)
	}
	if r.NoteAdded || r.LabelAdded {
		t.Fatalf("flags must stay false on update error: %+v", r)
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRunUsesOriginNonGoalsAndFallsBack(t *testing.T) {
	t.Setenv("ARC_NO_USER_CONFIG", "1")
	t.Setenv("ARC_HOLD_LABEL", "")
	const noNonGoals = `version: 1
system: {name: demo, summary: Demo.}
concepts:
  - id: goal
    name: Goal
    summary: Operator goals.
    paths: ["internal/goal/**"]
`
	const withNonGoals = noNonGoals + `non_goals:
  - id: no-web-ui
    text: No browser UI.
    keywords: [dashboard]
`
	// Set up bare origin, seed repo, and a local clone that falls behind origin.
	bare := filepath.Join(t.TempDir(), "origin.git")
	runGit(t, filepath.Dir(bare), "init", "-q", "--bare", "-b", "main", bare)
	seed := t.TempDir()
	runGit(t, seed, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(seed, ".arch/registry.yaml"), noNonGoals)
	writeFile(t, filepath.Join(seed, "internal/goal/goal.go"), "package goal\n")
	runGit(t, seed, "add", "-A")
	runGit(t, seed, "commit", "-q", "-m", "initial")
	runGit(t, seed, "remote", "add", "origin", bare)
	runGit(t, seed, "push", "-q", "-u", "origin", "main")

	local := filepath.Join(t.TempDir(), "local")
	runGit(t, filepath.Dir(local), "clone", "-q", bare, local)

	// Origin advances with a new non_goals list; local fetches without merging.
	writeFile(t, filepath.Join(seed, ".arch/registry.yaml"), withNonGoals)
	runGit(t, seed, "add", "-A")
	runGit(t, seed, "commit", "-q", "-m", "add non_goals")
	runGit(t, seed, "push", "-q", "origin", "main")
	runGit(t, local, "fetch", "-q", "origin")

	localReg, err := registry.Load(local)
	if err != nil || len(localReg.NonGoals) != 0 {
		t.Fatalf("local registry must still have no non_goals: %+v %v", localReg, err)
	}
	c, state := fakeBd(t)
	c.Root = local
	writeState(t, state, "show-t-1.json", `[{"id":"t-1","title":"Add a dashboard","description":"Replaces / removes: none\nConcepts touched: goal\nClosest existing thing: internal/goal"}]`)
	res, err := Run(c, localReg, []string{"t-1"}, time.Time{}, now, false)
	if err != nil || len(res) != 1 || !res[0].Held || !res[0].LabelAdded || len(res[0].NonGoals) != 1 || res[0].NonGoals[0].ID != "no-web-ui" {
		t.Fatalf("behind-origin repo must hold using origin non_goals: %+v %v", res, err)
	}

	// Broken registry on origin falls back to local registry without failing.
	writeFile(t, filepath.Join(seed, ".arch/registry.yaml"), "version: [\n")
	runGit(t, seed, "add", "-A")
	runGit(t, seed, "commit", "-q", "-m", "broken registry")
	runGit(t, seed, "push", "-q", "origin", "main")
	runGit(t, local, "fetch", "-q", "origin")
	localWithNG, err := registry.Parse([]byte(withNonGoals))
	if err != nil {
		t.Fatal(err)
	}
	res, err = Run(c, localWithNG, []string{"t-1"}, time.Time{}, now, true)
	if err != nil || len(res) != 1 || !res[0].Held || len(res[0].NonGoals) != 1 {
		t.Fatalf("broken origin must fall back to local non_goals: %+v %v", res, err)
	}

	// Repo with no remote falls back to local registry.
	solo := t.TempDir()
	runGit(t, solo, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(solo, ".arch/registry.yaml"), withNonGoals)
	runGit(t, solo, "add", "-A")
	runGit(t, solo, "commit", "-q", "-m", "solo")
	c.Root = solo
	res, err = Run(c, localWithNG, []string{"t-1"}, time.Time{}, now, true)
	if err != nil || len(res) != 1 || !res[0].Held || len(res[0].NonGoals) != 1 {
		t.Fatalf("no-remote repo must fall back to local non_goals: %+v %v", res, err)
	}
}
