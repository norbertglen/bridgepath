// Package app is Bridgepath's use-case layer. Every operation loads a
// profile, changes it, rebuilds the plan, and records how the plan moved,
// so the developer always sees the consequences of a change.
package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"bridgepath/internal/agent"
	"bridgepath/internal/catalog"
	"bridgepath/internal/planner"
	"bridgepath/internal/profile"
	"bridgepath/internal/skillgraph"
	"bridgepath/internal/store"
)

// Service implements Bridgepath's operations.
type Service struct {
	Graph   *skillgraph.Graph
	Catalog *catalog.Catalog
	planner *planner.Planner
	store   *store.Store
	agent   *agent.Guarded
	faults  *agent.Faulty
	now     func() time.Time
}

// New wires a Service.
func New(g *skillgraph.Graph, c *catalog.Catalog, st *store.Store, guarded *agent.Guarded, faults *agent.Faulty) *Service {
	return &Service{
		Graph:   g,
		Catalog: c,
		planner: planner.New(g, c),
		store:   st,
		agent:   guarded,
		faults:  faults,
		now:     time.Now,
	}
}

// View is everything the dashboard shows for one profile.
type View struct {
	Profile     *profile.Profile
	GoalTitle   string
	Gaps        planner.GapAnalysis
	Plan        planner.Plan
	Summary     planner.Summary
	Advice      *planner.Advice
	Changes     []planner.Change
	AgentEvents []store.AgentEvent
	Debates     []store.Debate
	Fault       agent.Fault
}

// ListProfiles lists stored profiles.
func (s *Service) ListProfiles(ctx context.Context) ([]store.ProfileSummary, error) {
	return s.store.ListProfiles(ctx)
}

// View builds the dashboard for a profile.
func (s *Service) View(ctx context.Context, id int64) (*View, error) {
	p, err := s.store.Profile(ctx, id)
	if err != nil {
		return nil, err
	}
	advice, err := s.store.Advice(ctx, id)
	if err != nil {
		return nil, err
	}
	progress, last, err := s.store.Progress(ctx, id)
	if err != nil {
		return nil, err
	}
	v := &View{Profile: p, Advice: advice, GoalTitle: s.planner.GoalTitle(p), Fault: s.faults.Mode()}
	v.Gaps, v.Plan = s.build(p, advice, progress)
	v.Summary = planner.Summarize(v.Plan, p.MinutesPerDay, last, s.now())
	if v.Changes, err = s.store.Changes(ctx, id, 5); err != nil {
		return nil, err
	}
	if v.AgentEvents, err = s.store.AgentEvents(ctx, id, 6); err != nil {
		return nil, err
	}
	if v.Debates, err = s.store.Debates(ctx, id, 4); err != nil {
		return nil, err
	}
	return v, nil
}

func (s *Service) build(p *profile.Profile, advice *planner.Advice, progress map[string]planner.StepProgress) (planner.GapAnalysis, planner.Plan) {
	ga := s.planner.Analyze(p)
	return ga, s.planner.BuildPath(p, ga, advice, progress)
}

// currentPlan rebuilds the plan exactly as the developer sees it now.
func (s *Service) currentPlan(ctx context.Context, p *profile.Profile) (planner.Plan, error) {
	advice, err := s.store.Advice(ctx, p.ID)
	if err != nil {
		return planner.Plan{}, err
	}
	progress, _, err := s.store.Progress(ctx, p.ID)
	if err != nil {
		return planner.Plan{}, err
	}
	_, plan := s.build(p, advice, progress)
	return plan, nil
}

// CreateProfile validates and stores a new profile. Project goals are mapped
// to skills by the agent first.
func (s *Service) CreateProfile(ctx context.Context, p *profile.Profile) error {
	if err := p.Validate(); err != nil {
		return err
	}
	var outcome *agent.Outcome
	if p.Goal.Kind == profile.GoalProject {
		o := s.mapProject(ctx, p)
		outcome = &o
	}
	if err := s.store.SaveProfile(ctx, p); err != nil {
		return err
	}
	if outcome != nil {
		if err := s.store.AddAgentEvent(ctx, p.ID, *outcome); err != nil {
			return err
		}
	}
	_, plan := s.build(p, nil, nil)
	return s.store.AddChange(ctx, p.ID, planner.Change{
		Reason:     fmt.Sprintf("Plan created: %d steps", len(plan.Steps)),
		At:         s.now(),
		HoursAfter: plan.TotalHours,
	})
}

