## Design (draft, pre-approval)

Source plan: /home/pkhang/braveduck-ai-tailor-cv-plan.md (20 Dec 2026).
Base verified: 6899692c02d14c1efb52a010085b51e91183016d on
feat/muse-owner-discovery; worktree /home/pkhang/braveduck-ai-tailor,
branch feat/ai-tailor-cv.

Boundaries before owner approval of the R-DOC06 exception:
- Allowed: baseline, this proposal, contracts, synthetic fixtures, local
  deterministic diagnostics, disconnected UI prototype (static examples).
- Forbidden: wiring BraveDuck to a writing model (loopback CLIProxy still
  counts), production AI, real CV transmission, merge/push/deploy, CI.

Contract sketch (plan sections 5-6): typed preview/suggest routes behind
existing auth, Cache-Control private no-store, single-use short-lived
preview binding, evidence aliases J/C/T, strict versioned JSON schema
(20 requirements / 12 suggestions / 5 questions / 8 findings max),
unsupported-claim blocking, fake provider by default in tests.

Provider defaults subject to approval: BRAVEDUCK_CV_AI_ENABLED off unless
explicit 1; model gpt-6.1-sol; 45s deadline; 18k CV / 8k JD code points;
one active generation per board, two per server, 20 dispatched/day/board,
reset midnight Asia/Ho_Chi_Minh; no silent retries.

Rollback: BRAVEDUCK_CV_AI_ENABLED=0 and restart; accepted edits are
ordinary CV data; no migration planned.
