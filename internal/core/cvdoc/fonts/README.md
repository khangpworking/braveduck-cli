# Bundled CV fonts

Noto Sans, Noto Serif and Noto Sans Mono (Regular/Bold/Italic as listed in
`../fonts.go`), subset with fontTools `pyftsubset` to Latin, Latin Extended,
combining diacritics and Vietnamese:

    pyftsubset <Noto*.ttf> --flavor=woff2 \
      --unicodes="U+0000-00FF,U+0100-024F,U+0300-036F,U+1E00-1EFF,U+2000-206F,U+20A0-20BF,U+2190-21FF,U+2212,U+2022,U+00B7" \
      --layout-features='kern,liga,tnum' --desubroutinize

Source: the `noto-fonts` package on the build machine
(`/usr/share/fonts/noto/Noto*.ttf`), 17 December 2026.
License: Apache License 2.0 (see `LICENSE` in this directory).
Noto fonts are © Google LLC. The subset files are embedded in the binary
and inlined into print HTML as data URIs; no font is fetched at runtime.
