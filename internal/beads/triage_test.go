package beads

import (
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
	if r.Label != LabelOK || len(r.Reasons) != 0 || !reflect.DeepEqual(r.Concepts, []string{"goal"}) {
		t.Fatalf("got %+v", r)
	}
	if !strings.HasPrefix(r.Note, noteBegin+"\narch:ok\narc brief:\nSystem: demo") ||
		!strings.Contains(r.Note, "Goals are work nodes.") || !strings.HasSuffix(r.Note, noteEnd) {
		t.Fatalf("note %q", r.Note)
	}
}

func TestAnalyzeMissingFields(t *testing.T) {
	r := Analyze(testRegistry(t), nil, Bead{ID: "t-1", Description: "Improve the objective handling.\nConcepts touched: goal"}, now)
	if r.Label != LabelReview || !reflect.DeepEqual(r.MissingFields, []string{"Replaces / removes", "Closest existing thing"}) {
		t.Fatalf("got %+v", r)
	}
	if !strings.Contains(r.Note, "- missing template field: Closest existing thing") {
		t.Fatalf("note %q", r.Note)
	}
}

func TestAnalyzeNonGoal(t *testing.T) {
	desc := goodDesc + "\nAlso add a Web  UI to browse goals.\n"
	r := Analyze(testRegistry(t), nil, Bead{ID: "t-1", Description: desc}, now)
	if r.Label != LabelReview || len(r.NonGoals) != 1 || r.NonGoals[0] != (NonGoalHit{"no-web-ui", "web ui"}) {
		t.Fatalf("got %+v", r)
	}
	// Whole words only: "dashboards" is not the keyword "dashboard".
	r = Analyze(testRegistry(t), nil, Bead{ID: "t-1", Description: goodDesc + "dashboards"}, now)
	if len(r.NonGoals) != 0 {
		t.Fatalf("got %+v", r.NonGoals)
	}
}

func TestAnalyzeUnknownConcept(t *testing.T) {
	desc := strings.Replace(goodDesc, "**Concepts touched:** goal", "Concepts touched:\n- goal (export)\n- exporter", 1)
	r := Analyze(testRegistry(t), nil, Bead{ID: "t-1", Description: desc}, now)
	if r.Label != LabelReview || !reflect.DeepEqual(r.UnknownConcepts, []string{"exporter"}) ||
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
	if r.Label != LabelReview || len(r.Concepts) != 0 || !strings.Contains(r.Summary(), "no registry concept resolved") {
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
	if r2 := Analyze(testRegistry(t), nil, b, now); r2.Label != LabelOK || !strings.Contains(Text(b), "human note") {
		t.Fatalf("got %+v", r2)
	}
}

func TestTriageWritesOnce(t *testing.T) {
	c, state := fakeBd(t)
	reg := testRegistry(t)
	b := Bead{ID: "t-1", Description: goodDesc}
	r, err := Triage(c, reg, nil, b, now, false)
	if err != nil || !r.NoteAdded || !r.LabelAdded {
		t.Fatalf("got %+v %v", r, err)
	}
	if calls := readState(t, state, "calls"); strings.Count(calls, "update t-1 ") != 1 ||
		!strings.HasPrefix(calls, "update t-1 --append-notes=") || !strings.Contains(calls, "--add-label=arch:ok") {
		t.Fatalf("calls %q", calls)
	}
	// Already triaged with the same outcome: nothing to write.
	b.Notes, b.Labels = "earlier\n"+r.Note, []string{LabelOK}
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
	b := Bead{ID: "t-1", Description: goodDesc, Labels: []string{LabelOK}}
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
	// Only the most recent note counts: a later arch:review note means the
	// decision changed back, so a new note is written.
	review := Analyze(reg, nil, Bead{ID: "t-1", Description: "no template"}, now).Note
	b.Notes = old + "\n" + review
	if r, err := Triage(c, reg, nil, b, now, false); err != nil || !r.NoteAdded {
		t.Fatalf("got %+v %v", r, err)
	}
}

func TestTriageSwapsOppositeLabel(t *testing.T) {
	c, state := fakeBd(t)
	reg := testRegistry(t)
	b := Bead{ID: "t-1", Description: "no template", Labels: []string{LabelOK, "keep"}}
	r, err := Triage(c, reg, nil, b, now, false)
	if err != nil || !r.LabelAdded || r.LabelRemoved != LabelOK {
		t.Fatalf("got %+v %v", r, err)
	}
	calls := readState(t, state, "calls")
	if !strings.Contains(calls, "--add-label=arch:review") || !strings.Contains(calls, "--remove-label=arch:ok") || strings.Contains(calls, "keep") {
		t.Fatalf("calls %q", calls)
	}
	// Fixed and re-triaged: arch:ok replaces arch:review.
	b = Bead{ID: "t-2", Description: goodDesc, Labels: []string{LabelReview, "keep"}}
	if r, err = Triage(c, reg, nil, b, now, false); err != nil || !r.LabelAdded || r.LabelRemoved != LabelReview {
		t.Fatalf("got %+v %v", r, err)
	}
	calls = readState(t, state, "calls")
	if !strings.Contains(calls, "--add-label=arch:ok") || !strings.Contains(calls, "--remove-label=arch:review") || strings.Contains(calls, "keep") {
		t.Fatalf("calls %q", calls)
	}
	// Only the opposite label is removed, and only when present.
	b = Bead{ID: "t-3", Description: goodDesc, Labels: []string{"arch:consolidation"}}
	if r, err = Triage(c, reg, nil, b, now, false); err != nil || r.LabelRemoved != "" {
		t.Fatalf("got %+v %v", r, err)
	}
	if calls = readState(t, state, "calls"); strings.Contains(calls[strings.Index(calls, "update t-3"):], "--remove-label=") {
		t.Fatalf("calls %q", calls)
	}
}

func TestTriageDryRun(t *testing.T) {
	c, state := fakeBd(t)
	r, err := Triage(c, testRegistry(t), nil, Bead{ID: "t-1", Description: goodDesc}, now, true)
	if err != nil || r.Label != LabelOK || r.NoteAdded || r.LabelAdded || r.Note == "" {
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
	if r.Label != LabelReview || !reflect.DeepEqual(r.Reasons, []string{want}) {
		t.Fatalf("got %+v", r)
	}
	// Naming the closest existing thing answers the question.
	r = Analyze(testRegistry(t), provides, Bead{ID: "t-1", Title: "Export goals", Description: goodDesc}, now)
	if r.Label != LabelOK {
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
	if r.Label != LabelReview || !reflect.DeepEqual(r.Reasons, []string{"module kit covers this"}) {
		t.Fatalf("got %+v", r)
	}
	b.Description = strings.Replace(goodDesc, "internal/goal/export.go", "kit", 1)
	if r := Analyze(reg, nil, b, now); r.Label != LabelOK {
		t.Fatalf("closest names the module: %+v", r)
	}
	// Naming an entry wires the module; only covers match (SPEC "triage").
	b = Bead{ID: "t-2", Title: "Call CursorKit.set_cursor from the menu", Description: goodDesc}
	if r := Analyze(reg, nil, b, now); r.Label != LabelOK {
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
			} else if r.Label != LabelOK || r.Error != "" {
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
