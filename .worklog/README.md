# Work log

Record the decisions that shaped your solution, and why you made them. Pick real choices you had to weigh, not every small step. Judges and reviewers read this alongside your code, demo and agent files.

Keep it short: a few lines per field is enough. Don't put your name or other personal details in this file.

## Linking decisions to your git history

Every decision must be traceable in your commits. Follow these three rules:

1. **Give each decision an ID**: `D1`, `D2`, `D3`, and so on, in the order you make them.
2. **Log it when you make it.** Add the entry to this file in the same commit as the first code that carries the decision out, or in an earlier commit. Don't write the log at the end.
3. **Tag every commit that carries the decision out** with a trailer on the last line of the commit message:

   ```
   Add retry wrapper for outbound HTTP calls

   Decision: D4
   ```

   A commit that carries out more than one decision gets one trailer line per decision.

Don't squash, rebase or force-push your history, because that removes the link between this log and your code.

Check your links before you submit:

```
git log --grep="Decision: D4" --oneline
git log --oneline -- .worklog/README.md
```

The first command should list the commits for that decision. The second should show this file growing over the five days, not appearing in one commit at the end.

## About your build

| | |
|---|---|
| Stack you built in | Go 1.27 (standard library HTTP and templates, SQLite via `modernc.org/sqlite`) |
| Interface (API, CLI, UI, other) | Server-rendered web UI, plus a JSON endpoint (`GET /api/profiles/{id}`) |
| Coding agent(s) and model(s) | Claude Code (desktop app), Claude Opus 5.5 |
| LLM used in the agent feature | Claude Opus 5.5 (`claude-opus-5-5`) through the Anthropic Go SDK, structured outputs, effort `low` |
| Extensions built, if any | Debate with the agent about step order, with "apply this order"; LLM failure simulator in the UI; study sessions sized to daily minutes; missed-day handling; plan-change diffs; agent call log; JSON API |

## Decisions

### D1. Choosing Go and a deliberately lightweight architecture

- **When:** day 5
- **Area:** architecture
- **Context:** The assigned stacks were Java, Kotlin and Go, all outside my primary stack. With a days to deliver, I needed a language that would let me build a complete, maintainable service while demonstrating idiomatic engineering rather than spending the majority of the time configuring frameworks.
- **Options considered:** Kotlin with Ktor; Java with Spring Boot; Go with the standard library.
- **Choice:** I selected Go and committed to a standard-library-first architecture using `net/http`, `html/template`, `database/sql` and `log/slog`. I deliberately limited external dependencies to the Anthropic SDK and a pure-Go SQLite driver.
- **Why:** I prioritised explicit control flow, a small dependency surface, fast compilation and straightforward deployment. Go offered the best balance between delivery speed and code that could be independently reviewed. The trade-off was giving up some framework conveniences and building the UI without a frontend framework.
- **Agent's role:** I used Claude to evaluate the available language options. It recommended Go based on the delivery constraints, which aligned with my assessment. I made the final selection and directed the implementation towards the standard library. The agent also handled installing the official Go release after Homebrew proved incompatible with the macOS environment.
- **Commits:** `63fa5b7`
- **Looking back:**

### D2. Making skill transfer the foundation of the learning engine

- **When:** day 5
- **Area:** data and domain architecture
- **Context:** The existing `skills.json` graph represented hierarchical relationships through "is a kind of" links, but these were not necessarily learning prerequisites. It also lacked effort estimates, proficiency levels and some important technologies, including Rust and Elixir. Using it directly would produce misleading learning paths.
- **Options considered:** Treat graph relationships as prerequisites; allow the LLM to invent learning requirements; or introduce a curated domain catalog while preserving the original graph as the source of truth.
- **Choice:** I chose a hybrid domain model: retain the existing skill graph as the authoritative source for skill relationships, and introduce an embedded `catalog.json` for learning-specific information. The catalog defines goal templates, prerequisites, estimated hours to working proficiency, milestone descriptions and transferable knowledge between skills. It is validated against the original graph at startup.
- **Why:** I wanted the product to distinguish between knowing related technologies and actually having the prerequisites to learn a new one. Skill transfer became a core differentiator: existing knowledge should reduce the effort required to acquire related skills, without incorrectly treating every hierarchical relationship as a prerequisite. Keeping this deterministic also makes the learning engine testable and prevents the LLM from inventing domain requirements. The trade-off is that the seven curated goal templates have better coverage than arbitrary skills.
- **Agent's role:** I explored the skill-transfer concept through earlier brainstorming with another assistant. Claude helped analyse the limitations of the existing graph and translate the domain model into a catalog structure. It implemented the catalog and its startup validation against the constraints of the architecture I selected.
- **Commits:** `c0fe3aa`
- **Looking back:**

