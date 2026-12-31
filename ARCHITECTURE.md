# braveduck-cli — Architecture

This file has two parts with different authority:

1. **As built (current)** — what the code does today. This part wins.
2. **Original build plan (October 2026)** — historical. Kept for its
   reasoning (login model, security, data at rest, API contract), not as a
   description of the current system. Where it names tools, versions or
   splits work between builders, the code went another way; do not quote
   the plan as current fact.

Approved behaviour rules live in `openspec/specs/` (one folder per area,
each rule with an ID); design records live in `docs/specs/`. Where any of
those disagree with the code, the code wins and the stale spot should be
flagged, not copied.

## As built (current)

**One binary, three faces over one core.** `cmd/braveduck` is the CLI (a
plain `switch` over subcommands, `flag` per command). `braveduck serve`
runs the board: `internal/api` (net/http `ServeMux`, the embedded board
built from `web/` (React, TypeScript, shadcn/ui) into `internal/api/app`, a
localhost-Host guard on every request and a per-run token on every `/api/`
request, SSE live updates). `braveduck mcp` runs `internal/mcp` (the
official `modelcontextprotocol/go-sdk`, stdio). All three call
**`internal/service`**, which holds every rule once (validation, duplicates,
the activity feed) and maps errors to `ErrNotFound` / `ErrInvalid` /
`ErrDuplicate` for each face.

**Storage.** `internal/store`: SQLite through `modernc.org/sqlite` (pure Go,
no cgo), hand-written SQL, numbered migrations tracked in `PRAGMA
user_version`. Files beside the database in the data dir (`~/.braveduck`,
0700): `profile.md`, the uploaded CV (`cv/`), tailored CVs (`cvs/`),
`platforms.json`, daily backups (`backups/`), and the session key file in
key-file mode only.

### Diagrams (as built)

System context — what braveduck talks to. Rating traffic goes to the
decision model the user configured (Jev by default, Clef if switched, with
a per-user opt-out); Sentry is the one default-on report to the developer,
scrubbed and switchable off with `BRAVEDUCK_SENTRY=off`. Dashed border =
outside your machine.

```mermaid
flowchart LR
  user["Job seeker"]
  agent["User's AI agent<br/>Claude Code / Codex / agy"]
  subgraph machine["User's machine (or one user's slice of a shared server)"]
    bd["braveduck<br/>one Go binary"]
    data[("SQLite + ~/.braveduck<br/>profile, CVs, sealed sessions, backups")]
    bd --- data
  end
  sites["Job sites<br/>TopCV, VietnamWorks, JobOKO,<br/>CareerLink, Nghiên AI"]
  fb["fb-watcher scanner<br/>public Facebook groups (optional)"]
  decision["Decision model<br/>Jev (default) or Clef"]
  lookup["Lookups<br/>OSM Nominatim, dulieuphapluat.vn"]
  notify["Configured notifications<br/>ntfy, email, webhook, Zalo, Telegram"]
  sentry["Sentry<br/>scrubbed error reports, on by default"]
  cliproxy["Loopback CLIProxy gateway<br/>external model provider"]
  cloak["CloakBrowser releases<br/>cloakbrowser.dev / GitHub"]
  user -->|"CLI + board"| bd
  user -->|"login + submit, on the site"| sites
  agent -->|"MCP tools, briefs/verdicts"| bd
  bd -->|"crawl, fetch, apply window"| sites
  bd -->|"fetch post, check group"| fb
  fb -->|"hosted: scanner delivery"| bd
  bd -->|"rating: profile + job, opt-out"| decision
  bd -->|"lead check: FB post text"| decision
  bd -->|"AI Tailor excerpts, confirmed"| cliproxy
  bd -->|"first use: Chromium download"| cloak
  bd -->|"address / company name"| lookup
  bd -->|"daily digest, if configured"| notify
  bd -->|"scrubbed error report"| sentry
  classDef core fill:#FFB900,color:#461901,stroke:#461901
  classDef external fill:#F5F5F5,color:#0A0A0A,stroke:#737373,stroke-dasharray:5 5
  classDef plain fill:#FFFFFF,color:#0A0A0A,stroke:#A3A3A3
  class bd core
  class user,data plain
  class sites,fb,decision,lookup,notify,sentry,agent,cliproxy,cloak external
```

