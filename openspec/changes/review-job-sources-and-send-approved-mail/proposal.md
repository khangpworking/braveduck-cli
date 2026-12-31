## Why

People need to check the original listing and its images, find shortlisted jobs across stages, and inspect the workplace before applying. The board can prepare an email but the user currently has to attach the CV and send it elsewhere.

## What Changes

- Put the original posting link beside the title. Add a persistent Favorites view independent of pin, keep and pipeline stage.
- Let an eligible Facebook import include recruitment images. Keep old deliveries valid and keep the original link available.
- Offer Google Maps on request for the job address, with a link fallback.
- Propose an exception to R-DOC05 solely for a user confirming one exact Gmail message with a PDF. Keep the external mail app option. The owner must accept the exception before activation.

## Capabilities

### New Capabilities

- None.

### Modified Capabilities

- `web-board` adds the listing link, Favorites, and a narrow origin policy for map views.
- `company-and-location` adds an optional workplace map.
- `job-discovery` covers optional Facebook images.
- `profile-and-documents` defines user-confirmed Gmail delivery and keeps AI actions separate.

## Impact

The change touches job persistence, the board, import validation, OAuth configuration, email delivery receipts and tests. No new agent permissions. No production data migration until deployment. Update the project context and product copy about sending only after owner acceptance.
