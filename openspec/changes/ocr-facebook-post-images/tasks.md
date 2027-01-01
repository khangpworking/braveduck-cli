## 1. Owner decision

- [x] 1.1 Owner chooses the OCR provider path in design.md (scanner-side
  vision, scanner-side local Tesseract, server-side Tesseract, or external
  vision API), including its privacy and cost terms. No implementation
  before this choice.

## 2. Implementation (after 1.1)

- [x] 2.1 Add optional bounded `image_text` to the Muse submit schema and
  validation, preserving legacy batch digests; allow empty caption only
  with images and transcribed text.
- [x] 2.2 Append the `jobs.image_text` migration; store per board.
- [x] 2.3 Include image_text in search/filter matching, board search,
  rating and summary inputs; compose the JD with a labelled machine-read
  section in JobDetail and Quick Review.
- [x] 2.4 Update scanner instructions for transcription (preserve accents
  and line breaks, no translation or invention, omit on failure).
- [x] 2.5 Tests: schema/digest, bounds, image-only matching, negative
  filters, storage isolation, JD labelling, receipt replay, dry-run.
- [x] 2.6 Rebuild embedded board and generated types in the same commit;
  web tests, lint, typecheck, Go and browser checks green.
- [x] 2.7 READY FOR OWNER REVIEW. Merge, deploy and any backfill of
  existing jobs each wait for separate owner approval.
