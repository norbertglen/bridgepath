// Package agent is the LLM side of Bridgepath. The agent does three jobs:
//
//   - ReviewPath: decides, step by step, what the developer can skip or
//     fast-track because of what they already know, what is a genuinely new
//     mental model, re-orders the path, and gives a 20-minute first task.
//   - MapProject: turns a free-text project goal into required skills.
//   - Debate: argues with the developer about the order of the steps.
//
// The skill graph stays the source of truth. Every answer is validated
// against the request before it is used, and every call has a deterministic
// fallback, so the service works the same way when the LLM is slow, down,
// refuses, or returns something unusable.
package agent

import (
	"context"
	"errors"
)

// Source says who produced an answer.
type Source string

const (
	SourceClaude   Source = "claude"
	SourceFallback Source = "fallback"
)

// Verdicts the agent may give a step.
const (
	VerdictLearn     = "learn"
	VerdictFastTrack = "fast_track"
	VerdictNewModel  = "new_model"
	VerdictSkip      = "skip"
)

// KnownSkill is something the developer already knows.
type KnownSkill struct {
	Skill string `json:"skill"`
	Level int    `json:"level"`
}

// StepInput is one step of the deterministic plan, as the agent sees it.
type StepInput struct {
	ID             string   `json:"id"`
	Skill          string   `json:"skill"`
	Level          int      `json:"level"`
	Title          string   `json:"title"`
	Hours          float64  `json:"estimated_hours"`
	DependsOn      []string `json:"depends_on"`
	NewModel       bool     `json:"new_mental_model"`
	TransferFrom   string   `json:"transfer_from,omitempty"`
	TransferFactor float64  `json:"transfer_factor,omitempty"`
	Done           bool     `json:"done"`
}

// ReviewRequest asks the agent to review a learning path.
type ReviewRequest struct {
	Goal            string       `json:"goal"`
	YearsExperience int          `json:"years_experience"`
	MinutesPerDay   int          `json:"minutes_per_day"`
	Known           []KnownSkill `json:"known_skills"`
	Steps           []StepInput  `json:"steps"`
}

// StepAdvice is the agent's view of one step.
type StepAdvice struct {
	StepID      string  `json:"step_id"`
	Verdict     string  `json:"verdict"`
	HoursFactor float64 `json:"hours_factor"`
	Rationale   string  `json:"rationale"`
	FirstTask   string  `json:"first_task"`
}

// Review is the agent's answer to a ReviewRequest.
type Review struct {
	Summary        string       `json:"summary"`
	Steps          []StepAdvice `json:"steps"`
	Order          []string     `json:"order"`
	OrderRationale string       `json:"order_rationale"`
}

// ProjectRequest asks which skills a project needs.
type ProjectRequest struct {
	Description string       `json:"description"`
	Known       []KnownSkill `json:"known_skills"`
	SkillNames  []string     `json:"skill_graph"`
}

// ProjectSkill is a skill a project needs.
type ProjectSkill struct {
	Skill  string `json:"skill"`
	Level  int    `json:"level"`
	Reason string `json:"reason"`
}

// ProjectMapping is the answer to a ProjectRequest.
type ProjectMapping struct {
	Summary string         `json:"summary"`
	Skills  []ProjectSkill `json:"skills"`
}

// DebateRequest is the developer pushing back on the path.
type DebateRequest struct {
	Message string        `json:"message"`
	Path    ReviewRequest `json:"path"`
}

// Debate stances.
const (
	StanceAgree    = "agree"
	StancePartly   = "partly_agree"
	StanceDisagree = "disagree"
)

// DebateReply is the agent's argument, with an optional new order.
type DebateReply struct {
	Stance        string   `json:"stance"`
	Reply         string   `json:"reply"`
	ProposedOrder []string `json:"proposed_order"`
}

// Advisor is anything that can do the agent's three jobs.
type Advisor interface {
	ReviewPath(ctx context.Context, req ReviewRequest) (Review, error)
	MapProject(ctx context.Context, req ProjectRequest) (ProjectMapping, error)
	Debate(ctx context.Context, req DebateRequest) (DebateReply, error)
}

// Errors an advisor can return besides transport and API errors.
var (
	ErrDisabled  = errors.New("LLM disabled")
	ErrRefused   = errors.New("model declined the request")
	ErrTruncated = errors.New("model response was cut off")
	ErrMalformed = errors.New("model response was not valid JSON")
	ErrUnusable  = errors.New("model response failed validation")
)
