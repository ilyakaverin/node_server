// Package scraperhttp builds the watcher's HTTP client with scraper-only CA trust.
package scraperhttp

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// NewClient augments a copy of the system roots. Neither the default transport
// nor other TLS users (in particular SMTP) inherit the extra certificates.
func NewClient(certsDir string) (*http.Client, error) {
	roots, err := x509.SystemCertPool()
	if err != nil {
		return nil, fmt.Errorf("system certificate pool: %w", err)
	}
	if err := addCAs(roots, certsDir); err != nil {
		return nil, err
	}

	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, errors.New("cannot clone default HTTP transport")
	}
	transport := base.Clone()
	transport.TLSClientConfig = &tls.Config{RootCAs: roots}
	return &http.Client{
		Transport:     transport,
		Timeout:       15 * time.Second,
		CheckRedirect: checkRedirect,
	}, nil
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	const maxRedirects = 5
	switch {
	case len(via) > maxRedirects:
		return errors.New("more than five redirects")
	case req.URL.User != nil:
		return errors.New("redirect contains credentials")
	case req.URL.Scheme != "http" && req.URL.Scheme != "https":
		return errors.New("redirect requires HTTP or HTTPS")
	case via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https":
		return errors.New("refusing HTTPS downgrade")
	}
	return nil
}

func addCAs(roots *x509.CertPool, dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("scraper certificates: %w", err)
	}

	remaining := int64(1 << 20)
	for _, entry := range entries {
		switch strings.ToLower(filepath.Ext(entry.Name())) {
		case ".pem", ".crt":
		default:
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if !entry.Type().IsRegular() {
			return fmt.Errorf("expected regular CA file: %s", path)
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(file, remaining+1))
		file.Close()
		if err != nil {
			return err
		}
		remaining -= int64(len(data))
		if remaining < 0 {
			return errors.New("scraper CA files exceed 1 MiB")
		}
		if err := addPEM(roots, data); err != nil {
			return fmt.Errorf("scraper CA %s: %w", path, err)
		}
	}
	return nil
}

// AppendCertsFromPEM also reports success for a partially corrupt bundle.
// Check every block, including any invalid prefix that pem.Decode skipped.
func addPEM(roots *x509.CertPool, data []byte) error {
	const begin = "-----BEGIN CERTIFICATE-----"
	data = bytes.TrimSpace(data)
	for {
		block, rest := pem.Decode(data)
		if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 {
			return errors.New("invalid certificate PEM")
		}
		consumed := data[:len(data)-len(rest)]
		if !bytes.HasPrefix(consumed, []byte(begin)) || bytes.Count(consumed, []byte(begin)) != 1 {
			return errors.New("invalid data before certificate")
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return err
		}
		if !cert.IsCA || (cert.KeyUsage != 0 && cert.KeyUsage&x509.KeyUsageCertSign == 0) {
			return errors.New("expected a CA with certificate signing permission")
		}
		roots.AddCert(cert)
		data = bytes.TrimSpace(rest)
		if len(data) == 0 {
			return nil
		}
	}
}
