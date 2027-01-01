## Why

Facebook recruitment posts often carry the whole job description inside
images (a poster or screenshot) with a one-line caption. Today R-CRW14 keeps
the bounded fbcdn image URLs for viewing, but eligibility, keyword filters,
search, rating and summaries see only the caption text. An image-only post
is filtered as `no_search_match`, and one that slips through shows an almost
empty JD. The owner has approved proposing OCR for these images so the text
in them can be searched, read and represented in the job description, with
the original images preserved.

## What Changes

- Propose scanner-side OCR: the scanner that already reads the public post
  transcribes its images and submits the result as a new optional,
  bounded `image_text` field per post. The server still never opens
  Facebook or fetches an image URL (R-CRW14 unchanged on that point), so no
  new egress, SSRF surface or image download is added to BraveDuck.
- The server treats `image_text` as untrusted post text: it joins the
  search/filter haystack, is stored in its own column, and is shown in the
  JD as a clearly labelled transcribed section. Original image URLs stay
  stored and viewable exactly as today.
- A post whose caption is empty but which carries images and transcribed
  text becomes submittable; today it is rejected for blank text.
- No OCR provider is approved yet. This change asks the owner to choose
  where transcription happens (see design.md): scanner-side vision model,
  scanner-side local Tesseract (Vietnamese data), server-side local
  Tesseract, or an external vision API. Implementation starts only after
  that choice; nothing is sent to any new external service by this
  proposal.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `job-discovery`: R-CRW14 gains transcribed image text as part of
  eligibility, storage and display, under the same bounds and board
  isolation as the images themselves.

## Impact

- Muse submit schema and digest: one optional field, `omitempty`, so
  legacy batches keep byte-identical digests and replay their receipts.
- Storage: one appended migration (`jobs.image_text`), per-board like
  `jobs.images`.
- Privacy/cost: depends on the provider choice. Scanner-side options add
  no new data flow inside BraveDuck; the images are public-group posts the
  scanner already reads. Server-side or external-API options would need
  the server to fetch fbcdn URLs (a rule change) and are not recommended.
- Existing live jobs are not OCRed by this change; backfill, if wanted, is
  a separate owner decision because fbcdn URLs expire.
