package crawl

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type nghienTransport func(*http.Request) (int, string)

func (f nghienTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	code, body := f(r)
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func TestNghienAISearch(t *testing.T) {
	c := NewNghienAI()
	c.delay = 0
	c.SkipKnown(func(u string) bool { return u == "https://nghien.ai/v/old" })
	term := "Tự động & AI+"
	c.client.Transport = nghienTransport(func(r *http.Request) (int, string) {
		if r.URL.Scheme != "https" || r.URL.Host != "nghien.ai" {
			t.Fatal(r.URL)
		}
		switch r.URL.Path {
		case "/viec-lam":
			q := r.URL.Query()
			if q.Get("q") != term || q.Get("sort") != "newest" {
				t.Fatalf("unexpected search %s", r.URL)
			}
			switch q.Get("page") {
			case "1":
				return 200, `<a href="/v/old">Known</a><a class="job-row" href="/v/one?utm_source=home">One</a>
				<a href="//evil.example/v/fake">external</a><a href="/v/../../admin">bad</a>
				<button aria-label="Trang sau"></button>`
			case "2":
				return 200, `<a href="/v/one/">Again</a><a href="/v/two">Two</a><button aria-label="Trang sau"></button>`
			}
		case "/v/one", "/v/two":
			return 200, fmt.Sprintf(`<script type="application/ld+json">{"@type":"JobPosting","title":"Kỹ sư %s","hiringOrganization":{"name":"Duck"},"description":"\u003cp>AI engineering\u003c/p>","jobLocation":{"address":{"addressLocality":"Hà Nội"}}}</script>`, r.URL.Path)
		}
		t.Fatalf("unexpected request %s", r.URL)
		return 404, ""
	})
	got, err := c.Search(t.Context(), term)
	if err != nil || len(got) != 3 || got[0].URL != "https://nghien.ai/v/old" || got[1].URL != "https://nghien.ai/v/one" || got[2].URL != "https://nghien.ai/v/two" || got[2].Title != "Kỹ sư /v/two" || got[2].Company != "Duck" || got[2].Location != "Hà Nội" || got[2].Description != "AI engineering" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestNghienAIOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		code       int
		wantErr    bool
	}{
		{"empty", `<p>Chưa có tin phù hợp</p>`, 200, false},
		{"unrecognized", `<html>Checking your browser</html>`, 200, true},
		{"missing details", `<a href="/v/gone">Gone</a>`, 200, true},
		{"unavailable", "", 503, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewNghienAI()
			c.delay = 0
			c.client.Transport = nghienTransport(func(r *http.Request) (int, string) { return tc.code, tc.body })
			got, err := c.Search(t.Context(), "automation")
			if len(got) != 0 || (err != nil) != tc.wantErr {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
}

func TestNghienAIStopsOnRateLimitAndCancellation(t *testing.T) {
	c := NewNghienAI()
	c.delay = 0
	c.client.Transport = nghienTransport(func(r *http.Request) (int, string) {
		switch r.URL.Path {
		case "/viec-lam":
			return 200, `<a href="/v/first"></a><a href="/v/second"></a><a href="/v/third"></a>`
		case "/v/first":
			return 200, `<script type="application/ld+json">{"@type":"JobPosting","title":"First"}</script>`
		case "/v/second":
			return 429, ""
		}
		t.Fatalf("continued after 429: %s", r.URL)
		return 500, ""
	})
	got, err := c.Search(t.Context(), "AI")
	if !errors.Is(err, ErrRateLimited) || len(got) != 1 || got[0].Title != "First" {
		t.Fatalf("got %+v, %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c.next = time.Now().Add(time.Minute)
	if _, err := c.Search(ctx, "AI"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}
