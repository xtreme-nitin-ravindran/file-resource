package resource_test

// check — version semantics.
//
// Wire behaviour: check returns the list of new versions, newest-first, to
// be emitted as a JSON array on stdout. The first check (version == nil)
// returns exactly the baseline [current] and nothing else; a check that
// observes no change returns an EMPTY slice (which must serialize as "[]",
// never "null").

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"

	"github.com/xtreme-nitin-ravindran/file-resource/resource"
)

const sha256Hello = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"

var _ = ginkgo.Describe("check", func() {
	ginkgo.Describe("strict mode (the default)", func() {
		ginkgo.It("seeds a hash baseline on the first check with one unconditional GET", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"ignored-in-strict"`)
				_, _ = w.Write([]byte("hello"))
			})

			stderr := new(strings.Builder)
			src := resource.Source{URL: srv.URL + "/feed.bin"} // strict unset ⇒ default true
			got, err := resource.Check(resource.CheckRequest{Source: src}, stderr)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(got).To(gomega.Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256Hello}}))

			gomega.Expect(srv.count()).To(gomega.Equal(1), "the baseline check makes exactly one request")
			req := srv.all()[0]
			gomega.Expect(req.Method).To(gomega.Equal(http.MethodGet), "strict check sends an unconditional GET")
			gomega.Expect(req.Header.Get("If-None-Match")).To(gomega.BeEmpty(), "strict check never sends If-None-Match")
			gomega.Expect(stderr.String()).To(gomega.BeEmpty(), "small strict files must not warn")
		})

		ginkgo.It("fires only when the content hash changes", func() {
			var mu sync.Mutex
			body := "abc"
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"rotating-per-request"`) // must be ignored
				mu.Lock()
				b := body
				mu.Unlock()
				_, _ = w.Write([]byte(b))
			})

			stderr := new(strings.Builder)
			src := resource.Source{URL: srv.URL + "/f.bin"}

			ginkgo.By("seeding the baseline")
			first, err := resource.Check(resource.CheckRequest{Source: src}, stderr)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(first).To(gomega.Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("abc")}}))

			ginkgo.By("staying silent while the hash is unchanged")
			got, err := resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, stderr)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(got).To(gomega.BeEmpty())
			b, err := json.Marshal(got)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(string(b)).To(gomega.Equal("[]"), "an unchanged check serializes as [], never null")

			ginkgo.By("firing one hash version when the bytes change")
			mu.Lock()
			body = "abd"
			mu.Unlock()
			got, err = resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, stderr)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(got).To(gomega.Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("abd")}}))

			ginkgo.By("staying silent again once the new hash is the baseline")
			got, err = resource.Check(resource.CheckRequest{Source: src, Version: &got[0]}, stderr)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(got).To(gomega.BeEmpty())

			ginkgo.By("never sending If-None-Match and never warning")
			for _, req := range srv.all() {
				gomega.Expect(req.Method).To(gomega.Equal(http.MethodGet))
				gomega.Expect(req.Header.Get("If-None-Match")).To(gomega.BeEmpty())
			}
			gomega.Expect(stderr.String()).To(gomega.BeEmpty())
		})

		ginkgo.It("does not fire when identical bytes are republished under a new ETag", func() {
			var calls atomic.Int64
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) == 1 {
					w.Header().Set("ETag", `"v1"`)
				} else {
					w.Header().Set("ETag", `"v2"`)
				}
				_, _ = w.Write([]byte("same-bytes"))
			})

			src := resource.Source{URL: srv.URL + "/f.bin"}
			first, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())

			got, err := resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(got).To(gomega.BeEmpty(), "strict mode must ignore ETag republishes")
		})
	})

	ginkgo.Describe("non-strict mode", func() {
		ginkgo.It("seeds an etag baseline and stays silent without ever downloading the body", func() {
			const body = "an expensive payload that must never cross the wire"
			etag := `"v1"`
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("If-None-Match") == etag {
					w.Header().Set("ETag", etag)
					w.WriteHeader(http.StatusNotModified)
					return
				}
				w.Header().Set("ETag", etag)
				serveBody(w, r, []byte(body))
			})

			src := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}

			ginkgo.By("seeding an etag baseline")
			first, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(first).To(gomega.Equal([]resource.Version{{Kind: resource.KindETag, Value: etag}}))

			ginkgo.By("staying silent when the etag is unchanged")
			got, err := resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(got).To(gomega.BeEmpty())

			ginkgo.By("transferring zero body bytes across all checks")
			gomega.Expect(srv.sentBodyBytes()).To(gomega.BeZero(), "metadata-only checks move no body")

			ginkgo.By("sending the stored etag verbatim when a conditional GET is used")
			for _, req := range srv.all() {
				if req.Method == http.MethodGet {
					gomega.Expect(req.Header.Get("If-None-Match")).To(gomega.Equal(etag))
				}
			}
		})

		ginkgo.It("fires on an ETag change even when the bytes are identical", func() {
			const body = "identical bytes in both versions"
			var calls atomic.Int64
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				etag := `"v1"`
				if calls.Add(1) >= 3 {
					etag = `"v2"`
				}
				if r.Header.Get("If-None-Match") == etag {
					w.Header().Set("ETag", etag)
					w.WriteHeader(http.StatusNotModified)
					return
				}
				w.Header().Set("ETag", etag)
				serveBody(w, r, []byte(body))
			})

			src := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}

			ginkgo.By("seeding the etag baseline")
			first, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(first).To(gomega.Equal([]resource.Version{{Kind: resource.KindETag, Value: `"v1"`}}))

			ginkgo.By("staying silent while the etag is unchanged")
			got, err := resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(got).To(gomega.BeEmpty())

			ginkgo.By("firing one etag version on the republish")
			got, err = resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(got).To(gomega.Equal([]resource.Version{{Kind: resource.KindETag, Value: `"v2"`}}))

			gomega.Expect(srv.sentBodyBytes()).To(gomega.BeZero(), "metadata-only checks move no body")
		})

		ginkgo.It("falls back to the hash when there is no ETag and still exits cleanly", func() {
			var mu sync.Mutex
			body := "one"
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				b := body
				mu.Unlock()
				_, _ = w.Write([]byte(b))
			})

			src := resource.Source{URL: srv.URL + "/no-etag.bin", Strict: boolPtr(false)}

			ginkgo.By("seeding a hash baseline")
			first, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			gomega.Expect(err).NotTo(gomega.HaveOccurred(), "the fallback must never error (exit 0)")
			gomega.Expect(first).To(gomega.Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("one")}}))

			ginkgo.By("firing when the hash changes")
			mu.Lock()
			body = "two"
			mu.Unlock()
			got, err := resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
			gomega.Expect(err).NotTo(gomega.HaveOccurred(), "the fallback must never error (exit 0)")
			gomega.Expect(got).To(gomega.Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("two")}}))

			gomega.Expect(srv.sentBodyBytes()).NotTo(gomega.BeZero(), "hashing requires a body download")
		})

		ginkgo.It("treats weak ETags as unusable and falls back to the hash", func() {
			var mu sync.Mutex
			body := "abc"
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `W/"v1"`)
				mu.Lock()
				b := body
				mu.Unlock()
				_, _ = w.Write([]byte(b))
			})

			src := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}

			ginkgo.By("seeding a hash baseline instead of trusting the weak etag")
			first, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(first).To(gomega.Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("abc")}}))

			ginkgo.By("staying silent while the bytes are unchanged")
			got, err := resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(got).To(gomega.BeEmpty())

			ginkgo.By("firing when the bytes change")
			mu.Lock()
			body = "abd"
			mu.Unlock()
			got, err = resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(got).To(gomega.Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("abd")}}))
		})

		ginkgo.Describe("kind flips", func() {
			ginkgo.It("falls back to hash when the ETag disappears", func() {
				var calls atomic.Int64
				srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
					if calls.Add(1) == 1 {
						w.Header().Set("ETag", `"v1"`)
					}
					_, _ = w.Write([]byte("same-body"))
				})

				src := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}
				first, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
				gomega.Expect(err).NotTo(gomega.HaveOccurred())
				gomega.Expect(first).To(gomega.Equal([]resource.Version{{Kind: resource.KindETag, Value: `"v1"`}}))

				got, err := resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
				gomega.Expect(err).NotTo(gomega.HaveOccurred())
				gomega.Expect(got).To(gomega.Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("same-body")}}),
					"a kind flip is a legitimate version change")
			})

			ginkgo.It("flips to etag when an ETag appears after a hash baseline", func() {
				var calls atomic.Int64
				srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
					if calls.Add(1) >= 2 {
						w.Header().Set("ETag", `"v1"`)
					}
					_, _ = w.Write([]byte("same-body"))
				})

				src := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}
				first, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
				gomega.Expect(err).NotTo(gomega.HaveOccurred())
				gomega.Expect(first).To(gomega.Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("same-body")}}))

				got, err := resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
				gomega.Expect(err).NotTo(gomega.HaveOccurred())
				gomega.Expect(got).To(gomega.Equal([]resource.Version{{Kind: resource.KindETag, Value: `"v1"`}}),
					"a kind flip is a legitimate version change")
			})

			ginkgo.It("flips to hash when strict is turned on between runs", func() {
				srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("ETag", `"v1"`)
					_, _ = w.Write([]byte("abc"))
				})

				nonStrict := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}
				strict := resource.Source{URL: srv.URL + "/f.bin"}

				first, err := resource.Check(resource.CheckRequest{Source: nonStrict}, io.Discard)
				gomega.Expect(err).NotTo(gomega.HaveOccurred())
				gomega.Expect(first).To(gomega.Equal([]resource.Version{{Kind: resource.KindETag, Value: `"v1"`}}))

				got, err := resource.Check(resource.CheckRequest{Source: strict, Version: &first[0]}, io.Discard)
				gomega.Expect(err).NotTo(gomega.HaveOccurred())
				gomega.Expect(got).To(gomega.Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("abc")}}),
					"flipping strict is a semantics change and legitimately flips the kind")
			})
		})
	})

	ginkgo.DescribeTable("fails the check on non-2xx responses",
		func(code int) {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "nope", code)
			})
			_, err := resource.Check(resource.CheckRequest{Source: resource.Source{URL: srv.URL + "/f"}}, io.Discard)
			gomega.Expect(err).To(gomega.HaveOccurred(), "HTTP %d must fail the check", code)
		},
		ginkgo.Entry("404", http.StatusNotFound),
		ginkgo.Entry("500", http.StatusInternalServerError),
	)
})
