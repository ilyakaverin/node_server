package scraper

import (
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/net/idna"
)

// resolveLink returns the history key or an empty string for skipped links.
func resolveLink(base *url.URL, href string) string {
	ref, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return ""
	}
	// With raw Unicode or spaces, net/url can discard RawPath and turn an
	// escaped slash into a path separator. Escape before resolving dot segments.
	ref.RawPath = escapeComponent(ref.RawPath, "?`^{}")
	ref.RawFragment = escapeComponent(ref.RawFragment, "`")
	u := base.ResolveReference(ref)
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return ""
	}

	// Node's URL.href lowercases hosts and removes default ports. Storage
	// compares exact strings, so these details affect notifications.
	host := u.Hostname()
	if addr, err := netip.ParseAddr(host); err == nil && addr.Is6() {
		host = "[" + addr.String() + "]"
	} else {
		host, err = idna.Lookup.ToASCII(host)
		if err != nil || host == "" {
			return ""
		}
	}
	if p := u.Port(); p != "" {
		port, err := strconv.ParseUint(p, 10, 16)
		if err != nil {
			return ""
		}
		if !(u.Scheme == "http" && port == 80 || u.Scheme == "https" && port == 443) {
			host += ":" + strconv.Itoa(int(port))
		}
	}
	u.Host = host
	if u.Path == "" {
		u.Path = "/"
	}
	u.RawQuery = escapeComponent(u.RawQuery, "'")
	return u.String()
}

// Escape unsafe bytes in place in the URL syntax, keeping existing escapes,
// query order, duplicate keys and literal '+' characters intact.
func escapeComponent(raw, extra string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	start := 0
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c > ' ' && c < 0x7f && c != '"' && c != '<' && c != '>' && strings.IndexByte(extra, c) < 0 {
			continue
		}
		b.WriteString(raw[start:i])
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&15])
		start = i + 1
	}
	if start == 0 {
		return raw
	}
	b.WriteString(raw[start:])
	return b.String()
}
