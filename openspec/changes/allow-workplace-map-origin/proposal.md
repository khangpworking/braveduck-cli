## Why

Google Maps Embed restricts browser keys using the requesting origin. R-WEB03 currently forbids sending a referrer. The workplace search link already works without this exception.

## What Changes

- Request owner approval to disclose only the board origin on a user-initiated Google Maps frame. Leave all other requests under the existing policy.
- Keep the embed key unset until approval and restricted-key verification. The Gmail decision does not grant this exception.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `web-board` would allow an origin-only referrer for the workplace frame.

## Impact

The frame would expose the board origin and the selected workplace to Google. No home location, credentials or page path may be included.
