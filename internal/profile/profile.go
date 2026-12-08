// Package profile defines a developer's skill profile: what they know,
// how long they have been at it, and where they want to go.
package profile

import (
	"fmt"
	"strings"
	"time"
)

// Levels run from 1 (aware) to 5 (expert); 0 means "does not know it".
const (
	MinLevel = 1
	MaxLevel = 5
)

// LevelName returns a human label for a level.
func LevelName(l int) string {
	switch l {
	case 0:
		return "none"
	case 1:
		return "aware"
	case 2:
		return "basic"
	case 3:
		return "working"
	case 4:
		return "strong"
	case 5:
		return "expert"
	default:
		return fmt.Sprintf("level %d", l)
	}
}

// GoalKind is what the developer is aiming for.
type GoalKind string

const (
	GoalRole    GoalKind = "role"
	GoalStack   GoalKind = "stack"
	GoalProject GoalKind = "project"
)

// Goal is where the developer wants to get to. Roles and stacks point at a
// catalog template; projects are free text the agent maps to skills.
type Goal struct {
	Kind        GoalKind
	TemplateID  string
	Description string
}

// SkillLevel is one skill the developer already has.
type SkillLevel struct {
	Skill string
	Level int
	Years float64
}

// GapAction is a manual edit to the gap list.
type GapAction string

const (
	GapAdd    GapAction = "add"
	GapRemove GapAction = "remove"
)

// GapEdit adds a skill to, or removes one from, the computed gap list.
type GapEdit struct {
	Skill  string
	Action GapAction
	Level  int
}

// ProjectSkill is a skill the agent (or the keyword fallback) decided a
// project goal needs.
type ProjectSkill struct {
	Skill  string
	Level  int
	Reason string
}

// Profile is everything we know about one developer.
type Profile struct {
	ID              int64
	Name            string
	YearsExperience int
	MinutesPerDay   int
	Goal            Goal
	Skills          []SkillLevel
	GapEdits        []GapEdit
	ProjectSkills   []ProjectSkill
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// Level returns the developer's own level in skill, or 0.
func (p *Profile) Level(skill string) int {
	for _, s := range p.Skills {
		if strings.EqualFold(s.Skill, skill) {
			return s.Level
		}
	}
	return 0
}

// SetSkill adds or updates a skill. A level of 0 removes it.
func (p *Profile) SetSkill(skill string, level int, years float64) {
	for i, s := range p.Skills {
		if strings.EqualFold(s.Skill, skill) {
			if level == 0 {
				p.Skills = append(p.Skills[:i], p.Skills[i+1:]...)
				return
			}
			p.Skills[i] = SkillLevel{Skill: s.Skill, Level: level, Years: years}
			return
		}
	}
	if level > 0 {
		p.Skills = append(p.Skills, SkillLevel{Skill: skill, Level: level, Years: years})
	}
}

// EditGap records a manual gap edit, replacing any earlier edit of the same skill.
func (p *Profile) EditGap(e GapEdit) {
	for i, old := range p.GapEdits {
		if strings.EqualFold(old.Skill, e.Skill) {
			p.GapEdits[i] = e
			return
		}
	}
	p.GapEdits = append(p.GapEdits, e)
}

// Validate checks the fields a user can type.
func (p *Profile) Validate() error {
	var problems []string
	if strings.TrimSpace(p.Name) == "" {
		problems = append(problems, "name is required")
	}
	if p.YearsExperience < 0 || p.YearsExperience > 60 {
		problems = append(problems, "years of experience must be between 0 and 60")
	}
	if p.MinutesPerDay < 5 || p.MinutesPerDay > 600 {
		problems = append(problems, "minutes per day must be between 5 and 600")
	}
	switch p.Goal.Kind {
	case GoalRole, GoalStack:
		if p.Goal.TemplateID == "" {
			problems = append(problems, "pick a goal")
		}
	case GoalProject:
		if strings.TrimSpace(p.Goal.Description) == "" {
			problems = append(problems, "describe the project")
		}
	default:
		problems = append(problems, "goal kind must be role, stack or project")
	}
	for _, s := range p.Skills {
		if s.Level < MinLevel || s.Level > MaxLevel {
			problems = append(problems, fmt.Sprintf("%s: level must be 1–5", s.Skill))
		}
	}
	if len(problems) > 0 {
		return &ValidationError{Problems: problems}
	}
	return nil
}

// ValidationError lists everything wrong with user input at once.
type ValidationError struct{ Problems []string }

func (e *ValidationError) Error() string {
	return "invalid profile: " + strings.Join(e.Problems, "; ")
}
