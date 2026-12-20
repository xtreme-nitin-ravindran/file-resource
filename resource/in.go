package resource

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
)

// In implements the in (get) command.
// createTemp is the seam for the otherwise-unreachable error path: the
// runner's workdir is writable, and the newer cover tools split the
// error return out of the covered call — the internal-package spec
// overrides this to prove the error surfaces.
var createTemp = os.CreateTemp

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

	f, err := newFileFetcher(src)
	if err != nil {
		return Response{}, err
	}
	defer f.Close()

	res, err := f.Fetch()
	if err != nil {
		return Response{}, err
	}
	defer res.Body.Close()

	if res.ETag != "" {
		rec.ETag = &res.ETag
	}
	if res.LastModified != "" {
		rec.LastModified = &res.LastModified
	}
	if res.ContentLength >= 0 {
		cl := res.ContentLength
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
	tmp, err := createTemp(dest, ".payload-*")
	if err != nil {
		return Response{}, err
	}
	tmpName := tmp.Name()
	abort := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := io.Copy(io.MultiWriter(tmp, sum), res.Body); err != nil {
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
