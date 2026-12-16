// Package config loads the settings and resources for one watcher run.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Config struct {
	ConfigPath string
	DBPath     string
	CertsDir   string
	Resources  []Resource
	SMTP       SMTP
}

type Resource struct {
	ID          string    `json:"id"`
	Description string    `json:"description"`
	URL         string    `json:"url"`
	Selectors   Selectors `json:"selectors"`
}

type Selectors struct {
	Title string `json:"title"`
	Files string `json:"files"`
	Date  string `json:"date,omitempty"`
}

// Load resolves .env, certs and relative paths against the absolute installation
// directory. It never changes the environment or opens the database.
func Load(baseDir string) (Config, error) {
	if !filepath.IsAbs(baseDir) {
		return Config{}, errors.New("installation directory must be absolute")
	}
	env, err := readEnv(filepath.Join(baseDir, ".env"))
	if err != nil {
		return Config{}, err
	}
	for _, key := range []string{
		"CONFIG_PATH", "DB_PATH", "SMTP_HOST", "SMTP_PORT", "SMTP_SECURE",
		"SMTP_USER", "SMTP_PASS", "MAIL_FROM", "MAIL_TO",
	} {
		if value, ok := os.LookupEnv(key); ok {
			env[key] = value
		}
	}

	cfg := Config{
		ConfigPath: resolve(baseDir, env["CONFIG_PATH"], "configuration/resources.json"),
		DBPath:     resolve(baseDir, env["DB_PATH"], "database.json"),
		CertsDir:   filepath.Join(baseDir, "certs"),
	}
	cfg.Resources, err = readResources(cfg.ConfigPath)
	if err != nil {
		return Config{}, fmt.Errorf("resources %s: %w", cfg.ConfigPath, err)
	}
	cfg.SMTP, err = smtpConfig(env)
	if err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func resolve(base, path, fallback string) string {
	if path == "" {
		path = fallback
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(base, path)
}

func readFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("file exceeds %d bytes", limit)
	}
	if !utf8.Valid(data) {
		return nil, errors.New("invalid UTF-8")
	}
	return data, nil
}

func readResources(path string) ([]Resource, error) {
	data, err := readFile(path, 1<<20)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Resources []Resource `json:"resources"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if len(doc.Resources) == 0 {
		return nil, errors.New("expected a nonempty resources array")
	}
	seen := make(map[string]int, len(doc.Resources))
	for i, r := range doc.Resources {
		if r.ID == "" || r.ID != strings.TrimSpace(r.ID) {
			return nil, fmt.Errorf("resources[%d].id is blank or has outer whitespace", i)
		}
		if prev, ok := seen[r.ID]; ok {
			return nil, fmt.Errorf("resources[%d].id duplicates resources[%d].id", i, prev)
		}
		seen[r.ID] = i
		if strings.TrimSpace(r.Description) == "" {
			return nil, fmt.Errorf("resources[%d].description is required", i)
		}
		if strings.TrimSpace(r.Selectors.Title) == "" || strings.TrimSpace(r.Selectors.Files) == "" {
			return nil, fmt.Errorf("resources[%d] requires selectors.title and selectors.files", i)
		}
		if !validURL(r.URL) {
			return nil, fmt.Errorf("resources[%d].url must be an absolute HTTP(S) URL without credentials", i)
		}
	}
	return doc.Resources, nil
}

func validURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil ||
		strings.IndexFunc(raw, unicode.IsSpace) >= 0 || !validHost(u.Hostname()) {
		return false
	}
	if strings.HasSuffix(u.Host, ":") {
		return false
	}
	if u.Port() != "" {
		_, err = parsePort(u.Port())
		return err == nil
	}
	return true
}

func parsePort(s string) (int, error) {
	n, err := strconv.ParseUint(s, 10, 16)
	if err != nil || n == 0 {
		return 0, errors.New("expected port in range 1–65535")
	}
	return int(n), nil
}

// Validate syntax without doing DNS lookups.
func validHost(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	host = strings.TrimSuffix(host, ".")
	if len(host) > 253 {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if r != '-' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
				return false
			}
		}
	}
	return true
}