Three faces, one core — every rule lives once in `internal/service`; the
faces only translate input/output and map errors. Single-user picture: on
a shared server `internal/hosted` wraps one of these per user (see Shared
server below), and browsers may run in the separate browser service.

```mermaid
flowchart TB
  cli["CLI<br/>cmd/braveduck, switch + flag<br/>also launches serve / mcp / browser-service"]
  board["Web board<br/>braveduck serve, 127.0.0.1<br/>React 19 + Vite build, go:embed<br/>Host guard, /api/ token, SSE"]
  mcp["MCP server<br/>braveduck mcp, stdio<br/>hosted: /mcp Streamable HTTP + agent key"]
  api["internal/api<br/>net/http ServeMux, JSON + SSE"]
  mcppkg["internal/mcp<br/>official go-sdk"]
  svc["internal/service<br/>every rule once: validation, duplicates,<br/>activity feed, scheduler"]
  store[("internal/store<br/>SQLite, modernc, hand-written SQL<br/>PRAGMA user_version migrations")]
  corepkgs["internal/core/*<br/>crawl, scrape, rating, jev, vault,<br/>browser (go-rod), cvfile/cvdoc/cvassist,<br/>company, geo, notify, errreport, fbwatcher, …"]
  files[("Data dir ~/.braveduck (0700)<br/>profile.md, cv/, cvs/, backups/, platforms.json<br/>key file only in key-file mode")]
  cli --> svc
  board --> api --> svc
  mcp --> mcppkg --> svc
  svc --> store
  svc --> corepkgs
  svc --- files
  classDef face fill:#0A0A0A,color:#FFFFFF,stroke:#0A0A0A
  classDef core fill:#FFB900,color:#461901,stroke:#461901
  classDef plain fill:#FFFFFF,color:#0A0A0A,stroke:#A3A3A3
  class cli,board,mcp face
  class svc core
  class api,mcppkg,store,corepkgs,files plain
```

Job pipeline — scheduled search covers VietnamWorks, CareerLink and
Nghiên AI; TopCV, JobOKO and Facebook arrive by paste (Facebook: link +
post text, or the optional scanner). Status sync is TopCV only; the user
always presses submit. Paste-add skips keyword filters (duplicate check
only); enrichment and rating are independent background passes.

```mermaid
flowchart LR
  sched["Scheduled crawl + FB scanner<br/>VietnamWorks, CareerLink, Nghiên AI, Facebook"]
  paste["Paste link/text<br/>+ TopCV, JobOKO"]
  filter{"Keyword filters<br/>+ duplicate check"}
  dup{"Duplicate check only"}
  saved[("Board jobs<br/>SQLite")]
  enrich["Enrich in background<br/>distance, company register"]
  rate{"Rating A-F<br/>Jev default / Clef alternative<br/>or user's own AI"}
  today["Today<br/>best matches, deadlines, follow-ups"]
  tailor["Tailor CV + draft email<br/>user's AI writes, braveduck stores"]
  apply["Assisted apply<br/>visible window, user's login<br/>user presses submit"]
  sync["TopCV status sync (scheduled)<br/>expiry sweep, daily backup"]
  drop["Dropped, counted in crawl status"]
  sched --> filter
  filter -->|"keep"| saved
  filter -->|"filtered / duplicate"| drop
  paste --> dup
  dup -->|"new"| saved
  saved --> enrich
  saved --> rate
  saved --> today
  today -.->|"user chooses"| tailor -.-> apply
  sync --> saved
  classDef core fill:#FFB900,color:#461901,stroke:#461901
  classDef good fill:#E6F4EF,color:#0A0A0A,stroke:#007A55
  classDef plain fill:#FFFFFF,color:#0A0A0A,stroke:#A3A3A3
  class today core
  class apply good
  class sched,paste,filter,dup,saved,enrich,rate,tailor,sync,drop plain
```

Trust boundary, single-user mode — what leaves the machine. Passwords,
OTPs and captchas are typed by the user in a real browser and never seen
or stored; only the session is kept, sealed. The vault protects against a
copied data directory, not against malware running as the user. On a
shared server "inside" moves to that server: per-user directory and key
file, login by Caddy/Authelia proxy secret or Cloudflare Access, per-user
agent keys at `/mcp`, scanner delivery on its own keyed routes, sessions
replayed in the separate browser-service container when configured, and
visible-window login / assisted apply refused there.

