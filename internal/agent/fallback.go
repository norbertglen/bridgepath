package agent

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

// Heuristic is the deterministic Advisor used when the LLM cannot answer.
// It never fails and never calls the network: it restates what the skill
// graph and the curated catalog already know.
type Heuristic struct{}

// ReviewPath gives each step a verdict from the catalog's transfer data and
// a templated first task. It keeps the graph's order.
func (Heuristic) ReviewPath(_ context.Context, req ReviewRequest) (Review, error) {
	var r Review
	fast := 0
	for _, s := range req.Steps {
		if s.Done {
			continue
		}
		a := StepAdvice{StepID: s.ID, Verdict: VerdictLearn, HoursFactor: 1}
		switch {
		case s.NewModel:
			a.Verdict, a.HoursFactor = VerdictNewModel, 1
			a.Rationale = "Marked in the catalog as a new mental model; plan the full time."
		case s.TransferFactor >= 0.3:
			fast++
			a.Verdict, a.HoursFactor = VerdictFastTrack, 1-s.TransferFactor
			a.Rationale = fmt.Sprintf("Your %s experience covers about %.0f%% of this.", s.TransferFrom, 100*s.TransferFactor)
		default:
			a.Rationale = "No known transfer from your current skills."
		}
		a.FirstTask = firstTask(s, req.MinutesPerDay)
		r.Steps = append(r.Steps, a)
	}
	r.Summary = fmt.Sprintf("Graph-based review: %d open steps, %d fast-tracked from skills you already have. Order follows the prerequisites in the skill graph.", len(r.Steps), fast)
	return r, nil
}

func firstTask(s StepInput, minutes int) string {
	switch {
	case s.Level <= 2:
		return fmt.Sprintf("In %d minutes: read the official %s introduction on %q and write one tiny example that runs.", minutes, s.Skill, s.Title)
	case s.Level == 3:
		return fmt.Sprintf("In %d minutes: sketch a small feature that uses %s (%s) and get the first piece running.", minutes, s.Skill, s.Title)
	default:
		return fmt.Sprintf("In %d minutes: pick one item from %q and apply it to code you already have.", minutes, s.Title)
	}
}

// aliases maps common shorthands to skill graph names.
var aliases = map[string]string{
	"go":       "Golang",
	"k8s":      "Kubernetes",
	"postgres": "PostgreSQL",
	"react":    "React.js",
	"node":     "Node.js",
	"vue":      "Vue.js",
	"next":     "Next.js",
	"llm":      "AI Engineering",
	"llms":     "AI Engineering",
	"ci":       "GitHub Actions",
	"rest":     "REST API",
}

// MapProject finds skill names and common aliases in the description.
func (Heuristic) MapProject(_ context.Context, req ProjectRequest) (ProjectMapping, error) {
	text := strings.ToLower(req.Description)
	var m ProjectMapping
	seen := make(map[string]bool)
	add := func(name, why string) {
		if !seen[name] {
			seen[name] = true
			m.Skills = append(m.Skills, ProjectSkill{Skill: name, Level: 3, Reason: why})
		}
	}
	for _, name := range req.SkillNames {
		if mentions(text, strings.ToLower(name)) {
			add(name, "Named in the project description.")
		}
	}
	for alias, name := range aliases {
		if mentions(text, alias) {
			add(name, fmt.Sprintf("The description mentions %q.", alias))
		}
	}
	if len(m.Skills) == 0 {
		add("Git", "Every project needs version control.")
	}
	m.Summary = fmt.Sprintf("Keyword match against the skill graph found %d skills. Add or remove skills below to refine the goal.", len(m.Skills))
	return m, nil
}

func mentions(text, term string) bool {
	re := regexp.MustCompile(`(^|[^a-z0-9])` + regexp.QuoteMeta(term) + `($|[^a-z0-9])`)
	return re.MatchString(text)
}

// Debate explains the dependencies behind the steps the developer mentions.
func (Heuristic) Debate(_ context.Context, req DebateRequest) (DebateReply, error) {
	text := strings.ToLower(req.Message)
	byID := make(map[string]StepInput, len(req.Path.Steps))
	for _, s := range req.Path.Steps {
		byID[s.ID] = s
	}
	var reasons []string
	for _, s := range req.Path.Steps {
		if s.Done || !mentions(text, strings.ToLower(s.Skill)) {
			continue
		}
		for _, d := range s.DependsOn {
			if dep, ok := byID[d]; ok && dep.Skill != s.Skill {
				reasons = append(reasons, fmt.Sprintf("%s (L%d) builds on %s (L%d)", s.Skill, s.Level, dep.Skill, dep.Level))
			}
		}
	}
	if len(reasons) == 0 {
		return DebateReply{
			Stance: StancePartly,
			Reply:  "The skill graph has no prerequisite between the steps you mention, so the order is only a suggestion: you can work on them in either order and mark them done as you go.",
		}, nil
	}
	return DebateReply{
		Stance: StanceDisagree,
		Reply:  "The skill graph keeps this order because " + strings.Join(dedupe(reasons), "; ") + ". Prerequisites are not negotiable without the agent, but you can mark a step done if you already know it.",
	}, nil
}

func dedupe(in []string) []string {
	seen := make(map[string]bool, len(in))
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
