package crawl

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/scrape"
)

const nghienOrigin = "https://nghien.ai"

var (
	nghienLink     = regexp.MustCompile(`(?i)<a\b[^>]*?\shref\s*=\s*["'](/v/[a-z0-9-]+)/?(?:[?#][^"']*)?["']`)
	ErrRateLimited = errors.New("HTTP 429: site rate limit reached")
)

// NghienAI uses the public search results and each posting's JSON-LD.
type NghienAI struct {
	client *http.Client
	delay  time.Duration
	next   time.Time
	known  func(string) bool
}

func NewNghienAI() *NghienAI {
	client := scrape.NewPublicClient()
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || req.URL.Host != "nghien.ai" || len(via) >= 5 {
			return http.ErrUseLastResponse
		}
		return nil
	}
	return &NghienAI{client: client, delay: time.Second}
}

func (c *NghienAI) Name() string                      { return "nghienai" }
func (c *NghienAI) SkipKnown(known func(string) bool) { c.known = known }

func (c *NghienAI) Search(ctx context.Context, query string) ([]Listing, error) {
	var listings []Listing
	seen := make(map[string]bool)
	var firstErr error
	for page := 1; page <= 2; page++ {
		path := fmt.Sprintf("/viec-lam?q=%s&sort=newest&page=%d", url.QueryEscape(query), page)
		body, err := c.get(ctx, path)
		if err != nil {
			return listings, err
		}
		links := nghienLink.FindAllStringSubmatch(body, -1)
		if len(links) == 0 {
			if strings.Contains(body, "Chưa có tin phù hợp") {
				break
			}
			return listings, errors.New("nghienai: unrecognized search results")
		}
		for _, link := range links {
			if len(seen) >= 20 {
				break
			}
			u := nghienOrigin + link[1]
			if seen[u] {
				continue
			}
			seen[u] = true
			if c.known != nil && c.known(u) {
				listings = append(listings, Listing{URL: u})
				continue
			}
			detail, err := c.get(ctx, link[1])
			if ctx.Err() != nil {
				return listings, ctx.Err()
			}
			if errors.Is(err, ErrRateLimited) {
				return listings, err
			}
			jp, ok := scrape.ExtractJobPosting(detail)
			if err == nil && (!ok || jp.Title == "") {
				err = errors.New("nghienai: missing JobPosting or title")
			}
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			listings = append(listings, Listing{
				Title: jp.Title, Company: jp.Company, URL: u, Location: jp.Location,
				Salary: jp.Salary, Skills: jp.Skills, Description: jp.Description,
				Deadline: jp.Deadline, Email: jp.Email,
			})
		}
		if len(seen) >= 20 || !strings.Contains(body, `aria-label="Trang sau"`) {
			break
		}
	}
	if len(listings) == 0 {
		return nil, firstErr
	}
	return listings, nil
}

func (c *NghienAI) get(ctx context.Context, path string) (string, error) {
	if wait := time.Until(c.next); wait > 0 {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(wait):
		}
	}
	c.next = time.Now().Add(c.delay)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, nghienOrigin+path, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "braveduck (+https://github.com/khangpworking/braveduck-cli)")
	req.Header.Set("Accept-Language", "vi,en;q=0.8")
	resp, err := c.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("nghienai: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return "", ErrRateLimited
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("nghienai: HTTP %d", resp.StatusCode)
	}
	const maxBytes = 4 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if len(body) > maxBytes {
		return "", errors.New("nghienai: page too large")
	}
	return string(body), err
}