```mermaid
flowchart LR
  pw["Job-site password, OTP, captcha<br/>typed by user in real browser<br/>never enters braveduck"]
  subgraph inside["Inside: user's machine / per-user data dir"]
    sess[("Session cookies<br/>AES-256-GCM sealed in vault<br/>key: keychain / key file / passphrase")]
    prof[("Profile + CV + jobs<br/>SQLite at rest")]
    keys[("Pasted Jev/Clef + notify secrets<br/>sealed, write-only")]
    tailor[("AI Tailor CV projection<br/>CV + job excerpts, no contact fields")]
    scrub["Sentry scrubber<br/>strips bodies, headers, cookies,<br/>query strings, PII patterns, home path"]
  end
  sites["Job sites"]
  decision["TypeSafe Jev / Cloudflare Clef"]
  sentry["Developer's Sentry<br/>on by default, BRAVEDUCK_SENTRY=off"]
  lookup["Nominatim / business register"]
  notify["User-configured notify channels"]
  agent["User's AI agent (MCP / brief)"]
  cliproxy["Loopback CLIProxy gateway<br/>external model provider"]
  pw -->|"login"| sites
  sites -->|"session only"| sess
  sess -->|"replayed in browser"| sites
  prof -->|"rating: profile + job text, opt-out"| decision
  prof -->|"lead check: FB post text only"| decision
  keys -->|"bearer key"| decision
  tailor -->|"preview + confirm, off by default"| cliproxy
  prof -->|"profile + job briefs, on ask"| agent
  prof -.->|"errors from any face"| scrub
  scrub -->|"error, stack, version, OS<br/>+ sampled request timings"| sentry
  prof -->|"address / company name only"| lookup
  prof -->|"digest, if configured"| notify
  classDef external fill:#F5F5F5,color:#0A0A0A,stroke:#737373,stroke-dasharray:5 5
  classDef danger fill:#FDECEC,color:#0A0A0A,stroke:#C10007
  classDef plain fill:#FFFFFF,color:#0A0A0A,stroke:#A3A3A3
  class sites,decision,sentry,lookup,notify,agent,cliproxy external
  class pw danger
  class sess,prof,keys,tailor,scrub plain
```

**Core packages** (`internal/core/*` — leaf packages; several do network
I/O, but none decide policy, `internal/service` does):
`jobs` (expiry grammar and clocks), `keyword` (crawler filters), `rating`
(A/B rater config, verdicts), `scrape` (schema.org JobPosting, pasted text,
supported links, SSRF guard), `crawl` (scheduled search: VietnamWorks API,
CareerLink, Nghiên AI), `cvfile` (PDF/.docx/Markdown/HTML text), `cvdoc`
(CV document/PDF), `cvassist` (optional AI Tailor CV), `platform` (job-site
registry: TopCV, VietnamWorks, JobOKO, CareerLink built in), `vault`
(AES-256-GCM sessions and pasted decision-model keys; key from the OS
keychain, a key file or a passphrase), `browser` (go-rod over a pinned
CloakBrowser Chromium build, downloaded on first use from
cloakbrowser.dev / GitHub releases and checksum-verified, cached in
`~/.cloakbrowser`: login windows, assisted-apply windows, PDF
printing, page fetching), `topcv` (read-only application history), `geo`
(OSM Nominatim, cached), `company` (dulieuphapluat.vn: exact legal names,
province checks for duplicate names and English aliases, verified
redirects; cached by name and province), `jev` (decision models: TypeSafe's
Jev, the default rater, and Cloudflare's Clef, the alternative — see
Rating below), `apply`, `markdown`, `errreport` (scrubbed Sentry error
reports), `fbwatcher` (optional Facebook scanner client), `notify`
(outbound daily notifications: ntfy, email, webhook, Zalo, Telegram).

**Rating.** Every job gets an A–F grade (1.0–5.0) with reasons, judged
against the user's profile. **Jev is the default rater** (R-RAT04,
`openspec/specs/rating/spec.md`), using the full profile; **Clef is the
alternative** decision model (R-RAT09: `clef-flash` by default, or `clef`,
on Cloudflare Workers AI). The user's own AI can rate instead or alongside
as a challenger, via MCP briefs/verdicts. Automatic decision-model rating
sends the full profile and each job's text to TypeSafe (Jev) or Cloudflare
(Clef); a per-user opt-out covers both. The same decision model also
classifies new Facebook posts (lead check: post text only, no profile);
that has its own per-source switch and is not covered by the rating
opt-out. Pasted keys are sealed in the vault
and never shown again. Design record: `docs/specs/jev-rating.md`.

