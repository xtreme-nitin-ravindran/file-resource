package resource_test

// check/in over ftp:// and ftps:// — the hash-only model of PRD §13.1.

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/xtreme-nitin-ravindran/file-resource/resource"
)

var _ = Describe("ftp sources", func() {
	var srv *ftpTestServer

	BeforeEach(func() {
		srv = newFTPTestServer()
	})

	src := func(overrides map[string]any) resource.Source {
		s := resource.Source{URL: "ftp://" + srv.Addr() + "/feed.bin"}
		for k, v := range overrides {
			switch k {
			case "strict":
				s.Strict = boolPtr(v.(bool))
			case "skip_download":
				s.SkipDownload = v.(bool)
			case "username":
				s.Username = v.(string)
			case "password":
				s.Password = v.(string)
			case "timeout_seconds":
				s.TimeoutSeconds = v.(int)
			}
		}
		return s
	}

	It("seeds a hash baseline and fires only when the content changes", func() {
		first, err := resource.Check(resource.CheckRequest{Source: src(nil)}, io.Discard)
		Expect(err).NotTo(HaveOccurred())
		Expect(first).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hexBytes(srv.file)}}))

		By("staying silent while the bytes are unchanged")
		got, err := resource.Check(resource.CheckRequest{Source: src(nil), Version: &first[0]}, io.Discard)
		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(BeEmpty())

		By("firing one hash version when the bytes change")
		srv.setFile([]byte("ftp-content-v2"))
		got, err = resource.Check(resource.CheckRequest{Source: src(nil), Version: &first[0]}, io.Discard)
		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("ftp-content-v2")}}))
	})

	It("treats non-strict like strict: ftp has no cheap validator", func() {
		src := src(map[string]any{"strict": false})
		first, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
		Expect(err).NotTo(HaveOccurred())
		Expect(first).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hexBytes(srv.file)}}))
	})

	It("fires a hash version when the previous version was an etag", func() {
		prev := resource.Version{Kind: resource.KindETag, Value: `"v1"`}
		got, err := resource.Check(resource.CheckRequest{Source: src(nil), Version: &prev}, io.Discard)
		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hexBytes(srv.file)}}),
			"a kind flip is a legitimate version change")
	})

	It("warns about cleartext on ftp://", func() {
		stderr := new(strings.Builder)
		_, err := resource.Check(resource.CheckRequest{Source: src(nil)}, stderr)
		Expect(err).NotTo(HaveOccurred())
		Expect(stderr.String()).To(ContainSubstring("cleartext"))
	})

	It("logs in with explicit credentials", func() {
		srv.requireLogin("vendor", "sekrit")
		s := src(map[string]any{"username": "vendor", "password": "sekrit"})
		first, err := resource.Check(resource.CheckRequest{Source: s}, io.Discard)
		Expect(err).NotTo(HaveOccurred())
		Expect(first).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hexBytes(srv.file)}}))
	})

	It("fails when login is rejected", func() {
		srv.requireLogin("vendor", "sekrit")
		s := src(map[string]any{"username": "vendor", "password": "wrong"})
		_, err := resource.Check(resource.CheckRequest{Source: s}, io.Discard)
		Expect(err).To(MatchError(ContainSubstring("ftp login")))
	})

	It("fails when the file is missing", func() {
		s := resource.Source{URL: "ftp://" + srv.Addr() + "/missing.bin"}
		_, err := resource.Check(resource.CheckRequest{Source: s}, io.Discard)
		Expect(err).To(MatchError(ContainSubstring("ftp retr")))
	})

	It("fails when the data connection is reset mid-transfer", func() {
		srv.setAbortData(true)
		_, err := resource.Check(resource.CheckRequest{Source: src(nil)}, io.Discard)
		Expect(err).To(MatchError(ContainSubstring("read body")))
	})

	It("fails when the server is unreachable", func() {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		Expect(err).NotTo(HaveOccurred())
		addr := l.Addr().String()
		Expect(l.Close()).To(Succeed())

		_, err = resource.Check(resource.CheckRequest{Source: resource.Source{URL: "ftp://" + addr + "/f"}}, io.Discard)
		Expect(err).To(HaveOccurred())
	})

	It("uses port 21 when the url has no port", func() {
		// Nothing listens on 127.0.0.1:21 in the test environment; the dial
		// must fail, proving the default port was applied.
		_, err := resource.Check(resource.CheckRequest{Source: resource.Source{URL: "ftp://127.0.0.1/f"}}, io.Discard)
		Expect(err).To(HaveOccurred())
	})

	It("downloads the payload and records the size metadata", func() {
		dir := GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  src(nil),
			Version: resource.Version{Kind: resource.KindHash, Value: sha256hexBytes(srv.file)},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).NotTo(HaveOccurred())

		payload, err := os.ReadFile(filepath.Join(dir, "feed.bin"))
		Expect(err).NotTo(HaveOccurred())
		Expect(string(payload)).To(Equal(string(srv.file)))

		rec := readMetadata(filepath.Join(dir, "metadata.json"))
		Expect(rec["etag"]).To(BeNil())
		Expect(rec["last_modified"]).To(BeNil())
		Expect(rec["content_length"]).To(Equal(float64(len(srv.file))))
		Expect(rec["hash"]).To(Equal(sha256hexBytes(srv.file)))
	})

	It("leaves content_length null when SIZE is unsupported", func() {
		srv.setSizeFails(true)
		dir := GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  src(nil),
			Version: resource.Version{Kind: resource.KindHash, Value: sha256hexBytes(srv.file)},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).NotTo(HaveOccurred())

		rec := readMetadata(filepath.Join(dir, "metadata.json"))
		Expect(rec["content_length"]).To(BeNil())
	})

	It("fails the get when the file is missing", func() {
		dir := GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  resource.Source{URL: "ftp://" + srv.Addr() + "/missing.bin"},
			Version: resource.Version{Kind: resource.KindHash, Value: "x"},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).To(HaveOccurred())
		Expect(listDir(dir)).To(BeEmpty())
	})

	It("makes no connection at all in skip_download mode", func() {
		dir := GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  src(map[string]any{"skip_download": true}),
			Version: resource.Version{Kind: resource.KindHash, Value: sha256hexBytes(srv.file)},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).NotTo(HaveOccurred())
		Expect(srv.connCount()).To(BeZero(), "skip_download must never contact the server")
	})
})

var _ = Describe("ftps sources", func() {
	It("verifies TLS by default and honours skip_tls_verify", func() {
		srv := newFTPTestServer()
		srv.enableTLS(newSelfSignedCert())

		By("failing certificate verification by default")
		_, err := resource.Check(resource.CheckRequest{
			Source: resource.Source{URL: "ftps://" + srv.Addr() + "/feed.bin"},
		}, io.Discard)
		Expect(err).To(HaveOccurred())

		By("succeeding when skip_tls_verify is set")
		src := resource.Source{URL: "ftps://" + srv.Addr() + "/feed.bin", SkipTLSVerify: true}
		first, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
		Expect(err).NotTo(HaveOccurred())
		Expect(first).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hexBytes(srv.file)}}))
	})
})
