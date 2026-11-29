package resource_test

// in (get) — payload placement and the decision record.
//
// get always writes metadata.json in the destination directory — alongside
// the payload when one is placed — and its stdout metadata carries the SAME
// record. Null record fields surface as empty strings in the stdout pairs.

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"

	"github.com/xtreme-nitin-ravindran/file-resource/resource"
)

var _ = ginkgo.Describe("in (get)", func() {
	ginkgo.It("downloads the payload and writes the full metadata.json record", func() {
		const body = "file content bytes"
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", `"et-1"`)
			w.Header().Set("Last-Modified", "Wed, 21 Oct 2015 07:28:00 GMT")
			_, _ = w.Write([]byte(body))
		})

		dir := ginkgo.GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL + "/feed.bin"},
			Version: resource.Version{Kind: resource.KindETag, Value: `"et-1"`},
		}
		stderr := new(strings.Builder)
		resp, err := resource.In(req, dir, stderr)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())

		ginkgo.By("placing the payload at the destination, named after the URL")
		payload, err := os.ReadFile(filepath.Join(dir, "feed.bin"))
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(string(payload)).To(gomega.Equal(body))

		ginkgo.By("writing the decision record to metadata.json")
		hash := sha256hex(body)
		gomega.Expect(readMetadata(filepath.Join(dir, "metadata.json"))).To(gomega.Equal(map[string]any{
			"url":            srv.URL + "/feed.bin",
			"kind":           "etag",
			"value":          `"et-1"`,
			"etag":           `"et-1"`,
			"last_modified":  "Wed, 21 Oct 2015 07:28:00 GMT",
			"content_length": float64(len(body)),
			"hash":           hash,
			"strict":         true,
			"skip_download":  false,
			"reason":         "payload downloaded",
		}))

		ginkgo.By("echoing the requested version and the same record on stdout")
		gomega.Expect(resp.Version).To(gomega.Equal(req.Version))
		gomega.Expect(resp.Metadata).To(gomega.Equal([]resource.MetadataField{
			{Name: "url", Value: srv.URL + "/feed.bin"},
			{Name: "kind", Value: "etag"},
			{Name: "value", Value: `"et-1"`},
			{Name: "etag", Value: `"et-1"`},
			{Name: "last_modified", Value: "Wed, 21 Oct 2015 07:28:00 GMT"},
			{Name: "content_length", Value: strconv.Itoa(len(body))},
			{Name: "hash", Value: hash},
			{Name: "strict", Value: "true"},
			{Name: "skip_download", Value: "false"},
			{Name: "reason", Value: "payload downloaded"},
		}))
		gomega.Expect(stderr.String()).To(gomega.BeEmpty())
	})

	ginkgo.It("honours destination and filename params, creating directories", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("b"))
		})

		dir := filepath.Join(ginkgo.GinkgoT().TempDir(), "nested", "new")
		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL + "/anything"},
			Version: resource.Version{Kind: resource.KindHash, Value: "abc"},
			Params:  resource.GetParams{Destination: "sub/dir", Filename: "custom.bin"},
		}
		_, err := resource.In(req, dir, io.Discard)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())

		payload, err := os.ReadFile(filepath.Join(dir, "sub", "dir", "custom.bin"))
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(string(payload)).To(gomega.Equal("b"))

		rec := readMetadata(filepath.Join(dir, "sub", "dir", "metadata.json"))
		gomega.Expect(rec["kind"]).To(gomega.Equal("hash"))
		gomega.Expect(rec["value"]).To(gomega.Equal("abc"))
	})

	ginkgo.It("falls back to 'download' when the URL has no basename", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("x"))
		})

		dir := ginkgo.GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL},
			Version: resource.Version{Kind: resource.KindHash, Value: sha256hex("x")},
		}
		_, err := resource.In(req, dir, io.Discard)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		_, err = os.Stat(filepath.Join(dir, "download"))
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
	})

	ginkgo.Describe("with skip_download", func() {
		ginkgo.It("makes no request and writes metadata.json only", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("never transferred"))
			})

			dir := ginkgo.GinkgoT().TempDir()
			stderr := new(strings.Builder)
			req := resource.GetRequest{
				Source:  resource.Source{URL: srv.URL + "/big.bin", SkipDownload: true},
				Version: resource.Version{Kind: resource.KindETag, Value: `"v1"`},
			}
			resp, err := resource.In(req, dir, stderr)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())

			ginkgo.By("never contacting the server")
			gomega.Expect(srv.count()).To(gomega.BeZero())

			ginkgo.By("placing nothing but metadata.json")
			gomega.Expect(listDir(dir)).To(gomega.Equal([]string{"metadata.json"}))

			ginkgo.By("echoing the requested version")
			gomega.Expect(resp.Version).To(gomega.Equal(req.Version))

			ginkgo.By("writing a record with null response fields and the skip reason")
			gomega.Expect(readMetadata(filepath.Join(dir, "metadata.json"))).To(gomega.Equal(map[string]any{
				"url":            srv.URL + "/big.bin",
				"kind":           "etag",
				"value":          `"v1"`,
				"etag":           nil,
				"last_modified":  nil,
				"content_length": nil,
				"hash":           nil,
				"strict":         true,
				"skip_download":  true,
				"reason":         "payload skipped (skip_download)",
			}))

			ginkgo.By("surfacing the same record on stdout with nulls as empty strings")
			gomega.Expect(resp.Metadata).To(gomega.Equal([]resource.MetadataField{
				{Name: "url", Value: srv.URL + "/big.bin"},
				{Name: "kind", Value: "etag"},
				{Name: "value", Value: `"v1"`},
				{Name: "etag", Value: ""},
				{Name: "last_modified", Value: ""},
				{Name: "content_length", Value: ""},
				{Name: "hash", Value: ""},
				{Name: "strict", Value: "true"},
				{Name: "skip_download", Value: "true"},
				{Name: "reason", Value: "payload skipped (skip_download)"},
			}))

			ginkgo.By("warning about the strict + skip_download combination")
			gomega.Expect(stderr.String()).To(gomega.ContainSubstring("strict"))
			gomega.Expect(stderr.String()).To(gomega.ContainSubstring("skip_download"))
		})
	})

	ginkgo.It("writes nothing when the download fails", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "gone", http.StatusNotFound)
		})

		dir := ginkgo.GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL + "/missing"},
			Version: resource.Version{Kind: resource.KindHash, Value: "x"},
		}
		_, err := resource.In(req, dir, io.Discard)
		gomega.Expect(err).To(gomega.HaveOccurred())

		_, statErr := os.Stat(filepath.Join(dir, "metadata.json"))
		gomega.Expect(os.IsNotExist(statErr)).To(gomega.BeTrue(), "no metadata.json may be written when the payload failed")
		gomega.Expect(listDir(dir)).To(gomega.BeEmpty())
	})

	ginkgo.It("sends configured headers", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer sekrit" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte("protected"))
		})

		dir := ginkgo.GinkgoT().TempDir()
		req := resource.GetRequest{
			Source: resource.Source{
				URL:     srv.URL + "/auth",
				Headers: map[string]string{"Authorization": "Bearer sekrit"},
			},
			Version: resource.Version{Kind: resource.KindHash, Value: "x"},
		}
		_, err := resource.In(req, dir, io.Discard)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())

		payload, err := os.ReadFile(filepath.Join(dir, "auth"))
		gomega.Expect(err).NotTo(gomega.HaveOccurred())
		gomega.Expect(string(payload)).To(gomega.Equal("protected"))
	})

	ginkgo.It("hashes the downloaded body even in non-strict mode", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", `"v1"`)
			_, _ = w.Write([]byte("data"))
		})

		dir := ginkgo.GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL + "/f", Strict: boolPtr(false)},
			Version: resource.Version{Kind: resource.KindETag, Value: `"v1"`},
		}
		_, err := resource.In(req, dir, io.Discard)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())

		rec := readMetadata(filepath.Join(dir, "metadata.json"))
		gomega.Expect(rec["strict"]).To(gomega.BeFalse())
		gomega.Expect(rec["hash"]).To(gomega.Equal(sha256hex("data")),
			"a body that was downloaded is always hashed and reported")
		gomega.Expect(rec["reason"]).To(gomega.Equal("payload downloaded"))
	})

	ginkgo.It("records weak ETags verbatim", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", `W/"w1"`)
			_, _ = w.Write([]byte("d"))
		})

		dir := ginkgo.GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL + "/f", Strict: boolPtr(false)},
			Version: resource.Version{Kind: resource.KindHash, Value: sha256hex("d")},
		}
		_, err := resource.In(req, dir, io.Discard)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())

		rec := readMetadata(filepath.Join(dir, "metadata.json"))
		gomega.Expect(rec["etag"]).To(gomega.Equal(`W/"w1"`), "the raw header, including W/ and quotes")
	})

	ginkgo.It("follows redirects and records final-hop metadata", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/start":
				http.Redirect(w, r, "/final", http.StatusFound)
			case "/final":
				w.Header().Set("ETag", `"fin"`)
				w.Header().Set("Last-Modified", "Thu, 01 Jan 1970 00:00:00 GMT")
				_, _ = w.Write([]byte("payload"))
			}
		})

		dir := ginkgo.GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL + "/start", Strict: boolPtr(false)},
			Version: resource.Version{Kind: resource.KindETag, Value: `"fin"`},
		}
		_, err := resource.In(req, dir, io.Discard)
		gomega.Expect(err).NotTo(gomega.HaveOccurred())

		rec := readMetadata(filepath.Join(dir, "metadata.json"))
		gomega.Expect(rec["url"]).To(gomega.Equal(srv.URL+"/start"), "the source URL as configured")
		gomega.Expect(rec["etag"]).To(gomega.Equal(`"fin"`), "validators come from the final hop")
		gomega.Expect(rec["hash"]).To(gomega.Equal(sha256hex("payload")))
		_, err = os.Stat(filepath.Join(dir, "start"))
		gomega.Expect(err).NotTo(gomega.HaveOccurred(), "the payload is named after the configured URL")
	})
})
