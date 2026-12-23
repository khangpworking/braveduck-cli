# Visuals — hero, social preview, diagrams, screenshots

How braveduck's GitHub visuals are made, so they stay consistent and never
leak real data. Palette and type come from the board itself
(`web/src/index.css` design tokens, Inter Variable in-app); do not mine
`ui-reference-airtable.html` for colours — it is a foreign reference.

## Hero / banner

- Source: [`assets/hero.svg`](assets/hero.svg), `viewBox="0 0 1280 640"`,
  embedded at the top of the README with a relative path so GitHub renders
  it. One opaque artwork (brand-muted cream `#FEFCE8`, ink text) that reads
  on both GitHub light and dark themes — no transparency, no
  `prefers-color-scheme` variants, no external fonts or images, no script.
- Brand tokens (sRGB approximations of the oklch tokens in
  `web/src/index.css`): brand yellow `#FFB900` (duck, accents — never body
  text on white), brand-foreground `#461901` (text on yellow), warning
  `#BB4D00` (kicker, Today), success `#007A55`, grade A `#009966`,
  B `#00786F`, C `#FE9A00` (dark letter), F `#C10007`.
- The board mock reuses the landing page's made-up jobs
  (`web/src/landing/Preview.tsx`) verbatim — sample data, captioned as such
  in the README alt text. It is an illustration, not a screenshot.
- The duck is a drawn geometric mark, not the 🦆 emoji the app uses as its
  favicon/wordmark (emoji renders differently per OS).
- Check before committing: valid XML (`python3 -c` with
  `xml.etree.ElementTree`, or `xmllint --noout`). At 320 px wide (README on
  a phone) only the wordmark, duck and grade badges survive; body text is
  not legible at that size, which is acceptable because the README repeats
  everything in real text immediately below the hero.

## Social preview (1280×640)

GitHub's social preview accepts PNG/JPG/GIF under 1 MB, not SVG, and is set
by the repo owner in **Settings → Social preview** — it cannot be done from
the repo. To prepare it:

1. Render `assets/hero.svg` at exactly 1280×640, e.g.
   `rsvg-convert -w 1280 -h 640 docs/assets/hero.svg -o social-preview.png`.
2. Keep wordmark, tagline and duck inside the central 1120×560; some
   surfaces crop edges. The wordmark/tagline/duck do; the footer line sits
   on the crop boundary and is expendable in a crop. Do not add corner
   badges — they half-crop and look broken.
3. No URL, version number or date in the artwork — it goes stale.
4. Owner uploads the PNG in repo Settings. Until then, link shares fall
   back to GitHub's automatic card.

## Diagram style (Mermaid)

Diagrams live in ARCHITECTURE.md as Mermaid, which GitHub renders
natively. Keep them semantic-coloured and theme-agnostic: light fills with
ink text carry their own background on GitHub dark mode; the one braveduck
core node is brand yellow with dark text, faces (CLI/MCP/board) are ink
with white text, external systems (job sites, Jev/Clef, Sentry) are grey
with a dashed border, and every other node takes the shared `plain` class
(white fill, ink text, grey border) — unclassed nodes fall back to
Mermaid's default lavender, which clashes and shifts with GitHub's theme.
Edge labels are verbs, four words at most; no emoji
in node text. Every diagram gets a one-sentence caption carrying the
qualifiers (opt-out, default-on Sentry, hosted boundary) that a diagram
alone would over-claim.

## Screenshots — synthetic data only

**Never screenshot the real board.** It holds a live pipeline (companies,
pay, deadlines, application states), profile/CV, job-site login states and
rating keys. Cropping or blurring is not reliable redaction. Every shot
comes from a throwaway instance: fresh temp database (`--db` /
`BRAVEDUCK_DB` pointing at a temp dir), no job-site logins, no API keys
entered, no real CV or profile, notifications off, clean browser profile.

Synthetic data rules:

1. People: invented names only; no real name, email, phone or address
   anywhere, including the CV filename (`mau-cv.pdf`).
2. Companies/jobs: reuse the landing preview's invented set (Thực phẩm Hoa
   Sen Vàng, Logistics Cảng Xanh, May Thành Phát, Du lịch Sen Việt) and
   extend in the same obviously-generic style. No real employer, posting or
   URL — links point to `example.com` or are omitted.
3. Numbers: round invented pay and distances; grades spread A/B/C plus one
   F deal-breaker example. No real salary expectations.
4. Secrets: rating settings show the model choice with key fields empty or
   masked only — never a real key, account ID, token or "logged in as …".
5. Environment: URL bar shows only `127.0.0.1:8080`; no other tabs,
   bookmarks bar, desktop, taskbar clock or username in paths. Crop to the
   app viewport; terminal shots use a fresh shell with a `~ $` prompt.
6. If seeding a throwaway board proves impractical, do not fake it by
   editing the real board — fall back to the drawn mock in the hero,
   captioned as an illustration.

Seeding recipe for shots 1–2 (the hard ones): throwaway database, upload a
synthetic CV, add the three invented jobs as plain text, and get A/B/C
grades with reasons through the own-AI/MCP verdict path (`submit_rating`)
— never enter a real Jev/Clef key. The "8 days, no answer" follow-up needs
an applied date 8 days back; if that cannot be set through the CLI, seed
the throwaway database directly or drop that element from the shot. Do not
screenshot the real board to save time (rule 6).

Shot-list (PNG, sRGB, metadata stripped, alt text naming it a demo board
with sample jobs; keep each file under ~500 KB and display at most 880 px
wide in the README):

| # | Shot | Viewport | Must show |
|---|---|---|---|
| 1 | Board — Today | 1440×900 @2x, light | Today card (follow-up + deadline), graded list A/B/C, selected job beside it |
| 2 | Job detail — rating | 1440×900 @2x | A badge, "Great fit", rating reasons, deadline callout, Apply button |
| 3 | Settings — Rating | 1200×900 | Jev (default) / Clef / your-AI choice, empty key field |
| 4 | MCP/CLI terminal | 1200×675, dark | `claude mcp add braveduck -- braveduck mcp` plus one exchange, or `braveduck today` on the synthetic database |
| 5 | Get started | 1440×900 | Three-step card: CV → what you're looking for → search terms |

Redaction checklist before committing any shot: throwaway database
confirmed · no real names/companies/URLs · key fields empty · the
command's own output checked (paths/usernames) · no login
identity · clean URL bar, no extra tabs · no OS chrome, notifications or
clock · prompt/paths anonymised · metadata stripped · zoom to 200% and
re-scan corners and toasts · alt text says sample data.
