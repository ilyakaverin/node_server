package scraper

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/ilyakaverin/node_server/internal/config"
	"github.com/ilyakaverin/node_server/internal/scraperhttp"
)

func newClient(t *testing.T) *http.Client {
	t.Helper()
	client, err := scraperhttp.NewClient(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.CloseIdleConnections)
	return client
}

func section(page string) config.Resource {
	return config.Resource{
		ID: "test", URL: page,
		Selectors: config.Selectors{Title: "h1", Files: "a.file", Date: "time"},
	}
}

func requireFailure(t *testing.T, result Result, err error, contains string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), contains) {
		t.Fatalf("expected error containing %q, got %v", contains, err)
	}
	if result.Title != "" || result.Date != "" || result.FileURLs != nil {
		t.Fatalf("partial result after failure: %+v", result)
	}
}

// The same fixture and selectors are usable with utils/scraper.js. Never use
// the configured host for a request, even when the test data changes.
func TestRepositorySelectors(t *testing.T) {
	data, err := os.ReadFile("../../configuration/resources.json")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Resources []config.Resource `json:"resources"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil || len(cfg.Resources) == 0 {
		t.Fatalf("invalid repository resources: %v", err)
	}
	page, err := os.ReadFile("testdata/section.html")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.UserAgent() != userAgent {
			t.Errorf("unexpected request: %s %s", r.Method, r.UserAgent())
		}
		switch r.URL.Path {
		case "/deposits/page":
			http.Redirect(w, r, "/other/landing", http.StatusFound)
		case "/other/landing":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write(page)
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := newClient(t)
	want := []string{
		server.URL + "/storage/operation-day-files/20260703_1.docx",
		"https://roskazna.gov.ru/storage/operation-day-files/20260703_1.xml",
		server.URL + "/deposits/files/relative.docx",
		"http://xn--e1afmkfd.xn--p1ai/%D0%BE%D1%82%D1%87%D1%91%D1%82%201.pdf?b=%D0%BE%D1%82%D1%87%D1%91%D1%82%201&a=x+y#%D1%87%D0%B0%D1%81%D1%82%D1%8C%201",
	}
	for _, resource := range cfg.Resources {
		t.Run(resource.ID, func(t *testing.T) {
			resource.URL = server.URL + "/deposits/page"
			got, err := Scrape(t.Context(), client, resource)
			if err != nil {
				t.Fatal(err)
			}
			if got.Title != "Информация о проведении операции & сроках" || got.Date != "03.07.2026" ||
				!slices.Equal(got.FileURLs, want) {
				t.Errorf("unexpected result: %+v", got)
			}
		})
	}
}

const validHTML = `<h1>Заголовок</h1><a class="file" href="/a.docx">docx</a>`

func TestHTML(t *testing.T) {
	client := newClient(t)
	for _, tc := range []struct {
		name, page, dateSelector, wantDate, wantErr string
	}{
		{"no date selector", validHTML + "<time>ignored</time>", "", "", ""},
		{"no date match", validHTML, "time", "", ""},
		{"multiple dates", validHTML + "<time>\ufeff 03.07.\t</time><time>2026\u00a0</time>", "time", "03.07. 2026", ""},
		{"malformed but recoverable", `<h1>Заголовок</h1><p><a class=file href=/a.docx>docx`, "time", "", ""},
		{"too deeply nested", validHTML + strings.Repeat("<div>", 520), "", "", "read HTML"},
		{"no title", `<a class=file href=/a.docx>file</a>`, "", "", "title"},
		{"whitespace only", `<h1>&nbsp; </h1><a class=file href=/a.docx>file</a>`, "", "", "title"},
		{"no links", "<h1>Title</h1>", "", "", "files"},
		{"no usable links", `<h1>Title</h1><a class=file href="http://[">1</a><a class=file href="data:,text">2</a>`, "", "", "files"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				io.WriteString(w, tc.page)
			}))
			defer server.Close()
			r := section(server.URL)
			r.Selectors.Date = tc.dateSelector
			got, err := Scrape(t.Context(), client, r)
			if tc.wantErr != "" {
				requireFailure(t, got, err, tc.wantErr)
				return
			}
			if err != nil || got.Title != "Заголовок" || got.Date != tc.wantDate ||
				!slices.Equal(got.FileURLs, []string{server.URL + "/a.docx"}) {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
}

func TestInvalidInputBeforeRequest(t *testing.T) {
	client := newClient(t)
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("invalid input reached the server")
	}))
	defer server.Close()
	for _, field := range []string{"title", "files", "date", "url"} {
		r := section(server.URL)
		switch field {
		case "title":
			r.Selectors.Title = "h1["
		case "files":
			r.Selectors.Files = "["
		case "date":
			r.Selectors.Date = "p:unknown("
		case "url":
			r.URL = "file:///bad"
			field = "URL"
		}
		got, err := Scrape(context.Background(), client, r)
		requireFailure(t, got, err, field)
	}
}

func TestHistoryKeys(t *testing.T) {
	base, err := url.Parse("https://example.org/dir/section")
	if err != nil {
		t.Fatal(err)
	}
	for href, want := range map[string]string{
		"Протокол (1).pdf":              "https://example.org/dir/%D0%9F%D1%80%D0%BE%D1%82%D0%BE%D0%BA%D0%BE%D0%BB%20(1).pdf",
		"/отчёт%2Fкопия.pdf":            "https://example.org/%D0%BE%D1%82%D1%87%D1%91%D1%82%2F%D0%BA%D0%BE%D0%BF%D0%B8%D1%8F.pdf",
		"a%2fb c":                       "https://example.org/dir/a%2fb%20c",
		"../files/a.xml":                "https://example.org/files/a.xml",
		"//EXAMPLE.ORG:443/file":        "https://example.org/file",
		"http://[::1]:80":               "http://[::1]/",
		"http://example.org:8080/a%2Fb": "http://example.org:8080/a%2Fb",
		" ?b=1&a=x+y&a=z%20x#part ":     "https://example.org/dir/section?b=1&a=x+y&a=z%20x#part",
		"https://example.org":           "https://example.org/",
		"http://host:65536/":            "", "https://:443/path": "", "https://[": "",
		"https://user:pass@example.org/file": "", "javascript:alert(1)": "", "blob:https://example.org": "",
	} {
		if got := resolveLink(base, href); got != want {
			t.Errorf("%q: got %q, want %q", href, got, want)
		}
	}
}

func TestHTTPStatus(t *testing.T) {
	client := newClient(t)
	for _, code := range []int{206, 301, 403, 404, 500} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(code)
				io.WriteString(w, validHTML)
			}))
			defer server.Close()
			got, err := Scrape(t.Context(), client, section(server.URL))
			requireFailure(t, got, err, fmt.Sprint(code))
		})
	}
}