### D3. A deterministic, dependency-aware learning path with stable progress

- **When:** day 5
- **Area:** planning architecture
- **Context:** A learning path is not simply a list of technologies to study. It needs to account for prerequisites, proficiency levels, available learning time and changes to a developer's goals or existing knowledge. Crucially, rebuilding a plan must not erase completed work.
- **Options considered:** One step per skill; free-form learning steps generated by the LLM; or stable steps representing individual proficiency levels within each skill.
- **Choice:** I adopted a model where each learning step represents one proficiency level of one skill, identified by a stable ID such as `golang-l3`. I chose a prioritised topological sort over skill prerequisites to determine the execution order. The prioritisation favours core skills directly related to the target goal, allowing them to advance ahead of peripheral skills. Agent recommendations can influence priority but cannot override dependency constraints.
- **Why:** This separates the correctness of the learning sequence from the flexibility of prioritisation. A developer cannot be asked to learn an advanced concept before its prerequisites, regardless of what the LLM recommends. Stable identifiers also allow progress to survive plan regeneration. Using proficiency levels gives the system meaningful milestones rather than treating a skill as something a developer either knows or does not know.
- **Agent's role:** Claude helped explore the ordering algorithm and implemented the planner. Its initial breadth-first ordering surfaced a usability problem: core Go concepts such as goroutines appeared after peripheral Kubernetes milestones. I used the resulting behaviour to refine the prioritisation requirement, and the agent adjusted the implementation while preserving prerequisite constraints.
- **Commits:** `f2445d9`
- **Looking back:**

### D4. Designing the learning experience around real daily availability

- **When:** day 5
- **Area:** product and interface architecture
- **Context:** The brief was about producing a learning path that developers could actually follow alongside their existing responsibilities. A conventional checklist would show what needs to be learned, but would not answer what someone should do with the 20 minutes they have before a meeting, or how a missed day affects their target.
- **Options considered:** A conventional completed/not-completed checklist; or a time-aware learning experience that breaks milestones into manageable sessions and adapts projected completion dates.
- **Choice:** I chose a time-aware learning workflow. The Today view identifies the next learning step, calculates a session based on the developer's available daily minutes and tracks progress towards the estimated effort for that milestone. Completing the estimated effort marks the step as finished. Missed days adjust the projected completion date without resetting progress. Changes to a learning plan record added, removed and reordered steps, alongside estimated hours before and after the change.
- **Why:** I wanted the product to move beyond generating a theoretically correct curriculum towards helping someone consistently execute it. The system should accommodate real working schedules, preserve accumulated progress and make the consequences of changing a learning goal transparent.
- **Agent's role:** Claude helped translate these product requirements into the session-sizing, missed-day and plan-diff implementation. I retained the product direction and the requirement that the learning experience account for actual developer availability rather than simply presenting a static curriculum.
- **Commits:** `a090ca6`, `a1f0115`
- **Looking back:**

### D5. Keeping the LLM advisory, with deterministic execution and recovery

