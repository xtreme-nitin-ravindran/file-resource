package resource_test

// Source validation — every command rejects a source it cannot act on, and
// never silently defaults around a broken configuration.

import (
	"io"
	"net/http"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"

	"github.com/xtreme-nitin-ravindran/file-resource/resource"
)

var _ = ginkgo.Describe("source validation", func() {
	ginkgo.It("requires a url in check", func() {
		_, err := resource.Check(resource.CheckRequest{Source: resource.Source{}}, io.Discard)
		gomega.Expect(err).To(gomega.MatchError(gomega.ContainSubstring("url")))
	})

	ginkgo.It("requires a url in get", func() {
		_, err := resource.In(resource.GetRequest{
			Source:  resource.Source{},
			Version: resource.Version{Kind: resource.KindHash, Value: "x"},
		}, ginkgo.GinkgoT().TempDir(), io.Discard)
		gomega.Expect(err).To(gomega.MatchError(gomega.ContainSubstring("url")))
	})

	ginkgo.It("requires a url in put", func() {
		_, err := resource.Out(resource.PutRequest{Source: resource.Source{}}, io.Discard)
		gomega.Expect(err).To(gomega.MatchError(gomega.ContainSubstring("url")))
	})

	ginkgo.DescribeTable("rejects non-http(s) schemes",
		func(u string) {
			_, err := resource.Check(resource.CheckRequest{Source: resource.Source{URL: u}}, io.Discard)
			gomega.Expect(err).To(gomega.HaveOccurred())
		},
		ginkgo.Entry("ftp", "ftp://host/f.bin"),
		ginkgo.Entry("file", "file:///etc/passwd"),
		ginkgo.Entry("no scheme at all", "host.example.com/f.bin"),
	)

	ginkgo.DescribeTable("treats timeout_seconds <= 0 as the default",
		func(to int) {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("ok"))
			})
			src := resource.Source{URL: srv.URL + "/f", TimeoutSeconds: to}
			got, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			gomega.Expect(err).NotTo(gomega.HaveOccurred(), "timeout_seconds=%d must fall back to the default", to)
			gomega.Expect(got).To(gomega.Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("ok")}}))
		},
		ginkgo.Entry("zero", 0),
		ginkgo.Entry("negative", -5),
	)
})
