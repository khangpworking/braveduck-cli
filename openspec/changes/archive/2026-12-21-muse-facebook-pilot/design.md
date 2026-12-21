## Context

The existing HTTPS host redirects /muse/mcp to interactive login. Both GET and POST at /mcp/muse reach the hosted application. The production application currently returns its normal sign-in error there.

## Goals

Test the agreed schema and the credential boundary independently of Facebook access. Never pass a tenant, database or scanner handle into the validator.

## Decisions

- Reserve the exact path /mcp/muse. Keep the existing proxy secret check in proxy mode. With Cloudflare Access, only the standalone validator can answer on this path without a browser session. The board still requires Access.
- Enable only with --muse-key-hash-file and an existing owner. Accept a dedicated bearer credential over HTTPS. Read its digest on every request and check owner eligibility. Refuse query parameters and browser Origin headers.
- Use the embedded schema for both discovery and validation. Enforce window membership, ordering, uniqueness and the 20,000-byte text limit before returning counts. A dry run may replay historical synthetic data.
- Treat successful validation as a test only. No acknowledgement for deduplication is issued. The tool must never provide a scheduling signal.

## Risks

A compromised pilot key could consume validation resources. Limit authenticated bodies to 2 MiB. Use synthetic text only. Remove the digest to revoke the key immediately for subsequent requests.

## Rollout and rollback

After approval, use a private directory for the digest. Configure the hosted flag, verify an unauthenticated request gets a Muse bearer challenge, then enter the key through secure connector settings and run a synthetic test. Stop there. To disable the route, revoke the key and restart without the flag. This change has no migration.
