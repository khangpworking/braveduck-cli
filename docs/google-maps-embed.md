# Google Maps embed (optional)

A job's detail page can show its workplace on Google Maps. It is off by
default and nothing is sent to Google until the user taps "Show the
workplace on Google Maps". Only the job's own address is sent — never the
user's home location. Job distances keep using the board's existing
OpenStreetMap calculation; the embed changes nothing there.

## Deployment policy

Keep `BRAVEDUCK_GOOGLE_MAPS_EMBED_KEY` unset. R-WEB03 currently forbids
sending a referrer. The workplace link works under this policy. Enabling
the frame requires separate approval of `allow-workplace-map-origin` and
verification of the restricted key.

## Setup after approval

1. In Google Cloud Console, enable the **Maps Embed API** for a project.
2. Create an API key and restrict it both ways:
   - **Application restriction:** HTTP referrers — only this board's
     origin(s), e.g. `http://localhost:*/` for a local board or
     `https://your-board.example/*` for a hosted one.
   - **API restriction:** Maps Embed API only.
3. Start braveduck with the key in the environment (never commit it):

   ```sh
   BRAVEDUCK_GOOGLE_MAPS_EMBED_KEY=AIza… braveduck serve
   ```

The board fetches the key from `GET /api/maps-config` only after the tap
and loads the iframe with `referrerpolicy="origin"`, so Google sees the
board's origin (which the key restriction needs) but not the page URL or
any token.

## Without a key

The button becomes a plain Google Maps search link for the workplace
address, opened in a new tab. That is also the fallback when the key is
unset or malformed — a malformed value is treated as unconfigured and is
never echoed back.
