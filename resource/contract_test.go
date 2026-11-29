package resource_test

// ============================================================================
// file-resource — API contract and wire format
// ============================================================================
//
// This suite is the specification. It compiles only against the exact public
// API documented below, and every behavioural spec pins part of that
// contract. When a spec fails, the implementation is wrong — or the spec is
// wrong, in which case fix the spec first.
//
// Expected layout
//
//   go.mod            module github.com/xtreme-nitin-ravindran/file-resource
//   main.go           thin CLI: dispatch on basename(os.Args[0]) to
//                     resource.Check / resource.In / resource.Out;
//                     "in" receives the destination dir as os.Args[1]
//   resource/*.go     the implementation
//
// Public API (compile-time pinned in resource_suite_test.go)
//
//   const (
//       KindETag = "etag"
//       KindHash = "hash"
//   )
//
//   type Source struct {
//       URL            string            `json:"url"`
//       Strict         *bool             `json:"strict,omitempty"`
//       SkipDownload   bool              `json:"skip_download,omitempty"`
//       SkipTLSVerify  bool              `json:"skip_tls_verify,omitempty"`
//       Headers        map[string]string `json:"headers,omitempty"`
//       TimeoutSeconds int               `json:"timeout_seconds,omitempty"`
//   }
//
//   type Version struct{ Kind, Value string }   // json tags: kind, value
//
//   type CheckRequest struct {
//       Source  Source   `json:"source"`
//       Version *Version `json:"version,omitempty"`
//   }
//
//   type GetParams struct {
//       Destination string `json:"destination,omitempty"`
//       Filename    string `json:"filename,omitempty"`
//   }
//
//   type GetRequest struct {
//       Source  Source    `json:"source"`
//       Version Version   `json:"version"`
//       Params  GetParams `json:"params,omitempty"`
//   }
//
//   type PutRequest struct {
//       Source  Source          `json:"source"`
//       Version *Version        `json:"version,omitempty"`
//       Params  json.RawMessage `json:"params,omitempty"`
//   }
//
//   type MetadataField struct{ Name, Value string } // json tags: name, value
//
//   type Response struct {
//       Version  Version         `json:"version"`
//       Metadata []MetadataField `json:"metadata"`
//   }
//
//   func Check(CheckRequest, stderr io.Writer) ([]Version, error)
//   func In(GetRequest, dir string, stderr io.Writer) (Response, error)
//   func Out(PutRequest, stderr io.Writer) (Response, error)
//
// Behavioural pins the specs enforce
//
//   Weak ETags (W/"...") are NOT usable validators → fall back to hash.
//   Hash = SHA-256, lowercase hex.
//   get payload filename: params.filename, else basename(URL path), else
//   "download".
//   get reason strings: "payload downloaded" |
//   "payload skipped (skip_download)".
//   put echoes the input version (reason "no-op"); a bare put emits version
//   {kind:"", value:""} (reason "no version supplied").
//   A strict check warns to stderr when Content-Length >= 100 MiB
//   (104857600 bytes).
//   A non-strict check transfers zero body bytes (HEAD, possibly
//   conditional; GET only when the check must hash).
//   On a cross-origin redirect ALL configured headers are dropped.
//   get does not verify the payload hash against the requested version; it
//   reports the hash of what it actually downloaded.
//   Warnings go to stderr and never stop the command; a returned error ⇒
//   the CLI exits non-zero, success ⇒ exit 0.
//   stdout metadata pairs follow the table order: url, kind, value, etag,
//   last_modified, content_length, hash, strict, skip_download, reason.
//   Null record fields surface as empty strings.
//   An unchanged check returns an EMPTY slice (serializes as "[]", never
//   "null"); it emits at most one version per run, so newest-first ordering
//   is trivially satisfied.

import (
	"encoding/json"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"

	"github.com/xtreme-nitin-ravindran/file-resource/resource"
)

