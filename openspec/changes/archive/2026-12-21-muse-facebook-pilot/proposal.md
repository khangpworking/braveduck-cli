## Why

Muse can read recruitment posts from the public KHU PHỐ FREELANCER group and retain its own delivery history. We need to test its connection without giving it access to a board or to the shared Facebook scanner.

## What Changes

- Add an optional, validation-only MCP endpoint at `/mcp/muse` with a dedicated, revocable bearer key. The server advertises one tool.
- Check a synthetic batch and an empty heartbeat over Streamable HTTP. Explicitly refuse live delivery.
- Keep all existing Facebook scans, board permissions and filters unchanged.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `hosted-mode` adds a separate validator under proposed R-HST12. Board login, board agent keys and the scanner remain governed by R-HST03, R-HST06, R-MCP07 and R-HST11.

## Impact

Only hosted mode gains a new flag. No database changes, Facebook requests, job imports, durable receipts or schedules are in scope. Live delivery requires a separate review of R-CRW11 eligibility, deduplication and retry semantics.
