# Tasks

- [x] Verify base release and create isolated worktree/branch
- [x] Draft OpenSpec change ai-tailor-cv (proposal/design/tasks/spec delta)
- [x] Contracts + synthetic fixtures + local diagnostics (no model wiring)
- [x] Disconnected UI prototype review state with static examples
- [x] Owner-review repair: 9 regression cases (strict decode, mandatory
      fields, quantity/unit claims, JD-only skill, master job refs,
      finding category enum) plus escaped/sibling keys, empty-vs-missing
      arrays, source-binding transfer block, Vietnamese controls
- [x] Typed preview/suggest inputs, scope and source bindings with tests
- [x] Document-aware diagnostics (visibility, title/summary sections)
      and local PDF-text checks for classic/compact/columns
- [x] Rendered disconnected review component with EN/VI, keyboard and
      375px stacking tests (static fixture, not wired into the editor)
- [x] OWNER DECISION: narrow R-DOC06 exception APPROVED by owner Khang
      on 2026-12-20, exactly as drafted (see proposal.md). That
      decision covered the rule only. See the rollout entry below.
- [x] 6de1a7d review repair: 6 findings fixed before model wiring
      (review-bound selection, money claim, unbound evidence,
      requirement grounding, master job_refs, bullet target);
      check.sh + check-ui.sh PASS, permanent regressions added
- [x] Provider adapter (CLIProxy, gpt-6.1-sol allowlist), quotas,
      routes, editor integration, runbook/attribution, rollback
      rehearsal (synthetic tests only, feature off by default)
- [x] T01-T15 acceptance with fake provider + real browser/PDF tests
- [x] Synthetic provider smoke against live CLIProxy: PASS 10/10 on
      e57691d (cvassist-prompt-2, gpt-6.1-sol; eight confirmed API
      calls, one direct adapter empty-evidence probe, one key-unset
      fallback; fictional data only). HTTP smoke is distinct from the
      full browser cancellation/language and service freshness race
      regressions added after the e57691d owner review.
- [x] 1d1dc4d review repair: apply-time freshness check routes
      (POST /api/jobs/{id}/cv/ai/check, /api/cv/master/ai/check;
      409 requires fresh review, no model call/write/budget charge,
      32-result metadata ring) and metadata-only pending previews
      (rebuild + items-fingerprint match on Send); reproduced both
      findings before the fix, full verification PASS with fake
      provider (web 124 tests, go vet/test, race service+api,
      check-service/check/check-after/check-metadata, openspec
      strict).
- [x] Repeated the synthetic CLIProxy smoke on 47bbd16. All ten cases
      passed, including eight Apply checks without a second charge.
- [x] The owner authorized the hosted pilot on 2026-12-20. Guest requests
      were denied on isolated boards. PR #158 landed on 2026-12-21
      after all five checks passed. The deployed build remained 47bbd16.
