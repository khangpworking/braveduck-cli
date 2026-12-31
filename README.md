<p align="center"><img src="docs/assets/hero.svg" width="100%" alt="braveduck — a local-first job-hunt pipeline: CLI, MCP server and web board over one core, grading jobs A–F against your CV. An illustrated board mock shows sample jobs."></p>

# braveduck-cli

[![CI](https://github.com/khangpworking/braveduck-cli/actions/workflows/ci.yml/badge.svg)](https://github.com/khangpworking/braveduck-cli/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](./LICENSE)

**A local-first job-hunt pipeline for Vietnam's job boards:** braveduck finds
new postings on a schedule, AI-rates each one against your CV, and opens the
apply page logged in as you — you always press submit.

> Braveduck là trợ lý tìm việc chạy ngay trên máy của bạn: tự tìm tin
> tuyển dụng mới trên các trang tuyển dụng Việt Nam theo lịch, chấm điểm độ
> phù hợp với CV bằng AI, và mở sẵn trang ứng tuyển với tài khoản của bạn đã
> đăng nhập — không lưu mật khẩu của bạn, bạn là người bấm nộp. Giao diện
> bảng việc mặc định tiếng Việt (chuyển sang English trong Settings).

One Go binary, three faces over a shared core:

- **`braveduck …`** — CLI commands for the job pipeline (add, rate, apply, list)
- **`braveduck mcp`** — an MCP server, so **Claude Code / Codex / agy** can
  drive your job hunt as native tools
- **`braveduck serve`** — a local web board on `127.0.0.1:8080`: your jobs as
  a list, the one job beside it, and what to do today (the board speaks
  Vietnamese by default, English on request)

In single-user mode everything runs on your machine against your own
logins: no braveduck account, no stored passwords — only an encrypted
session from your login in a real browser. braveduck itself is free
(MIT); rating uses your own Jev/Clef key or your existing AI. The one
exception sent on its own is a scrubbed error report to the developer when
something breaks ([what's sent, and how to turn it
off](#privacy-and-control)).

> Status: **early.** The owner runs it daily for one person's job hunt.
> Best fit today: a job seeker in Vietnam comfortable installing a Go
> binary, or already using Claude Code / Codex. See
> [`ARCHITECTURE.md`](./ARCHITECTURE.md) for the design and the
> [documentation index](./docs/README.md) for everything else.

## What it does

- **Finds jobs.** Three sites are searched on a schedule using your search
  terms; paste a link (or plain job text) to add one from the others.
  Duplicates are caught however a job arrives. Which site does what is in
  the table below.
- **Rates them against you.** Upload your CV and say what you want; every job
  gets an A–F score (1.0–5.0) with reasons — from Jev (TypeSafe's decision
  model) by default, from Cloudflare's Clef instead if you switch, or from
  your own AI (Claude Code, any chat).
- **Tells you what to do next.** *Today* lists the best matches not applied to
  yet, deadlines this week and applications to follow up. If you configure
  a channel (ntfy, email, webhook, Zalo, Telegram), a daily digest flags
  new strong matches.
- **Helps you apply.** Your AI tailors a CV (printed to PDF) and drafts the
  email. On a site you're logged in to, a visible window opens on the job
  with your login and you press submit. For email applications, review the
  message and PDF and confirm each Gmail send on the board. Your TopCV application
  statuses sync back to the board.

### Which sites do what

| Site | Searched on a schedule | Paste a link to add | Log in + assisted apply | Status sync |
|---|---|---|---|---|
| VietnamWorks | yes | yes | yes | asks you |
| CareerLink | yes | yes | yes | asks you |
| Nghiên AI | yes | yes (individual `/v/…` posting) | — | — |
| TopCV | — | yes | yes | yes (only site) |
| JobOKO | — | yes | yes | asks you |
| Facebook | — * | link **+ post text** | — | — |
| Plain job text | — | yes | — | — |

\* A pasted Facebook group link *follows* the group; only with the optional
external fb-watcher scanner do a public group's matching posts arrive by
themselves. braveduck itself never opens Facebook. Jobs that take applications by email (from any source above) get a drafted
email. Send it with your own mail app or [connect Gmail](docs/gmail-connect.md). You can add another site for login
in `~/.braveduck/platforms.json` (see
[platform sessions](docs/specs/platform-sessions.md)); that adds login only
— no scheduled search, paste-add, or assisted apply for it.

## Quick start

Requires Go 1.25+.

```bash
go install github.com/khangpworking/braveduck-cli/cmd/braveduck@latest
braveduck cv upload ~/Downloads/my-cv.pdf   # .pdf .docx .md .html — fills your profile, kept for applying
braveduck keywords add search_queries "n8n" "marketing ai"   # what the crawlers search for
braveduck crawl        # fetch new jobs now (they also run on a schedule while the board is up)
braveduck add https://www.topcv.vn/viec-lam/...   # or VietnamWorks, JobOKO, CareerLink, Nghiên AI
braveduck today        # what to act on now
braveduck serve        # web board on http://127.0.0.1:8080
```

Then paste a TypeSafe (Jev) key under ⚙ Settings → Rating — without a key
(or your own AI over MCP) jobs are found but not rated.

More:

- `braveduck doctor` — checks your setup, including whether the board runs
- `braveduck add <facebook-post-url> - < post.txt` — Facebook: link + post text
- `braveduck list --search "ky su ai"` — accents optional
- `braveduck export --out jobs.csv` — every job as a spreadsheet (`--json`
  for full records)

A new board walks you through the same steps (**Get started**: CV → what
you're looking for → search terms). Everything else is under **⚙ Settings**.
Sort each list by fit, pay, distance or deadline, or go through new jobs
one by one ("Go through them"). On the board, `?` lists the keyboard
shortcuts.

### Your data, and keeping it running

Data lives in `~/.braveduck/braveduck.db` (override with `--db` or
`BRAVEDUCK_DB`), with your profile, CVs and backups beside it. While the
board runs it keeps a daily copy of the database for a week in
`~/.braveduck/backups/`; `braveduck backup` makes one now. To restore, stop
the board and copy a backup over `braveduck.db`.

Crawls, rating, the expiry sweep and backups only run while the board does.
To keep it running on Linux, a systemd user service works:

```ini
# ~/.config/systemd/user/braveduck.service
[Service]
ExecStart=%h/go/bin/braveduck serve --no-open
Restart=on-failure

[Install]
WantedBy=default.target
```

then `systemctl --user enable --now braveduck`. On Windows/macOS there is
no service setup yet: crawls and rating run while the board process stays
open.

## Use it from your AI (MCP)

```bash
claude mcp add braveduck -- braveduck mcp
```

Then ask Claude things like *"save this job: <url>"*, *"what's in my
interview lane?"* or *"move job 12 to applied"*. The server speaks MCP over
stdio and exposes the board as tools (`list_jobs`, `add_job`, `set_status`,
`get_stats`, …). Codex and other MCP clients work the same way: point them
at `braveduck mcp`. Design record: [MCP server spec](docs/specs/mcp-server.md).

## How jobs are rated

Rating compares each job with your profile (`~/.braveduck/profile.md`, also
editable on the board under 👤 Profile). `braveduck cv upload` fills its
"About me" part from your CV; add your target roles, minimum pay, location
and deal-breakers. Rating stays off while the profile is empty. Scores are
1.0–5.0 with letters A–F; the reasons show on each card.

- **Jev (default).** braveduck sends your full profile and the job's text to
  TypeSafe's Jev decision model (`api.typesafe.ai`) and stores the verdict —
  every 30 minutes for new jobs while the board runs. Key in
  `~/.config/jev-route/typesafe.env`, or paste it on the board under
  ⚙ Settings → Rating; `braveduck jev status` shows what is sent. A per-user
  opt-out ("Don't send my profile to Jev") stops automatic rating.
- **Clef instead of Jev.** Cloudflare's Clef decision models (`clef-flash`,
  fast, or `clef`, careful) answer the same questions on Workers AI. Paste a
  Cloudflare API token with Workers AI permission and your account ID under
  ⚙ Settings → Rating and switch the rating model to Clef; switching makes Clef
  the rater whose grade shows on each card. The opt-out covers
  Clef too.
- **Your own AI.** From an agent over MCP, ask *"rate my unrated jobs"*
  (`get_rating_queue` → `submit_rating`). From any chat, `braveduck rate`
  prints a ready-to-paste brief and the AI answers with
  `braveduck rate 12 --score 4.2 --why "..."` lines. Claude can run as an A/B
  challenger next to Jev (`braveduck rate-config`).

Pasted Jev/Clef keys are sealed with the session vault and never shown
again. Full design: [rating with Jev (and Clef)](docs/specs/jev-rating.md).

Tailored CVs and emails are written the same bring-your-own-AI way
(`braveduck cv <id>`, `braveduck draft <id>`): braveduck stores what your AI
writes. Only the board owner can approve Gmail delivery, one message at a time. The CV editor also has an optional AI
Tailor CV panel (off by default, owner-only on a shared server): it shows
the exact data that would be sent, and suggestions change nothing until you
select and apply them. Operator notes:
[AI Tailor CV runbook](docs/ai-tailor-cv-runbook.md).

## Log in to job sites (sessions) and apply

braveduck can act on job sites as you, with **no password ever stored**:

```bash
braveduck login topcv     # a browser window opens; you log in there yourself
braveduck platforms       # who you're logged in to
braveduck logout topcv    # delete the saved login (or: logout --all)
```

Built in: TopCV, VietnamWorks, JobOKO and CareerLink. Sessions are encrypted
(AES-256-GCM) with a key from your OS keychain, a private key file, or
`BRAVEDUCK_PASSPHRASE`. Also on the board (⚙ Settings → 🔑 Job-site logins)
and via MCP (`list_platforms`, `connect_platform`, `disconnect_platform`).
Design record: [platform sessions](docs/specs/platform-sessions.md).

Linux/WSL needs Chromium's libraries once:
`sudo apt install -y libnss3 libasound2t64`.

`braveduck apply <id>` (or **Apply on …** on the card) opens the job in a
visible window with that site's login and your CV ready — you review and
submit yourself. On TopCV, braveduck then checks your application history;
on other sites it asks whether you submitted. With a TopCV login,
`braveduck sync topcv` (also every 6 h) moves the jobs you applied to on
TopCV to Applied.

## Run it for several people

`braveduck serve --users DIR` is a shared server: everyone logs in and gets
their own board, with their own data. Two routes:

- **Your own server:** logins handled by [Authelia](https://www.authelia.com)
  behind [Caddy](https://caddyserver.com) (HTTPS from Let's Encrypt);
  [deploy/hosted](deploy/hosted/README.md) has the Docker Compose setup,
  scripts to add people, and a test of the whole chain.
- **No server:** [deploy/cloudflare](deploy/cloudflare/README.md) runs it
  from your own computer: Cloudflare Tunnel brings people in, Cloudflare
  Access logs them in with an email code (`--access-team`, `--access-aud`).

AI agents connect to `https://…/mcp` with a key made on the person's board.
That route is also how the board reaches a phone. Job-site logins and
assisted apply open windows on your own screen, so they stay on braveduck
running on your computer.

## Privacy and control

**What stays on your machine:** your jobs, profile, CVs, tailored documents
and encrypted job-site sessions, in `~/.braveduck/`. No password is ever
stored; you log in on the real site and braveduck keeps only the session.

**What leaves, and only as configured:** your full profile + job text to
Jev (default) or Clef (if you switch) for rating, with a per-user opt-out;
new Facebook post text (no profile) to the same decision model for the
lead check, under its own per-source switch; AI Tailor CV excerpts to the
model provider behind your local CLIProxy gateway, only when you enable it
and confirm each send; rating briefs to your own AI when you ask it to
rate; crawl/search requests to the job sites above; address/company
lookups for distance and company checks; and notification digests to
channels you configure.

**Error reports (Sentry)** are the one thing sent to the developer without
you asking each time: when something breaks — a crash, a failed scheduled
crawl, TopCV sync or rating, or a server error on the board — braveduck
sends a report to its developer's [Sentry](https://sentry.io) project. This
is on by default, in every face (CLI, `serve`, `mcp`).

A report holds:

- the error's type and message, and the stack trace (function names, files,
  line numbers)
- braveduck's version, whether it is a development build, the OS and Go
  version
- the job and site that failed (e.g. `job=crawl`, `site=vietnamworks`), and
  for a board request its method and path (`GET /api/jobs/12`)
- with tracing, a sample of board requests' timings (all of them in
  development builds, 1 in 10 otherwise)

braveduck removes these before sending: request bodies, cookies, headers
(`Authorization` and the rest) and query strings; your IP address, user and
computer name; email addresses, phone numbers, coordinates, tokens,
passwords and other secrets, wherever they appear in a message; your home
folder in paths (`/home/you` or `C:\Users\you` becomes `~`); and anything
that looks like a CV, a job description or a saved session, which is
replaced whole. Local variables are never sent. The rules are in
[`internal/core/errreport/scrub.go`](internal/core/errreport/scrub.go).
They are patterns, so personal data in an unusual shape (a name on its own,
a street address) can still get through in an error message.

**Turn it off** with `BRAVEDUCK_SENTRY=off` (or an empty `SENTRY_DSN=`) in
the environment braveduck runs in, for example
`claude mcp add braveduck -e BRAVEDUCK_SENTRY=off -- braveduck mcp`, or
`Environment=BRAVEDUCK_SENTRY=off` in the systemd service. `SENTRY_DSN=…`
sends reports to your own Sentry project instead.

## FAQ

**Does it apply to jobs for me automatically?**
No. It opens the job in a visible window, logged in as you, with your CV
ready — you review and press submit. Gmail delivery requires a separate
confirmation for every message and attached PDF.

**Where does my data live? Do you store my job-site passwords?**
On your machine (`~/.braveduck/`), in SQLite with your profile and CVs
beside it. No braveduck account in single-user mode, no stored passwords —
only an encrypted session (AES-256-GCM) from your own login in a real
browser. The one exception is scrubbed error reports to the developer's
Sentry, on by default — see [Privacy and control](#privacy-and-control)
for what's in them and how to turn them off.

**Does rating send my profile to an AI company?**
With the default rater, yes: Jev receives your full profile and each job's
text at TypeSafe. Clef sends the same to Cloudflare instead. There is a
per-user opt-out, and rating with your own AI sends data only where your AI
already goes. `braveduck jev status` shows what is sent.

**What does it cost?**
braveduck itself is MIT-licensed and runs on your machine — no account or
hosting fee. Rating does nothing until you add your own key (TypeSafe for
Jev, a Cloudflare token for Clef) or use your existing AI; check those
providers for their charges.

**Does it keep working when I close the board?**
No — crawls, rating, the expiry sweep and backups run only while the board
runs. On Linux, the systemd user service above keeps it up.

**Could this get my job-site account limited or banned?**
Possibly. braveduck logs in as you and reads/searches on a schedule;
automated access can breach a site's terms. It never submits for you,
sessions are encrypted locally, and you can turn any source off — but the
account risk is yours to accept.

**Who is it for — and who is it not for?**
For job seekers on Vietnam's boards who already use an AI CLI (Claude Code,
Codex, agy) or want a local board to triage with. Not for auto-apply or
mass-apply, not a hosted SaaS you sign up for (you can self-host a shared
server for a group — see above), and install currently needs the Go
toolchain (1.25+).

## Design principles

- **BYO agent.** The MCP server plugs into your existing Claude Code / Codex /
  agy — you don't have to adopt a new agent.
- **You stay in control.** You submit site applications and approve each
  Gmail message yourself. Notification digests are configured separately.
- **One binary.** No Node, no database server; install needs the Go
  toolchain.

## Documentation

- [Documentation index](docs/README.md) — user-facing docs vs internal
  specs and operator runbooks
- [Architecture](ARCHITECTURE.md) — as-built design, diagrams, and the
  original October 2026 build plan kept for its reasoning
- [Contributing](CONTRIBUTING.md) — layout, workflow and CI checks
- [Visuals](docs/visuals.md) — hero/social-preview spec and the
  synthetic-data screenshot shot-list

## Roadmap

1. Core + CLI + local web board ✓
2. MCP server over the same core ✓
3. Logins, status sync and assisted apply ✓ (status sync: TopCV only so far)
4. Community release

## License

MIT — see [LICENSE](./LICENSE). Adapted third-party material is credited in
[docs/third-party-notices.md](docs/third-party-notices.md).
