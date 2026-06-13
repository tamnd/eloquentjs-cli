package eloquentjs_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tamnd/eloquentjs-cli/eloquentjs"
)

// minimalTOCHTML is a trimmed replica of the real main page TOC structure.
const minimalTOCHTML = `<!DOCTYPE html>
<html>
<body>
<h2>Contents</h2>
<ol class=toc>
  <li class="contents-intro"><a href="00_intro.html">Introduction</a>
  <li>
    <h3>(Part 1: Language)</h3>
    <a href="01_values.html">Values, Types, and Operators</a>
  </li>
  <li><a href="02_program_structure.html">Program Structure</a>
  <li><a href="03_functions.html">Functions</a>
  <li>
    <h3>(Part 2: Browser)</h3>
    <a href="13_browser.html">JavaScript and the Browser</a>
  </li>
  <li><a href="14_dom.html">The Document Object Model</a>
  <li>
    <h3>(Part 3: Node)</h3>
    <a href="20_node.html">Node.js</a>
  </li>
  <li><a href="21_skillsharing.html">Project: Skill-Sharing Website</a>
</ol>
</body>
</html>`

func newTestServer(t *testing.T, body string) (*httptest.Server, *eloquentjs.Client) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Error("request carried no User-Agent")
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	cfg := eloquentjs.DefaultConfig()
	cfg.BaseURL = srv.URL
	cfg.Rate = 0
	c := eloquentjs.NewClient(cfg)
	return srv, c
}

func TestContents(t *testing.T) {
	_, c := newTestServer(t, minimalTOCHTML)

	chapters, err := c.Contents(context.Background(), 0)
	if err != nil {
		t.Fatalf("Contents: %v", err)
	}
	// Expect: Introduction, Values, Program Structure, Functions,
	// JavaScript and the Browser, Document Object Model, Node.js,
	// Project: Skill-Sharing Website = 8 chapters
	if len(chapters) != 8 {
		t.Fatalf("got %d chapters, want 8", len(chapters))
	}

	// Chapter 0: Introduction
	if chapters[0].Title != "Introduction" {
		t.Errorf("chapters[0].Title = %q, want Introduction", chapters[0].Title)
	}
	if chapters[0].Part != "Introduction" {
		t.Errorf("chapters[0].Part = %q, want Introduction", chapters[0].Part)
	}
	if chapters[0].Number != 0 {
		t.Errorf("chapters[0].Number = %d, want 0", chapters[0].Number)
	}

	// Chapter 1: Values — first Language chapter
	if chapters[1].Title != "Values, Types, and Operators" {
		t.Errorf("chapters[1].Title = %q, want Values, Types, and Operators", chapters[1].Title)
	}
	if chapters[1].Part != "Language" {
		t.Errorf("chapters[1].Part = %q, want Language", chapters[1].Part)
	}

	// Browser part
	if chapters[4].Part != "Browser" {
		t.Errorf("chapters[4].Part = %q, want Browser", chapters[4].Part)
	}

	// Node part
	if chapters[6].Part != "Node" {
		t.Errorf("chapters[6].Part = %q, want Node", chapters[6].Part)
	}
}

func TestContentsLimit(t *testing.T) {
	_, c := newTestServer(t, minimalTOCHTML)

	chapters, err := c.Contents(context.Background(), 3)
	if err != nil {
		t.Fatalf("Contents: %v", err)
	}
	if len(chapters) != 3 {
		t.Fatalf("got %d chapters with limit=3, want 3", len(chapters))
	}
}

func TestContentsURLs(t *testing.T) {
	srv, c := newTestServer(t, minimalTOCHTML)

	chapters, err := c.Contents(context.Background(), 0)
	if err != nil {
		t.Fatalf("Contents: %v", err)
	}
	for _, ch := range chapters {
		if !strings.HasPrefix(ch.URL, srv.URL) {
			t.Errorf("chapter %q URL %q does not start with base URL %q", ch.Title, ch.URL, srv.URL)
		}
		if !strings.HasSuffix(ch.URL, ".html") {
			t.Errorf("chapter %q URL %q does not end with .html", ch.Title, ch.URL)
		}
	}
}

func TestSearch(t *testing.T) {
	_, c := newTestServer(t, minimalTOCHTML)

	hits, err := c.Search(context.Background(), "function", 0)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 1 {
		t.Fatalf("Search(function): got %d hits, want 1", len(hits))
	}
	if hits[0].Title != "Functions" {
		t.Errorf("hit title = %q, want Functions", hits[0].Title)
	}
}

func TestSearchPart(t *testing.T) {
	_, c := newTestServer(t, minimalTOCHTML)

	hits, err := c.Search(context.Background(), "browser", 0)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	// Should match "JavaScript and the Browser" (title) + "The Document Object Model" (part=Browser)
	if len(hits) < 2 {
		t.Fatalf("Search(browser): got %d hits, want >= 2", len(hits))
	}
}

func TestSearchLimit(t *testing.T) {
	_, c := newTestServer(t, minimalTOCHTML)

	hits, err := c.Search(context.Background(), "p", 2)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) > 2 {
		t.Errorf("Search with limit=2 returned %d hits", len(hits))
	}
}

func TestSearchNoResults(t *testing.T) {
	_, c := newTestServer(t, minimalTOCHTML)

	hits, err := c.Search(context.Background(), "zzznomatch", 0)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) != 0 {
		t.Errorf("expected 0 hits for no-match query, got %d", len(hits))
	}
}

func TestGetRetriesOn503(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("recovered"))
	}))
	defer srv.Close()

	cfg := eloquentjs.DefaultConfig()
	cfg.BaseURL = srv.URL
	cfg.Rate = 0
	cfg.Retries = 5
	c := eloquentjs.NewClient(cfg)

	body, err := c.Get(context.Background(), srv.URL+"/test")
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "recovered" {
		t.Errorf("body = %q after retries", body)
	}
	if hits != 3 {
		t.Errorf("server saw %d hits, want 3", hits)
	}
}
