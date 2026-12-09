package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync/atomic"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// Outcome tells the caller, and through it the developer, where an answer
// came from and why.
type Outcome struct {
	Op       string
	Source   Source
	Reason   string
	Notes    []string
	Duration time.Duration
}

// FellBack reports whether the deterministic fallback produced the answer.
func (o Outcome) FellBack() bool { return o.Source == SourceFallback }

// Guarded runs every call against the primary advisor with a deadline,
// validates the answer, and falls back to a deterministic advisor on any
// failure. Callers always get a usable answer and an Outcome.
type Guarded struct {
	primary  Advisor
	fallback Advisor
	timeout  time.Duration
	log      *slog.Logger
}

// NewGuarded wraps primary. A nil primary means the LLM is disabled.
func NewGuarded(primary Advisor, timeout time.Duration, log *slog.Logger) *Guarded {
	return &Guarded{primary: primary, fallback: Heuristic{}, timeout: timeout, log: log}
}

// ReviewPath reviews a path.
func (g *Guarded) ReviewPath(ctx context.Context, req ReviewRequest) (Review, Outcome) {
	return guard(ctx, g, "review", req,
		Advisor.ReviewPath,
		func(r Review) (Review, []string, error) { return ValidateReview(req, r) })
}

// MapProject maps a project goal to skills. canonical resolves skill names.
func (g *Guarded) MapProject(ctx context.Context, req ProjectRequest, canonical func(string) (string, bool)) (ProjectMapping, Outcome) {
	return guard(ctx, g, "map-project", req,
		Advisor.MapProject,
		func(m ProjectMapping) (ProjectMapping, []string, error) { return ValidateProject(m, canonical) })
}

// Debate argues about the path.
func (g *Guarded) Debate(ctx context.Context, req DebateRequest) (DebateReply, Outcome) {
	return guard(ctx, g, "debate", req,
		Advisor.Debate,
		func(d DebateReply) (DebateReply, []string, error) { return ValidateDebate(req, d) })
}

// guard is the shared try-validate-fall-back sequence.
func guard[Req, Res any](
	ctx context.Context,
	g *Guarded,
	op string,
	req Req,
	call func(Advisor, context.Context, Req) (Res, error),
	validate func(Res) (Res, []string, error),
) (Res, Outcome) {
	start := time.Now()
	out := Outcome{Op: op, Source: SourceClaude}

	err := ErrDisabled
	if g.primary != nil {
		cctx, cancel := context.WithTimeout(ctx, g.timeout)
		var res Res
		res, err = call(g.primary, cctx, req)
		cancel()
		if err == nil {
			var valid Res
			valid, out.Notes, err = validate(res)
			if err == nil {
				out.Duration = time.Since(start)
				g.log.Info("agent call", "op", op, "source", out.Source, "duration", out.Duration, "notes", len(out.Notes))
				return valid, out
			}
		}
	}

	out.Source = SourceFallback
	out.Reason = Describe(err)
	res, ferr := call(g.fallback, ctx, req)
	if ferr == nil {
		var notes []string
		res, notes, ferr = validate(res)
		out.Notes = append(out.Notes, notes...)
	}
	if ferr != nil {
		// The fallback is deterministic; if it fails the input is empty.
		out.Reason += "; fallback had nothing to add: " + ferr.Error()
	}
	out.Duration = time.Since(start)
	g.log.Warn("agent fell back", "op", op, "reason", out.Reason, "error", err, "duration", out.Duration)
	return res, out
}

