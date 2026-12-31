# Spec Delta

## ADDED Requirements

### Requirement: R-LOC06 On-demand workplace map
The job detail SHALL offer Google Maps for a known workplace on explicit request. Only the job address or workplace coordinates MAY be used as the search query. The board MUST NOT send home coordinates, notes, or applicant information. R-LOC03 distance calculation remains unchanged.

#### Scenario: Embed configured
- **WHEN** a user opens the map with a restricted Maps Embed key configured
- **THEN** the map loads for the selected workplace and closes or resets on job change

#### Scenario: No key or blocked frame
- **WHEN** the workplace is known but the frame cannot be used
- **THEN** the user can open the same workplace in Google Maps via a safe encoded link
