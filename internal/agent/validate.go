package agent

import (
	"fmt"
	"slices"
	"strings"
)

// Limits on what the agent may say. Anything outside them is corrected or
// dropped, and the developer is told.
const (
	maxRationale   = 400
	maxFirstTask   = 300
	maxReply       = 1200
	maxProjectSkls = 12
)

// factorRange bounds hours_factor per verdict.
var factorRange = map[string][2]float64{
	VerdictSkip:      {0, 0},
	VerdictFastTrack: {0.15, 0.8},
	VerdictNewModel:  {0.8, 2},
	VerdictLearn:     {0.5, 1.5},
}

// ValidateReview checks a review against the path it reviews. It returns the
// usable part of the review and a note for everything it changed or dropped.
// It fails only if nothing usable is left.
func ValidateReview(req ReviewRequest, r Review) (Review, []string, error) {
	open := make(map[string]StepInput)
	for _, s := range req.Steps {
		if !s.Done {
			open[s.ID] = s
		}
	}
	var notes []string
	out := Review{
		Summary:        clip(r.Summary, maxReply),
		OrderRationale: clip(r.OrderRationale, maxReply),
	}
	seen := make(map[string]bool)
	for _, a := range r.Steps {
		step, ok := open[a.StepID]
		switch {
		case !ok:
			notes = append(notes, fmt.Sprintf("Ignored advice for unknown or finished step %q.", a.StepID))
			continue
		case seen[a.StepID]:
			continue
		}
		seen[a.StepID] = true
		bounds, ok := factorRange[a.Verdict]
		if !ok {
			notes = append(notes, fmt.Sprintf("Ignored advice for %s: unknown verdict %q.", step.Title, a.Verdict))
			continue
		}
		if a.Verdict == VerdictSkip && step.Level >= 3 {
			notes = append(notes, fmt.Sprintf("Did not skip %s: only foundation levels (1–2) can be skipped; fast-tracked it instead.", step.Title))
			a.Verdict, bounds = VerdictFastTrack, factorRange[VerdictFastTrack]
			a.HoursFactor = bounds[0]
		}
		a.HoursFactor = clamp(a.HoursFactor, bounds)
		a.Rationale = clip(a.Rationale, maxRationale)
		a.FirstTask = clip(a.FirstTask, maxFirstTask)
		out.Steps = append(out.Steps, a)
	}
	out.Order, notes = filterOrder(r.Order, open, notes)
	if len(out.Steps) == 0 && len(out.Order) == 0 {
		return Review{}, notes, fmt.Errorf("%w: no advice matched the path", ErrUnusable)
	}
	return out, notes, nil
}

// ValidateProject checks a project mapping. canonical resolves a skill name
// to its graph spelling and reports whether it is in the graph.
func ValidateProject(m ProjectMapping, canonical func(string) (string, bool)) (ProjectMapping, []string, error) {
	var notes []string
	out := ProjectMapping{Summary: clip(m.Summary, maxReply)}
	seen := make(map[string]bool)
	for _, s := range m.Skills {
		name := strings.TrimSpace(s.Skill)
		if name == "" || len(name) > 40 {
			continue
		}
		canon, inGraph := canonical(name)
		if seen[strings.ToLower(canon)] {
			continue
		}
		seen[strings.ToLower(canon)] = true
		if !inGraph {
			notes = append(notes, fmt.Sprintf("%s is not in the skill graph; added as a custom skill.", canon))
		}
		out.Skills = append(out.Skills, ProjectSkill{
			Skill:  canon,
			Level:  min(5, max(1, s.Level)),
			Reason: clip(s.Reason, maxRationale),
		})
		if len(out.Skills) == maxProjectSkls {
			notes = append(notes, fmt.Sprintf("Kept the first %d skills.", maxProjectSkls))
			break
		}
	}
	if len(out.Skills) == 0 {
		return ProjectMapping{}, notes, fmt.Errorf("%w: no skills", ErrUnusable)
	}
	return out, notes, nil
}

// ValidateDebate checks a debate reply against the path being debated.
func ValidateDebate(req DebateRequest, d DebateReply) (DebateReply, []string, error) {
	if strings.TrimSpace(d.Reply) == "" {
		return DebateReply{}, nil, fmt.Errorf("%w: empty reply", ErrUnusable)
	}
	if !slices.Contains([]string{StanceAgree, StancePartly, StanceDisagree}, d.Stance) {
		d.Stance = StancePartly
	}
	open := make(map[string]StepInput)
	for _, s := range req.Path.Steps {
		if !s.Done {
			open[s.ID] = s
		}
	}
	var notes []string
	d.Reply = clip(d.Reply, maxReply)
	d.ProposedOrder, notes = filterOrder(d.ProposedOrder, open, notes)
	return d, notes, nil
}

// filterOrder keeps known, open, unique step ids in the order given.
func filterOrder(order []string, open map[string]StepInput, notes []string) ([]string, []string) {
	var out []string
	seen := make(map[string]bool)
	dropped := 0
	for _, id := range order {
		if _, ok := open[id]; !ok || seen[id] {
			dropped++
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if dropped > 0 {
		notes = append(notes, fmt.Sprintf("Dropped %d unknown or repeated step ids from the proposed order.", dropped))
	}
	return out, notes
}

func clamp(v float64, r [2]float64) float64 {
	return min(r[1], max(r[0], v))
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