**Background work** (`service.RunScheduler`, while the board runs): built-in
crawlers on their schedules, TopCV status sync, decision-model rating
(Jev by default, Clef if switched), distance and company-register lookups,
configured outbound notifications, an hourly sweep that moves expired jobs
to Closed, and a daily database backup. External tools (fb-watcher) report
their runs with `braveduck crawl-report`. Nothing in this list runs while
the board is closed.

**The board** is React 19 + TypeScript + Vite (Tailwind, shadcn/ui
components) in `web/`, built into `internal/api/app` and embedded in the
binary with `go:embed` — so running braveduck needs no Node, but changing
the board does (`cd web && npm run build`, then commit `internal/api/app`;
CI fails when the committed build is stale). It talks only to the REST API.
Job fields are rendered as text (React escaping) and links are allow-listed
to http(s). The buildless plain-HTML board described in the original plan
and in `docs/web-board-brief.md` is historical, not what shipped.

**Shared server** (`braveduck serve --users DIR`, `internal/hosted`): one
complete single-user braveduck per user (store, service with its scheduler,
the same board and API with its own per-run token) in `DIR/<user>/`. It
does no logins: Caddy asks Authelia about each request and passes the user
in `Remote-User`, which `internal/hosted` trusts only with the secret Caddy
adds (`X-Braveduck-Proxy-Secret`). In that mode the service refuses the
visible-window features (job-site login, assisted apply), seals sessions with
a key file per user (never the OS keychain or a shared passphrase), and all
users share a cap on running browsers. `/mcp` is each user's MCP server over
Streamable HTTP (stateless, cross-origin protected), without the tools that
read server files or open windows; it skips Authelia and takes the agent key
the user made on the board (`<user>:<random>`, only its hash stored). With `BRAVEDUCK_BROWSER_SERVICE` set,
every browser runs in the browser service (`braveduck browser-service`:
go-rod's launcher manager behind a key, its own container in
`deploy/hosted`) instead of beside the users' data. Agent keys stop working
when their user is disabled or removed in Authelia's users file
(`--login-users-file`). Facebook groups: a pasted group link is followed
(`service/facebook.go`, table `fb_groups`); a scanner (fb-watcher) uses the
scanner API (`--scanner-addr`, its own key and network) to list followed
groups, report each one's name and visibility, and hand over public groups'
posts, which each follower's board filters by its own search terms; the
owner's scanner can also deliver through a second keyed MCP endpoint (its
own Bearer key, hash on file). On one
computer the same contract is `braveduck facebook status|ingest`. The same
shared server can instead sit behind Cloudflare Tunnel + Access (email-code
login, `--access-team`/`--access-aud`; `deploy/cloudflare`), and the AI
Tailor CV panel is owner-only on a shared server. Setup and an end-to-end test of the
chain: `deploy/hosted`.

**Tests.** `go test ./...` (unit; CI adds `-race` and staticcheck),
`go test -tags browser` (real Chromium: the board, logins, PDFs), and for
the board `cd web && npm run typecheck && npm run lint && npm test`
(vitest), plus CI's stale-build check on `internal/api/app`. Specs live in
`docs/` and `docs/specs/`; approved rules in `openspec/specs/`. See
`CONTRIBUTING.md` for the exact checks CI runs.

---

# Original build plan (October 2026) — historical

> **Historical document.** Everything below is the plan as written before
> the code existed, kept for its reasoning. It is superseded wherever it
> conflicts with "As built (current)" above — including the board
> technology (plain HTML/JS or templ/HTMX in the plan; React 19 + Vite as
> built), the CLI/router and storage libraries (cobra/chi/sqlc in the
> plan; stdlib `switch`/`flag`/`ServeMux` and hand-written SQL as built),
> the browser and keychain libraries (chromedp/99designs in the plan;
> go-rod/zalando as built), the Go version (1.23+ in the plan; 1.25 as
> built), "no hosting, no accounts" (a shared server now exists), and the
> API/CLI/MCP surface lists (all greatly expanded since), Mode B
> (attach to a running Chrome — not built), and draft approve-and-send
> (only the board can confirm an individual Gmail delivery under R-DOC11). Do not
> implement from this part without checking the code first.

