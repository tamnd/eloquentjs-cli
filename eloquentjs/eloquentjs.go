// Package eloquentjs is the library behind the ejs command line:
// the HTTP client, request shaping, and the typed data models for the
// Eloquent JavaScript book at https://eloquentjavascript.net.
//
// The Client here is the spine every command shares. It sets a real
// User-Agent, paces requests so a busy session stays polite, and retries the
// transient failures (429 and 5xx) that any public site throws under load.
package eloquentjs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// DefaultUserAgent identifies the client to eloquentjavascript.net. A real,
// honest User-Agent is both polite and the thing most likely to keep you
// unblocked.
const DefaultUserAgent = "ejs/dev (+https://github.com/tamnd/eloquentjs-cli)"

// ErrNotFound is returned when a resource cannot be found.
var ErrNotFound = errors.New("not found")

// Config holds constructor parameters.
type Config struct {
	BaseURL   string
	UserAgent string
	Rate      time.Duration
	Retries   int
	Timeout   time.Duration
}

// DefaultConfig returns sensible defaults.
func DefaultConfig() Config {
	return Config{
		BaseURL:   "https://eloquentjavascript.net",
		UserAgent: DefaultUserAgent,
		Rate:      200 * time.Millisecond,
		Retries:   5,
		Timeout:   30 * time.Second,
	}
}

// Chapter is a single chapter in the Eloquent JavaScript book.
type Chapter struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Part   string `json:"part"`
	URL    string `json:"url"`
}

// Client talks to eloquentjavascript.net over HTTP.
type Client struct {
	httpClient *http.Client
	baseURL    string
	userAgent  string
	rate       time.Duration
	retries    int
	mu         sync.Mutex
	last       time.Time
}

// NewClient returns a Client with the given config.
func NewClient(cfg Config) *Client {
	return &Client{
		httpClient: &http.Client{Timeout: cfg.Timeout},
		baseURL:    strings.TrimRight(cfg.BaseURL, "/"),
		userAgent:  cfg.UserAgent,
		rate:       cfg.Rate,
		retries:    cfg.Retries,
	}
}

// Get fetches url and returns the response body. It paces and retries according
// to the client's settings. The caller owns nothing extra; the body is read
// fully and closed here.
func (c *Client) Get(ctx context.Context, url string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt <= c.retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff(attempt)):
			}
		}
		body, retry, err := c.do(ctx, url)
		if err == nil {
			return body, nil
		}
		lastErr = err
		if !retry {
			return nil, err
		}
	}
	return nil, fmt.Errorf("get %s: %w", url, lastErr)
}

func (c *Client) do(ctx context.Context, url string) (body []byte, retry bool, err error) {
	c.pace()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "text/html")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, true, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return nil, true, fmt.Errorf("http %d", resp.StatusCode)
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, false, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("http %d", resp.StatusCode)
	}

	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, true, err
	}
	return b, false, nil
}

// pace blocks until at least Rate has passed since the previous request.
func (c *Client) pace() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rate <= 0 {
		return
	}
	if wait := c.rate - time.Since(c.last); wait > 0 {
		time.Sleep(wait)
	}
	c.last = time.Now()
}

func backoff(attempt int) time.Duration {
	d := time.Duration(attempt) * 500 * time.Millisecond
	if d > 5*time.Second {
		d = 5 * time.Second
	}
	return d
}

// Contents fetches the table of contents from the main page and returns chapters.
// It parses the HTML using only the strings stdlib.
// limit <= 0 returns all chapters.
func (c *Client) Contents(ctx context.Context, limit int) ([]Chapter, error) {
	rawURL := c.baseURL + "/"
	body, err := c.Get(ctx, rawURL)
	if err != nil {
		return nil, fmt.Errorf("contents: %w", err)
	}
	chapters := parseContents(string(body), c.baseURL)
	if limit > 0 && limit < len(chapters) {
		chapters = chapters[:limit]
	}
	return chapters, nil
}

