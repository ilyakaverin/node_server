package scraperhttp

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fixtures = "../../test/fixtures/tls/"

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func write(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func clientFor(t *testing.T, dir string) *http.Client {
	t.Helper()
	client, err := NewClient(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.CloseIdleConnections)
	if client.Timeout != 15*time.Second || client.Transport == http.DefaultTransport {
		t.Fatal("expected a private HTTP transport and 15s timeout")
	}
	return client
}

func request(client *http.Client, url string) error {
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

func TestLocalHTTP(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	if err := request(clientFor(t, t.TempDir()), server.URL); err != nil {
		t.Fatal(err)
	}
}

func TestTLS(t *testing.T) {
	pair, err := tls.LoadX509KeyPair(fixtures+"server.pem", fixtures+"server.key")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	server.Config.ErrorLog = log.New(io.Discard, "", 0) // Expected handshake failures.
	server.TLS = &tls.Config{Certificates: []tls.Certificate{pair}}
	server.StartTLS()
	defer server.Close()

	dir := t.TempDir()
	write(t, dir, "extra.CRT", read(t, fixtures+"ca.pem"))
	write(t, dir, "ignored.txt", []byte("not PEM"))

	t.Run("trusted CA", func(t *testing.T) {
		if err := request(clientFor(t, dir), server.URL); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("untrusted without extra CA", func(t *testing.T) {
		for _, path := range []string{t.TempDir(), filepath.Join(dir, "missing")} {
			err := request(clientFor(t, path), server.URL)
			var unknown x509.UnknownAuthorityError
			if !errors.As(err, &unknown) {
				t.Fatalf("expected unknown authority, got %v", err)
			}
		}
	})
	t.Run("wrong hostname", func(t *testing.T) {
		client := clientFor(t, dir)
		client.Transport.(*http.Transport).TLSClientConfig.ServerName = "wrong.invalid"
		err := request(client, server.URL)
		var mismatch x509.HostnameError
		if !errors.As(err, &mismatch) {
			t.Fatalf("expected hostname error, got %v", err)
		}
	})
	t.Run("expired", func(t *testing.T) {
		client := clientFor(t, dir)
		client.Transport.(*http.Transport).TLSClientConfig.Time = func() time.Time {
			return pair.Leaf.NotAfter.Add(time.Second)
		}
		err := request(client, server.URL)
		var invalid x509.CertificateInvalidError
		if !errors.As(err, &invalid) || invalid.Reason != x509.Expired {
			t.Fatalf("expected expiry error, got %v", err)
		}
	})
	t.Run("other TLS connections retain system trust", func(t *testing.T) {
		if err := request(http.DefaultClient, server.URL); !errors.As(err, new(x509.UnknownAuthorityError)) {
			t.Fatalf("default HTTP client should reject the scraper CA, got %v", err)
		}
		dialer := &net.Dialer{Timeout: 3 * time.Second}
		conn, err := tls.DialWithDialer(dialer, "tcp", server.Listener.Addr().String(), &tls.Config{})
		if err == nil {
			conn.Close()
			t.Fatal("unrelated TLS connection trusted the scraper CA")
		}
		var unknown x509.UnknownAuthorityError
		if !errors.As(err, &unknown) {
			t.Fatalf("expected unknown authority, got %v", err)
		}
	})
}

func TestCertificateFiles(t *testing.T) {
	dir := t.TempDir()
	extra := read(t, fixtures+"ca.pem")
	root := read(t, "../../certs/russian_trusted_root_ca.pem")
	write(t, dir, "a.PEM", extra)
	write(t, dir, "b.crt", root)
	write(t, dir, "ignore.key", []byte("ignored"))

	want, err := x509.SystemCertPool()
	if err != nil {
		t.Fatal(err)
	}
	if !want.AppendCertsFromPEM(extra) || !want.AppendCertsFromPEM(root) {
		t.Fatal("invalid fixtures")
	}
	got := clientFor(t, dir).Transport.(*http.Transport).TLSClientConfig.RootCAs
	if !got.Equal(want) {
		t.Fatal("expected system roots and both extra CAs")
	}
	bundle, err := x509.SystemCertPool()
	if err != nil {
		t.Fatal(err)
	}
	if err := addPEM(bundle, append(extra, root...)); err != nil {
		t.Fatal(err)
	}
	if !bundle.Equal(want) {
		t.Fatal("one or more CA certificates missing from bundle")
	}
}

func TestBadCertificates(t *testing.T) {
	ca := string(read(t, fixtures+"ca.pem"))
	for name, data := range map[string]string{
		"empty": "", "not PEM": "garbage", "leaf": string(read(t, fixtures+"server.pem")),
		"bad DER":       "-----BEGIN CERTIFICATE-----\nYWJj\n-----END CERTIFICATE-----\n",
		"trailing junk": ca + "garbage", "leading junk": "ignored\n" + ca,
		"broken first block": "-----BEGIN CERTIFICATE-----\nbroken\n" + ca,
		"wrong block":        ca + "-----BEGIN PUBLIC KEY-----\nYWJj\n-----END PUBLIC KEY-----\n",
		"oversized":          strings.Repeat(" ", 1<<20) + ca,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "bad.pem", []byte(data))
			if client, err := NewClient(dir); err == nil || client != nil {
				t.Error("expected CA loading to fail")
			}
		})
	}
	dir := t.TempDir()
	write(t, dir, "a.crt", []byte(ca))
	write(t, dir, "b.crt", []byte(ca+strings.Repeat(" ", (1<<20)-len(ca))))
	if _, err := NewClient(dir); err == nil {
		t.Fatal("total CA size limit not enforced across files")
	}
	dir = t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "unexpected.crt"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := NewClient(dir); err == nil {
		t.Fatal("directory with certificate suffix accepted")
	}
	if _, err := NewClient(fixtures + "ca.pem"); err == nil {
		t.Fatal("file used as a CA directory")
	}
}

// Keep in sync with certs/README.md and test/certs.test.js. Review new trust
// anchors independently before changing these DER fingerprints.
func TestRepositoryCAs(t *testing.T) {
	const dir = "../../certs"
	const rootFile = "russian_trusted_root_ca.pem"
	pinned := map[string]string{
		rootFile:                          "d26d2d0231b7c39f92cc738512ba54103519e4405d68b5bd703e9788ca8ecf31",
		"russian_trusted_sub_ca.pem":      "bbbde2103e790b999ec62bd03cf625a5a2e7c316e10afe6a490eedead8b3fd9b",
		"russian_trusted_sub_ca_2024.pem": "2155785036c900dbb5f1bb2a1569c80c55595bd6bf94867a29bbddbc7d88a3f2",
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	certs := make(map[string]*x509.Certificate)
	for _, entry := range entries {
		name := entry.Name()
		ext := strings.ToLower(filepath.Ext(name))
		if ext != ".pem" && ext != ".crt" {
			continue
		}
		block, rest := pem.Decode(read(t, filepath.Join(dir, name)))
		if block == nil || len(rest) != 0 || fmt.Sprintf("%x", sha256.Sum256(block.Bytes)) != pinned[name] {
			t.Fatalf("unreviewed CA file: %s", name)
		}
		certs[name], err = x509.ParseCertificate(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(certs) != len(pinned) {
		t.Fatal("missing repository CA")
	}
	now := time.Now()
	validSub := false
	for name, cert := range certs {
		if !cert.IsCA || cert.CheckSignatureFrom(certs[rootFile]) != nil {
			t.Fatalf("invalid CA or signature: %s", name)
		}
		valid := !now.Before(cert.NotBefore) && !now.After(cert.NotAfter)
		if name == rootFile && !valid {
			t.Fatal("renew the root CA in certs/")
		}
		if name != rootFile && valid {
			validSub = true
		}
	}
	if !validSub {
		t.Fatal("renew intermediate CAs in certs/")
	}
	clientFor(t, dir)
}
