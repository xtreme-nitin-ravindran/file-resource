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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/xtreme-nitin-ravindran/file-resource/resource"
)

var _ = Describe("in (get)", func() {
	It("downloads the payload and writes the full metadata.json record", func() {
		const body = "file content bytes"
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", `"et-1"`)
			w.Header().Set("Last-Modified", "Wed, 21 Oct 2015 07:28:00 GMT")
			_, _ = w.Write([]byte(body))
		})

		dir := GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL + "/feed.bin"},
			Version: resource.Version{Kind: resource.KindETag, Value: `"et-1"`},
		}
		stderr := new(strings.Builder)
		resp, err := resource.In(req, dir, stderr)
		Expect(err).NotTo(HaveOccurred())

		By("placing the payload at the destination, named after the URL")
		payload, err := os.ReadFile(filepath.Join(dir, "feed.bin"))
		Expect(err).NotTo(HaveOccurred())
		Expect(string(payload)).To(Equal(body))

		By("writing the decision record to metadata.json")
		hash := sha256hex(body)
		Expect(readMetadata(filepath.Join(dir, "metadata.json"))).To(Equal(map[string]any{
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

		By("echoing the requested version and the same record on stdout")
		Expect(resp.Version).To(Equal(req.Version))
		Expect(resp.Metadata).To(Equal([]resource.MetadataField{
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
		Expect(stderr.String()).To(BeEmpty())
	})

	It("honours destination and filename params, creating directories", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("b"))
		})

		dir := filepath.Join(GinkgoT().TempDir(), "nested", "new")
		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL + "/anything"},
			Version: resource.Version{Kind: resource.KindHash, Value: "abc"},
			Params:  resource.GetParams{Destination: "sub/dir", Filename: "custom.bin"},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).NotTo(HaveOccurred())

		payload, err := os.ReadFile(filepath.Join(dir, "sub", "dir", "custom.bin"))
		Expect(err).NotTo(HaveOccurred())
		Expect(string(payload)).To(Equal("b"))

		rec := readMetadata(filepath.Join(dir, "sub", "dir", "metadata.json"))
		Expect(rec["kind"]).To(Equal("hash"))
		Expect(rec["value"]).To(Equal("abc"))
	})

	It("falls back to 'download' when the URL has no basename", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("x"))
		})

		dir := GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL},
			Version: resource.Version{Kind: resource.KindHash, Value: sha256hex("x")},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).NotTo(HaveOccurred())
		_, err = os.Stat(filepath.Join(dir, "download"))
		Expect(err).NotTo(HaveOccurred())
	})

	Describe("with skip_download", func() {
		It("makes no request and writes metadata.json only", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("never transferred"))
			})

			dir := GinkgoT().TempDir()
			stderr := new(strings.Builder)
			req := resource.GetRequest{
				Source:  resource.Source{URL: srv.URL + "/big.bin", SkipDownload: true},
				Version: resource.Version{Kind: resource.KindETag, Value: `"v1"`},
			}
			resp, err := resource.In(req, dir, stderr)
			Expect(err).NotTo(HaveOccurred())

			By("never contacting the server")
			Expect(srv.count()).To(BeZero())

			By("placing nothing but metadata.json")
			Expect(listDir(dir)).To(Equal([]string{"metadata.json"}))

			By("echoing the requested version")
			Expect(resp.Version).To(Equal(req.Version))

			By("writing a record with null response fields and the skip reason")
			Expect(readMetadata(filepath.Join(dir, "metadata.json"))).To(Equal(map[string]any{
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

			By("surfacing the same record on stdout with nulls as empty strings")
			Expect(resp.Metadata).To(Equal([]resource.MetadataField{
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

			By("warning about the strict + skip_download combination")
			Expect(stderr.String()).To(ContainSubstring("strict"))
			Expect(stderr.String()).To(ContainSubstring("skip_download"))
		})
	})

	It("writes nothing when the download fails", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "gone", http.StatusNotFound)
		})

		dir := GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL + "/missing"},
			Version: resource.Version{Kind: resource.KindHash, Value: "x"},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).To(HaveOccurred())

		_, statErr := os.Stat(filepath.Join(dir, "metadata.json"))
		Expect(os.IsNotExist(statErr)).To(BeTrue(), "no metadata.json may be written when the payload failed")
		Expect(listDir(dir)).To(BeEmpty())
	})

	It("errors when the destination directory cannot be created", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("x"))
		})
		file := filepath.Join(GinkgoT().TempDir(), "occupied")
		Expect(os.WriteFile(file, []byte("not a dir"), 0o644)).To(Succeed())

		for _, skip := range []bool{false, true} {
			req := resource.GetRequest{
				Source:  resource.Source{URL: srv.URL + "/f", SkipDownload: skip},
				Version: resource.Version{Kind: resource.KindHash, Value: "abc"},
			}
			_, err := resource.In(req, file, io.Discard)
			Expect(err).To(HaveOccurred(), "skip_download=%t", skip)
		}
	})

	It("errors when the download cannot connect", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			panic(http.ErrAbortHandler)
		})
		dir := GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL + "/f.bin"},
			Version: resource.Version{Kind: resource.KindHash, Value: "x"},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).To(HaveOccurred())
	})

	It("errors when the destination directory cannot host a temp file", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("x"))
		})
		if os.Geteuid() == 0 {
			Skip("permission bits are not enforced for root")
		}
		dir := filepath.Join(GinkgoT().TempDir(), "locked")
		Expect(os.MkdirAll(dir, 0o755)).To(Succeed())
		Expect(os.Chmod(dir, 0o555)).To(Succeed())

		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL + "/f.bin"},
			Version: resource.Version{Kind: resource.KindHash, Value: "x"},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).To(HaveOccurred())
	})

	It("errors when metadata.json cannot be written", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("x"))
		})
		dir := GinkgoT().TempDir()
		Expect(os.Mkdir(filepath.Join(dir, "metadata.json"), 0o755)).To(Succeed())

		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL + "/f.bin"},
			Version: resource.Version{Kind: resource.KindHash, Value: "x"},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).To(HaveOccurred())
		_, statErr := os.Stat(filepath.Join(dir, "f.bin"))
		Expect(statErr).NotTo(HaveOccurred(), "the payload was placed before the metadata write failed")
	})

	It("errors in skip_download mode when metadata.json cannot be written", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("never"))
		})
		dir := GinkgoT().TempDir()
		Expect(os.Mkdir(filepath.Join(dir, "metadata.json"), 0o755)).To(Succeed())

		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL + "/f.bin", SkipDownload: true},
			Version: resource.Version{Kind: resource.KindETag, Value: `"v1"`},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).To(HaveOccurred())
		Expect(srv.count()).To(BeZero(), "skip_download must not contact the server even when metadata fails")
	})

	It("removes the temp file when the download is truncated", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte("short"))
		})
		dir := GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL + "/f.bin"},
			Version: resource.Version{Kind: resource.KindHash, Value: "x"},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).To(HaveOccurred())
		Expect(listDir(dir)).To(BeEmpty(), "a failed download must leave the destination untouched")
	})

	It("fails when the payload path is an existing directory", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("x"))
		})
		dir := GinkgoT().TempDir()
		Expect(os.Mkdir(filepath.Join(dir, "feed.bin"), 0o755)).To(Succeed())

		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL + "/feed.bin"},
			Version: resource.Version{Kind: resource.KindHash, Value: "x"},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).To(HaveOccurred())
		Expect(listDir(dir)).To(Equal([]string{"feed.bin"}), "no temp file may remain")
	})

	It("sends configured headers", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer sekrit" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte("protected"))
		})

		dir := GinkgoT().TempDir()
		req := resource.GetRequest{
			Source: resource.Source{
				URL:     srv.URL + "/auth",
				Headers: map[string]string{"Authorization": "Bearer sekrit"},
			},
			Version: resource.Version{Kind: resource.KindHash, Value: "x"},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).NotTo(HaveOccurred())

		payload, err := os.ReadFile(filepath.Join(dir, "auth"))
		Expect(err).NotTo(HaveOccurred())
		Expect(string(payload)).To(Equal("protected"))
	})

	It("hashes the downloaded body even in non-strict mode", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", `"v1"`)
			_, _ = w.Write([]byte("data"))
		})

		dir := GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL + "/f", Strict: boolPtr(false)},
			Version: resource.Version{Kind: resource.KindETag, Value: `"v1"`},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).NotTo(HaveOccurred())

		rec := readMetadata(filepath.Join(dir, "metadata.json"))
		Expect(rec["strict"]).To(BeFalse())
		Expect(rec["hash"]).To(Equal(sha256hex("data")),
			"a body that was downloaded is always hashed and reported")
		Expect(rec["reason"]).To(Equal("payload downloaded"))
	})

	It("records weak ETags verbatim", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", `W/"w1"`)
			_, _ = w.Write([]byte("d"))
		})

		dir := GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL + "/f", Strict: boolPtr(false)},
			Version: resource.Version{Kind: resource.KindHash, Value: sha256hex("d")},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).NotTo(HaveOccurred())

		rec := readMetadata(filepath.Join(dir, "metadata.json"))
		Expect(rec["etag"]).To(Equal(`W/"w1"`), "the raw header, including W/ and quotes")
	})

	It("follows redirects and records final-hop metadata", func() {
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

		dir := GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  resource.Source{URL: srv.URL + "/start", Strict: boolPtr(false)},
			Version: resource.Version{Kind: resource.KindETag, Value: `"fin"`},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).NotTo(HaveOccurred())

		rec := readMetadata(filepath.Join(dir, "metadata.json"))
		Expect(rec["url"]).To(Equal(srv.URL+"/start"), "the source URL as configured")
		Expect(rec["etag"]).To(Equal(`"fin"`), "validators come from the final hop")
		Expect(rec["hash"]).To(Equal(sha256hex("payload")))
		_, err = os.Stat(filepath.Join(dir, "start"))
		Expect(err).NotTo(HaveOccurred(), "the payload is named after the configured URL")
	})
})