- **When:** day 5
- **Area:** AI architecture and reliability
- **Context:** The AI component needed to provide genuine value beyond a conversational interface. At the same time, I did not want the application's core functionality to depend on an external LLM being available or returning valid output.
- **Options considered:** A chat interface alongside a conventional learning plan; an LLM responsible for generating the entire plan; or an LLM that advises a deterministic planning engine through validated structured outputs.
- **Choice:** I selected the third approach. The agent has three responsibilities:
  1. Review a proposed learning path and recommend skipping, fast-tracking or changing the learning approach for individual steps, including effort adjustments and practical first tasks.
  2. Interpret a developer's free-text project goal and map it to relevant skills.
  3. Collaborate with the developer to evaluate and debate alternative learning-path orderings.

  Every LLM operation runs through `agent.Guarded`, with deadlines, structured-output validation and a deterministic `agent.Heuristic` fallback. Invalid skill IDs are discarded, effort factors are bounded, skipping is restricted to foundation levels, and the planner repairs recommendations that violate prerequisites.
- **Why:** I deliberately separated probabilistic reasoning from deterministic execution. The LLM contributes context, interpretation and recommendations; the planning engine remains responsible for correctness and consistency. This means the application remains usable when the API fails, and an LLM response cannot arbitrarily corrupt a developer's progress or learning sequence. The trade-off is that the agent operates within defined boundaries rather than having unrestricted control over the plan.
- **Agent's role:** Claude implemented the Anthropic SDK integration, structured-output handling, typed errors and validation plumbing. It also built tests against a fake Messages API covering successful responses, malformed JSON, truncation, refusals and HTTP 500 errors. I retained the architectural boundary between the AI advisor and the deterministic planning engine.
- **Commits:** `11d3c5c`, `a1f0115`
- **Looking back:**

### D6. Making AI failure behaviour demonstrable, not theoretical

- **When:** day 5
- **Area:** reliability and testing
- **Context:** A resilient AI integration should demonstrate what happens when the underlying model is unavailable, returns malformed data or exceeds its deadline. Merely describing fallback behaviour would not be sufficient for a meaningful demonstration.
- **Options considered:** An environment-variable-only failure switch; or a runtime-configurable failure simulator integrated into the advisor architecture.
- **Choice:** I chose a decorator-based approach. `agent.Faulty` wraps the Claude advisor and allows the application to simulate timeouts, HTTP 503 responses and malformed JSON. A UI control on each profile makes these scenarios accessible during the demonstration. The same decorator is reusable in automated tests.
- **Why:** I wanted to demonstrate the actual reliability mechanisms rather than show a disconnected mock error screen. The simulator exercises the same guard and fallback path used in normal operation. The trade-off is that the control is intended for demonstration and would need to be restricted behind an administrative or testing flag in production.
- **Agent's role:** Claude suggested the decorator implementation and built the failure scenarios. I selected the approach because it aligned with the system's reliability requirements and made the fallback architecture observable.
- **Commits:** `11d3c5c`, `a1f0115`
- **Looking back:**

### D7. SQLite persistence and recomputation as the source of truth

- **When:** day 5
- **Area:** data architecture
- **Context:** The application needed to retain developer profiles, existing skills, completed learning sessions, agent recommendations and the history of changes to learning plans. I also wanted a self-contained application that could be run without provisioning external infrastructure.
- **Options considered:** JSON-file persistence; PostgreSQL running in Docker; SQLite.
- **Choice:** I selected SQLite through `database/sql`, using the pure-Go `modernc.org/sqlite` driver. The database schema is embedded and applied at startup. Rather than persisting generated learning plans as authoritative records, the application recomputes them from the developer's profile, progress and current agent recommendations. Only changes between successive plans are persisted.
- **Why:** This gives the application a single source of truth and avoids inconsistencies between stored plans and changing developer profiles. It also keeps setup simple: the application runs with `go run` without requiring a separate database server or C compiler. The trade-off is that the initial implementation uses embedded schema creation rather than a dedicated migration framework.
- **Agent's role:** Claude recommended SQLite and the recomputation approach. I selected this persistence model based on the application's deployment constraints and the requirement to preserve progress independently of generated plan ordering. The agent implemented the schema and persistence layer.
- **Commits:** `9fa76ad`
- **Looking back:**

## Anything else

- The Claude path was tested against a fake Messages API, not the live API, because no credentials were available while building. The live call uses the same request the tests check.
- The catalog has curated data for the seven goal templates. Other skills get default estimates and generic milestone titles.
- Next: an LLM coach that re-plans around a target date; editing the catalog in the UI; login and multiple users.
