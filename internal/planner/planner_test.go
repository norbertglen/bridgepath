package planner

import (
	"slices"
	"strings"
	"testing"
	"time"

	"bridgepath/internal/catalog"
	"bridgepath/internal/profile"
	"bridgepath/internal/skillgraph"
)

func newPlanner(t *testing.T) *Planner {
	t.Helper()
	g, err := skillgraph.Load("../../skills.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := catalog.Default(g)
	if err != nil {
		t.Fatal(err)
	}
	return New(g, c)
}

// tsDev is a TypeScript/Node.js developer aiming for Go backend work.
func tsDev() *profile.Profile {
	return &profile.Profile{
		Name: "ts", YearsExperience: 8, MinutesPerDay: 20,
		Goal: profile.Goal{Kind: profile.GoalStack, TemplateID: "go-backend"},
		Skills: []profile.SkillLevel{
			{Skill: "TypeScript", Level: 4},
			{Skill: "Node.js", Level: 4},
			{Skill: "MySQL", Level: 3},
			{Skill: "Git", Level: 4},
			{Skill: "Docker", Level: 2},
		},
	}
}

func gapFor(ga GapAnalysis, skill string) (Gap, bool) {
	for _, g := range ga.Gaps {
		if g.Skill == skill {
			return g, true
		}
	}
	return Gap{}, false
}

func TestAnalyze(t *testing.T) {
	pl := newPlanner(t)
	ga := pl.Analyze(tsDev())

	if _, ok := gapFor(ga, "Git"); ok {
		t.Error("Git 4 meets the goal's Git 3 and should be covered")
	}
	golang, ok := gapFor(ga, "Golang")
	if !ok || golang.Have != 0 || golang.Need != 4 {
		t.Fatalf("Golang gap = %+v", golang)
	}
	if golang.Transfer == nil || golang.Transfer.From != "TypeScript" {
		t.Errorf("Golang should get transfer credit from TypeScript, got %+v", golang.Transfer)
	}
	// MySQL (a child of SQL) implies SQL at level 2.
	if sql, ok := gapFor(ga, "SQL"); !ok || sql.Have != 2 {
		t.Errorf("SQL gap = %+v, want have 2 via MySQL", sql)
	}
	if pg, _ := gapFor(ga, "PostgreSQL"); !slices.Contains(pg.Prereqs, "SQL") {
		t.Errorf("PostgreSQL prereqs = %v, want SQL", pg.Prereqs)
	}
}

func TestGapEdits(t *testing.T) {
	pl := newPlanner(t)
	p := tsDev()
	p.EditGap(profile.GapEdit{Skill: "Redis", Action: profile.GapRemove})
	p.EditGap(profile.GapEdit{Skill: "Rust", Action: profile.GapAdd, Level: 2})
	ga := pl.Analyze(p)

	if _, ok := gapFor(ga, "Redis"); ok {
		t.Error("Redis was removed by the developer")
	}
	if !slices.Contains(ga.Removed, "Redis") {
		t.Errorf("Removed = %v", ga.Removed)
	}
	rust, ok := gapFor(ga, "Rust")
	if !ok || rust.InGraph || rust.Need != 2 || rust.Source != "you" {
		t.Errorf("Rust gap = %+v", rust)
	}
}

func TestBuildPathRespectsDependencies(t *testing.T) {
	pl := newPlanner(t)
	p := tsDev()
	plan := pl.BuildPath(p, pl.Analyze(p), nil, nil)
	assertTopological(t, plan)

	if plan.Steps[0].ID != "golang-l1" {
		t.Errorf("first step = %s, want golang-l1 (the goal's core skill)", plan.Steps[0].ID)
	}
	byID := index(plan)
	if s := byID["golang-l3"]; s.Verdict != VerdictNewModel || s.Hours != s.BaseHours {
		t.Errorf("goroutines step should be a full-price new mental model, got %+v", s)
	}
	if s := byID["golang-l1"]; s.Verdict != VerdictFastTrack || s.Hours >= s.BaseHours {
		t.Errorf("Go syntax should be fast-tracked from TypeScript, got %+v", s)
	}
}

func TestAdviceCannotBreakDependencies(t *testing.T) {
	pl := newPlanner(t)
	p := tsDev()
	ga := pl.Analyze(p)
	advice := &Advice{
		Source: "claude",
		Steps: map[string]StepAdvice{
			"golang-l1": {Verdict: VerdictSkip},
			"golang-l2": {Verdict: VerdictFastTrack, HoursFactor: 0.5, FirstTask: "Write an interface"},
		},
		// Asks for PostgreSQL before SQL, which the graph forbids.
		Order: []string{"postgresql-l3", "sql-l3", "golang-l2"},
	}
	plan := pl.BuildPath(p, ga, advice, nil)
	assertTopological(t, plan)

	byID := index(plan)
	if s := byID["golang-l1"]; s.Status != StatusSkipped || s.Hours != 0 {
		t.Errorf("skipped step = %+v", s)
	}
	if s := byID["golang-l2"]; s.Hours != s.BaseHours*0.5 || s.FirstTask == "" {
		t.Errorf("fast-tracked step = %+v", s)
	}
	if len(plan.Notes) == 0 || !strings.Contains(plan.Notes[0], "prerequisite") {
		t.Errorf("want a note explaining the kept dependency, got %v", plan.Notes)
	}

	// Choosing to do a skipped step restores its estimate.
	plan = pl.BuildPath(p, ga, advice, map[string]StepProgress{"golang-l1": {Status: StatusTodo}})
	if s := index(plan)["golang-l1"]; s.Status != StatusTodo || s.Hours != s.BaseHours {
		t.Errorf("un-skipped step = %+v", s)
	}
}

func TestSummarize(t *testing.T) {
	pl := newPlanner(t)
	p := tsDev()
	ga := pl.Analyze(p)
	plan := pl.BuildPath(p, ga, nil, map[string]StepProgress{
		"golang-l1":   {Status: StatusDone},
		"rest-api-l1": {Status: StatusSkipped},
		"golang-l2":   {Status: StatusTodo, Minutes: 25},
	})
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	lastActivity := now.AddDate(0, 0, -4)
	sum := Summarize(plan, 20, lastActivity, now)

	if sum.DoneSteps != 2 || sum.Next == nil || sum.Next.ID != "golang-l2" {
		t.Fatalf("summary = %+v", sum)
	}
	if sum.MissedDays != 3 {
		t.Errorf("MissedDays = %d, want 3", sum.MissedDays)
	}
	if sum.Today == nil || sum.Today.Minutes != 20 || sum.Today.Number != 2 {
		t.Errorf("Today = %+v, want 20 minutes, session 2", sum.Today)
	}
	wantDays := int(sum.RemainingHours*60/20 + 0.999)
	if sum.DaysLeft != wantDays || !sum.Finish.Equal(time.Date(2026, 12, 10+wantDays, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("DaysLeft = %d, Finish = %v", sum.DaysLeft, sum.Finish)
	}
}

func TestDiff(t *testing.T) {
	pl := newPlanner(t)
	p := tsDev()
	before := pl.BuildPath(p, pl.Analyze(p), nil, map[string]StepProgress{"golang-l1": {Status: StatusDone}})

	p.EditGap(profile.GapEdit{Skill: "Kubernetes", Action: profile.GapRemove})
	p.EditGap(profile.GapEdit{Skill: "GraphQL", Action: profile.GapAdd, Level: 2})
	after := pl.BuildPath(p, pl.Analyze(p), nil, map[string]StepProgress{"golang-l1": {Status: StatusDone}})

	c := Diff(before, after, "edit", time.Now())
	if len(c.Added) != 2 || len(c.Removed) != 2 {
		t.Errorf("added %v, removed %v", c.Added, c.Removed)
	}
	if c.KeptDone != 1 {
		t.Errorf("KeptDone = %d, want 1", c.KeptDone)
	}
	if c.Empty() {
		t.Error("change should not be empty")
	}
	if !Diff(after, after, "noop", time.Now()).Empty() {
		t.Error("identical plans should give an empty change")
	}
}

func TestStepID(t *testing.T) {
	for in, want := range map[string]string{
		"Golang":   "golang-l1",
		"C++":      "cplusplus-l1",
		"C#":       "csharp-l1",
		"REST API": "rest-api-l1",
		".NET":     "net-l1",
	} {
		if got := StepID(in, 1); got != want {
			t.Errorf("StepID(%q) = %q, want %q", in, got, want)
		}
	}
}

func assertTopological(t *testing.T, plan Plan) {
	t.Helper()
	pos := make(map[string]int, len(plan.Steps))
	for i, s := range plan.Steps {
		pos[s.ID] = i
	}
	for i, s := range plan.Steps {
		for _, d := range s.DependsOn {
			if j, ok := pos[d]; !ok || j > i {
				t.Errorf("%s comes before its dependency %s", s.ID, d)
			}
		}
	}
}

func index(p Plan) map[string]Step {
	m := make(map[string]Step, len(p.Steps))
	for _, s := range p.Steps {
		m[s.ID] = s
	}
	return m
}
