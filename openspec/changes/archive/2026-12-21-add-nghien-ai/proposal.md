## Why

People searching for AI roles in Vietnam want jobs from [Nghiên AI](https://nghien.ai/viec-lam?page=2) alongside their existing results. BraveDuck currently rejects its links and never searches the site.

## What Changes

- Add Nghiên AI (`nghienai`) to scheduled and manual discovery with the existing filters, duplicate checks, health reporting and source switch.
- Accept individual public job links under `https://nghien.ai/v/`. Search pages contain many jobs and cannot be saved as a single job.
- Keep login, assisted apply and Facebook group permissions unchanged.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `job-discovery` expands R-CRW01 to three built-in crawlers.
- `job-intake` expands R-ADD01 to include Nghiên AI job links.

## Impact

The Go crawler, link parser, board labels, CLI and MCP help change. Search terms go to the site's public search pages when enabled. No new credentials, API service or database migration are needed. The owner reviews these changes before they land.