var _ = ginkgo.Describe("Contract: API and wire formats", func() {
	ginkgo.It("marshals versions as a {kind, value} object", func() {
		b, err := json.Marshal(resource.Version{Kind: resource.KindETag, Value: `"v1"`})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())

		var m map[string]string
		gomega.Expect(json.Unmarshal(b, &m)).To(gomega.Succeed())
		gomega.Expect(m).To(gomega.Equal(map[string]string{"kind": "etag", "value": `"v1"`}))
	})

	ginkgo.It("unmarshals versions", func() {
		var v resource.Version
		gomega.Expect(json.Unmarshal([]byte(`{"kind":"hash","value":"abc123"}`), &v)).To(gomega.Succeed())
		gomega.Expect(v).To(gomega.Equal(resource.Version{Kind: resource.KindHash, Value: "abc123"}))
	})

	ginkgo.It("unmarshals the full source block", func() {
		in := `{
			"url": "https://example.com/f.bin",
			"strict": false,
			"skip_download": true,
			"skip_tls_verify": true,
			"headers": {"A": "B"},
			"timeout_seconds": 5
		}`
		var s resource.Source
		gomega.Expect(json.Unmarshal([]byte(in), &s)).To(gomega.Succeed())

		gomega.Expect(s.URL).To(gomega.Equal("https://example.com/f.bin"))
		gomega.Expect(s.Strict).NotTo(gomega.BeNil(), "an explicit strict:false must be preserved (nil means the default)")
		gomega.Expect(*s.Strict).To(gomega.BeFalse())
		gomega.Expect(s.SkipDownload).To(gomega.BeTrue())
		gomega.Expect(s.SkipTLSVerify).To(gomega.BeTrue())
		gomega.Expect(s.Headers).To(gomega.Equal(map[string]string{"A": "B"}))
		gomega.Expect(s.TimeoutSeconds).To(gomega.Equal(5))
	})

	ginkgo.It("omits strict from the wire when unset", func() {
		b, err := json.Marshal(resource.Source{URL: "u"})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())

		var m map[string]any
		gomega.Expect(json.Unmarshal(b, &m)).To(gomega.Succeed())
		gomega.Expect(m).NotTo(gomega.HaveKey("strict"))
	})

	ginkgo.It("unmarshals a check request carrying a version", func() {
		var req resource.CheckRequest
		in := `{"source": {"url": "https://example.com/f.bin"}, "version": {"kind": "etag", "value": "x"}}`
		gomega.Expect(json.Unmarshal([]byte(in), &req)).To(gomega.Succeed())

		gomega.Expect(req.Source.URL).To(gomega.Equal("https://example.com/f.bin"))
		gomega.Expect(req.Version).NotTo(gomega.BeNil())
		gomega.Expect(*req.Version).To(gomega.Equal(resource.Version{Kind: "etag", Value: "x"}))
	})

	ginkgo.It("treats a first check (no version key) as a nil version", func() {
		var first resource.CheckRequest
		gomega.Expect(json.Unmarshal([]byte(`{"source": {"url": "https://example.com/f.bin"}}`), &first)).To(gomega.Succeed())
		gomega.Expect(first.Version).To(gomega.BeNil())
	})

	ginkgo.It("unmarshals a get request with params", func() {
		var req resource.GetRequest
		in := `{
			"source": {"url": "https://example.com/f.bin"},
			"version": {"kind": "hash", "value": "abc"},
			"params": {"destination": "sub", "filename": "x.bin"}
		}`
		gomega.Expect(json.Unmarshal([]byte(in), &req)).To(gomega.Succeed())

		gomega.Expect(req.Version).To(gomega.Equal(resource.Version{Kind: "hash", Value: "abc"}))
		gomega.Expect(req.Params.Destination).To(gomega.Equal("sub"))
		gomega.Expect(req.Params.Filename).To(gomega.Equal("x.bin"))
	})

	ginkgo.It("unmarshals a bare put request and preserves params verbatim", func() {
		var req resource.PutRequest
		gomega.Expect(json.Unmarshal([]byte(`{"source": {"url": "https://example.com/f.bin"}, "params": {"nested": [1,2]}}`), &req)).To(gomega.Succeed())

		gomega.Expect(req.Version).To(gomega.BeNil())
		gomega.Expect(string(req.Params)).To(gomega.Equal(`{"nested": [1,2]}`))
	})

	ginkgo.It("marshals responses as {version, metadata}", func() {
		b, err := json.Marshal(resource.Response{
			Version:  resource.Version{Kind: resource.KindHash, Value: "abc"},
			Metadata: []resource.MetadataField{{Name: "strict", Value: "true"}},
		})
		gomega.Expect(err).NotTo(gomega.HaveOccurred())

		var m map[string]any
		gomega.Expect(json.Unmarshal(b, &m)).To(gomega.Succeed())
		gomega.Expect(m).To(gomega.HaveKeyWithValue("version", gomega.HaveKeyWithValue("kind", "hash")))
		gomega.Expect(m["version"].(map[string]any)["value"]).To(gomega.Equal("abc"))
		gomega.Expect(m).To(gomega.HaveKey("metadata"))
		md := m["metadata"].([]any)
		gomega.Expect(md).To(gomega.HaveLen(1))
		gomega.Expect(md[0]).To(gomega.Equal(map[string]any{"name": "strict", "value": "true"}))
	})
})
