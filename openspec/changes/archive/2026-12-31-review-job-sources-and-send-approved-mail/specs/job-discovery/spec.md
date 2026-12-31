# Spec Delta

## ADDED Requirements

### Requirement: R-CRW14 Public recruitment images
An eligible Muse post MAY include bounded images from the same public post. The board SHALL offer an enlarged view with keyboard dismissal and access to the original post. The server MUST NOT open Facebook or follow a submitted image URL. Images MUST be isolated by board. Existing R-CRW11 eligibility and text matching, R-ADD07 deduplication and R-HST13 receipt semantics SHALL still apply.

#### Scenario: Existing deliveries
- **WHEN** an old client sends a text-only batch or retries a committed batch
- **THEN** the result remains valid and no job is duplicated

#### Scenario: Missing media
- **WHEN** no image is available or an image expires
- **THEN** the listing text and original posting link remain usable

#### Scenario: Untrusted image
- **WHEN** the sender includes an unsafe or oversized image
- **THEN** no unsafe resource is fetched or rendered and a rejected batch makes no partial changes