// Describe turns an advisor error into a sentence for the developer.
func Describe(err error) string {
	var apiErr *anthropic.Error
	var netErr net.Error
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrDisabled):
		return "The LLM is switched off, so the graph-based planner answered."
	case errors.Is(err, context.DeadlineExceeded):
		return "The LLM took too long to answer, so the graph-based planner answered."
	case errors.Is(err, context.Canceled):
		return "The request was cancelled."
	case errors.Is(err, ErrRefused):
		return "The LLM declined the request, so the graph-based planner answered."
	case errors.Is(err, ErrTruncated):
		return "The LLM's answer was cut off, so the graph-based planner answered."
	case errors.Is(err, ErrMalformed):
		return "The LLM returned something that was not valid JSON, so the graph-based planner answered."
	case errors.Is(err, ErrUnusable):
		return "The LLM's answer did not match your path, so the graph-based planner answered."
	case isNoCredentials(err):
		return "No Claude credentials found (set ANTHROPIC_API_KEY in the environment or .env, or run `ant auth login`), so the graph-based planner answered."
	case errors.As(err, &apiErr):
		switch {
		case apiErr.StatusCode == 401 || apiErr.StatusCode == 403:
			return "The LLM rejected our credentials (check ANTHROPIC_API_KEY or `ant auth login`), so the graph-based planner answered."
		case apiErr.StatusCode == 429:
			return "The LLM is rate-limiting us, so the graph-based planner answered."
		case apiErr.StatusCode >= 500:
			return fmt.Sprintf("The LLM service had an error (HTTP %d), so the graph-based planner answered.", apiErr.StatusCode)
		default:
			return fmt.Sprintf("The LLM rejected the request (HTTP %d), so the graph-based planner answered.", apiErr.StatusCode)
		}
	case errors.As(err, &netErr):
		return "The LLM could not be reached, so the graph-based planner answered."
	default:
		return "The LLM call failed (" + err.Error() + "), so the graph-based planner answered."
	}
}

// isNoCredentials reports whether the SDK found no credentials. The SDK's
// sentinel for this lives in an internal package, so match its message.
func isNoCredentials(err error) bool {
	return strings.Contains(err.Error(), "no Anthropic credentials found")
}

// Fault is a failure mode the Faulty advisor can simulate.
type Fault string

const (
	FaultNone      Fault = ""
	FaultTimeout   Fault = "timeout"
	FaultError     Fault = "error"
	FaultMalformed Fault = "malformed"
)

// simulatedHang is how long FaultTimeout hangs before giving up.
var simulatedHang = 2 * time.Second

// Faults lists the modes the UI offers.
var Faults = []Fault{FaultNone, FaultTimeout, FaultError, FaultMalformed}

// Faulty wraps an Advisor and can make it fail on demand, so the failure
// paths can be shown and tested without breaking the network.
type Faulty struct {
	next Advisor
	mode atomic.Value // Fault
}

// NewFaulty wraps next. A nil next behaves like a disabled LLM.
func NewFaulty(next Advisor) *Faulty {
	f := &Faulty{next: next}
	f.mode.Store(FaultNone)
	return f
}

// Set switches the simulated failure mode.
func (f *Faulty) Set(m Fault) { f.mode.Store(m) }

// Mode returns the current failure mode.
func (f *Faulty) Mode() Fault { return f.mode.Load().(Fault) }

func (f *Faulty) inject(ctx context.Context) error {
	switch f.Mode() {
	case FaultTimeout:
		// Hang briefly, then report a deadline, so a demo does not have to
		// sit through the full production timeout.
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(simulatedHang):
			return fmt.Errorf("simulated hang: %w", context.DeadlineExceeded)
		}
	case FaultError:
		return errors.New("simulated outage: 503 service unavailable")
	case FaultMalformed:
		return fmt.Errorf("%w: simulated: unexpected end of JSON input", ErrMalformed)
	}
	if f.next == nil {
		return ErrDisabled
	}
	return nil
}

func (f *Faulty) ReviewPath(ctx context.Context, req ReviewRequest) (Review, error) {
	if err := f.inject(ctx); err != nil {
		return Review{}, err
	}
	return f.next.ReviewPath(ctx, req)
}

func (f *Faulty) MapProject(ctx context.Context, req ProjectRequest) (ProjectMapping, error) {
	if err := f.inject(ctx); err != nil {
		return ProjectMapping{}, err
	}
	return f.next.MapProject(ctx, req)
}

func (f *Faulty) Debate(ctx context.Context, req DebateRequest) (DebateReply, error) {
	if err := f.inject(ctx); err != nil {
		return DebateReply{}, err
	}
	return f.next.Debate(ctx, req)
}
