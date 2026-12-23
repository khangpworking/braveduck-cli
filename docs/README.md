# braveduck documentation

New here? Start with the [README](../README.md) — install, quick start,
rating, sessions, privacy and FAQ all live there. This page is the map of
everything else: what is for people running braveduck, and what is internal
specs and operator runbooks.

## Running braveduck (user-facing)

Day-to-day use — install, quick start, rating, sessions, privacy, FAQ — is
in the [README](../README.md). The pages below are for running it for
several people.

- [Shared server (hosted)](../deploy/hosted/README.md) — shared server
  for several people: Caddy + Authelia in front of `braveduck serve --users`,
  Docker Compose setup and an end-to-end test of the chain.
- [Shared server via Cloudflare](../deploy/cloudflare/README.md) — the
  same idea with no server to rent: Cloudflare Tunnel + Access (email code)
  from your own computer.

## How it is built (contributors)

- [../ARCHITECTURE.md](../ARCHITECTURE.md) — as-built design and diagrams
  first; the rest is the original October 2026 build plan, kept for its
  reasoning and labelled historical where it conflicts with the code.
- [../CONTRIBUTING.md](../CONTRIBUTING.md) — layout, workflow, the checks
  CI runs, and the rules that matter.
- [../openspec/specs/](../openspec/specs/) — the owner's approved behaviour
  rules, one folder per area, each rule with an ID (for example `R-RAT04`,
  Jev as the default rater; `R-RAT09`, Clef as the alternative).
- [visuals.md](visuals.md) — hero/banner and social-preview spec, diagram
  style, and the screenshot shot-list (synthetic data only).

## Internal specs (design records, not user guides)

These describe how features were designed and built; where a spec and the
code disagree, the code wins (see
[../ARCHITECTURE.md](../ARCHITECTURE.md)).

- [specs/jev-rating.md](specs/jev-rating.md) — rating with Jev, the default
  decision model, and Clef as the alternative: questions, scoring, privacy,
  keys, opt-out.
- [specs/platform-sessions.md](specs/platform-sessions.md) — log in once,
  reuse safely: session capture, encryption, storage, security model.
- [specs/mcp-server.md](specs/mcp-server.md) — design spec for
  `braveduck mcp`, the stdio MCP server over the shared core.
- [career-page-functional-spec.md](career-page-functional-spec.md) —
  inventory of what every element of the board's Career page is for, for
  redesigns that must preserve capability.

## Operator runbooks (owner/operator only)

These describe staged rollouts and gates. They do not authorize a deploy, a
schedule change, or retiring anything.

- [ai-tailor-cv-runbook.md](ai-tailor-cv-runbook.md) — enabling, validating,
  disabling and rolling back the opt-in AI Tailor CV panel.
- [facebook-discovery-runbook.md](facebook-discovery-runbook.md) — Facebook
  group discovery through Muse: contract, scan stats, rollout gates,
  rollback.

## Reference material (historical)

- [web-board-brief.md](web-board-brief.md) — original build brief for the
  web board UI. Historical: the board as built is React + TypeScript +
  Vite in `web/` (see [../ARCHITECTURE.md](../ARCHITECTURE.md)).
- [third-party-notices.md](third-party-notices.md) — third-party material
  adapted into braveduck (currently ResumeSkills guidance for AI Tailor CV),
  with its licence.
- [ui-reference-airtable.html](ui-reference-airtable.html) — static HTML
  visual reference ("Career Tracker") kept for design comparison. Not the
  braveduck palette or layout.
