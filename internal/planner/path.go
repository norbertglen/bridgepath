package planner

import (
	"container/heap"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"

	"bridgepath/internal/profile"
)

// Verdict says how a step relates to what the developer already knows.
type Verdict string

const (
	VerdictLearn     Verdict = "learn"
	VerdictFastTrack Verdict = "fast_track"
	VerdictNewModel  Verdict = "new_model"
	VerdictSkip      Verdict = "skip"
)

// Status is where the developer is with a step.
type Status string

const (
	StatusTodo    Status = "todo"
	StatusDone    Status = "done"
	StatusSkipped Status = "skipped"
)

// Step is one unit of the learning path: reaching one level of one skill.
type Step struct {
	ID        string
	Skill     string
	Level     int
	Title     string
	BaseHours float64
	Hours     float64
	Verdict   Verdict
	Rationale string
	FirstTask string
	NewModel  bool
	DependsOn []string
	// AdviceFrom is "claude", "fallback" or "" when no advice was applied.
	AdviceFrom string
	Status     Status
	Minutes    int
}

// RemainingHours is the effort left on a step after logged sessions.
func (s Step) RemainingHours() float64 {
	if s.Status != StatusTodo {
		return 0
	}
	return math.Max(0, s.Hours-float64(s.Minutes)/60)
}

// Advice is the agent's accepted input to a plan. It is applied on top of the
// deterministic plan and never overrides the dependency rules.
type Advice struct {
	Source   string
	Summary  string
	Steps    map[string]StepAdvice
	Order    []string
	OrderWhy string
	At       time.Time
}

// StepAdvice is the agent's view of a single step.
type StepAdvice struct {
	Verdict     Verdict
	HoursFactor float64
	Rationale   string
	FirstTask   string
}

// StepProgress is what the developer has recorded for a step.
type StepProgress struct {
	Status  Status
	Minutes int
	At      time.Time
}

// Plan is an ordered learning path.
type Plan struct {
	Steps      []Step
	TotalHours float64
	// Notes explain where advice could not be followed.
	Notes []string
}

// levelShare is the share of a skill's "hours to working level" that each
// level takes. Levels 1–3 add up to 1; deeper levels cost more.
var levelShare = map[int]float64{1: 0.3, 2: 0.3, 3: 0.4, 4: 0.6, 5: 0.8}

// experienceFactor speeds up estimates for experienced developers.
func experienceFactor(years int) float64 {
	switch {
	case years >= 10:
		return 0.75
	case years >= 5:
		return 0.85
	default:
		return 1
	}
}

// StepID is the stable id of the step that reaches level in skill. Stable ids
// keep progress attached to steps when the path is rebuilt.
func StepID(skill string, level int) string {
	var b strings.Builder
	for _, r := range strings.ToLower(skill) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		case r == '+':
			b.WriteString("plus")
		case r == '#':
			b.WriteString("sharp")
		default:
			b.WriteRune('-')
		}
	}
	return fmt.Sprintf("%s-l%d", strings.Trim(b.String(), "-"), level)
}

// BuildPath turns a gap analysis into an ordered path. Advice and progress
// may be nil.
func (pl *Planner) BuildPath(p *profile.Profile, ga GapAnalysis, advice *Advice, progress map[string]StepProgress) Plan {
	expFactor := experienceFactor(p.YearsExperience)
	var steps []Step
	stepsBySkill := make(map[string][]string)
	gapIndex := make(map[string]int, len(ga.Gaps))

	for gi, g := range ga.Gaps {
		key := strings.ToLower(g.Skill)
		gapIndex[key] = gi
		meta := pl.catalog.Meta(g.Skill)
		for level := g.Have + 1; level <= g.Need; level++ {
			m := pl.catalog.Milestone(g.Skill, level)
			base := meta.Hours * levelShare[level] * expFactor
			s := Step{
				ID:        StepID(g.Skill, level),
				Skill:     g.Skill,
				Level:     level,
				Title:     m.Title,
				BaseHours: base,
				Hours:     base,
				Verdict:   VerdictLearn,
				NewModel:  m.NewModel,
				Status:    StatusTodo,
			}
			switch {
			case m.NewModel:
				s.Verdict = VerdictNewModel
				s.Rationale = "A new mental model: little carries over from other stacks."
			case g.Transfer != nil:
				s.Hours = base * (1 - g.Transfer.Factor)
				if g.Transfer.Factor >= 0.3 {
					s.Verdict = VerdictFastTrack
				}
				s.Rationale = fmt.Sprintf("From %s: %s", g.Transfer.From, g.Transfer.Note)
			}
			stepsBySkill[key] = append(stepsBySkill[key], s.ID)
			steps = append(steps, s)
		}
	}

	// Dependencies: the previous level of the same skill, and the matching
	// level of each prerequisite skill that is itself part of the path.
	for i := range steps {
		s := &steps[i]
		if s.Level > ga.Gaps[gapIndex[strings.ToLower(s.Skill)]].Have+1 {
			s.DependsOn = append(s.DependsOn, StepID(s.Skill, s.Level-1))
		}
		for _, q := range ga.Gaps[gapIndex[strings.ToLower(s.Skill)]].Prereqs {
			if dep := closestStep(stepsBySkill[strings.ToLower(q)], q, s.Level); dep != "" {
				s.DependsOn = append(s.DependsOn, dep)
			}
		}
	}

	if advice != nil {
		applyAdvice(steps, advice)
	}
	ordered, notes := order(steps, gapIndex, advice)

	plan := Plan{Steps: ordered, Notes: notes}
	for i := range plan.Steps {
		s := &plan.Steps[i]
		if pr, ok := progress[s.ID]; ok {
			s.Minutes = pr.Minutes
			if pr.Status != "" {
				s.Status = pr.Status
			}
			if s.Status == StatusTodo && s.Verdict == VerdictSkip {
				// The developer chose to do a step the agent said to skip.
				s.Hours = s.BaseHours
			}
		}
		plan.TotalHours += s.Hours
	}
	return plan
}

