package config

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const resource = `{"id":"deposits","description":"Депозиты","url":"https://example.org/section","selectors":{"title":"#section p","files":"a.file"}}`
const document = `{"resources":[` + resource + `]}`

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func cleanEnv(t *testing.T) {
	t.Helper()
	for _, key := range strings.Fields("CONFIG_PATH DB_PATH SMTP_HOST SMTP_PORT SMTP_SECURE SMTP_USER SMTP_PASS MAIL_FROM MAIL_TO") {
		t.Setenv(key, "") // Restore even a previously unset value on cleanup.
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRepositoryResources(t *testing.T) {
	resources, err := readResources("../../configuration/resources.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range resources {
		if !strings.HasPrefix(r.URL, "https://") {
			t.Errorf("expected HTTPS for %s", r.ID)
		}
	}
	first := resources[0]
	if first.ID != "bank_deposits" || first.Selectors != (Selectors{
		Title: ".raisin-funds #op-inform p", Files: ".colleges__link", Date: ".info-archive-table-block__title + p",
	}) {
		t.Error("unexpected first resource or CSS selectors")
	}
}

func TestLoadDefaultsAndReload(t *testing.T) {
	cleanEnv(t)
	base := t.TempDir()
	t.Chdir(t.TempDir())
	write(t, ".env", "MAIL_TO=wrong-directory")
	path := filepath.Join(base, "configuration/resources.json")
	write(t, path, document)

	cfg, err := Load(base)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ConfigPath != path || cfg.DBPath != filepath.Join(base, "database.json") || cfg.CertsDir != filepath.Join(base, "certs") {
		t.Error("default paths must resolve against the installation directory")
	}
	if _, err := os.Stat(cfg.DBPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("unexpected database access: %v", err)
	}
	if cfg.SMTP.Port != 587 || cfg.SMTP.Secure || len(cfg.SMTP.To) != 0 {
		t.Error("expected STARTTLS on 587, no recipients")
	}
	if len(cfg.Resources) != 1 || cfg.Resources[0].Selectors.Date != "" {
		t.Error("date should be optional")
	}

	write(t, path, strings.Replace(document, "deposits", "updated", 1))
	write(t, filepath.Join(base, ".env"), "DB_PATH=data/db.json")
	cfg, err = Load(base)
	if err != nil || cfg.Resources[0].ID != "updated" || cfg.DBPath != filepath.Join(base, "data/db.json") {
		t.Fatalf("expected both files to be reloaded: %v", err)
	}
}

func TestLoadOverrides(t *testing.T) {
	cleanEnv(t)
	base := t.TempDir()
	path := filepath.Join(base, "custom.json")
	write(t, path, document)
	write(t, filepath.Join(base, ".env"), `# local settings
CONFIG_PATH=custom.json
DB_PATH=unused.json
export SMTP_HOST = smtp.example.org
SMTP_PORT=465
SMTP_SECURE=true
SMTP_USER=login
SMTP_PASS="  p#a=ss  " # comment
MAIL_FROM='Казна <sender@example.org>'
MAIL_TO=one@example.org, two@example.org,, ,one@example.org
`)
	t.Setenv("DB_PATH", "/var/lib/kazna-watcher/database.json")
	t.Setenv("SMTP_HOST", "127.0.0.1")
	cfg, err := Load(base)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DBPath != "/var/lib/kazna-watcher/database.json" || cfg.ConfigPath != path {
		t.Error("environment override or relative CONFIG_PATH lost")
	}
	s := cfg.SMTP
	if s.Host != "127.0.0.1" || s.Port != 465 || !s.Secure || s.User != "login" || s.Password != "  p#a=ss  " ||
		s.From != "Казна <sender@example.org>" || !slices.Equal(s.To, []string{"one@example.org", "two@example.org", "one@example.org"}) {
		t.Error("unexpected SMTP settings or recipient list")
	}
	if _, ok := os.LookupEnv("SMTP_PASS"); ok {
		t.Error("loading .env changed the process environment")
	}

	t.Setenv("CONFIG_PATH", path)
	t.Setenv("DB_PATH", "")
	t.Setenv("MAIL_TO", "")
	t.Setenv("SMTP_PASS", "")
	cfg, err = Load(base)
	if err != nil || cfg.ConfigPath != path || cfg.DBPath != filepath.Join(base, "database.json") || len(cfg.SMTP.To) != 0 {
		t.Fatalf("explicit empty environment values must take precedence: %v", err)
	}
	t.Setenv("MAIL_TO", "one@example.org")
	if _, err := Load(base); err == nil || !strings.Contains(err.Error(), "SMTP_PASS") {
		t.Fatalf("expected a missing password error, got %v", err)
	}
}

func TestLoadErrors(t *testing.T) {
	cleanEnv(t)
	if _, err := Load("."); err == nil {
		t.Error("relative base directory accepted")
	}
	base := t.TempDir()
	if _, err := Load(base); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing resources: %v", err)
	}
	if err := os.Mkdir(filepath.Join(base, ".env"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(base); err == nil || !strings.Contains(err.Error(), ".env") {
		t.Errorf("unreadable .env ignored: %v", err)
	}
}

func TestInvalidResources(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resources.json")
	for name, data := range map[string]string{
		"bad JSON": "{", "trailing JSON": document + "{}", "invalid UTF-8": strings.Replace(document, "deposits", "\xff", 1),
		"missing resources": "{}", "empty": `{"resources":[]}`, "wrong type": `{"resources":{}}`,
		"too large":      document + strings.Repeat(" ", 1<<20),
		"duplicate":      `{"resources":[` + resource + "," + resource + "]}",
		"blank ID":       strings.Replace(document, "deposits", " ", 1),
		"padded ID":      strings.Replace(document, "deposits", " deposits", 1),
		"no description": strings.Replace(document, "Депозиты", "", 1),
		"missing title":  strings.Replace(document, "title", "other", 1),
		"blank files":    strings.Replace(document, "a.file", "  ", 1),
		"bad URL":        strings.Replace(document, "https://", "ftp://", 1),
	} {
		t.Run(name, func(t *testing.T) {
			write(t, path, data)
			if _, err := readResources(path); err == nil {
				t.Error("invalid document accepted")
			}
		})
	}
}

func TestResourceURLs(t *testing.T) {
	for _, u := range []string{"https://example.org/a?x=1", "http://127.0.0.1:8080/", "http://[::1]:8080/", "https://пример.рф/тест"} {
		if !validURL(u) {
			t.Errorf("rejected %q", u)
		}
	}
	for _, u := range []string{"", "/relative", "//example.org", "file:///etc/passwd", "https:///path", "https://:443",
		"https://user:pass@example.org", "https://example.org:0", "http://host:65536", "http://host:", "http://host/a b", "https://.invalid", "https://host/%zz"} {
		if validURL(u) {
			t.Errorf("accepted %q", u)
		}
	}
}
