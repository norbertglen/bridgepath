package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// DefaultModel is the Claude model the agent uses unless configured otherwise.
const DefaultModel = "claude-opus-5-5"

// Claude is an Advisor backed by the Claude Messages API with structured
// outputs, so every answer arrives as JSON matching a schema.
type Claude struct {
	client anthropic.Client
	model  string
	effort anthropic.OutputConfigEffort
}

// NewClaude builds a Claude advisor. Credentials are resolved by the SDK
// (ANTHROPIC_API_KEY, or a profile saved by `ant auth login`). The caller
// bounds each call with a context deadline; the SDK retries once on
// transient errors inside that deadline.
func NewClaude(model string, opts ...option.RequestOption) *Claude {
	if model == "" {
		model = DefaultModel
	}
	opts = append([]option.RequestOption{option.WithMaxRetries(1)}, opts...)
	return &Claude{
		client: anthropic.NewClient(opts...),
		model:  model,
		// Low effort keeps the demo responsive; the tasks are bounded and
		// every answer is validated, so depth matters less than latency.
		effort: anthropic.OutputConfigEffortLow,
	}
}

const systemPrompt = `You are Bridgepath's learning-path agent. You help experienced developers move into a new role, project or stack.

Your edge is skill transfer: you know which concepts carry over from the stacks a developer already knows, which ones only look familiar, and which ones need a genuinely new mental model. Be concrete and specific to the developer's actual skills; name the concept that transfers or doesn't.

Rules:
- The skill graph and the step ids you are given are the source of truth. Only use step ids and skill names from the input.
- Never invent prerequisites that contradict depends_on; a step must come after the steps it depends on.
- Estimates are in hours. hours_factor multiplies the base estimate: 0.3 means "this will take 30% of the usual time".
- Keep rationales to one or two sentences. First tasks must fit in the developer's daily minutes and be doable without setup beyond the language toolchain.
- Answer only with JSON matching the schema.`

// ReviewPath asks Claude to review the whole path.
func (c *Claude) ReviewPath(ctx context.Context, req ReviewRequest) (Review, error) {
	payload, err := json.MarshalIndent(req, "", " ")
	if err != nil {
		return Review{}, err
	}
	prompt := fmt.Sprintf(`Review this learning path.

For every step that is not done, give a verdict:
- "skip": the developer effectively knows this already from another stack (be conservative; only for foundations).
- "fast_track": most of it transfers; set hours_factor between 0.2 and 0.7.
- "new_model": little transfers; set hours_factor between 0.9 and 1.5.
- "learn": ordinary learning; hours_factor about 1.
Give each step a first_task the developer can finish in %d minutes.
Then propose an order for the not-done steps (all of their ids, each once) that respects depends_on, and explain the most important ordering choice in order_rationale.

Path:
%s`, req.MinutesPerDay, payload)
	return ask[Review](ctx, c, prompt, reviewSchema)
}

// MapProject asks Claude which skills a project needs.
func (c *Claude) MapProject(ctx context.Context, req ProjectRequest) (ProjectMapping, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return ProjectMapping{}, err
	}
	prompt := fmt.Sprintf(`A developer wants to build this project. List the 4 to 10 skills it needs and the level (1 aware, 2 basic, 3 working, 4 strong, 5 expert) needed to build it well.
Use exact names from skill_graph whenever one fits. Only use a name outside skill_graph if the project clearly needs a skill the graph lacks (for example a language).
Include skills the developer already knows if the project needs them; the service works out the gaps.

Input:
%s`, payload)
	return ask[ProjectMapping](ctx, c, prompt, projectSchema)
}

// Debate asks Claude to argue about the order of the path.
func (c *Claude) Debate(ctx context.Context, req DebateRequest) (DebateReply, error) {
	payload, err := json.MarshalIndent(req.Path, "", " ")
	if err != nil {
		return DebateReply{}, err
	}
	prompt := fmt.Sprintf(`The developer is pushing back on their learning path. Argue honestly: agree when they are right, disagree with reasons when the order protects them from a real problem. Reason about what actually transfers from the skills they know.
If you change your mind, put the full new order of the not-done steps (every id once, respecting depends_on) in proposed_order; otherwise leave proposed_order empty.
Keep the reply under 120 words.

Developer says: %q

Current path:
%s`, req.Message, payload)
	return ask[DebateReply](ctx, c, prompt, debateSchema)
}

// ask sends one structured-output request and decodes the answer into T.
func ask[T any](ctx context.Context, c *Claude, prompt string, schema map[string]any) (T, error) {
	var zero T
	msg, err := c.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     c.model,
		MaxTokens: 16000,
		System:    []anthropic.TextBlockParam{{Text: systemPrompt}},
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock(prompt)),
		},
		OutputConfig: anthropic.OutputConfigParam{
			Effort: c.effort,
			Format: anthropic.JSONOutputFormatParam{Schema: schema},
		},
	})
	if err != nil {
		return zero, err
	}
	switch msg.StopReason {
	case anthropic.StopReasonRefusal:
		return zero, fmt.Errorf("%w (%s)", ErrRefused, msg.StopDetails.Category)
	case anthropic.StopReasonMaxTokens:
		return zero, ErrTruncated
	}
	var text strings.Builder
	for _, block := range msg.Content {
		if t, ok := block.AsAny().(anthropic.TextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	var out T
	if err := json.Unmarshal([]byte(text.String()), &out); err != nil {
		return zero, fmt.Errorf("%w: %v", ErrMalformed, err)
	}
	return out, nil
}

// object builds a strict JSON schema object: every property required and
// no extra properties, as structured outputs expect.
func object(props map[string]any) map[string]any {
	required := make([]string, 0, len(props))
	for k := range props {
		required = append(required, k)
	}
	return map[string]any{
		"type":                 "object",
		"properties":           props,
		"required":             required,
		"additionalProperties": false,
	}
}

var (
	str      = map[string]any{"type": "string"}
	num      = map[string]any{"type": "number"}
	integer  = map[string]any{"type": "integer"}
	strArray = map[string]any{"type": "array", "items": str}

	reviewSchema = object(map[string]any{
		"summary": str,
		"steps": map[string]any{
			"type": "array",
			"items": object(map[string]any{
				"step_id":      str,
				"verdict":      map[string]any{"type": "string", "enum": []string{VerdictSkip, VerdictFastTrack, VerdictNewModel, VerdictLearn}},
				"hours_factor": num,
				"rationale":    str,
				"first_task":   str,
			}),
		},
		"order":           strArray,
		"order_rationale": str,
	})

	projectSchema = object(map[string]any{
		"summary": str,
		"skills": map[string]any{
			"type": "array",
			"items": object(map[string]any{
				"skill":  str,
				"level":  integer,
				"reason": str,
			}),
		},
	})

	debateSchema = object(map[string]any{
		"stance":         map[string]any{"type": "string", "enum": []string{StanceAgree, StancePartly, StanceDisagree}},
		"reply":          str,
		"proposed_order": strArray,
	})
)
