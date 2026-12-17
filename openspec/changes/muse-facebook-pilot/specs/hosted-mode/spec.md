## ADDED Requirements

### Requirement: R-HST12 Validate Muse Facebook batches without board access

Hosted mode MAY offer a separate Streamable HTTP endpoint at `/mcp/muse`. It MUST be disabled by default and MUST require its own bearer key, an existing owner and an active login when a users file is configured. Only the key digest may be stored. The endpoint MUST offer only `submit_facebook_results`. It MUST reject live delivery unless the operator enables R-HST13. The validator MUST NOT read or write a board, alter scanner status, schedule jobs or acknowledge delivery.

#### Scenario: Ordinary credentials

- **WHEN** a caller sends a board agent key to the enabled pilot, or the pilot key to /mcp
- **THEN** the server returns 401 and exposes no tools

#### Scenario: Synthetic post or heartbeat

- **WHEN** a caller sends a valid dry run for group 1092167969340374 with zero to ten posts ordered newest first in a 24-hour UTC+07:00 window
- **THEN** the tool returns the batch ID, scan completeness, validated count, dry_run true, imported zero and mark_seen false

#### Scenario: Invalid batch or live delivery

- **WHEN** a batch requests writes in validation-only mode, targets another group, repeats a post, supplies an invalid timestamp or fails to explain an incomplete scan
- **THEN** the tool rejects the batch and no job is saved

#### Scenario: Revocation

- **WHEN** the operator removes or replaces the digest or disables the owner in the configured login file
- **THEN** the next request with the former key gets 401
