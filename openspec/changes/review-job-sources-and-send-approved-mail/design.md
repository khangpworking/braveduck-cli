# Design

## Context

R-PIP12 gives pin and keep lifecycle effects. R-ADD04 delegates Facebook reading. R-WEB03 sets no-referrer. R-DOC05 currently forbids all employer delivery. Owner review of these deltas precedes activation of exceptions.

## Goals / Non-Goals

A person can find a job again, inspect its source and location, and decide whether to send one application. Existing model, agent, scanner, site application and notification permissions stay unchanged. This proposal grants no billing, publishing or production access.

## Decisions

- Reuse the validated posting URL and keep the link independent of the apply action. Derive favorites from per-job state across lanes, preserve pin sorting and use an additive migration with a false default. Deleting a job removes it from Favorites.
- Accept optional bounded post media through the existing Muse contract with strict format checks. Avoid server retrieval of arbitrary URLs, list payload growth and secondary sharing of image data with models. Preserve old payload identity and reject changed replays. For old listings keep the permalink. A separate owner decision covers text transcribed from image-only posts.
- Use Google Maps search URLs without credentials. When a browser key restricted to Maps Embed and approved website origins is configured, load the iframe only after a click. Only the origin may be sent as its referrer. No change to geocoding.
- Keep the OAuth client and refresh token outside the web bundle. Use loopback authorization on the owner's machine for a desktop client, with state and PKCE. Use board-scoped sealed storage. Never accept tokens or arbitrary file paths from the job. Generate the actual PDF once for review and bind its content to a short-lived server-side approval. Require the authenticated board and one explicit final confirmation. Keep the external mail option.
- Claim delivery once before contacting Google. Persist a provider receipt and the local transition atomically where possible. Treat a connection loss or crash after claim as uncertain. Never resend automatically. Do not include mail or credentials in logs.

## Risks / Trade-offs

Public image URLs can expire. A fallback link is essential. Maps needs account verification and origin restrictions. Gmail has no transactional guarantee spanning Google and local SQLite. Test with fakes and synthetic jobs. Roll out each feature independently. Roll back by disabling external integrations and retaining receipts. Do not downgrade a database with a newer schema.
