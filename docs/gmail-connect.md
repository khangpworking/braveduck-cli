# Confirm one application with Gmail

The local user or hosted owner can send one reviewed message for a Saved
or Ready to apply job. Preview and the external mail app still work without
Google consent. Connecting by itself sends nothing.

## Connect

Enable Gmail API and create a Desktop OAuth client in Google Cloud.
Keep its JSON outside the repository, readable only by the owner. Set
the file path for the CLI and the board process.

```sh
export BRAVEDUCK_GMAIL_CLIENT_FILE="$HOME/.config/braveduck/gmail-oauth-client.json"
braveduck gmail status
braveduck gmail connect
braveduck gmail status
```

Alternatively set both BRAVEDUCK_GMAIL_CLIENT_ID and
BRAVEDUCK_GMAIL_CLIENT_SECRET in the process environment. They take
precedence over the JSON file. Keep credentials out of shell history.

Run connect on the board host with the browser on the same computer.
For a hosted owner, use the owner's database with the global --db option
and the same data directory and vault configuration as the board service.
Check the Google account in the consent screen. The CLI uses a temporary
loopback redirect with PKCE and state. It requests only gmail.send and
stores the refresh token encrypted in the board vault. Status checks
local configuration and token readability. Google checks authorization
when a confirmed send requests an access token.

## Review

Open the job's CV and email section. Check the address, subject and body,
save any edits and preview the message. Choose the main or tailored PDF.
Download the exact attachment from the preview to check it. Select Review
and send via Gmail, then confirm in the dialog to send once. Cancel returns
to the preview. The CLI, MCP, Muse and schedulers cannot send applications.

A review lasts ten minutes at most. The board keeps up to eight reviews
in memory. Draft, connection or CV changes require another review.
Gmail acceptance produces a message ID. The board records the receipt and
moves the unchanged application to Applied. A later edit is preserved.
Acceptance does not guarantee delivery to the recipient's inbox.

If a request times out or Gmail gives an ambiguous response, check Gmail's
Sent folder. The board blocks further Gmail sends for that job while the
outcome is unresolved, including after restart. No automatic retry runs.
If you verify the message was sent, mark it sent manually. A definite
rejection leaves the draft available for correction and a new confirmation.

Use Disconnect Gmail or run `braveduck gmail disconnect` to remove the
local token. If revocation fails, remove the grant in your Google Account.
