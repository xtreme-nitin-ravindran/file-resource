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

	h := newHTTPGetter(src)
	if effectiveStrict(src) {
		return checkStrict(h, src, request.Version, stderr)
	}
	return checkNonStrict(h, src, request.Version)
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

	resp, err := h.do(http.MethodHead, src.URL, ifNoneMatch)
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

	if etag := resp.Header.Get("ETag"); usableETag(etag) {
		cur := Version{Kind: KindETag, Value: etag}
		if prev == nil || prev.Kind != KindETag || prev.Value != etag {
			return []Version{cur}, nil
		}
		return []Version{}, nil
	}

	// No usable ETag: the full-body hash keeps correctness.
	return checkHashFallback(h, src, prev)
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
	sum := sha256.New()
	if _, err := io.Copy(sum, resp.Body); err != nil {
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
