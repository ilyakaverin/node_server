// Package scraper fetches and parses one configured Treasury section.
package scraper

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"

	"github.com/ilyakaverin/node_server/internal/config"
)

const (
	maxPageBytes = 4 << 20
	userAgent    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
)

type Result struct {
	Title    string
	Date     string
	FileURLs []string
}

// Scrape uses the shared client from scraperhttp.NewClient for trust, timeout
// and redirect policy. An error never returns a partial snapshot.
func Scrape(ctx context.Context, client *http.Client, resource config.Resource) (Result, error) {
	title, err := cascadia.ParseGroup(resource.Selectors.Title)
	if err != nil {
		return Result{}, fmt.Errorf("selectors.title: %w", err)
	}
	files, err := cascadia.ParseGroup(resource.Selectors.Files)
	if err != nil {
		return Result{}, fmt.Errorf("selectors.files: %w", err)
	}
	var date cascadia.SelectorGroup
	if resource.Selectors.Date != "" {
		date, err = cascadia.ParseGroup(resource.Selectors.Date)
		if err != nil {
			return Result{}, fmt.Errorf("selectors.date: %w", err)
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, resource.URL, nil)
	if err != nil || req.URL.Hostname() == "" || req.URL.User != nil ||
		(req.URL.Scheme != "https" && req.URL.Scheme != "http") {
		return Result{}, errors.New("invalid resource URL")
	}
	req.Header.Set("User-Agent", userAgent)
	doc, err := fetch(client, req)
	if err != nil {
		return Result{}, err
	}

	var titleText, dateText strings.Builder
	var result Result
	seen := make(map[string]bool)
	skipped := 0
	for node := range doc.Descendants() {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		if node.Type != html.ElementNode {
			continue
		}
		if title.Match(node) {
			appendText(&titleText, node)
		}
		if date.Match(node) {
			appendText(&dateText, node)
		}
		if !files.Match(node) {
			continue
		}
		href := hrefOf(node)
		if href == "" {
			continue
		}
		// Node resolves against the configured URL, even after redirects.
		link := resolveLink(req.URL, href)
		if link == "" {
			skipped++
			continue
		}
		if !seen[link] {
			seen[link] = true
			result.FileURLs = append(result.FileURLs, link)
		}
	}
	if skipped > 0 {
		slog.WarnContext(ctx, "skipped invalid or unsupported file links", "resource", resource.ID, "count", skipped)
	}
	result.Title = normalize(titleText.String())
	if result.Title == "" {
		return Result{}, errors.New("no title matched selectors.title")
	}
	if len(result.FileURLs) == 0 {
		return Result{}, errors.New("no HTTP(S) links matched selectors.files")
	}
	result.Date = normalize(dateText.String())
	return result, nil
}

func fetch(client *http.Client, req *http.Request) (*html.Node, error) {
	resp, err := client.Do(req)
	if err != nil {
		// The outer URL error can contain credentials from a rejected Location.
		if e, ok := err.(*url.Error); ok {
			err = e.Err
		}
		// net/http also embeds the raw header in an untyped parse error
		// before CheckRedirect runs.
		if strings.HasPrefix(err.Error(), "failed to parse Location header") {
			return nil, errors.New("fetch page: invalid redirect URL")
		}
		return nil, fmt.Errorf("fetch page: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || resp.StatusCode == http.StatusPartialContent {
		return nil, fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
	}
	if enc := resp.Header.Get("Content-Encoding"); enc != "" && !strings.EqualFold(enc, "identity") {
		return nil, errors.New("unsupported response encoding")
	}
	if resp.ContentLength > maxPageBytes {
		return nil, fmt.Errorf("HTML exceeds %d bytes", maxPageBytes)
	}

	// net/http transparently decodes gzip. Read one extra byte to distinguish
	// an exact fit from truncated HTML, without copying the body into memory.
	body := &io.LimitedReader{R: resp.Body, N: maxPageBytes + 1}
	doc, err := html.Parse(body)
	if body.N == 0 {
		return nil, fmt.Errorf("HTML exceeds %d bytes", maxPageBytes)
	}
	if err != nil {
		return nil, fmt.Errorf("read HTML: %w", err)
	}
	return doc, nil
}

// Cheerio joins distinct matches with spaces, but concatenates adjacent text
// nodes inside each match without adding whitespace around inline elements.
func appendText(dst *strings.Builder, element *html.Node) {
	dst.WriteByte(' ')
	for n := range element.Descendants() {
		if n.Type == html.TextNode {
			dst.WriteString(n.Data)
		}
	}
}

func normalize(text string) string {
	fields := strings.FieldsFunc(text, func(r rune) bool {
		// ECMAScript \s includes BOM but excludes NEXT LINE.
		return r == '\uFEFF' || r != '\u0085' && unicode.IsSpace(r)
	})
	return strings.Join(fields, " ")
}

func hrefOf(n *html.Node) string {
	for _, attr := range n.Attr {
		if attr.Namespace == "" && attr.Key == "href" {
			return attr.Val
		}
	}
	return ""
}
