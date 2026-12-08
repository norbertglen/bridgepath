// Package planner turns a profile and a goal into a gap analysis, an
// ordered learning path with estimates, and a progress summary.
//
// Everything here is deterministic: the same inputs always give the same
// plan. The agent only adjusts a plan through Advice, which the planner
// applies within the rules of the skill graph.
package planner

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"bridgepath/internal/catalog"
	"bridgepath/internal/profile"
	"bridgepath/internal/skillgraph"
)

// Planner holds the static knowledge plans are built from.
type Planner struct {
	graph   *skillgraph.Graph
	catalog *catalog.Catalog
}

// New returns a Planner over the given graph and catalog.
func New(g *skillgraph.Graph, c *catalog.Catalog) *Planner {
	return &Planner{graph: g, catalog: c}
}

// Requirement is a skill the goal needs, with where that need came from.
type Requirement struct {
	Skill  string
	Level  int
	Source string
}

// Transfer is credit for something the developer already knows.
type Transfer struct {
	From   string
	Factor float64
	Note   string
}

// Gap is a skill the developer is missing, or has below the needed level.
type Gap struct {
	Skill    string
	InGraph  bool
	Have     int
	Need     int
	Source   string
	Transfer *Transfer
	Prereqs  []string
}

// GapAnalysis is the result of comparing a profile to its goal.
type GapAnalysis struct {
	GoalTitle string
	Required  []Requirement
	Gaps      []Gap
	Covered   []Requirement
	Removed   []string
}

// GoalTitle describes a profile's goal for display.
func (pl *Planner) GoalTitle(p *profile.Profile) string {
	if p.Goal.Kind == profile.GoalProject {
		return "Project: " + p.Goal.Description
	}
	if g, ok := pl.catalog.Goal(p.Goal.TemplateID); ok {
		return g.Title
	}
	return p.Goal.TemplateID
}

// Requirements lists what the goal needs, after the developer's own edits.
func (pl *Planner) Requirements(p *profile.Profile) ([]Requirement, []string) {
	var reqs []Requirement
	switch p.Goal.Kind {
	case profile.GoalProject:
		for _, s := range p.ProjectSkills {
			reqs = append(reqs, Requirement{Skill: s.Skill, Level: s.Level, Source: "project"})
		}
	default:
		if g, ok := pl.catalog.Goal(p.Goal.TemplateID); ok {
			for _, r := range g.Requires {
				reqs = append(reqs, Requirement{Skill: r.Skill, Level: r.Level, Source: "goal"})
			}
		}
	}

	var removed []string
	for _, e := range p.GapEdits {
		i := slices.IndexFunc(reqs, func(r Requirement) bool { return strings.EqualFold(r.Skill, e.Skill) })
		switch e.Action {
		case profile.GapRemove:
			if i >= 0 {
				reqs = slices.Delete(reqs, i, i+1)
				removed = append(removed, e.Skill)
			}
		case profile.GapAdd:
			level := cmp.Or(e.Level, 3)
			if i >= 0 {
				reqs[i].Level = level
				reqs[i].Source = "you"
			} else {
				reqs = append(reqs, Requirement{Skill: pl.canonical(e.Skill), Level: level, Source: "you"})
			}
		}
	}
	return reqs, removed
}

// Analyze compares the profile with its goal and lists the gaps.
func (pl *Planner) Analyze(p *profile.Profile) GapAnalysis {
	reqs, removed := pl.Requirements(p)
	ga := GapAnalysis{GoalTitle: pl.GoalTitle(p), Required: reqs, Removed: removed}
	needed := make(map[string]bool, len(reqs))
	for _, r := range reqs {
		needed[strings.ToLower(r.Skill)] = true
	}
	for _, r := range reqs {
		have := pl.EffectiveLevel(p, r.Skill)
		if have >= r.Level {
			ga.Covered = append(ga.Covered, r)
			continue
		}
		_, inGraph := pl.graph.ByName(r.Skill)
		gap := Gap{
			Skill:    r.Skill,
			InGraph:  inGraph,
			Have:     have,
			Need:     r.Level,
			Source:   r.Source,
			Transfer: pl.bestTransfer(p, r.Skill),
		}
		for _, q := range pl.catalog.Meta(r.Skill).Prereqs {
			if needed[strings.ToLower(q)] {
				gap.Prereqs = append(gap.Prereqs, q)
			}
		}
		ga.Gaps = append(ga.Gaps, gap)
	}
	return ga
}

// EffectiveLevel is the developer's level in a skill, counting knowledge of
// its children in the graph: knowing PostgreSQL well implies working SQL.
func (pl *Planner) EffectiveLevel(p *profile.Profile, skill string) int {
	level := p.Level(skill)
	s, ok := pl.graph.ByName(skill)
	if !ok {
		return level
	}
	for _, c := range pl.graph.Children(s.ID) {
		level = max(level, p.Level(c.Name)-1)
	}
	return level
}

// bestTransfer finds the largest credit the developer earns towards skill,
// from curated transfers first and from graph siblings second.
func (pl *Planner) bestTransfer(p *profile.Profile, skill string) *Transfer {
	var best *Transfer
	consider := func(t Transfer) {
		if best == nil || t.Factor > best.Factor {
			best = &t
		}
	}
	for _, t := range pl.catalog.TransfersTo(skill) {
		if l := p.Level(t.From); l >= 3 {
			consider(Transfer{From: t.From, Factor: t.Factor * min(1, float64(l)/4), Note: t.Note})
		}
	}
	if s, ok := pl.graph.ByName(skill); ok {
		parent, _ := pl.graph.Parent(s.ID)
		for _, sib := range pl.graph.Siblings(s.ID) {
			if p.Level(sib.Name) >= 3 {
				consider(Transfer{
					From:   sib.Name,
					Factor: 0.15,
					Note:   fmt.Sprintf("%s and %s are both kinds of %s in the skill graph.", sib.Name, skill, parent.Name),
				})
			}
		}
	}
	return best
}

func (pl *Planner) canonical(name string) string {
	if s, ok := pl.graph.ByName(name); ok {
		return s.Name
	}
	return strings.TrimSpace(name)
}
