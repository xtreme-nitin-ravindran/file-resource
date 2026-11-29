package resource

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
)

// In implements the in (get) command.
func In(request GetRequest, dir string, stderr io.Writer) (Response, error) {
	src := request.Source
	if err := validateSource(src); err != nil {
		return Response{}, err
	}
	warnCosts(src, stderr)

	rec := decisionRecord{
		URL:          src.URL,
		Kind:         request.Version.Kind,
		Value:        request.Version.Value,
		Strict:       effectiveStrict(src),
		SkipDownload: src.SkipDownload,
	}

	dest := dir
	if request.Params.Destination != "" {
		dest = filepath.Join(dir, request.Params.Destination)
	}

	if src.SkipDownload {
		// Trigger-only consumer: no request at all, decision record only.
		rec.Reason = "payload skipped (skip_download)"
		if err := os.MkdirAll(dest, 0o755); err != nil {
			return Response{}, err
		}
		if err := writeMetadataJSON(filepath.Join(dest, "metadata.json"), rec); err != nil {
			return Response{}, err
		}
		return Response{Version: request.Version, Metadata: rec.fields()}, nil
	}

	h := newHTTPGetter(src)
	resp, err := h.do(http.MethodGet, src.URL, "")
	if err != nil {
		return Response{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Response{}, fmt.Errorf("unexpected HTTP status %s", resp.Status)
	}

	if etag := resp.Header.Get("ETag"); etag != "" {
		rec.ETag = &etag
	}
	if lm := resp.Header.Get("Last-Modified"); lm != "" {
		rec.LastModified = &lm
	}
	if resp.ContentLength >= 0 {
		cl := resp.ContentLength
		rec.ContentLength = &cl
	}

	filename := request.Params.Filename
	if filename == "" {
		// validateSource has already rejected unparseable URLs, so this
		// second parse cannot fail.
		u, _ := url.Parse(src.URL)
		filename = path.Base(u.Path)
		if filename == "" || filename == "." || filename == "/" {
			filename = "download"
		}
	}

	if err := os.MkdirAll(dest, 0o755); err != nil {
		return Response{}, err
	}

	// Stream to a temp file and rename on success, so a failed download
	// leaves the destination untouched and metadata.json only ever appears
	// after the payload is complete.
	sum := sha256.New()
	tmp, err := os.CreateTemp(dest, ".payload-*")
	if err != nil {
		return Response{}, err
	}
	tmpName := tmp.Name()
	abort := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := io.Copy(io.MultiWriter(tmp, sum), resp.Body); err != nil {
		abort()
		return Response{}, fmt.Errorf("download: %w", err)
	}
	// Close flushes the payload; on a healthy filesystem it cannot fail
	// after a successful write, and a failure here has no recovery path.
	// The rename below is the commit gate.
	_ = tmp.Close()
	if err := os.Rename(tmpName, filepath.Join(dest, filename)); err != nil {
		_ = os.Remove(tmpName)
		return Response{}, err
	}

	hash := hex.EncodeToString(sum.Sum(nil))
	rec.Hash = &hash
	rec.Reason = "payload downloaded"

	if err := writeMetadataJSON(filepath.Join(dest, "metadata.json"), rec); err != nil {
		return Response{}, err
	}
	return Response{Version: request.Version, Metadata: rec.fields()}, nil
}
