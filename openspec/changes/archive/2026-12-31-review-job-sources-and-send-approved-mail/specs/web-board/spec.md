# Spec Delta

## ADDED Requirements

### Requirement: R-WEB11 Original listing and favorites
The board SHALL show a valid original posting link beside the job title on phones and larger screens. Opening it MUST NOT begin an application. Each board SHALL persist an independent favorite flag per job. A separate Favorites view SHALL support search, sorting, count and removal across stages without changing stage, pin, keep, expiry or application state.

#### Scenario: A saved job becomes an interview
- **WHEN** a user stars a Saved job, moves it to Interview and reloads
- **THEN** it appears in Interview and Favorites on that board only

#### Scenario: Remove from Favorites
- **WHEN** the user unstars a pinned job in Favorites
- **THEN** the row disappears from Favorites and the job stays pinned in its stage

#### Scenario: Unsafe or absent link
- **WHEN** the URL is missing or fails the posting URL policy
- **THEN** the header has no active link to that URL
