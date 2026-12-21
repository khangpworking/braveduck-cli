## Context

The public search form accepts a query and a page number. Job cards link to /v/ slugs. Individual pages expose schema.org JobPosting data. BraveDuck already has a parser, a per-site crawl lock, automatic scheduling and a board-wide duplicate index.

## Goals / Non-Goals

Search without a browser or account. Avoid fetching detail pages for known jobs. Keep Facebook collection in its own service. No access to internal site APIs or new application flows.

## Decisions

- Request public /viec-lam pages with URL-encoded q, newest-first sort and up to two pages per query. Follow only individual links on the expected origin. Limit to 20 unique detail links per term. Pace requests sequentially and honor cancellation.
- Reuse the public-address guard at connection time and existing JobPosting fields. Discard tracking parameters. Avoid storing an empty card when an automatic detail fetch fails.
- Preserve partial results when another page fails. Distinguish an explicit empty search from a changed page layout. Use existing schedule defaults, source controls and the normal service ingestion path.

## Risks / Trade-offs

Two pages bound traffic but can miss older jobs. The site may change its HTML. Keep representative fixtures and run an isolated real search before release. Stop on rate limiting. Users can switch the new source off without losing saved jobs.
