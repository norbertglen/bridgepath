// Package catalog holds the curated knowledge that skills.json lacks:
// goal templates, prerequisites between skills, effort estimates,
// milestone titles and known transfer between skills.
//
// The catalog is embedded in the binary and validated against the skill
// graph at start-up, so a typo in a skill name fails fast.
package catalog

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"bridgepath/internal/skillgraph"
)

//go:embed catalog.json
var defaultJSON []byte

// DefaultHours is the effort, in hours, assumed to reach working level (3)
// in a skill the catalog has no estimate for.
const DefaultHours = 20

// Requirement is a skill a goal needs, at a minimum level (1–5).
type Requirement struct {
	Skill string `json:"skill"`
	Level int    `json:"level"`
}

// Goal is a predefined target: a role or a stack.
type Goal struct {
	ID          string        `json:"id"`
	Kind        string        `json:"kind"`
	Title       string        `json:"title"`
	Description string        `json:"description"`
	Requires    []Requirement `json:"requires"`
}

// Milestone names what a learner works on to reach one level of a skill.
type Milestone struct {
	Title string `json:"title"`
	// NewModel marks concepts that rarely transfer from other stacks
	// (ownership in Rust, goroutines in Go), so transfer credit skips them.
	NewModel bool `json:"new_model"`
}

// SkillMeta is the curated information about one skill.
type SkillMeta struct {
	Hours      float64              `json:"hours"`
	Prereqs    []string             `json:"prereqs"`
	Milestones map[string]Milestone `json:"milestones"`
}

// Transfer says that knowing From makes To cheaper to learn.
// Factor is the share of the effort saved, from 0 to 1.
type Transfer struct {
	From   string  `json:"from"`
	To     string  `json:"to"`
	Factor float64 `json:"factor"`
	Note   string  `json:"note"`
}

// Catalog is the parsed, validated catalog.
type Catalog struct {
	ExtraSkills []string             `json:"extra_skills"`
	Goals       []Goal               `json:"goals"`
	Skills      map[string]SkillMeta `json:"skills"`
	Transfers   []Transfer           `json:"transfers"`
}

// Default returns the embedded catalog, validated against g.
func Default(g *skillgraph.Graph) (*Catalog, error) {
	var c Catalog
	if err := json.Unmarshal(defaultJSON, &c); err != nil {
		return nil, fmt.Errorf("decode catalog: %w", err)
	}
	if err := c.Validate(g); err != nil {
		return nil, err
	}
	return &c, nil
}

// Validate checks that every skill the catalog names exists in the graph
// or is declared as an extra skill, and that levels and factors are in range.
func (c *Catalog) Validate(g *skillgraph.Graph) error {
	var errs []error
	check := func(where, name string) {
		if !c.Known(g, name) {
			errs = append(errs, fmt.Errorf("%s: unknown skill %q", where, name))
		}
	}
	for _, goal := range c.Goals {
		for _, r := range goal.Requires {
			check("goal "+goal.ID, r.Skill)
			if r.Level < 1 || r.Level > 5 {
				errs = append(errs, fmt.Errorf("goal %s: level %d for %s out of range", goal.ID, r.Level, r.Skill))
			}
		}
	}
	for name, meta := range c.Skills {
		check("skills", name)
		for _, p := range meta.Prereqs {
			check("prereq of "+name, p)
		}
	}
	for _, t := range c.Transfers {
		check("transfer", t.From)
		check("transfer", t.To)
		if t.Factor <= 0 || t.Factor >= 1 {
			errs = append(errs, fmt.Errorf("transfer %s→%s: factor %.2f out of range", t.From, t.To, t.Factor))
		}
	}
	return errors.Join(errs...)
}

// Known reports whether name is a graph skill or a declared extra skill.
func (c *Catalog) Known(g *skillgraph.Graph, name string) bool {
	if _, ok := g.ByName(name); ok {
		return true
	}
	for _, s := range c.ExtraSkills {
		if strings.EqualFold(s, name) {
			return true
		}
	}
	return false
}

// Goal returns the goal template with the given id.
func (c *Catalog) Goal(id string) (Goal, bool) {
	for _, g := range c.Goals {
		if g.ID == id {
			return g, true
		}
	}
	return Goal{}, false
}

// Meta returns the curated information for a skill, with defaults filled in.
func (c *Catalog) Meta(skill string) SkillMeta {
	for name, m := range c.Skills {
		if strings.EqualFold(name, skill) {
			if m.Hours <= 0 {
				m.Hours = DefaultHours
			}
			return m
		}
	}
	return SkillMeta{Hours: DefaultHours}
}

// Milestone returns the milestone for reaching level in skill.
// Skills without curated milestones get generic titles.
func (c *Catalog) Milestone(skill string, level int) Milestone {
	if m, ok := c.Meta(skill).Milestones[strconv.Itoa(level)]; ok {
		return m
	}
	switch {
	case level <= 2:
		return Milestone{Title: fmt.Sprintf("%s foundations (level %d)", skill, level)}
	case level == 3:
		return Milestone{Title: fmt.Sprintf("Build something real with %s", skill)}
	default:
		return Milestone{Title: fmt.Sprintf("Production depth in %s (level %d)", skill, level)}
	}
}

// TransfersTo returns the curated transfers that make skill cheaper to learn.
func (c *Catalog) TransfersTo(skill string) []Transfer {
	var out []Transfer
	for _, t := range c.Transfers {
		if strings.EqualFold(t.To, skill) {
			out = append(out, t)
		}
	}
	return out
}
