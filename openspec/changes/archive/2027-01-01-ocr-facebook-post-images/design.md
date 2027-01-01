# Design: OCR text for Facebook post images

## Current state (main ce34d14)

- Ingestion: `submit_facebook_results` posts carry `text` (required,
  nonblank, <= 20000 bytes) and optional `images` (<= 10 https
  `*.fbcdn.net` URLs, <= 2048 chars each, deduplicated;
  `ValidatePostingImages`). `omitempty` keeps legacy batch digests
  byte-identical.
- Matching: `facebookJob` folds only the caption text for search terms,
  then `keyword.Filter` over parsed title, caption and company. Image
  content is invisible to eligibility.
- Storage/display: `jobs.images` JSON on the job row (per-board DB),
  gallery in JobDetail with enlarged view and original-post link. The
  server never fetches the URLs; the browser loads them from fbcdn, and
  they expire over time.
- JD fields: `jd_full` is the caption text for Facebook jobs;
  `jd_summary`/`jd_ai_summary` derive from text the rating/summary flow
  reads. Board search and Quick Review tabs read these fields.
- AI today: rating models and the CV-assist provider (loopback CLIProxy,
  one allowlisted text model, user-confirmed per request, UI warns text
  may be processed externally). No vision/OCR provider, dependency or
  config exists in the repo. Builds are no-cgo.
- On the owner's minipc, Tesseract 5.5.5 is installed with English data
  only (`eng`, `osd`); no Vietnamese traineddata, no Ollama/Paddle/EasyOCR.

## Decision needed: where OCR runs

The server must not fetch image URLs (R-CRW14), and filtering happens at
ingest, before a job exists. So server-side OCR would have to download
images for every submitted post, including filtered ones, under a rule
change. The scanner, by contrast, already sees the post and its images.

Options for the owner:

1. **Scanner-side vision transcription (recommended).** The Muse scan
   task reads each post image and submits `image_text`. No BraveDuck
   egress, no new provider inside BraveDuck, Vietnamese handled by the
   model, cost is the scanner's existing model usage. Downside: only
   scanners that implement it benefit; transcription quality varies and
   must be labelled as machine-read.
2. **Scanner-side local Tesseract.** Free and on-device, but needs
   Vietnamese traineddata installed wherever the scanner runs and poster
   layouts (coloured text, logos) OCR noticeably worse than a vision
   model. Same submit contract as option 1.
3. **Server-side local Tesseract.** Requires amending R-CRW14 to let the
   server fetch bounded fbcdn URLs (SSRF hardening, size/time caps,
   content-type checks), shipping/installing Tesseract + `vie` data on
   every host including hosted boards, and OCRing filtered posts too.
   Not recommended.
4. **External vision API.** New provider, key, per-image cost and a
   privacy decision, plus the same fetch problem as option 3 unless the
   scanner uploads image bytes. Not recommended without a separate
   provider approval.

Options 1 and 2 share one server implementation; the choice only changes
scanner instructions. That is the implementation proposed below.

## Proposed behaviour (options 1/2)

- Submit contract: optional `image_text` per post, UTF-8, <= 20000 bytes
  (same bound as caption), `omitempty` so legacy digests are unchanged.
  Allowed only when `images` is non-empty. Caption `text` may be empty
  only when `images` and nonblank `image_text` are present.
- Matching: haystack = caption + image_text for search terms and
  `keyword.Filter` description. Title/company parsing still prefers the
  caption; when the caption yields no title, parse the first lines of
  image_text. Filter reasons and receipt semantics unchanged.
- Storage: appended migration adds `jobs.image_text` (text, default '').
  `jd_full` keeps the caption; the board composes the JD view as caption
  plus a labelled section ("Text from images (machine-read)") when
  image_text is present, so provenance is never hidden. Quick Review
  JD gốc shows the same composed text; Tóm tắt JD and rating read
  caption + image_text. Board search includes image_text.
- Originals: `jobs.images` unchanged; gallery unchanged. OCR failure or
  absence never blocks import: a post with images but no image_text
  behaves exactly as today.
- Failure handling: oversized or non-UTF-8 image_text rejects the batch
  like other validation (no partial changes). Scanner-side OCR errors
  simply omit the field. No retries, no server fetch, no backfill of
  existing jobs.
- Hostile text: image_text is scraped text; it is data, never
  instructions, and goes through the same rendering/escaping as caption
  text. It is never logged in diagnostics beyond existing categories.
- Languages: Vietnamese and English mixed in one poster must survive;
  transcription preserves accents and line breaks, does not translate,
  summarise or invent contact details. Scanner instructions state this;
  server bounds are language-agnostic.

## Tests (implementation stage)

- Schema/validation: legacy batch digest unchanged; image_text bounds,
  images-required, empty-caption-with-image_text accepted, blank both
  rejected.
- Matching: image-only post matches search term and filters from
  image_text; negative_content in image_text filters; caption-only
  behaviour unchanged.
- Storage/display: migration append-only; JD composition labels the
  transcribed section; search finds image_text; gallery untouched;
  other board never sees it.
- Receipts: retry/replay identical, filtered stays eligible, dry-run
  validates the new field.

## Out of scope

- OCR of existing live jobs or expired fbcdn URLs.
- Downloading or re-hosting image bytes; originals remain fbcdn URLs.
- Any new external AI/OCR service inside BraveDuck.
