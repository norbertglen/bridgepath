package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func sampleRequest() ReviewRequest {
	return ReviewRequest{
		Goal:          "Go backend engineer",
		MinutesPerDay: 20,
		Known:         []KnownSkill{{Skill: "TypeScript", Level: 4}},
		Steps: []StepInput{
			{ID: "golang-l1", Skill: "Golang", Level: 1, Title: "Go syntax", Hours: 15, TransferFrom: "TypeScript", TransferFactor: 0.35},
			{ID: "golang-l2", Skill: "Golang", Level: 2, Title: "Interfaces", Hours: 15, DependsOn: []string{"golang-l1"}},
			{ID: "golang-l3", Skill: "Golang", Level: 3, Title: "Goroutines", Hours: 20, NewModel: true, DependsOn: []string{"golang-l2"}},
			{ID: "sql-l3", Skill: "SQL", Level: 3, Title: "SQL", Hours: 8, Done: true},
		},
	}
}

func TestValidateReview(t *testing.T) {
	req := sampleRequest()
	tests := []struct {
		name      string
		in        Review
		wantErr   bool
		wantSteps int
		check     func(*testing.T, Review, []string)
	}{
		{
			name:    "nothing usable",
			in:      Review{Steps: []StepAdvice{{StepID: "made-up", Verdict: VerdictLearn}}},
			wantErr: true,
		},
		{
			name: "drops unknown, finished and duplicate steps",
			in: Review{Steps: []StepAdvice{
				{StepID: "golang-l1", Verdict: VerdictFastTrack, HoursFactor: 0.4},
				{StepID: "golang-l1", Verdict: VerdictLearn, HoursFactor: 1},
				{StepID: "sql-l3", Verdict: VerdictSkip},
				{StepID: "rust-l1", Verdict: VerdictSkip},
			}},
			wantSteps: 1,
			check: func(t *testing.T, r Review, notes []string) {
				if r.Steps[0].HoursFactor != 0.4 {
					t.Errorf("factor = %v", r.Steps[0].HoursFactor)
				}
				if len(notes) != 2 {
					t.Errorf("notes = %v", notes)
				}
			},
		},
		{
			name: "clamps factors and refuses to skip deep levels",
			in: Review{Steps: []StepAdvice{
				{StepID: "golang-l1", Verdict: VerdictFastTrack, HoursFactor: 0.01},
				{StepID: "golang-l3", Verdict: VerdictSkip},
				{StepID: "golang-l2", Verdict: "maybe"},
			}},
			wantSteps: 2,
			check: func(t *testing.T, r Review, notes []string) {
				if r.Steps[0].HoursFactor != 0.15 {
					t.Errorf("factor = %v, want clamped to 0.15", r.Steps[0].HoursFactor)
				}
				if r.Steps[1].Verdict != VerdictFastTrack {
					t.Errorf("level-3 skip should become fast_track, got %s", r.Steps[1].Verdict)
				}
			},
		},
		{
			name:      "keeps only valid order ids",
			in:        Review{Order: []string{"golang-l2", "nope", "golang-l1", "golang-l2", "sql-l3"}},
			wantSteps: 0,
			check: func(t *testing.T, r Review, _ []string) {
				if strings.Join(r.Order, ",") != "golang-l2,golang-l1" {
					t.Errorf("order = %v", r.Order)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, notes, err := ValidateReview(req, tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				if !errors.Is(err, ErrUnusable) {
					t.Errorf("err = %v, want ErrUnusable", err)
				}
				return
			}
			if len(got.Steps) != tt.wantSteps {
				t.Fatalf("steps = %+v", got.Steps)
			}
			if tt.check != nil {
				tt.check(t, got, notes)
			}
		})
	}
}

func TestGuardedFallsBackOnEveryFault(t *testing.T) {
	simulatedHang = 10 * time.Millisecond
	ok := stubAdvisor{review: Review{Steps: []StepAdvice{{StepID: "golang-l1", Verdict: VerdictFastTrack, HoursFactor: 0.5}}}}
	for _, f := range []Fault{FaultTimeout, FaultError, FaultMalformed} {
		t.Run(string(f), func(t *testing.T) {
			faulty := NewFaulty(ok)
			faulty.Set(f)
			g := NewGuarded(faulty, time.Second, quiet)
			r, o := g.ReviewPath(context.Background(), sampleRequest())
			if !o.FellBack() || o.Reason == "" {
				t.Fatalf("outcome = %+v, want fallback with a reason", o)
			}
			if len(r.Steps) != 3 {
				t.Errorf("fallback should advise every open step, got %d", len(r.Steps))
			}
		})
	}
	t.Run("healthy", func(t *testing.T) {
		g := NewGuarded(NewFaulty(ok), time.Second, quiet)
		r, o := g.ReviewPath(context.Background(), sampleRequest())
		if o.FellBack() || len(r.Steps) != 1 {
			t.Fatalf("outcome = %+v, review = %+v", o, r)
		}
	})
	t.Run("disabled", func(t *testing.T) {
		g := NewGuarded(NewFaulty(nil), time.Second, quiet)
		_, o := g.ReviewPath(context.Background(), sampleRequest())
		if !o.FellBack() || !strings.Contains(o.Reason, "switched off") {
			t.Fatalf("outcome = %+v", o)
		}
	})
	t.Run("real deadline", func(t *testing.T) {
		g := NewGuarded(stubAdvisor{delay: time.Second}, 20*time.Millisecond, quiet)
		_, o := g.ReviewPath(context.Background(), sampleRequest())
		if !o.FellBack() || !strings.Contains(o.Reason, "too long") {
			t.Fatalf("outcome = %+v", o)
		}
	})
}

func TestHeuristicMapProject(t *testing.T) {
	m, err := Heuristic{}.MapProject(context.Background(), ProjectRequest{
		Description: "A chat backend in Go with Postgres, Redis and Docker, deployed on k8s",
		SkillNames:  []string{"Golang", "PostgreSQL", "Redis", "Docker", "Kubernetes", "Java"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range m.Skills {
		got = append(got, s.Skill)
	}
	for _, want := range []string{"Golang", "PostgreSQL", "Redis", "Docker", "Kubernetes"} {
		if !strings.Contains(strings.Join(got, ","), want) {
			t.Errorf("missing %s in %v", want, got)
		}
	}
	if strings.Contains(strings.Join(got, ","), "Java") {
		t.Errorf("Java was not mentioned: %v", got)
	}
}

func TestHeuristicDebateExplainsDependencies(t *testing.T) {
	d, err := Heuristic{}.Debate(context.Background(), DebateRequest{
		Message: "Why do I need the golang basics first?",
		Path: ReviewRequest{Steps: []StepInput{
			{ID: "sql-l1", Skill: "SQL", Level: 1},
			{ID: "golang-l1", Skill: "Golang", Level: 1, DependsOn: []string{"sql-l1"}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if d.Stance != StanceDisagree || !strings.Contains(d.Reply, "Golang (L1) builds on SQL (L1)") {
		t.Errorf("reply = %+v", d)
	}
}

// TestClaude checks the request Claude receives and how its answers and
// failures are handled, against a fake Messages API.
func TestClaude(t *testing.T) {
	reviewJSON, _ := json.Marshal(Review{
		Summary: "ok",
		Steps:   []StepAdvice{{StepID: "golang-l1", Verdict: VerdictSkip, Rationale: "TS covers it"}},
	})
	tests := []struct {
		name     string
		status   int
		body     string
		wantErr  error
		checkReq bool
	}{
		{name: "success", status: 200, body: message("end_turn", string(reviewJSON)), checkReq: true},
		{name: "malformed", status: 200, body: message("end_turn", `{"summary": "cut`), wantErr: ErrMalformed},
		{name: "truncated", status: 200, body: message("max_tokens", `{}`), wantErr: ErrTruncated},
		{name: "refusal", status: 200, body: `{"id":"m","type":"message","role":"assistant","model":"x","content":[],"stop_reason":"refusal","stop_details":{"type":"refusal","category":"cyber","explanation":"no"},"usage":{"input_tokens":1,"output_tokens":1}}`, wantErr: ErrRefused},
		{name: "server error", status: 500, body: `{"type":"error","error":{"type":"api_error","message":"boom"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tt.checkReq {
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					oc, _ := body["output_config"].(map[string]any)
					format, _ := oc["format"].(map[string]any)
					if body["model"] != DefaultModel || oc["effort"] != "low" || format["type"] != "json_schema" {
						t.Errorf("unexpected request: model=%v output_config=%v", body["model"], oc)
					}
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				io.WriteString(w, tt.body)
			}))
			defer srv.Close()

			c := NewClaude("", option.WithBaseURL(srv.URL), option.WithAPIKey("test-key"), option.WithMaxRetries(0))
			r, err := c.ReviewPath(context.Background(), sampleRequest())
			switch {
			case tt.status >= 400:
				if err == nil || !strings.Contains(Describe(err), "HTTP 500") {
					t.Fatalf("err = %v, describe = %q", err, Describe(err))
				}
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
			default:
				if err != nil || len(r.Steps) != 1 || r.Steps[0].Verdict != VerdictSkip {
					t.Fatalf("review = %+v, err = %v", r, err)
				}
			}
		})
	}
}

func message(stop, text string) string {
	b, _ := json.Marshal(map[string]any{
		"id": "msg_test", "type": "message", "role": "assistant", "model": DefaultModel,
		"content":     []map[string]any{{"type": "text", "text": text}},
		"stop_reason": stop,
		"usage":       map[string]int{"input_tokens": 10, "output_tokens": 10},
	})
	return string(b)
}

type stubAdvisor struct {
	review Review
	delay  time.Duration
}

func (s stubAdvisor) ReviewPath(ctx context.Context, _ ReviewRequest) (Review, error) {
	select {
	case <-ctx.Done():
		return Review{}, ctx.Err()
	case <-time.After(s.delay):
		return s.review, nil
	}
}

func (stubAdvisor) MapProject(context.Context, ProjectRequest) (ProjectMapping, error) {
	return ProjectMapping{}, errors.New("not used")
}

func (stubAdvisor) Debate(context.Context, DebateRequest) (DebateReply, error) {
	return DebateReply{}, errors.New("not used")
}