// Update applies fn to a profile, saves it and records how the plan moved.
// If the goal changed to a new project, the agent maps it to skills again.
func (s *Service) Update(ctx context.Context, id int64, reason string, fn func(*profile.Profile) error) error {
	p, err := s.store.Profile(ctx, id)
	if err != nil {
		return err
	}
	before, err := s.currentPlan(ctx, p)
	if err != nil {
		return err
	}
	oldGoal := p.Goal
	if err := fn(p); err != nil {
		return err
	}
	if err := p.Validate(); err != nil {
		return err
	}
	if p.Goal.Kind == profile.GoalProject && p.Goal != oldGoal {
		o := s.mapProject(ctx, p)
		if err := s.store.AddAgentEvent(ctx, id, o); err != nil {
			return err
		}
	}
	if p.Goal.Kind != profile.GoalProject {
		p.ProjectSkills = nil
	}
	if err := s.store.SaveProfile(ctx, p); err != nil {
		return err
	}
	return s.recordChange(ctx, p, before, reason)
}

func (s *Service) recordChange(ctx context.Context, p *profile.Profile, before planner.Plan, reason string) error {
	after, err := s.currentPlan(ctx, p)
	if err != nil {
		return err
	}
	c := planner.Diff(before, after, reason, s.now())
	if c.Empty() {
		return nil
	}
	return s.store.AddChange(ctx, p.ID, c)
}

// SetStepStatus marks a step done, skipped or back to do.
func (s *Service) SetStepStatus(ctx context.Context, id int64, stepID string, st planner.Status) error {
	switch st {
	case planner.StatusTodo, planner.StatusDone, planner.StatusSkipped:
	default:
		return fmt.Errorf("unknown status %q", st)
	}
	return s.store.SetStepStatus(ctx, id, stepID, st)
}

// LogSession records study minutes on a step and completes the step once
// the logged time covers its estimate.
func (s *Service) LogSession(ctx context.Context, id int64, stepID string, minutes int) error {
	if minutes <= 0 || minutes > 600 {
		return fmt.Errorf("minutes must be between 1 and 600")
	}
	if err := s.store.LogMinutes(ctx, id, stepID, minutes); err != nil {
		return err
	}
	p, err := s.store.Profile(ctx, id)
	if err != nil {
		return err
	}
	plan, err := s.currentPlan(ctx, p)
	if err != nil {
		return err
	}
	for _, st := range plan.Steps {
		if st.ID == stepID && st.Status == planner.StatusTodo && st.RemainingHours() == 0 {
			return s.store.SetStepStatus(ctx, id, stepID, planner.StatusDone)
		}
	}
	return nil
}

// Review asks the agent to review the path and applies the result.
func (s *Service) Review(ctx context.Context, id int64) (agent.Outcome, error) {
	p, err := s.store.Profile(ctx, id)
	if err != nil {
		return agent.Outcome{}, err
	}
	before, err := s.currentPlan(ctx, p)
	if err != nil {
		return agent.Outcome{}, err
	}
	progress, _, err := s.store.Progress(ctx, id)
	if err != nil {
		return agent.Outcome{}, err
	}
	// The agent reviews the deterministic plan, not earlier advice.
	ga, base := s.build(p, nil, progress)
	review, outcome := s.agent.ReviewPath(ctx, s.reviewRequest(p, ga, base))

	advice := &planner.Advice{
		Source:   string(outcome.Source),
		Summary:  review.Summary,
		Steps:    make(map[string]planner.StepAdvice, len(review.Steps)),
		Order:    review.Order,
		OrderWhy: review.OrderRationale,
		At:       s.now(),
	}
	for _, a := range review.Steps {
		advice.Steps[a.StepID] = planner.StepAdvice{
			Verdict:     planner.Verdict(a.Verdict),
			HoursFactor: a.HoursFactor,
			Rationale:   a.Rationale,
			FirstTask:   a.FirstTask,
		}
	}
	if err := s.store.SaveAdvice(ctx, id, advice); err != nil {
		return outcome, err
	}
	if err := s.store.AddAgentEvent(ctx, id, outcome); err != nil {
		return outcome, err
	}
	reason := "Agent review applied"
	if outcome.FellBack() {
		reason = "Graph-based review applied (agent unavailable)"
	}
	return outcome, s.recordChange(ctx, p, before, reason)
}

// ClearAdvice drops the agent's advice and returns to the graph-only plan.
func (s *Service) ClearAdvice(ctx context.Context, id int64) error {
	p, err := s.store.Profile(ctx, id)
	if err != nil {
		return err
	}
	before, err := s.currentPlan(ctx, p)
	if err != nil {
		return err
	}
	if err := s.store.SaveAdvice(ctx, id, nil); err != nil {
		return err
	}
	return s.recordChange(ctx, p, before, "Agent advice removed")
}

