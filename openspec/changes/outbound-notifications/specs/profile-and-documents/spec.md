# Spec Delta

## MODIFIED Requirements

### Requirement: R-DOC05 Application email drafts
braveduck MUST never send an application email to an employer. A draft SHALL have an optional recipient (the job's contact email when none is given; when present it MUST be a valid address), a subject of 1–300 characters and a body of 20–20,000 characters, and is stored ready to review. When the user says they sent it from their own mail app, the draft SHALL be marked sent and a Saved or Waiting job moved to Applied; rejecting a draft discards it.

#### Scenario: Mark as sent
- **WHEN** the user runs `braveduck draft 12 --sent` for a Saved job with a draft
- **THEN** the draft is marked sent and job 12 moves to Applied

#### Scenario: Bad recipient
- **WHEN** a draft's recipient is "hr at example"
- **THEN** it is refused as not an email address