// parseContents extracts chapters from the Eloquent JavaScript main page TOC.
//
// The TOC is an <ol class=toc> with entries like:
//
//	<li class="contents-intro"><a href="00_intro.html">Introduction</a>
//	<li>
//	  <h3>(Part 1: Language)</h3>
//	  <a href="01_values.html">Values, Types, and Operators</a>
//	</li>
//	<li><a href="02_program_structure.html">Program Structure</a>
//
// Parts are: Introduction (chapter 0), Language (1-12), Browser (13-19), Node.js (20-21).
func parseContents(html, baseURL string) []Chapter {
	// Find the <ol class=toc> block.
	tocStart := strings.Index(html, `<ol class=toc>`)
	if tocStart < 0 {
		tocStart = strings.Index(html, `<ol class="toc">`)
	}
	if tocStart < 0 {
		return nil
	}
	tocEnd := strings.Index(html[tocStart:], `</ol>`)
	if tocEnd < 0 {
		return nil
	}
	toc := html[tocStart : tocStart+tocEnd]

	var chapters []Chapter
	currentPart := "Introduction"
	num := 0

	lines := strings.Split(toc, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)

		// Detect part transitions from <h3>(Part N: Name)</h3>
		if strings.Contains(line, "<h3>") && strings.Contains(line, "Part") {
			inner := extractBetween(line, "<h3>", "</h3>")
			// inner looks like "(Part 1: Language)"
			inner = strings.TrimPrefix(inner, "(")
			inner = strings.TrimSuffix(inner, ")")
			// "Part 1: Language" -> take after ": "
			if idx := strings.Index(inner, ": "); idx >= 0 {
				currentPart = strings.TrimSpace(inner[idx+2:])
			}
			continue
		}

		// Chapter links: <a href="NN_slug.html">Title</a>
		// Skip if no href attribute.
		if !strings.Contains(line, `href="`) {
			continue
		}
		href := extractAttr(line, "href")
		if href == "" {
			continue
		}
		// Only local chapter files match the NN_slug.html pattern.
		if !isChapterHref(href) {
			continue
		}
		title := extractTagText(line, "a")
		if title == "" {
			continue
		}

		url := baseURL + "/" + href
		chapters = append(chapters, Chapter{
			Number: num,
			Title:  title,
			Part:   currentPart,
			URL:    url,
		})
		num++
	}
	return chapters
}

// isChapterHref returns true if href looks like a local chapter file (NN_slug.html).
func isChapterHref(href string) bool {
	if strings.HasPrefix(href, "http") {
		return false
	}
	if strings.Contains(href, "#") {
		return false
	}
	if !strings.HasSuffix(href, ".html") {
		return false
	}
	// Must start with a digit (00_, 01_, ...).
	if len(href) < 2 {
		return false
	}
	return href[0] >= '0' && href[0] <= '9'
}

// Search filters Contents by query string (case-insensitive match in title or part).
// limit <= 0 returns all matching chapters.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]Chapter, error) {
	all, err := c.Contents(ctx, 0)
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(query)
	var out []Chapter
	for _, ch := range all {
		if strings.Contains(strings.ToLower(ch.Title), q) ||
			strings.Contains(strings.ToLower(ch.Part), q) {
			out = append(out, ch)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

// extractBetween returns the substring between start and end markers, or "".
func extractBetween(s, start, end string) string {
	i := strings.Index(s, start)
	if i < 0 {
		return ""
	}
	s = s[i+len(start):]
	j := strings.Index(s, end)
	if j < 0 {
		return ""
	}
	return s[:j]
}

// extractAttr returns the value of the first occurrence of attr="..." in s.
func extractAttr(s, attr string) string {
	needle := attr + `="`
	i := strings.Index(s, needle)
	if i < 0 {
		return ""
	}
	s = s[i+len(needle):]
	j := strings.Index(s, `"`)
	if j < 0 {
		return ""
	}
	return s[:j]
}

// extractTagText returns the text content of the first <tag>...</tag> in s.
func extractTagText(s, tag string) string {
	open := "<" + tag
	i := strings.Index(s, open)
	if i < 0 {
		return ""
	}
	s = s[i:]
	j := strings.Index(s, ">")
	if j < 0 {
		return ""
	}
	s = s[j+1:]
	close := "</" + tag + ">"
	k := strings.Index(s, close)
	if k < 0 {
		return ""
	}
	return strings.TrimSpace(s[:k])
}
