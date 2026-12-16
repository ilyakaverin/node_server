package config

import (
	"errors"
	"fmt"
	"net/mail"
	"strings"
)

type SMTP struct {
	Host     string
	Port     int
	Secure   bool // true: implicit TLS, false: STARTTLS
	User     string
	Password string
	From     string
	To       []string
}

func smtpConfig(env map[string]string) (SMTP, error) {
	s := SMTP{
		Host:     env["SMTP_HOST"],
		Port:     587,
		User:     env["SMTP_USER"],
		Password: env["SMTP_PASS"],
		From:     env["MAIL_FROM"],
	}
	if s.From == "" {
		s.From = s.User
	}
	if port := env["SMTP_PORT"]; port != "" {
		var err error
		s.Port, err = parsePort(port)
		if err != nil {
			return SMTP{}, fmt.Errorf("SMTP_PORT: %w", err)
		}
	}
	switch env["SMTP_SECURE"] {
	case "true":
		s.Secure = true
	case "", "false":
	default:
		return SMTP{}, errors.New("SMTP_SECURE must be true or false")
	}
	if s.Host != "" && !validHost(s.Host) {
		return SMTP{}, errors.New("SMTP_HOST must be a hostname or IP address without a port")
	}
	for address := range strings.SplitSeq(env["MAIL_TO"], ",") {
		address = strings.TrimSpace(address)
		if address == "" {
			continue
		}
		if !validAddress(address) {
			return SMTP{}, errors.New("invalid address in MAIL_TO")
		}
		s.To = append(s.To, address)
	}
	// With no recipients, the watcher can still record snapshots without SMTP.
	if len(s.To) == 0 {
		return s, nil
	}
	var missing []string
	for _, key := range []string{"SMTP_HOST", "SMTP_USER", "SMTP_PASS"} {
		if strings.TrimSpace(env[key]) == "" {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		return SMTP{}, fmt.Errorf("MAIL_TO requires %s", strings.Join(missing, ", "))
	}
	if !validAddress(s.From) {
		return SMTP{}, errors.New("invalid MAIL_FROM (defaults to SMTP_USER)")
	}
	return s, nil
}

func validAddress(s string) bool {
	if strings.ContainsAny(s, "\r\n") {
		return false
	}
	_, err := mail.ParseAddress(s)
	return err == nil
}
