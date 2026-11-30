package resource_test

// check/in over sftp:// — the hash-only model of PRD §13.1, with password or
// private-key auth and optional host-key pinning.

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"golang.org/x/crypto/ssh"

	"github.com/xtreme-nitin-ravindran/file-resource/resource"
)

var _ = Describe("sftp sources", func() {
	var (
		srv     *sftpTestServer
		workDir string
		file    []byte
	)

	BeforeEach(func() {
		workDir = GinkgoT().TempDir()
		file = []byte("sftp-content")
		Expect(os.WriteFile(filepath.Join(workDir, "feed.bin"), file, 0o644)).To(Succeed())
		srv = newSFTPServer(workDir)
	})

	// The test server serves the real filesystem, so URLs carry the
	// absolute path into the working directory.
	urlFor := func(name string) string {
		return "sftp://" + srv.Addr() + filepath.Join(workDir, name)
	}

	src := func(overrides map[string]any) resource.Source {
		s := resource.Source{URL: urlFor("feed.bin"), Username: "user", Password: "pass"}
		for k, v := range overrides {
			switch k {
			case "username":
				s.Username = v.(string)
			case "password":
				s.Password = v.(string)
			case "sftp_private_key":
				s.SFTPPrivateKey = v.(string)
			case "sftp_known_hosts":
				s.SFTPKnownHosts = v.(string)
			case "skip_download":
				s.SkipDownload = v.(bool)
			}
		}
		return s
	}

	It("seeds a hash baseline and fires only when the content changes", func() {
		first, err := resource.Check(resource.CheckRequest{Source: src(nil)}, io.Discard)
		Expect(err).NotTo(HaveOccurred())
		Expect(first).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hexBytes(file)}}))

		got, err := resource.Check(resource.CheckRequest{Source: src(nil), Version: &first[0]}, io.Discard)
		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(BeEmpty())

		By("firing when the file changes")
		Expect(os.WriteFile(filepath.Join(workDir, "feed.bin"), []byte("sftp-content-v2"), 0o644)).To(Succeed())
		got, err = resource.Check(resource.CheckRequest{Source: src(nil), Version: &first[0]}, io.Discard)
		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("sftp-content-v2")}}))
	})

	It("authenticates with a private key", func() {
		clientPEM, clientAuthorized := newClientKeyPair()
		srv.setPublicKeyAuth(func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			pinned, _, _, _, err := ssh.ParseAuthorizedKey([]byte(clientAuthorized))
			Expect(err).NotTo(HaveOccurred())
			if string(key.Marshal()) != string(pinned.Marshal()) {
				return nil, errors.New("denied")
			}
			return nil, nil
		})

		s := src(map[string]any{"password": "", "sftp_private_key": clientPEM})
		first, err := resource.Check(resource.CheckRequest{Source: s}, io.Discard)
		Expect(err).NotTo(HaveOccurred())
		Expect(first).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hexBytes(file)}}))
	})

	It("fails when authentication is rejected", func() {
		srv.setPasswordAuth(func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
			return nil, errors.New("denied")
		})
		_, err := resource.Check(resource.CheckRequest{Source: src(nil)}, io.Discard)
		Expect(err).To(HaveOccurred())
	})

	It("verifies the host key when pinned", func() {
		By("accepting the pinned key")
		s := src(map[string]any{"sftp_known_hosts": srv.HostKey()})
		stderr := new(strings.Builder)
		first, err := resource.Check(resource.CheckRequest{Source: s}, stderr)
		Expect(err).NotTo(HaveOccurred())
		Expect(first).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hexBytes(file)}}))
		Expect(stderr.String()).NotTo(ContainSubstring("host key"))

		By("rejecting a mismatched key")
		_, wrongAuthorized := newClientKeyPair()
		bad := src(map[string]any{"sftp_known_hosts": wrongAuthorized})
		_, err = resource.Check(resource.CheckRequest{Source: bad}, io.Discard)
		Expect(err).To(HaveOccurred())
	})

	It("warns when the host key is not pinned", func() {
		stderr := new(strings.Builder)
		first, err := resource.Check(resource.CheckRequest{Source: src(nil)}, stderr)
		Expect(err).NotTo(HaveOccurred())
		Expect(first).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hexBytes(file)}}))
		Expect(stderr.String()).To(ContainSubstring("host key is not verified"))
	})

	It("fails when the sftp subsystem is refused", func() {
		srv.setRejectSubsystem(true)
		_, err := resource.Check(resource.CheckRequest{Source: src(nil)}, io.Discard)
		Expect(err).To(HaveOccurred())
	})

	It("fails when the file is missing", func() {
		s := resource.Source{URL: urlFor("missing.bin"), Username: "user", Password: "pass"}
		_, err := resource.Check(resource.CheckRequest{Source: s}, io.Discard)
		Expect(err).To(MatchError(ContainSubstring("sftp open")))
	})

	It("fails when the server is unreachable", func() {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		Expect(err).NotTo(HaveOccurred())
		addr := l.Addr().String()
		Expect(l.Close()).To(Succeed())

		s := resource.Source{URL: "sftp://" + addr + "/f", Username: "user", Password: "pass"}
		_, err = resource.Check(resource.CheckRequest{Source: s}, io.Discard)
		Expect(err).To(HaveOccurred())
	})

	It("uses port 22 when the url has no port", func() {
		s := resource.Source{URL: "sftp://127.0.0.1/f", Username: "user", Password: "pass"}
		_, err := resource.Check(resource.CheckRequest{Source: s}, io.Discard)
		Expect(err).To(HaveOccurred(), "dialing the default port must fail when nothing listens")
	})

	It("downloads the payload and records the size metadata", func() {
		dir := GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  src(nil),
			Version: resource.Version{Kind: resource.KindHash, Value: sha256hexBytes(file)},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).NotTo(HaveOccurred())

		payload, err := os.ReadFile(filepath.Join(dir, "feed.bin"))
		Expect(err).NotTo(HaveOccurred())
		Expect(string(payload)).To(Equal(string(file)))

		rec := readMetadata(filepath.Join(dir, "metadata.json"))
		Expect(rec["etag"]).To(BeNil())
		Expect(rec["last_modified"]).To(BeNil())
		Expect(rec["content_length"]).To(Equal(float64(len(file))))
		Expect(rec["hash"]).To(Equal(sha256hexBytes(file)))
	})

	It("makes no connection at all in skip_download mode", func() {
		dir := GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  src(map[string]any{"skip_download": true}),
			Version: resource.Version{Kind: resource.KindHash, Value: sha256hexBytes(file)},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).NotTo(HaveOccurred())
		Expect(srv.connCount()).To(BeZero(), "skip_download must never contact the server")
	})

	It("rejects a malformed private key", func() {
		s := src(map[string]any{"password": "", "sftp_private_key": "not a pem"})
		_, err := resource.Check(resource.CheckRequest{Source: s}, io.Discard)
		Expect(err).To(MatchError(ContainSubstring("sftp_private_key")))
	})

	It("fails the get when the fetcher cannot be built", func() {
		dir := GinkgoT().TempDir()
		req := resource.GetRequest{
			Source:  src(map[string]any{"password": "", "sftp_private_key": "not a pem"}),
			Version: resource.Version{Kind: resource.KindHash, Value: "x"},
		}
		_, err := resource.In(req, dir, io.Discard)
		Expect(err).To(HaveOccurred())
	})

	It("rejects a malformed sftp_known_hosts entry", func() {
		s := src(map[string]any{"sftp_known_hosts": "ssh-ed25519 not-base64!!"})
		_, err := resource.Check(resource.CheckRequest{Source: s}, io.Discard)
		Expect(err).To(MatchError(ContainSubstring("sftp_known_hosts")))
	})
})
