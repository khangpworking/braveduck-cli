# Spec Delta

## MODIFIED Requirements

### Requirement: R-HST03 Cloudflare Access login
With `--access-team` (an HTTPS team address) and `--access-aud`, braveduck SHALL check the token Cloudflare Access signed on each board request (team keys, issuer, audience, expiry) and take the user from its email, lower-cased. A board request without a valid token MUST get 401 even from the same machine. The board's log-out link SHALL default to Access's own log-out page. The dedicated machine endpoints have separate credentials under R-HST06, R-HST11 and R-HST13. Only R-HST13 may authorize a Muse submission to the owner board without a browser session.

#### Scenario: Local request without Access
- **WHEN** someone on the computer itself requests `/` without an Access token
- **THEN** they get 401 "not logged in"

#### Scenario: Muse key outside its route
- **WHEN** a client sends only a Muse key to a board page or to the general agent endpoint
- **THEN** the request gets 401

## ADDED Requirements

### Requirement: R-HST13 Owner-only Muse Facebook delivery

The operator MAY enable live delivery explicitly at `/mcp/muse`. Validation MUST remain the default. The dedicated bearer key SHALL authorize only `submit_facebook_results` for KHU PHỐ FREELANCER (1092167969340374) on the existing owner board. Requests MUST NOT select a board, set visibility or update shared scanner health. Live delivery SHALL preserve R-CRW11, R-ADD07 and R-HST09.

#### Scenario: Safe default
- **WHEN** live mode is off or a request specifies a dry run
- **THEN** no job or delivery receipt is written and a live request with the mode off fails

#### Scenario: Group eligibility
- **WHEN** the board does not follow the group, the public check is missing, Facebook is off, or the group is paused
- **THEN** a new batch fails without a receipt or new jobs

#### Scenario: Batch boundaries
- **WHEN** a batch has over ten posts, repeated links, incorrect ordering, or a time outside the 24-hour UTC+07:00 window including the start and excluding the end
- **THEN** it fails without changes

#### Scenario: Receipt contents
- **WHEN** the server commits a batch
- **THEN** it returns the batch ID, scan completeness, validated and imported counts, and a status and seen flag per submitted link

#### Scenario: Incomplete scan
- **WHEN** the sender sets complete to false without a reason
- **THEN** the batch is rejected

#### Scenario: Mixed batch
- **WHEN** a batch contains a matching new post, an existing listing and a filtered post
- **THEN** only one job is added to the owner's board and the respective statuses are imported, duplicate and filtered
- **AND** only imported and duplicate items have mark_seen true

#### Scenario: Interrupted scan or empty heartbeat
- **WHEN** a valid incomplete scan reports a reason with zero posts
- **THEN** the receipt has committed true, complete false, imported zero and mark_seen false

#### Scenario: Response lost
- **WHEN** the same batch ID and payload are retried after a commit, including after restart
- **THEN** the original receipt is returned without new jobs
- **AND** changing that payload under the same ID fails

#### Scenario: Write failure
- **WHEN** the board fills before the last job can be added
- **THEN** the entire transaction rolls back and Muse can retry the original batch unchanged
