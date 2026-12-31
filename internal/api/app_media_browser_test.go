//go:build browser

package api

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/khangpworking/braveduck-cli/internal/service"
)

func TestAppPostingImagesAndWorkMap(t *testing.T) {
	t.Setenv("BRAVEDUCK_LANG", "en")
	t.Setenv(service.MapsEmbedKeyEnv, "")
	jobs := appJobs()
	jobs[0].Location = "Bạch Mai & Q1"
	jobs[1].Location = "Other workplace"
	jobs[0].DiscoverySource = "facebook"
	jobs[0].Images = []string{"https://scontent.fna.fbcdn.net/one.jpg", "https://scontent.fna.fbcdn.net/two.jpg"}
	_, _, url := appBoard(t, jobs)
	p := launchBrowser(t).MustPage("")
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAusB9Y9Zl4YAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	hijack(t, p, "https://*.fbcdn.net/*", func(h *rod.Hijack) { h.Response.SetHeader("Content-Type", "image/png").SetBody(png) })
	p.MustSetViewport(1280, 844, 1, false).MustNavigate(url).MustWaitLoad()
	const show = "Show the workplace on Google Maps"
	p.MustElementR("button", show)
	if p.MustHas("iframe") || p.MustEval(`()=>[...document.querySelectorAll("button")].filter(b=>b.innerText.includes("Show the workplace on Google Maps")).length`).Int() != 1 {
		t.Fatal("expected one map control and no iframe before click")
	}
	p.MustElementR("button", show).MustClick()
	link := p.MustElementR("a", "Open the workplace in Google Maps")
	if !strings.HasSuffix(*link.MustAttribute("href"), "api=1&query=B%E1%BA%A1ch+Mai+%26+Q1") {
		t.Fatal("unexpected workplace URL")
	}
	p.MustElement("button[aria-label='Open picture 1 of 2']").MustClick()
	p.MustElement("[role=dialog]")
	p.Keyboard.MustType(input.ArrowRight)
	p.MustElement("[role=dialog][aria-label='Picture 2 of 2']")
	p.Keyboard.MustType(input.Escape)
	p.MustWait(`()=>!document.querySelector('[role=dialog]')`)
	p.MustElementR("[data-job]", "Cashier").MustClick()
	p.MustElement("section[aria-label='Cashier']")
	p.MustElementR("button", show)
	if p.MustHas("img[src*='fbcdn.net']") {
		t.Fatal("pictures persisted on a different job")
	}
}
