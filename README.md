# Bridgepath

**Learn less. Transfer more. Build sooner.**

Bridgepath takes a developer's current skills and a goal (a role, a project or a new stack) and returns a personal learning path they can work through 20 minutes at a time. Its edge is **skill transfer**: it works out what you already know from another stack, what you can fast-track or skip, and what is a genuinely new mental model.

- **Stack:** Go 1.27 (standard library `net/http` + `html/template`, SQLite via the pure-Go `modernc.org/sqlite` driver)
- **Interface:** server-rendered web UI, plus a JSON endpoint
- **Agent:** Claude (`claude-opus-5-5`) through the official Anthropic Go SDK, with structured outputs and a deterministic fallback

The challenge brief is in [docs/CHALLENGE.md](docs/CHALLENGE.md), and the decision log is in [.worklog/README.md](.worklog/README.md).

## Run it locally

You need Go 1.27 or newer.

```bash
go run ./cmd/bridgepath
```

Then open <http://127.0.0.1:8080> and click **Create demo profile**.

The agent uses Claude when credentials are available: `ANTHROPIC_API_KEY` in the environment or in a local `.env` file (git-ignored; shell variables win), or a profile saved by `ant auth login`. Without credentials, or with `BRIDGEPATH_LLM=off`, everything still works and the graph-based fallback answers instead. Never commit a key; `.env` files are git-ignored.

```bash
echo 'ANTHROPIC_API_KEY=...' > .env   # optional, or export it in your shell
go run ./cmd/bridgepath -addr 127.0.0.1:8080 -db bridgepath.db
```

| Flag | Environment variable | Default |
|---|---|---|
| `-addr` | `BRIDGEPATH_ADDR` | `127.0.0.1:8080` |
| `-db` | `BRIDGEPATH_DB` | `bridgepath.db` |
| `-skills` | `BRIDGEPATH_SKILLS` | `skills.json` |
| `-model` | `BRIDGEPATH_MODEL` | `claude-opus-5-5` |
| `-llm-timeout` | `BRIDGEPATH_LLM_TIMEOUT` | `60s` |
| | `BRIDGEPATH_LLM=off` | LLM on |

Run the tests:

```bash
go test -race ./...
```

## The five core capabilities

| Capability | Where | How it works |
|---|---|---|
| **Skill profile** | Skill profile section | Skills with a level from 1 (aware) to 5 (expert) and years of use, overall experience, daily study minutes, and a goal: a role or stack template, or a free-text project. Stored in SQLite. |
| **Gap analysis** | Gap analysis section | The goal's required skills minus what you have, using `skills.json`. Knowing a child skill counts towards its parent (PostgreSQL 4 implies SQL 3). You can remove required skills or add any skill, including ones not in the graph (like Rust). |
| **Learning path** | Learning path section | One step per level of each missing skill, with an hour estimate, ordered so prerequisites come first and core goal skills advance fastest. Transfer credit from skills you know lowers the estimates, except for "new mental model" steps such as goroutines. |
| **Progress check** | Progress check and "What changed" | Shows what's done, the next step, today's session sized to your daily minutes, and the finish date. Logged sessions complete a step once its estimate is covered. A missed day only moves the finish date. Every change to the profile, gaps or order is recorded as a diff (added, removed and moved steps, hours before and after), and finished steps are kept by stable step ids. |
| **Agent feature** | Agent section | Claude reviews the path step by step (skip, fast-track or new mental model, with an hours factor and a first task that fits your daily minutes), re-orders it, maps free-text project goals to skills, and **argues with you about the order**. If it proposes a new order, you can apply it. |

## How the agent is kept honest

- **The skill graph is the source of truth.** The deterministic planner builds the path; the agent only adjusts it through validated advice. Unknown step ids are dropped, hours factors are clamped per verdict, only foundation levels can be skipped, and an order that breaks a prerequisite is repaired, with a note explaining why.
- **Every call has a deterministic fallback.** `agent.Guarded` runs each call with a deadline, validates the answer, and falls back to `agent.Heuristic` on any failure: timeout, API error, rate limit, bad credentials, refusal, truncated output, malformed JSON, or an answer that doesn't match the path. The UI says which one answered and why, and an agent call log keeps the history.
- **Failures can be simulated on demand.** The "Simulate LLM failure" switch at the top of a profile makes the next calls time out, error or return malformed JSON, so the fallback can be shown live.

## Layout

```
cmd/bridgepath      main: flags, wiring, graceful shutdown
internal/skillgraph skills.json loading and lookups
internal/catalog    curated goals, prerequisites, estimates, milestones, transfers (embedded JSON)
internal/profile    the skill profile model
internal/planner    gap analysis, path building, progress summary, plan diffs (pure, deterministic)
internal/agent      Advisor interface, Claude client, heuristic fallback, validation, fault injection
internal/store      SQLite persistence
internal/app        use cases: load, change, rebuild, record what changed
internal/web        HTTP handlers, templates, JSON API
```

## JSON API

`GET /api/profiles/{id}` returns the full view for a profile: profile, gaps, path, progress summary, changes, agent advice and agent events.
