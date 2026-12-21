## MODIFIED Requirements

### Requirement: R-CRW01 Built-in crawlers use the user's search terms
BraveDuck SHALL ship three built-in crawlers, `vietnamworks`, `careerlink` and `nghienai`, which search for every term in the `search_queries` keyword list. With no search terms, a crawl started by hand MUST fail with a hint to add terms, and scheduled crawls SHALL be skipped without being reported as failing.

#### Scenario: No search terms yet
- **WHEN** the user runs `braveduck crawl vietnamworks` with an empty `search_queries` list
- **THEN** the command fails and says how to add search terms

#### Scenario: Matching Nghiên AI jobs span two pages
- **WHEN** the user searches Nghiên AI and a job appears on both the first and second result pages
- **THEN** BraveDuck considers jobs from both pages and saves the repeated job at most once

#### Scenario: Search response has no readable results
- **WHEN** the only Nghiên AI search returns an unrecognizable page instead of results or an explicit empty state
- **THEN** the crawl reports a failure
