package resource

// White-box coverage for the two branches that cannot be reached through
// the public API with a real server: a URL that passes source validation
// but fails http.NewRequest, and a nil response body, which http.Client.Do
// guarantees against. These are plain testing tests using a local Gomega so
// they coexist with the resource_test Ginkgo suite (RunSpecs can only run
// once per package).

import (
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"strings"
	"testing"
	"time"

	. "github.com/onsi/gomega"
	"golang.org/x/crypto/ssh"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestDoRejectsURLsNewRequestCannotBuild(t *testing.T) {
	g := NewWithT(t)

	h := newHTTPGetter(Source{URL: "http://example.com/f.bin"})
	_, err := h.do(http.MethodGet, "http://example.com/\x00", "")

	g.Expect(err).To(HaveOccurred())
}

func TestPerHopTransportAllowsNilBody(t *testing.T) {
	g := NewWithT(t)

	tr := perHopTransport{
		base: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK}, nil
		}),
		timeout: time.Second,
	}
	resp, err := tr.RoundTrip(&http.Request{Header: make(http.Header)})

	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(resp.StatusCode).To(Equal(http.StatusOK))
	g.Expect(resp.Body).To(BeNil())
}

// TestNonHTTPHelpers covers the credential and host-key parsing branches
// that only trigger on inputs validateSource never lets through.
func TestNonHTTPHelpers(t *testing.T) {
	g := NewWithT(t)

	g.Expect(schemeOf("http://example.com/%zz")).To(Equal(""))

	_, err := sftpAuthMethods(Source{})
	g.Expect(err).To(MatchError(ContainSubstring("password or sftp_private_key")))

	g.Expect(parsePinnedHostKeys("")).Error().To(MatchError(ContainSubstring("contains no keys")))
	g.Expect(parsePinnedHostKeys("# comment\n\n")).Error().To(MatchError(ContainSubstring("contains no keys")))
	g.Expect(parsePinnedHostKeys("justoneword")).Error().To(MatchError(ContainSubstring("line 1")))
	g.Expect(parsePinnedHostKeys("ssh-ed25519 !!!not-base64")).Error().To(MatchError(ContainSubstring("invalid base64")))
	g.Expect(parsePinnedHostKeys("ssh-ed25519 c2hvcnQ=")).Error().To(MatchError(ContainSubstring("invalid key")))

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	g.Expect(err).NotTo(HaveOccurred())
	signer, err := ssh.NewSignerFromKey(priv)
	g.Expect(err).NotTo(HaveOccurred())
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	keys, err := parsePinnedHostKeys("# comment\n\n" + line + "\n")
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(keys).To(HaveLen(1))
}
