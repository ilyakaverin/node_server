package config

import (
	"maps"
	"path/filepath"
	"strings"
	"testing"
)

func TestDotenv(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	write(t, path, "\uFEFF# comment\r\n\r\n  export A=one\r\nA=two # inline\r\n"+
		"B: '  #literal\\n  '\r\nC=\"a\\nb\\rc\"\r\nD=`line 1\r\nline 2`\r\nE=\r\nF=$A")
	got, err := readEnv(path)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(got, map[string]string{
		"A": "two", "B": "  #literal\\n  ", "C": "a\nb\rc", "D": "line 1\nline 2", "E": "", "F": "$A",
	}) {
		t.Error("unexpected dotenv values")
	}
}

func TestDotenvErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	for _, input := range []string{"SMTP_PASS=\"secret", "SMTP_PASS='secret' garbage", "SMTP_PASS secret", "secret=\\n" + strings.Repeat("x", 64<<10)} {
		write(t, path, "# first line\n"+input)
		_, err := readEnv(path)
		if err == nil || strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), ".env") {
			t.Error("expected a safe .env error")
		}
	}
}

func TestSMTPDefaults(t *testing.T) {
	s, err := smtpConfig(map[string]string{
		"SMTP_HOST": "::1", "SMTP_USER": "sender@example.org", "SMTP_PASS": "test",
		"SMTP_SECURE": "false", "MAIL_TO": "other@example.org",
	})
	if err != nil || s.From != "sender@example.org" || s.Port != 587 || s.Secure {
		t.Errorf("unexpected SMTP defaults: %v", err)
	}
	s, err = smtpConfig(map[string]string{"MAIL_TO": " , , "})
	if err != nil || len(s.To) != 0 {
		t.Errorf("expected no recipients: %v", err)
	}
}

func TestInvalidSMTP(t *testing.T) {
	for key, values := range map[string][]string{
		"SMTP_HOST":   {"", "smtp://example.org", "example.org:465", "smtp host", "bad..host", "-host"},
		"SMTP_PORT":   {"0", "-1", "65536", "1.2", "not-a-number"},
		"SMTP_SECURE": {"yes", "1", "TRUE"},
		"SMTP_USER":   {"", "login-without-from"},
		"SMTP_PASS":   {"", "   "},
		"MAIL_FROM":   {"bad-address", "sender@example.org\r\nBcc: other@example.org"},
		"MAIL_TO":     {"one@example.org, bad-address", "one@example.org\nBcc: other@example.org"},
	} {
		for _, value := range values {
			env := map[string]string{
				"SMTP_HOST": "smtp.example.org", "SMTP_USER": "secret-user@example.org",
				"SMTP_PASS": "secret-pass", "MAIL_TO": "to@example.org",
			}
			env[key] = value
			_, err := smtpConfig(env)
			if err == nil || !strings.Contains(err.Error(), key) || strings.Contains(err.Error(), "secret") {
				t.Errorf("expected a safe validation error naming %s", key)
			}
		}
	}
}
