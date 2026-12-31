# Spec Delta

## MODIFIED Requirements

### Requirement: R-WEB03 Localhost Host header and no framing
Every request whose Host header does not name localhost or a loopback address MUST be refused with 403. Every answer SHALL tell browsers not to frame the board, not to guess content types, and not to send a referrer. Only the user-initiated Google Maps frame under R-LOC06 MAY send the board origin to Google for key restrictions. It MUST never send the page path, query, fragment or board credentials.

#### Scenario: DNS rebinding
- **WHEN** a request arrives with Host `evil.example:8080`
- **THEN** it gets 403 "braveduck only answers on localhost"