// Debate sends the developer's objection to the agent and stores the reply.
func (s *Service) Debate(ctx context.Context, id int64, message string) (agent.Outcome, error) {
	message = strings.TrimSpace(message)
	if message == "" {
		return agent.Outcome{}, fmt.Errorf("say what you disagree with")
	}
	p, err := s.store.Profile(ctx, id)
	if err != nil {
		return agent.Outcome{}, err
	}
	advice, err := s.store.Advice(ctx, id)
	if err != nil {
		return agent.Outcome{}, err
	}
	progress, _, err := s.store.Progress(ctx, id)
	if err != nil {
		return agent.Outcome{}, err
	}
	ga, plan := s.build(p, advice, progress)
	reply, outcome := s.agent.Debate(ctx, agent.DebateRequest{Message: message, Path: s.reviewRequest(p, ga, plan)})
	if _, err := s.store.AddDebate(ctx, id, store.Debate{
		Message: message, Reply: reply, Source: outcome.Source, Reason: outcome.Reason,
	}); err != nil {
		return outcome, err
	}
	return outcome, s.store.AddAgentEvent(ctx, id, outcome)
}

// ApplyDebate adopts the order the agent proposed in a debate round.
func (s *Service) ApplyDebate(ctx context.Context, id, debateID int64) error {
	d, err := s.store.Debate(ctx, id, debateID)
	if err != nil {
		return err
	}
	if len(d.Reply.ProposedOrder) == 0 {
		return fmt.Errorf("that reply did not propose a new order")
	}
	p, err := s.store.Profile(ctx, id)
	if err != nil {
		return err
	}
	before, err := s.currentPlan(ctx, p)
	if err != nil {
		return err
	}
	advice, err := s.store.Advice(ctx, id)
	if err != nil {
		return err
	}
	if advice == nil {
		advice = &planner.Advice{Source: string(d.Source), Steps: map[string]planner.StepAdvice{}}
	}
	advice.Order = d.Reply.ProposedOrder
	advice.OrderWhy = d.Reply.Reply
	advice.At = s.now()
	if err := s.store.SaveAdvice(ctx, id, advice); err != nil {
		return err
	}
	if err := s.store.MarkDebateApplied(ctx, debateID); err != nil {
		return err
	}
	return s.recordChange(ctx, p, before, "Order changed after debate")
}

// DeleteProfile removes a profile.
func (s *Service) DeleteProfile(ctx context.Context, id int64) error {
	return s.store.DeleteProfile(ctx, id)
}

// SetFault switches the simulated LLM failure mode.
func (s *Service) SetFault(f agent.Fault) { s.faults.Set(f) }

// mapProject asks the agent which skills the project goal needs and stores
// them on the profile.
func (s *Service) mapProject(ctx context.Context, p *profile.Profile) agent.Outcome {
	names := make([]string, 0, s.Graph.Len())
	for _, sk := range s.Graph.All() {
		names = append(names, sk.Name)
	}
	names = append(names, s.Catalog.ExtraSkills...)
	m, outcome := s.agent.MapProject(ctx, agent.ProjectRequest{
		Description: p.Goal.Description,
		Known:       known(p),
		SkillNames:  names,
	}, s.canonical)
	p.ProjectSkills = p.ProjectSkills[:0]
	for _, sk := range m.Skills {
		p.ProjectSkills = append(p.ProjectSkills, profile.ProjectSkill{Skill: sk.Skill, Level: sk.Level, Reason: sk.Reason})
	}
	return outcome
}

func (s *Service) canonical(name string) (string, bool) {
	if sk, ok := s.Graph.ByName(name); ok {
		return sk.Name, true
	}
	for _, extra := range s.Catalog.ExtraSkills {
		if strings.EqualFold(extra, name) {
			return extra, false
		}
	}
	return strings.TrimSpace(name), false
}

func (s *Service) reviewRequest(p *profile.Profile, ga planner.GapAnalysis, plan planner.Plan) agent.ReviewRequest {
	transfer := make(map[string]*planner.Transfer, len(ga.Gaps))
	for _, g := range ga.Gaps {
		transfer[g.Skill] = g.Transfer
	}
	req := agent.ReviewRequest{
		Goal:            ga.GoalTitle,
		YearsExperience: p.YearsExperience,
		MinutesPerDay:   p.MinutesPerDay,
		Known:           known(p),
	}
	for _, st := range plan.Steps {
		in := agent.StepInput{
			ID:        st.ID,
			Skill:     st.Skill,
			Level:     st.Level,
			Title:     st.Title,
			Hours:     round1(st.BaseHours),
			DependsOn: st.DependsOn,
			NewModel:  st.NewModel,
			Done:      st.Status != planner.StatusTodo,
		}
		if t := transfer[st.Skill]; t != nil {
			in.TransferFrom, in.TransferFactor = t.From, t.Factor
		}
		req.Steps = append(req.Steps, in)
	}
	return req
}

func known(p *profile.Profile) []agent.KnownSkill {
	out := make([]agent.KnownSkill, 0, len(p.Skills))
	for _, sk := range p.Skills {
		out = append(out, agent.KnownSkill{Skill: sk.Skill, Level: sk.Level})
	}
	return out
}

func round1(f float64) float64 { return float64(int(f*10+0.5)) / 10 }
