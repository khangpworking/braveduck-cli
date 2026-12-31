# Spec Delta

## ADDED Requirements

### Requirement: R-LOC06 On-demand workplace map
The job detail SHALL offer Google Maps for a known workplace on explicit request. Only the job address or workplace coordinates MAY be used as the search query. The board MUST NOT send home coordinates, notes, or applicant information. R-LOC03 distance calculation remains unchanged.

The board SHALL offer a safely encoded workplace search link without a referrer. An embedded map that discloses the origin MUST remain disabled while R-WEB03 prohibits that disclosure.

#### Scenario: Open the workplace
- **WHEN** the user chooses Google Maps for a known workplace without an enabled embed
- **THEN** a new tab opens the workplace search without a referrer

#### Scenario: No workplace
- **WHEN** the listing has no workplace address or coordinates
- **THEN** the board does not substitute the user's home location
