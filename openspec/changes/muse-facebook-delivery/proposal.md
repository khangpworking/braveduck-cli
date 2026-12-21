# Proposal

## Why

Muse verified the production pilot with batch `muse-dryrun-20261218-0047`. It validated one item and saved none. Scheduled runs need a reliable way to distinguish saved posts, existing jobs, filtered posts and failed requests.

## What Changes

- Keep validation as the default. Add operator-controlled live delivery for KHU PHỐ FREELANCER on the existing owner board only.
- The owner requested UI control of Muse on 18 December 2026. Add R-HST14 for opt-in access to the owner’s Facebook groups, keyword lists and scan timing.
- Save accepted jobs and their receipt together. Return the original receipt when Muse retries an identical batch.
- Preserve all board filters, group visibility checks, limits and scanner isolation. Keep scheduling under separate owner control.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `hosted-mode` proposes a narrowly scoped R-HST03 exception and a new R-HST13 for delivery. The pilot draft R-HST12 remains the contract for validation-only mode. The pilot draft now names R-HST13 as the explicit exception.

## Impact

The CLI flag, hosted MCP handler, Facebook intake service and SQLite storage change. The dedicated key gains permission to submit posts only when live mode is enabled. No schema upgrade or general agent access is needed. The owner approved the exception and group follow on 18 December 2026.
