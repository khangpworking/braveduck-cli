# Gmail connect + preview (owner, local only)

braveduck **never sends application email** (R-DOC05). Connecting Gmail
does not change that: there is no send button, route, CLI command, MCP
tool or cron that sends. What connecting gives you today is a read-only
**preview** in the job's email section — exactly the recipient, subject,
body and CV PDF (your main CV or the tailored one) that would be sent,
bound by a content hash — while sending stays with your own mail app
(the existing "Send from my mail app" / mailto button).

## Set up your OAuth client

1. In Google Cloud Console, create (or reuse) a project and enable the
   **Gmail API**.
2. Create an OAuth client of type **Desktop app**. Desktop clients use a
   loopback redirect (`http://127.0.0.1:<random port>`), which is what
   braveduck listens on; nothing is exposed to the network.
3. Give braveduck the client credentials through the environment —
   they are never stored or logged:

   ```sh
   export BRAVEDUCK_GMAIL_CLIENT_ID=...apps.googleusercontent.com
   export BRAVEDUCK_GMAIL_CLIENT_SECRET=...
   ```

## Connect, check, disconnect

```sh
braveduck gmail connect     # opens Google's consent page (scope: gmail.send only)
braveduck gmail status      # configured / connected / scope / since
braveduck gmail disconnect  # deletes the local token, revokes it at Google
```

The flow uses PKCE (S256) and a `state` check, waits at most five
minutes for Google's redirect, and stores only the **refresh token**,
sealed with the same vault as job-site sessions, in this board's own
database. Another board/account cannot open it. The token is never
returned by the API, shown in the UI, or written to a log; `status`
reports only whether it is connected, the scope and the date.

Connecting is only possible on your own computer (the CLI), never on a
shared server for another user. The board can show status, preview and
disconnect for the owner.

## Why connect if nothing sends?

The read-only preview does not need a Gmail connection. The connection is
kept as an optional owner-only setup so a future owner-approved rule change
(R-DOC05 delta, currently only a proposal) would not need a new connection
flow. Until that approval exists, no code path sends.
