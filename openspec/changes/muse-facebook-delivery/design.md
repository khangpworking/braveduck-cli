# Design

## Context

See proposal.md for the confirmed pilot. The owner has Facebook enabled and search terms. The owner approved R-HST03, R-HST13, the group follow and deployment on 18 December 2026. The watcher independently confirmed the group ID, name and public status. The scanner currently returns only an added count, so an interrupted delivery cannot safely infer individual outcomes.

## Goals / Non-Goals

The owner must be able to disable writes without changing the URL or board schema. Other boards, the browser login, scanner health and the general MCP endpoint remain independent. This change does not start a recurring task, fetch Facebook pages, or certify Muse's recruitment classifications.

## Decisions

- Bind the service to the configured owner at startup with an explicit `--muse-live` flag. The scanner's normal fan-out would affect all followers.
- Keep the existing schema. Check the whole request before processing. Use the existing link normalizer and board filters. Preserve original text on saved jobs and reject oversized input before truncation.
- Record a payload digest, receipt, time and scan reason under a dedicated board settings key per live batch. A separate file would make it possible to save jobs and lose the receipt. Running the optional lead check before the SQLite transaction avoids holding a write lock across a network request. Recheck the group, source, filters and duplicate decisions inside the transaction.
- Commit the batch as a unit. A partial write would need a second delivery protocol. An incomplete scan can still have a fully committed batch. A heartbeat records no seen items.
- Muse must require a matching batch ID and committed=true. Use the individual results in mixed batches. Normalize permalink aliases before updating seen state. A filtered item stays eligible for a later search and does not need an immediate retry. Retry unknown outcomes with the same ID and unchanged envelope.

## Risks / Trade-offs

- A leaked credential can submit invented text. Keep the single-group boundary, board cap, digest revocation and independent public check.
- Receipts grow with successful batch count. Keep them small and monitor size. Deleting them would remove the replay guarantee.
- A failing watcher can leave verification pending. Block delivery until the owner board records the group as public.
- A timed-out lead check may incur a model call before a rollback. The transaction covers jobs and receipts only.
- R-HST12 describes the default mode. Only the explicit live flag activates R-HST13.

## Migration Plan

1. Obtain approval for the rule exception, owner group follow and live deployment. Check that the group has no existing alias. Follow it through BraveDuck and wait for scanner verification.
2. Back up the service configuration, executable and board data. Deploy with scheduling off. Confirm Muse can process individual results before sending the first real batch.
3. Replay the same batch, verify one receipt and unchanged job count, then request scheduling approval. Keep the watcher active.
4. For rollback, remove the live flag and restart. The prior pilot binary can read this unchanged schema. Keep committed jobs and receipts. Revoke the digest if access must stop immediately.

## UI configuration

The operator can add `--muse-config` to the live service. Removing that flag restores the single-group contract. Use Settings → Job sources → Facebook to select the Muse interval. The existing source switch controls all Facebook intake. The interval controls Muse and has no effect on the independent watcher’s clock. Owner-only configuration uses the existing Facebook schedule row. Missing means six hours. Explicit zero disables scans and new delivery.

The external client polls for configuration, including while disabled. It must keep that check separate from actual Facebook scans. Use the smallest supported polling period that meets the desired cadence, ideally five minutes. Muse must read the configuration before scanning and skip the run on any lookup error. Each group's last accepted window end advances atomically with its receipt. A two-minute early allowance covers the observed wake times. Delayed retries cannot move the cursor backwards. The original group's legacy receipts provide its initial schedule.

Only independently verified, active public groups appear. The watcher account list remains an independent restriction. An unlisted group needs watcher approval before it can become a target. Treat group names, search terms and post text as untrusted data. Use a globally unique batch ID per group and delivery. Preserve per-item seen semantics and leave authoritative filtering to BraveDuck.