> Working name: **braveduck-cli**. A local-first, single-binary Go tool for the
> AI-job-hunt-agent community. Three faces over one core: CLI commands, an MCP
> server, and a locally-served web board. No hosting, no accounts, no stored
> passwords — everything runs on the user's own machine against their own logins.

This doc has three parts:
1. **Shared architecture** (read by both builders — this is the contract between them)
2. **Backend/CLI/MCP spec** → for **opencode**
3. **UI spec** → for **agy**

The two builders can work in parallel because Part 1 defines the REST API
contract they both build to. opencode implements it; agy's UI consumes it
(against a stub/mock server if the real one isn't ready yet).

---

## Part 1 — Shared Architecture (historical plan)

### 1.1 The three faces, one core

```
                    ┌─────────────────────┐
                    │   braveduck core     │   (Go packages, SQLite)
                    │ jobs / rating / apply │
                    │ / cv / scraping       │
                    └──────────┬──────────┘
              ┌────────────────┼────────────────┐
              │                │                │
      braveduck <cmd>   braveduck mcp     braveduck serve
      (CLI commands)    (MCP tools for    (embedded web UI,
                         Claude Code/      localhost, REST
                         Codex/agy)        API underneath)
```

- **One Go binary.** `go install` / brew / GitHub release. No server, no Docker
  required for a user to run it.
- **SQLite** (not Postgres) — local-first, one file, zero config. Lives at
  `~/.braveduck/braveduck.db` (path overridable via `BRAVEDUCK_HOME`).
- **The web UI's HTML/CSS/JS is embedded in the binary** via Go's `embed.FS` —
  `braveduck serve` needs no separate deploy step.
- **`braveduck mcp` and `braveduck serve`'s REST API are both thin adapters**
  over the same core package calls. No duplicated business logic.

### 1.2 Login model — "hold a session, never a password"

This is the part that makes local-first actually safe. Two supported modes:

**Mode A — Managed login (default)**
- `braveduck login topcv` (and `login vnw`, `login joboko`, `login careerlink`)
  opens a real, visible Chromium window to the platform's actual login page.
- The user logs in themselves — password, OTP, captcha, whatever the site
  requires. **braveduck never sees or stores the password.**
- On success, braveduck captures the resulting cookies/session and persists
  them **encrypted at rest** (see 1.4) in the local SQLite/`~/.braveduck/`
  data dir, keyed per platform.
- Later commands (`scrape`, `apply`, `status-sync`) reuse that session
  headlessly via CDP. When it expires, the user re-runs `login`.

**Mode B — Attach to the user's own running Chrome**
- Power-user path: connect via CDP to a Chrome the user is already logged
  into (same trick as `browser-harness`). Zero profile management, lowest
  bot-detection footprint, no separate encrypted-session storage needed for
  that platform (it's live in their own browser).

Both modes reuse the same downstream apply/scrape code — only how the
session is obtained differs.

**Explicitly rejected:** auto-filling stored username/password. It reintroduces
the exact liability local-first is meant to avoid, and breaks on OTP/captcha.

### 1.3 Local server security (non-optional, `braveduck serve` + `mcp`)

- Bind **`127.0.0.1` only** — never `0.0.0.0` — so nothing off-machine can
  reach it.
- Generate a **per-run token** on startup (printed to terminal / put in the
  URL braveduck opens), required on every request. Prevents another local
  process or a malicious webpage from hitting `localhost:PORT` (DNS-rebinding
  / CSRF-on-localhost class of bug).
- Same token model for the MCP server's local transport.

### 1.4 Data at rest

- Session cookies encrypted with a key derived from the OS keychain
  (`keyring` — macOS Keychain / Windows Credential Manager / Linux
  Secret Service), falling back to a passphrase-derived key if no keychain
  is available. Never plaintext session data on disk.
- Everything else (job listings, scores, notes) is plain SQLite — it's the
  user's own data on their own disk, no special handling needed.

### 1.5 REST API contract (the seam between opencode's backend and agy's UI)

`braveduck serve` exposes this JSON API on `127.0.0.1:<port>` (token via
`Authorization: Bearer <token>` header or `?token=` query param for simple
`fetch()` calls from the embedded UI). This is the **one thing both builders
must agree on and not diverge from independently** — if it needs to change,
update this doc first.

```
GET    /api/jobs                    list jobs (query: status, platform, sort)
GET    /api/jobs/:id                single job detail
POST   /api/jobs                    add job (paste JD or URL)
PATCH  /api/jobs/:id                update fields (status, pinned, keep, notes...)
DELETE /api/jobs/:id                delete
POST   /api/jobs/:id/rate           trigger AI scoring (body: {model?})
POST   /api/jobs/:id/rate/ask       ask an additional model for this job
POST   /api/jobs/:id/cv             generate/regenerate tailored CV
GET    /api/jobs/:id/cv.pdf         download the CV
POST   /api/jobs/:id/draft          draft/redraft application email
POST   /api/jobs/:id/draft/approve  approve + send the draft
POST   /api/jobs/:id/draft/reject
POST   /api/jobs/:id/apply          trigger the platform apply engine
POST   /api/jobs/:id/keep           exempt from auto-clear
POST   /api/jobs/:id/pin

GET    /api/stats                   funnel counts + interview-rate widget data
GET    /api/crawl-status            per-source last-run/health
POST   /api/crawl/:source/retry

GET    /api/platforms               connection status per platform (topcv/vnw/...)
POST   /api/platforms/:name/login   kick off Mode-A managed login (opens browser)
DELETE /api/platforms/:name/login   disconnect / clear session

GET    /api/rating-config           current default model + A/B config
PUT    /api/rating-config
GET    /api/jev                     Jev available + this user's opt-out
PUT    /api/jev                     set the opt-out (body: {opt_out})
GET    /api/keywords                crawler keyword lists
PUT    /api/keywords

GET    /api/events                  SSE stream (mirrors current live-update behavior)
GET    /api/activity                recent activity log (for the 🔔 panel)
```

Response shapes mirror the fields already enumerated in
`career-page-functional-spec.md` §11 (title, company, salary, status, score*,
expires_at, apply_state, cv_*, draft_*, discovery_source, company_*, etc.) —
reuse those field names verbatim so the UI work already validated against
mock data ports over directly.

---

## Part 2 — Backend / CLI / MCP (historical plan; assign to **opencode**)

### 2.1 Stack

- **Go** 1.23+. `net/http` + `chi` for routing. No heavy framework.
- **SQLite** via `mattn/go-sqlite3` or `modernc.org/sqlite` (pure-Go, no cgo —
  prefer this for easier cross-compilation of release binaries).
- **`sqlc`** to generate typed Go from hand-written SQL — no ORM.
- **`goose`** or **`golang-migrate`** for migrations.
- **`chromedp`** for local Chrome/CDP control (login capture + scrape/apply) —
  same underlying protocol as `browser-harness`, just Go instead of Python.
- **MCP:** `mark3labs/mcp-go` (or the official Go MCP SDK if stable) to expose
  the tool list below.
- **Session encryption:** `99designs/keyring` (cross-platform OS keychain).

### 2.2 Core packages (rough shape)

```
/cmd/braveduck/          main.go — cobra CLI root, wires subcommands
/internal/core/
  jobs/                  CRUD, status transitions, expires_at grammar (port
                         directly from src/lib/jobExpiry.ts logic)
  rating/                multi-model scoring, A/B orchestration, dealbreakers
  cv/                    CV tailoring (calls out to an LLM), PDF render
  draft/                 email drafting + approve/send
  apply/                 per-platform apply engines (topcv, vnw, joboko,
                         careerlink) — port logic from the existing Python
                         apply skills, now driving chromedp instead
  session/               Mode A/B login capture, encrypted persistence
  scrape/                deadline + salary detail-page scraping (port
                         topcv_detail.py logic), public discovery (SerpAPI)
/internal/api/            REST handlers implementing the §1.5 contract
/internal/mcp/             MCP tool implementations (thin wrappers over core)
/internal/db/              sqlc-generated code + migrations
/web/                      embedded UI build output (agy's deliverable lands
                         here; go:embed picks it up)
```

### 2.3 SQLite schema (v1 — port of the current `job_listings` shape)

Carry over the existing field set (it's already battle-tested — see
functional-spec §11), adapted to SQLite conventions:

```sql
CREATE TABLE jobs (
  id                    INTEGER PRIMARY KEY AUTOINCREMENT,
  title                 TEXT NOT NULL,
  company               TEXT NOT NULL,
  url                   TEXT,
  location              TEXT,
  salary                TEXT,
  skills                TEXT,                 -- comma-separated, as today
  status                TEXT NOT NULL DEFAULT 'saved', -- saved/waiting/applied/interview/offer/closed
  pinned                INTEGER NOT NULL DEFAULT 0,
  keep                  INTEGER NOT NULL DEFAULT 0,
  notes                 TEXT,

  jd_summary            TEXT,
  jd_ai_summary         TEXT,
  jd_full               TEXT,

  discovery_source      TEXT,                 -- topcv/vietnamworks/joboko/careerlink/serpapi/linkedin/paste
  saved_at              TEXT NOT NULL,

  score                 REAL,
  score_letter          TEXT,
  score_status          TEXT,                 -- pending/scored/failed
  score_reasoning       TEXT,

  apply_method          TEXT,                 -- email/on-site
  apply_state           TEXT,                 -- queued/filling/cooldown/failed/manual
  apply_next_at         TEXT,
  apply_detail          TEXT,

  cv_path               TEXT,
  cv_status             TEXT,
  cv_version            INTEGER,
  cv_generated_at        TEXT,

  draft_email           TEXT,
  draft_status          TEXT,
  draft_notes           TEXT,
  contact_email         TEXT,

  expires_at            TEXT,                 -- grammar: NULL / 'unknown' / 'expire:ISO' / 'applied:ISO'
  followup_sent_at      TEXT,

  topcv_status          TEXT,
  vnw_status             TEXT,

  company_active_date   TEXT,                 -- business register: YYYY-MM-DD / 'not_found' / 'no_date' / NULL (not looked up)
  company_distance_km   REAL,
  company_geo_status    TEXT,
  company_masothue_url  TEXT,                 -- the company's register page (or its search); JSON company_info_url
  company_masothue_name TEXT,                 -- its registered name; JSON company_legal_name
  company_tax_code      TEXT,                 -- migration 10
  company_reg_status    TEXT,                 -- migration 10: the register's status words

  created_at             TEXT NOT NULL,
  updated_at             TEXT NOT NULL
);

CREATE TABLE job_ratings (        -- per-model A/B ratings, one row per (job, model)
  job_id     INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
  model      TEXT NOT NULL,
  status     TEXT NOT NULL,       -- pending/scored/failed
  score      REAL,
  score_letter TEXT,
  score_reasoning TEXT,
  PRIMARY KEY (job_id, model)
);

CREATE TABLE platform_sessions (   -- encrypted session blobs, one per platform
  platform    TEXT PRIMARY KEY,   -- topcv/vietnamworks/joboko/careerlink
  session_enc BLOB NOT NULL,
  created_at  TEXT NOT NULL,
  expires_hint TEXT
);

CREATE TABLE crawl_runs (
  name TEXT PRIMARY KEY,
  last_success_date TEXT,
  last_run_at TEXT
);

CREATE TABLE keywords ( ... );     -- crawler keyword lists, per source
CREATE TABLE rating_config ( ... ); -- default model + A/B model set
```

### 2.4 CLI command surface (cobra)

```
braveduck init                          detect + wire Claude Code/Codex/agy MCP config
braveduck login <platform>              Mode A managed login
braveduck login <platform> --attach     Mode B: attach to running Chrome
braveduck logout <platform>

braveduck add <url|-->                  add a job (URL or piped JD text)
braveduck list [--status=] [--platform=]
braveduck show <id>
braveduck rate <id> [--model=]
braveduck cv <id>
braveduck draft <id>
braveduck apply <id>
braveduck status <id> <stage>

braveduck crawl [--source=]             run public-discovery crawlers now
braveduck sync <platform>               status-sync (recruiter views, closed jobs)

braveduck serve [--port=]               local web UI
braveduck mcp                           MCP server (stdio, for CLI-tool config)
braveduck doctor                        env/session/health check
```

### 2.5 MCP tool list (exposed by `braveduck mcp`)

Mirrors the REST API 1:1 so behavior is identical whether driven by a human
via the UI or an AI agent via MCP:

```
list_jobs, get_job, add_job, update_job, delete_job,
rate_job, ask_model, generate_cv, draft_email, approve_draft, reject_draft,
apply_job, pin_job, keep_job, mark_followed_up,
get_stats, get_crawl_status, retry_crawl,
list_platforms, connect_platform, disconnect_platform,
get_rating_config, set_rating_config,
get_keywords, set_keywords
```

Each tool's input/output schema should match the REST contract's request/
response bodies — don't invent a second shape.

### 2.6 Porting priorities (don't re-derive logic that's already correct)

Port these directly from the existing TypeScript/Python — the *logic* is
proven, only the language changes:
- `expires_at` grammar + `parseExpiry`/`expiryState`/`appliedState` (jobExpiry.ts)
- Dealbreaker detection (textDealbreakers/geoDealbreakers)
- Interview-rate / morale calculation (successRate)
- TopCV detail scraping (topcv_detail.py → chromedp)
- Apply engines per platform (the 4 existing Python skills → Go + chromedp)

### 2.7 Explicitly out of scope for v1

- No multi-user auth, no hosted mode, no Postgres.
- No auto-fill of platform passwords.
- n8n-based workflows (follow-up email, interview detector) — port the *logic*
  into Go jobs later; don't take a dependency on n8n in the OSS tool.

---

## Part 3 — UI (historical plan; assign to **agy**)

### 3.1 What to build

A static frontend (plain HTML/CSS/vanilla JS, or `templ`+HTMX server-rendered
partials — either is fine, pick whichever fits how it'll be embedded) that:

- Reproduces the **Career kanban board** exactly as scoped in
  `career-page-functional-spec.md` (attached — every feature, badge, panel,
  and interaction is enumerated there; this is the source of truth for
  *what* to build).
- Uses the **Airtable-style visual design** already validated and approved —
  reference file: the final mockup at `agy-airtable-final.html` (sober
  editorial: white canvas, dark-ink type, near-black pill primary CTAs, white
  outlined secondaries, coral/dark-green/peach/navy signature accents used as
  tasteful badge/callout colors, 20px/bold column titles — that fix is already
  baked in, keep it).
- Talks to the backend **only** through the REST API defined in §1.5 above.
  Don't invent extra endpoints; if something's missing, flag it back rather
  than guessing a shape.
- Ships as static assets (`/web/dist` or similar) that opencode's Go binary
  will `go:embed`. No Node build step required *at runtime* — a build step to
  *produce* the static assets (Vite, esbuild, whatever) is fine, as long as
  the output is plain files.

### 3.2 Constraints (learned the hard way this session)

- **Do not drift into a marketing/landing-page aesthetic.** This is an
  internal dashboard/tool, not a SaaS homepage. No "Sign up free", no
  pricing sections, no testimonials.
- **Single responsibility per pass** — if asked for a targeted tweak (e.g.
  "make column titles bolder"), edit the existing files in place; don't
  regenerate the whole app from scratch as a side effect.
- Keep it framework-light if possible (plain HTML/CSS/JS embeds most simply);
  if a framework is used, the *build output* must still be static files with
  no runtime Node server.
- Real-time updates: implement against `GET /api/events` (SSE) the same way
  the current board does (see functional-spec §9) — badges update in place,
  no full-page reload on background changes.
- Local-only concerns (the `Authorization`/token requirement in §1.3) should
  be handled transparently — token is injected into the page by the Go
  server at serve-time (e.g. a small inline `<script>window.__TOKEN__=...`),
  not something the user manages.

### 3.3 Inputs to hand agy

1. `career-page-functional-spec.md` — full feature/purpose spec.
2. The Airtable mockup HTML (`agy-airtable-final.html`) — visual reference,
   titles-fixed version.
3. This doc's §1.5 (REST API contract) — the data contract to build against.
4. If the real backend isn't up yet, agy should build against a small mock
   JSON server or static fixtures matching the same shapes, then swap the
   base URL once opencode's API is live.

---

## Open decisions at kickoff (historical; since resolved — name kept, MIT, public repo)

1. **Project name** — keep `braveduck-cli`, or rename now that it's a fresh
   public repo (clean break from the personal "braveduck" branding)?
2. **License** — MIT/Apache-2.0 for community adoption (matches Impeccable's
   choice)?
3. **Repo home** — new public GitHub repo, separate from the personal-assistant
   monorepo entirely (per your "completely separate web app" framing)?