// closestStep returns the step of prerequisite q at level, or the highest
// level below it that is in the path.
func closestStep(ids []string, q string, level int) string {
	for l := level; l >= 1; l-- {
		want := StepID(q, l)
		for _, id := range ids {
			if id == want {
				return id
			}
		}
	}
	return ""
}

// applyAdvice merges the agent's per-step advice into the steps.
func applyAdvice(steps []Step, a *Advice) {
	for i := range steps {
		s := &steps[i]
		adv, ok := a.Steps[s.ID]
		if !ok {
			continue
		}
		s.AdviceFrom = a.Source
		s.Verdict = adv.Verdict
		if adv.Rationale != "" {
			s.Rationale = adv.Rationale
		}
		if adv.FirstTask != "" {
			s.FirstTask = adv.FirstTask
		}
		if adv.Verdict == VerdictSkip {
			s.Hours = 0
			s.Status = StatusSkipped
			continue
		}
		if adv.HoursFactor > 0 {
			s.Hours = s.BaseHours * adv.HoursFactor
		}
	}
}

// order sorts steps topologically. Among steps that are ready, the agent's
// order wins when there is one; otherwise core skills (listed first by the
// goal) advance faster than peripheral ones. Dependencies always win over
// advice.
func order(steps []Step, gapIndex map[string]int, advice *Advice) ([]Step, []string) {
	byID := make(map[string]int, len(steps))
	for i, s := range steps {
		byID[s.ID] = i
	}
	agentRank := make(map[string]int)
	if advice != nil {
		for i, id := range advice.Order {
			if _, ok := byID[id]; ok {
				agentRank[id] = i
			}
		}
	}
	priority := func(i int) [3]int {
		s := steps[i]
		if r, ok := agentRank[s.ID]; ok {
			return [3]int{0, r, 0}
		}
		// Skills the goal lists first are its core: let them advance two
		// levels for every step a later skill takes.
		gi := gapIndex[strings.ToLower(s.Skill)]
		return [3]int{1, 2*(s.Level-1) + gi, gi}
	}

	indegree := make([]int, len(steps))
	dependents := make([][]int, len(steps))
	for i, s := range steps {
		for _, d := range s.DependsOn {
			if j, ok := byID[d]; ok {
				indegree[i]++
				dependents[j] = append(dependents[j], i)
			}
		}
	}

	ready := &stepQueue{priority: priority}
	for i := range steps {
		if indegree[i] == 0 {
			heap.Push(ready, i)
		}
	}
	out := make([]Step, 0, len(steps))
	for ready.Len() > 0 {
		i := heap.Pop(ready).(int)
		out = append(out, steps[i])
		for _, j := range dependents[i] {
			if indegree[j]--; indegree[j] == 0 {
				heap.Push(ready, j)
			}
		}
	}

	var notes []string
	for _, s := range steps {
		for _, d := range s.DependsOn {
			rs, okS := agentRank[s.ID]
			rd, okD := agentRank[d]
			if okS && okD && rs < rd {
				notes = append(notes, fmt.Sprintf("Kept %s before %s: it is a prerequisite.", steps[byID[d]].Title, s.Title))
			}
		}
	}
	return out, notes
}

// stepQueue is a min-heap of step indexes ordered by priority.
type stepQueue struct {
	items    []int
	priority func(int) [3]int
}

func (q *stepQueue) Len() int { return len(q.items) }
func (q *stepQueue) Less(a, b int) bool {
	pa, pb := q.priority(q.items[a]), q.priority(q.items[b])
	for k := range pa {
		if pa[k] != pb[k] {
			return pa[k] < pb[k]
		}
	}
	return q.items[a] < q.items[b]
}
func (q *stepQueue) Swap(a, b int) { q.items[a], q.items[b] = q.items[b], q.items[a] }
func (q *stepQueue) Push(x any)    { q.items = append(q.items, x.(int)) }
func (q *stepQueue) Pop() any {
	n := len(q.items)
	x := q.items[n-1]
	q.items = q.items[:n-1]
	return x
}
