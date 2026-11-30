package resource_test

// Source validation — every command rejects a source it cannot act on, and
// never silently defaults around a broken configuration.

import (
	"io"
	"net/http"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/xtreme-nitin-ravindran/file-resource/resource"
)

var _ = Describe("source validation", func() {
	It("requires a url in check", func() {
		_, err := resource.Check(resource.CheckRequest{Source: resource.Source{}}, io.Discard)
		Expect(err).To(MatchError(ContainSubstring("url")))
	})

	It("requires a url in get", func() {
		_, err := resource.In(resource.GetRequest{
			Source:  resource.Source{},
			Version: resource.Version{Kind: resource.KindHash, Value: "x"},
		}, GinkgoT().TempDir(), io.Discard)
		Expect(err).To(MatchError(ContainSubstring("url")))
	})

	It("requires a url in put", func() {
		_, err := resource.Out(resource.PutRequest{Source: resource.Source{}}, io.Discard)
		Expect(err).To(MatchError(ContainSubstring("url")))
	})

	It("rejects an unparseable url", func() {
		_, err := resource.Check(resource.CheckRequest{Source: resource.Source{URL: "http://example.com/%zz"}}, io.Discard)
		Expect(err).To(MatchError(ContainSubstring("invalid url")))
	})

	It("requires a username for sftp", func() {
		_, err := resource.Check(resource.CheckRequest{Source: resource.Source{URL: "sftp://host/f.bin", Password: "pass"}}, io.Discard)
		Expect(err).To(MatchError(ContainSubstring("username is required")))
	})

	It("requires password or private key for sftp", func() {
		_, err := resource.Check(resource.CheckRequest{Source: resource.Source{URL: "sftp://host/f.bin", Username: "user"}}, io.Discard)
		Expect(err).To(MatchError(ContainSubstring("password or sftp_private_key")))
	})

	DescribeTable("rejects non-http(s) schemes",
		func(u string) {
			_, err := resource.Check(resource.CheckRequest{Source: resource.Source{URL: u}}, io.Discard)
			Expect(err).To(HaveOccurred())
		},
		Entry("gopher", "gopher://host/f.bin"),
		Entry("file", "file:///etc/passwd"),
		Entry("no scheme at all", "host.example.com/f.bin"),
	)

	DescribeTable("treats timeout_seconds <= 0 as the default",
		func(to int) {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("ok"))
			})
			src := resource.Source{URL: srv.URL + "/f", TimeoutSeconds: to}
			got, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).NotTo(HaveOccurred(), "timeout_seconds=%d must fall back to the default", to)
			Expect(got).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("ok")}}))
		},
		Entry("zero", 0),
		Entry("negative", -5),
	)
})
