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
//       Username       string            `json:"username,omitempty"`
//       Password       string            `json:"password,omitempty"`
//       SFTPPrivateKey string            `json:"sftp_private_key,omitempty"`
//       SFTPKnownHosts string            `json:"sftp_known_hosts,omitempty"`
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
//   conditional; a server that does not implement HEAD is retried with a
//   conditional GET; a full GET only when the check must hash). An ETag is
//   trusted only when stable across two samples: a check about to emit a
//   version re-samples once, and a rotating ETag falls back to the hash.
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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/xtreme-nitin-ravindran/file-resource/resource"
)

var _ = Describe("Contract: API and wire formats", func() {
	It("marshals versions as a {kind, value} object", func() {
		b, err := json.Marshal(resource.Version{Kind: resource.KindETag, Value: `"v1"`})
		Expect(err).NotTo(HaveOccurred())

		var m map[string]string
		Expect(json.Unmarshal(b, &m)).To(Succeed())
		Expect(m).To(Equal(map[string]string{"kind": "etag", "value": `"v1"`}))
	})

	It("unmarshals versions", func() {
		var v resource.Version
		Expect(json.Unmarshal([]byte(`{"kind":"hash","value":"abc123"}`), &v)).To(Succeed())
		Expect(v).To(Equal(resource.Version{Kind: resource.KindHash, Value: "abc123"}))
	})

	It("unmarshals the full source block", func() {
		in := `{
			"url": "https://example.com/f.bin",
			"strict": false,
			"skip_download": true,
			"skip_tls_verify": true,
			"headers": {"A": "B"},
			"timeout_seconds": 5
		}`
		var s resource.Source
		Expect(json.Unmarshal([]byte(in), &s)).To(Succeed())

		Expect(s.URL).To(Equal("https://example.com/f.bin"))
		Expect(s.Strict).NotTo(BeNil(), "an explicit strict:false must be preserved (nil means the default)")
		Expect(*s.Strict).To(BeFalse())
		Expect(s.SkipDownload).To(BeTrue())
		Expect(s.SkipTLSVerify).To(BeTrue())
		Expect(s.Headers).To(Equal(map[string]string{"A": "B"}))
		Expect(s.TimeoutSeconds).To(Equal(5))
	})

	It("unmarshals the ftp/sftp credential fields", func() {
		in := `{
			"url": "sftp://example.com/f.bin",
			"username": "u",
			"password": "p",
			"sftp_private_key": "k",
			"sftp_known_hosts": "hk"
		}`
		var s resource.Source
		Expect(json.Unmarshal([]byte(in), &s)).To(Succeed())

		Expect(s.Username).To(Equal("u"))
		Expect(s.Password).To(Equal("p"))
		Expect(s.SFTPPrivateKey).To(Equal("k"))
		Expect(s.SFTPKnownHosts).To(Equal("hk"))
	})

	It("omits strict from the wire when unset", func() {
		b, err := json.Marshal(resource.Source{URL: "u"})
		Expect(err).NotTo(HaveOccurred())

		var m map[string]any
		Expect(json.Unmarshal(b, &m)).To(Succeed())
		Expect(m).NotTo(HaveKey("strict"))
	})

	It("unmarshals a check request carrying a version", func() {
		var req resource.CheckRequest
		in := `{"source": {"url": "https://example.com/f.bin"}, "version": {"kind": "etag", "value": "x"}}`
		Expect(json.Unmarshal([]byte(in), &req)).To(Succeed())

		Expect(req.Source.URL).To(Equal("https://example.com/f.bin"))
		Expect(req.Version).NotTo(BeNil())
		Expect(*req.Version).To(Equal(resource.Version{Kind: "etag", Value: "x"}))
	})

	It("treats a first check (no version key) as a nil version", func() {
		var first resource.CheckRequest
		Expect(json.Unmarshal([]byte(`{"source": {"url": "https://example.com/f.bin"}}`), &first)).To(Succeed())
		Expect(first.Version).To(BeNil())
	})

	It("unmarshals a get request with params", func() {
		var req resource.GetRequest
		in := `{
			"source": {"url": "https://example.com/f.bin"},
			"version": {"kind": "hash", "value": "abc"},
			"params": {"destination": "sub", "filename": "x.bin"}
		}`
		Expect(json.Unmarshal([]byte(in), &req)).To(Succeed())

		Expect(req.Version).To(Equal(resource.Version{Kind: "hash", Value: "abc"}))
		Expect(req.Params.Destination).To(Equal("sub"))
		Expect(req.Params.Filename).To(Equal("x.bin"))
	})

	It("unmarshals a bare put request and preserves params verbatim", func() {
		var req resource.PutRequest
		Expect(json.Unmarshal([]byte(`{"source": {"url": "https://example.com/f.bin"}, "params": {"nested": [1,2]}}`), &req)).To(Succeed())

		Expect(req.Version).To(BeNil())
		Expect(string(req.Params)).To(Equal(`{"nested": [1,2]}`))
	})

	It("marshals responses as {version, metadata}", func() {
		b, err := json.Marshal(resource.Response{
			Version:  resource.Version{Kind: resource.KindHash, Value: "abc"},
			Metadata: []resource.MetadataField{{Name: "strict", Value: "true"}},
		})
		Expect(err).NotTo(HaveOccurred())

		var m map[string]any
		Expect(json.Unmarshal(b, &m)).To(Succeed())
		Expect(m).To(HaveKeyWithValue("version", HaveKeyWithValue("kind", "hash")))
		Expect(m["version"].(map[string]any)["value"]).To(Equal("abc"))
		Expect(m).To(HaveKey("metadata"))
		md := m["metadata"].([]any)
		Expect(md).To(HaveLen(1))
		Expect(md[0]).To(Equal(map[string]any{"name": "strict", "value": "true"}))
	})
})
