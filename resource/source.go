package resource

import (
	"fmt"
	"io"
	"net/url"
)

// effectiveStrict resolves the strict flag: unset (nil) means the default
// strict behaviour.
func effectiveStrict(s Source) bool {
	return s.Strict == nil || *s.Strict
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
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("unsupported url scheme %q: only http and https are supported", u.Scheme)
	}
	return nil
}

// warnCosts emits the non-fatal configuration warnings to stderr.
// Warnings never change what the resource does.
func warnCosts(s Source, stderr io.Writer) {
	if effectiveStrict(s) && s.SkipDownload {
		fmt.Fprintln(stderr, "warning: strict: true with skip_download: true means check pays the full-body download cost while get places nothing; this is almost never what is wanted")
	}
}
