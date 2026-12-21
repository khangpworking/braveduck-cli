package cvdoc

import (
	_ "embed"
	"encoding/base64"
	"fmt"
	"strings"
)

// Bundled fonts: Noto Sans / Noto Serif / Noto Sans Mono, subset to Latin,
// Latin Extended and Vietnamese (U+1E00–1EFF plus combining marks), so the
// PDF renders identically on any machine, including the browser-service
// mode, with full Vietnamese diacritics. Noto fonts are © Google LLC,
// licensed under the Apache License 2.0; see fonts/LICENSE and
// fonts/README.md for provenance and the subsetting command.

//go:embed fonts/NotoSans-Regular.woff2
var notoSansRegular []byte

//go:embed fonts/NotoSans-Bold.woff2
var notoSansBold []byte

//go:embed fonts/NotoSans-Italic.woff2
var notoSansItalic []byte

//go:embed fonts/NotoSans-BoldItalic.woff2
var notoSansBoldItalic []byte

//go:embed fonts/NotoSerif-Regular.woff2
var notoSerifRegular []byte

//go:embed fonts/NotoSerif-Bold.woff2
var notoSerifBold []byte

//go:embed fonts/NotoSerif-Italic.woff2
var notoSerifItalic []byte

//go:embed fonts/NotoSansMono-Regular.woff2
var notoMonoRegular []byte

//go:embed fonts/NotoSansMono-Bold.woff2
var notoMonoBold []byte

type fontFace struct {
	family string
	weight int
	style  string
	data   []byte
}

var fontFamilies = map[string][]fontFace{
	"sans": {
		{"BraveDuck Noto Sans", 400, "normal", notoSansRegular},
		{"BraveDuck Noto Sans", 700, "normal", notoSansBold},
		{"BraveDuck Noto Sans", 400, "italic", notoSansItalic},
		{"BraveDuck Noto Sans", 700, "italic", notoSansBoldItalic},
	},
	"serif": {
		{"BraveDuck Noto Serif", 400, "normal", notoSerifRegular},
		{"BraveDuck Noto Serif", 700, "normal", notoSerifBold},
		{"BraveDuck Noto Serif", 400, "italic", notoSerifItalic},
	},
	"mono": {
		{"BraveDuck Noto Sans Mono", 400, "normal", notoMonoRegular},
		{"BraveDuck Noto Sans Mono", 700, "normal", notoMonoBold},
	},
}

// fontFaceCSS embeds the chosen family as data URIs: no external requests,
// no dependence on fonts installed where Chromium runs.
func fontFaceCSS(font string) string {
	var b strings.Builder
	for _, f := range fontFamilies[font] {
		fmt.Fprintf(&b, "@font-face{font-family:'%s';font-weight:%d;font-style:%s;src:url(data:font/woff2;base64,%s) format('woff2')}\n",
			f.family, f.weight, f.style, base64.StdEncoding.EncodeToString(f.data))
	}
	return b.String()
}
