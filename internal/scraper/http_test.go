package scraper

import (
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ilyakaverin/node_server/internal/scraperhttp"
)

func TestRedirects(t *testing.T) {
	client := newClient(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/0":
			io.WriteString(w, validHTML)
		case "/credentials":
			http.Redirect(w, r, "http://user:secret@"+r.Host+"/0", 302)
		case "/malformed":
			w.Header().Set("Location", "http://user:secret@[")
			w.WriteHeader(http.StatusFound)
		case "/protocol":
			http.Redirect(w, r, "ftp://"+r.Host+"/0", 302)
		default:
			n, _ := strconv.Atoi(r.URL.Path[1:])
			http.Redirect(w, r, fmt.Sprintf("/%d", n-1), 302)
		}
	}))
	defer server.Close()

	for _, tc := range []struct {
		path, wantErr string
		requests      int32
	}{
		{"/5", "", 6}, {"/6", "redirects", 6},
		{"/credentials", "credentials", 1}, {"/protocol", "HTTP or HTTPS", 1},
		{"/malformed", "fetch page", 1},
	} {
		t.Run(tc.path[1:], func(t *testing.T) {
			requests.Store(0)
			got, err := Scrape(t.Context(), client, section(server.URL+tc.path))
			if tc.wantErr == "" {
				if err != nil || got.Title != "Заголовок" {
					t.Fatalf("allowed redirect failed: %v", err)
				}
			} else {
				requireFailure(t, got, err, tc.wantErr)
				if strings.Contains(err.Error(), "secret") {
					t.Error("error includes redirect credentials")
				}
			}
			if requests.Load() != tc.requests {
				t.Errorf("got %d requests, want %d", requests.Load(), tc.requests)
			}
		})
	}
}

func TestScraperTLS(t *testing.T) {
	const dir = "../../test/fixtures/tls/"
	cert, err := tls.LoadX509KeyPair(dir+"server.pem", dir+"server.key")
	if err != nil {
		t.Fatal(err)
	}
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("followed a downgrade to HTTP")
	}))
	defer target.Close()
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/downgrade" {
			http.Redirect(w, r, target.URL, 302)
			return
		}
		io.WriteString(w, validHTML)
	}))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	server.StartTLS()
	defer server.Close()

	_, err = Scrape(t.Context(), newClient(t), section(server.URL))
	var untrusted x509.UnknownAuthorityError
	if !errors.As(err, &untrusted) {
		t.Fatalf("expected unknown CA, got %v", err)
	}
	ca, err := os.ReadFile(dir + "ca.pem")
	if err != nil {
		t.Fatal(err)
	}
	certs := t.TempDir()
	if err := os.WriteFile(filepath.Join(certs, "fixture.pem"), ca, 0600); err != nil {
		t.Fatal(err)
	}
	client, err := scraperhttp.NewClient(certs)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	got, err := Scrape(t.Context(), client, section(server.URL))
	if err != nil || got.Title != "Заголовок" {
		t.Fatalf("trusted fixture: %v", err)
	}
	got, err = Scrape(t.Context(), client, section(server.URL+"/downgrade"))
	requireFailure(t, got, err, "downgrade")
}

func TestResponseLimits(t *testing.T) {
	client := newClient(t)
	padding := strings.Repeat(" ", maxPageBytes-len(validHTML))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body io.Writer = w
		switch r.URL.Path {
		case "/gzip":
			w.Header().Set("Content-Encoding", "gzip")
			z := gzip.NewWriter(w)
			defer z.Close()
			body = z
		case "/unsupported":
			w.Header().Set("Content-Encoding", "unknown")
			io.WriteString(w, validHTML)
			return
		case "/truncated":
			w.Header().Set("Content-Length", strconv.Itoa(len(validHTML)+1))
			io.WriteString(w, validHTML)
			return
		case "/declared":
			w.Header().Set("Content-Length", strconv.Itoa(maxPageBytes+1))
			w.WriteHeader(http.StatusOK)
			return
		}
		w.(http.Flusher).Flush() // No Content-Length to rely on.
		io.WriteString(body, validHTML)
		io.WriteString(body, padding)
		if r.URL.Path != "/exact" {
			io.WriteString(body, " ")
		}
	}))
	defer server.Close()

	if _, err := Scrape(t.Context(), client, section(server.URL+"/exact")); err != nil {
		t.Fatalf("exact limit: %v", err)
	}
	for path, msg := range map[string]string{
		"/large": "exceeds", "/gzip": "exceeds", "/declared": "exceeds",
		"/truncated": "unexpected EOF", "/unsupported": "encoding",
	} {
		t.Run(path[1:], func(t *testing.T) {
			got, err := Scrape(t.Context(), client, section(server.URL+path))
			requireFailure(t, got, err, msg)
		})
	}
}

func TestRequestFailures(t *testing.T) {
	client := newClient(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, validHTML)
		w.(http.Flusher).Flush()
		if r.URL.Path == "/cancel" {
			cancel()
		}
		<-r.Context().Done()
	}))
	defer server.Close()

	got, err := Scrape(ctx, client, section(server.URL+"/cancel"))
	if !errors.Is(err, context.Canceled) || len(got.FileURLs) != 0 {
		t.Fatalf("cancellation returned %+v, %v", got, err)
	}
	deadline, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stop()
	got, err = Scrape(deadline, client, section(server.URL+"/stall"))
	if !errors.Is(err, context.DeadlineExceeded) || len(got.FileURLs) != 0 {
		t.Fatalf("deadline returned %+v, %v", got, err)
	}
	server.Close()
	got, err = Scrape(t.Context(), client, section(server.URL))
	requireFailure(t, got, err, "fetch page")
}
