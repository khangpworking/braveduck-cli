## Design (draft; R-DOC06 exception approved 2026-12-20)

Source plan: /home/pkhang/braveduck-ai-tailor-cv-plan.md (20 Dec 2026).
Base verified: 6899692c02d14c1efb52a010085b51e91183016d on
feat/muse-owner-discovery; worktree /home/pkhang/braveduck-ai-tailor,
branch feat/ai-tailor-cv.

Owner Khang approved the narrow R-DOC06 exception as drafted on
2026-12-20 (see proposal.md). Boundaries now:
- Allowed: wiring BraveDuck to the explicitly configured provider behind
  the off-by-default switch, owner-only hosted pilot, explicit data
  review before every send, synthetic data in tests/smoke.
- Still forbidden without a separate owner decision: enabling production
  AI, transmitting a real CV for testing, merge/push/deploy, CI,
  background generation, email writing/sending, application submission.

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
