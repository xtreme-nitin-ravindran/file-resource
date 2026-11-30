package resource

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// largeContentLengthBytes is the threshold above which a strict check
// warns, because every check re-downloads that much.
const largeContentLengthBytes = 104857600 // 100 MiB

// Check implements the check command.
func Check(request CheckRequest, stderr io.Writer) ([]Version, error) {
	src := request.Source
	if err := validateSource(src); err != nil {
		return nil, err
	}
	warnCosts(src, stderr)

	// Non-http transports have no usable cheap validator: strict and
	// non-strict both hash (the lean model of PRD §13.1).
	if s := schemeOf(src.URL); s == "ftp" || s == "ftps" || s == "sftp" {
		f, err := newFileFetcher(src)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return checkHashedFile(f, request.Version)
	}

	h := newHTTPGetter(src)
	if effectiveStrict(src) {
		return checkStrict(h, src, request.Version, stderr)
	}
	return checkNonStrict(h, src, request.Version)
}

// checkHashedFile versions a non-http source on the content hash.
func checkHashedFile(f fileFetcher, prev *Version) ([]Version, error) {
	res, err := f.Fetch()
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	hash, err := hashReader(res.Body)
	if err != nil {
		return nil, err
	}
	cur := Version{Kind: KindHash, Value: hash}
	if prev == nil || prev.Kind != KindHash || prev.Value != hash {
		return []Version{cur}, nil
	}
	return []Version{}, nil
}

// checkStrict sends an unconditional GET, hashes the body, and fires only
// when the content hash differs.
func checkStrict(h *httpGetter, src Source, prev *Version, stderr io.Writer) ([]Version, error) {
	resp, err := h.do(http.MethodGet, src.URL, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected HTTP status %s", resp.Status)
	}
	warnLargeFile(resp, stderr)

	hash, err := hashResponseBody(resp)
	if err != nil {
		return nil, err
	}

	cur := Version{Kind: KindHash, Value: hash}
	if prev == nil || prev.Kind != KindHash || prev.Value != hash {
		return []Version{cur}, nil
	}
	return []Version{}, nil
}

// checkNonStrict versions on the ETag without downloading the body, falling
// back to the content hash when the server offers no usable ETag.
func checkNonStrict(h *httpGetter, src Source, prev *Version) ([]Version, error) {
	var ifNoneMatch string
	if prev != nil && prev.Kind == KindETag {
		ifNoneMatch = prev.Value
	}

	resp, usedGET, err := probe(h, src.URL, ifNoneMatch)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusNotModified:
		if ifNoneMatch == "" {
			return nil, fmt.Errorf("unexpected HTTP 304 without a stored ETag")
		}
		return []Version{}, nil
	case http.StatusOK:
	default:
		return nil, fmt.Errorf("unexpected HTTP status %s", resp.Status)
	}

	etag := resp.Header.Get("ETag")
	if !usableETag(etag) {
		// No usable ETag: the full-body hash keeps correctness. A probe that
		// already fell back to GET holds the body; hash it in place.
		if usedGET {
			return hashVersion(resp, prev)
		}
		return checkHashFallback(h, src, prev)
	}

	// An unchanged ETag needs no second sample.
	if prev != nil && prev.Kind == KindETag && prev.Value == etag {
		return []Version{}, nil
	}

	// A new version is about to fire. Sample the ETag once more: a server
	// that rotates its ETag on every request is not a usable validator and
	// must fall back to the hash instead of firing on every check.
	stable, err := stableETag(h, src, etag)
	if err != nil {
		return nil, err
	}
	if !stable {
		return checkHashFallback(h, src, prev)
	}
	return []Version{{Kind: KindETag, Value: etag}}, nil
}

// probe issues one metadata-only sample: a HEAD, or a conditional GET for
// servers that do not implement HEAD. The boolean reports whether the sample
// ended up a GET, whose body is available to hash in place.
func probe(h *httpGetter, rawURL, ifNoneMatch string) (*http.Response, bool, error) {
	resp, err := h.do(http.MethodHead, rawURL, ifNoneMatch)
	if err != nil {
		return nil, false, err
	}
	if resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented {
		resp.Body.Close()
		resp, err = h.do(http.MethodGet, rawURL, ifNoneMatch)
		return resp, true, err
	}
	return resp, false, nil
}

// stableETag re-samples the resource with If-None-Match set to the candidate
// ETag. A 304 (or a repeated ETag) confirms stability; anything else means
// the server rotates its validator and the candidate must not be trusted.
func stableETag(h *httpGetter, src Source, etag string) (bool, error) {
	resp, _, err := probe(h, src.URL, etag)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusNotModified:
		return true, nil
	case http.StatusOK:
		return resp.Header.Get("ETag") == etag, nil
	default:
		return false, fmt.Errorf("unexpected HTTP status %s", resp.Status)
	}
}

func checkHashFallback(h *httpGetter, src Source, prev *Version) ([]Version, error) {
	resp, err := h.do(http.MethodGet, src.URL, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected HTTP status %s", resp.Status)
	}
	return hashVersion(resp, prev)
}

// hashVersion versions the body of an in-hand response: it hashes the bytes
// and fires only when the content hash differs from the last-seen version.
func hashVersion(resp *http.Response, prev *Version) ([]Version, error) {
	hash, err := hashResponseBody(resp)
	if err != nil {
		return nil, err
	}
	cur := Version{Kind: KindHash, Value: hash}
	if prev == nil || prev.Kind != KindHash || prev.Value != hash {
		return []Version{cur}, nil
	}
	return []Version{}, nil
}

// usableETag reports whether an ETag may drive a non-strict version. Weak
// ETags (W/) are not usable validators; anything else, verbatim, is.
func usableETag(etag string) bool {
	return etag != "" && !strings.HasPrefix(etag, "W/")
}

func hashResponseBody(resp *http.Response) (string, error) {
	return hashReader(resp.Body)
}

// hashReader hashes a stream in full.
func hashReader(r io.Reader) (string, error) {
	sum := sha256.New()
	if _, err := io.Copy(sum, r); err != nil {
		return "", fmt.Errorf("read body: %w", err)
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// warnLargeFile is the strict-mode Content-Length warning: non-fatal, and
// the check proceeds exactly as configured.
func warnLargeFile(resp *http.Response, stderr io.Writer) {
	cl := resp.Header.Get("Content-Length")
	if cl == "" {
		return
	}
	n, err := strconv.ParseInt(cl, 10, 64)
	if err != nil || n < largeContentLengthBytes {
		return
	}
	fmt.Fprintf(stderr, "warning: large file (%s bytes) in strict mode: every check re-downloads the full body to hash it\n", cl)
}
