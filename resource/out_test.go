package resource_test

// out (put) — a read-only no-op.

import (
	"encoding/json"
	"io"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/xtreme-nitin-ravindran/file-resource/resource"
)

var _ = Describe("out (put)", func() {
	It("echoes the input version without touching the network", func() {
		stderr := new(strings.Builder)
		req := resource.PutRequest{
			Source:  resource.Source{URL: "https://example.invalid/nope"},
			Version: &resource.Version{Kind: resource.KindETag, Value: `"v9"`},
			Params:  json.RawMessage(`{"ignored": true}`),
		}
		resp, err := resource.Out(req, stderr)
		Expect(err).NotTo(HaveOccurred(), "out must never fail on a read-only resource")
		Expect(resp.Version).To(Equal(resource.Version{Kind: resource.KindETag, Value: `"v9"`}))

		Expect(resp.Metadata).To(Equal([]resource.MetadataField{
			{Name: "url", Value: "https://example.invalid/nope"},
			{Name: "kind", Value: "etag"},
			{Name: "value", Value: `"v9"`},
			{Name: "etag", Value: ""},
			{Name: "last_modified", Value: ""},
			{Name: "content_length", Value: ""},
			{Name: "hash", Value: ""},
			{Name: "strict", Value: "true"},
			{Name: "skip_download", Value: "false"},
			{Name: "reason", Value: "no-op"},
		}))
		Expect(stderr.String()).To(BeEmpty())
	})

	It("is harmless with no input version", func() {
		req := resource.PutRequest{Source: resource.Source{URL: "https://example.invalid/x"}}
		resp, err := resource.Out(req, io.Discard)
		Expect(err).NotTo(HaveOccurred(), "a bare put must not error")
		Expect(resp.Version).To(Equal(resource.Version{Kind: "", Value: ""}))

		var reasons []string
		for _, f := range resp.Metadata {
			if f.Name == "reason" {
				reasons = append(reasons, f.Value)
			}
		}
		Expect(reasons).To(Equal([]string{"no version supplied"}))
	})

	It("warns on the strict + skip_download combination", func() {
		stderr := new(strings.Builder)
		req := resource.PutRequest{
			Source:  resource.Source{URL: "https://example.invalid/x", SkipDownload: true},
			Version: &resource.Version{Kind: resource.KindHash, Value: "abc"},
		}
		_, err := resource.Out(req, stderr)
		Expect(err).NotTo(HaveOccurred())
		Expect(stderr.String()).To(ContainSubstring("strict"))
		Expect(stderr.String()).To(ContainSubstring("skip_download"))
	})
})
