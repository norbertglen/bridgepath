# Bridgepath: notes for coding agents

Go service that builds personal learning paths. See README.md for what it does and how to run it.

## Ground rules

- Build in Go only (the challenge's assigned stack). Prefer the standard library; the only dependencies are the Anthropic Go SDK and the pure-Go SQLite driver.
- Never commit secrets. The Claude key comes from `ANTHROPIC_API_KEY` or `ant auth login`, never from files in the repo.
- The skill graph (`skills.json`) and the curated catalog (`internal/catalog/catalog.json`) are the source of truth. LLM output is advice: it must pass the validators in `internal/agent/validate.go`, and the planner must still enforce prerequisites.
- Every agent feature needs a deterministic fallback in `internal/agent/fallback.go`, and a test that shows the fallback answering.
- Keep `internal/planner` pure: no I/O, no clock reads (pass `now` in).
- Record design decisions in `.worklog/README.md` in the same commit as the code, and add a `Decision: Dn` trailer to the commit message.

## Commands

```bash
go build ./... && go vet ./... && gofmt -l .
go test -race ./...
BRIDGEPATH_LLM=off go run ./cmd/bridgepath   # run without an LLM
```

## Idioms used here

- Small packages with concrete types; interfaces only where there are two implementations (`agent.Advisor`).
- Errors wrap with `%w`, and sentinel errors are checked with `errors.Is` / `errors.As`.
- Table-driven tests; `httptest` for the Claude client and for end-to-end HTTP tests.
- Go 1.22+ `http.ServeMux` method patterns; `slog` for logs; `signal.NotifyContext` for shutdown.
