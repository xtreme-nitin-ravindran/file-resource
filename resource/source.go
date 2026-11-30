package resource

import (
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
)

// effectiveStrict resolves the strict flag: unset (nil) means the default
// strict behaviour.
func effectiveStrict(s Source) bool {
	return s.Strict == nil || *s.Strict
}

// schemeOf extracts the URL scheme in lowercase, or "" when the URL cannot
// be parsed.
func schemeOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Scheme)
}

// withDefaultPort returns host:port, filling in def when the URL carries no
// explicit port.
func withDefaultPort(u *url.URL, def string) string {
	if u.Port() != "" {
		return u.Host
	}
	return net.JoinHostPort(u.Hostname(), def)
}

// validateSource rejects configurations the resource cannot act on.
func validateSource(s Source) error {
	if s.URL == "" {
		return fmt.Errorf("url is required")
	}
	u, err := url.Parse(s.URL)
	if err != nil {
		return fmt.Errorf("invalid url %q: %v", s.URL, err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	case "ftp", "ftps":
		// username/password optional: anonymous login when unset
	case "sftp":
		if s.Username == "" {
			return fmt.Errorf("username is required for sftp sources")
		}
		if s.Password == "" && s.SFTPPrivateKey == "" {
			return fmt.Errorf("sftp sources require password or sftp_private_key")
		}
	default:
		return fmt.Errorf("unsupported url scheme %q: only http, https, ftp, ftps and sftp are supported", u.Scheme)
	}
	return nil
}

// warnCosts emits the non-fatal configuration warnings to stderr.
// Warnings never change what the resource does.
func warnCosts(s Source, stderr io.Writer) {
	if effectiveStrict(s) && s.SkipDownload {
		fmt.Fprintln(stderr, "warning: strict: true with skip_download: true means check pays the full-body download cost while get places nothing; this is almost never what is wanted")
	}
	switch schemeOf(s.URL) {
	case "ftp":
		fmt.Fprintln(stderr, "warning: ftp:// transfers credentials and the payload in cleartext; prefer ftps:// or sftp://")
	case "sftp":
		if s.SFTPKnownHosts == "" {
			fmt.Fprintln(stderr, "warning: sftp host key is not verified; set sftp_known_hosts to pin the server key")
		}
	}
}
