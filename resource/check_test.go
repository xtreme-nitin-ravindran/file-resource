package resource_test

// check — version semantics.
//
// Wire behaviour: check returns the list of new versions, newest-first, to
// be emitted as a JSON array on stdout. The first check (version == nil)
// returns exactly the baseline [current] and nothing else; a check that
// observes no change returns an EMPTY slice (which must serialize as "[]",
// never "null").

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/xtreme-nitin-ravindran/file-resource/resource"
)

const sha256Hello = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"

var _ = Describe("check", func() {
	Describe("strict mode (the default)", func() {
		It("seeds a hash baseline on the first check with one unconditional GET", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"ignored-in-strict"`)
				_, _ = w.Write([]byte("hello"))
			})

			stderr := new(strings.Builder)
			src := resource.Source{URL: srv.URL + "/feed.bin"} // strict unset ⇒ default true
			got, err := resource.Check(resource.CheckRequest{Source: src}, stderr)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256Hello}}))

			Expect(srv.count()).To(Equal(1), "the baseline check makes exactly one request")
			req := srv.all()[0]
			Expect(req.Method).To(Equal(http.MethodGet), "strict check sends an unconditional GET")
			Expect(req.Header.Get("If-None-Match")).To(BeEmpty(), "strict check never sends If-None-Match")
			Expect(stderr.String()).To(BeEmpty(), "small strict files must not warn")
		})

		It("fires only when the content hash changes", func() {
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

			By("seeding the baseline")
			first, err := resource.Check(resource.CheckRequest{Source: src}, stderr)
			Expect(err).NotTo(HaveOccurred())
			Expect(first).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("abc")}}))

			By("staying silent while the hash is unchanged")
			got, err := resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, stderr)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(BeEmpty())
			b, err := json.Marshal(got)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(b)).To(Equal("[]"), "an unchanged check serializes as [], never null")

			By("firing one hash version when the bytes change")
			mu.Lock()
			body = "abd"
			mu.Unlock()
			got, err = resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, stderr)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("abd")}}))

			By("staying silent again once the new hash is the baseline")
			got, err = resource.Check(resource.CheckRequest{Source: src, Version: &got[0]}, stderr)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(BeEmpty())

			By("never sending If-None-Match and never warning")
			for _, req := range srv.all() {
				Expect(req.Method).To(Equal(http.MethodGet))
				Expect(req.Header.Get("If-None-Match")).To(BeEmpty())
			}
			Expect(stderr.String()).To(BeEmpty())
		})

		It("does not fire when identical bytes are republished under a new ETag", func() {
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
			Expect(err).NotTo(HaveOccurred())

			got, err := resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(BeEmpty(), "strict mode must ignore ETag republishes")
		})

		It("fails the check when the response body is truncated", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", "100")
				_, _ = w.Write([]byte("short"))
			})
			_, err := resource.Check(resource.CheckRequest{Source: resource.Source{URL: srv.URL + "/f"}}, io.Discard)
			Expect(err).To(MatchError(ContainSubstring("read body")))
		})

		It("skips the size warning when the server sends no Content-Length", func() {
			body := bytes.Repeat([]byte("x"), 10240)
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write(body)
			})

			stderr := new(strings.Builder)
			got, err := resource.Check(resource.CheckRequest{Source: resource.Source{URL: srv.URL + "/f"}}, stderr)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hexBytes(body)}}))
			Expect(stderr.String()).To(BeEmpty(), "a chunked response has no Content-Length to warn about")
		})
	})

	Describe("non-strict mode", func() {
		It("seeds an etag baseline and stays silent without ever downloading the body", func() {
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

			By("seeding an etag baseline")
			first, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(first).To(Equal([]resource.Version{{Kind: resource.KindETag, Value: etag}}))

			By("staying silent when the etag is unchanged")
			got, err := resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(BeEmpty())

			By("transferring zero body bytes across all checks")
			Expect(srv.sentBodyBytes()).To(BeZero(), "metadata-only checks move no body")

			By("sending the stored etag verbatim when a conditional GET is used")
			for _, req := range srv.all() {
				if req.Method == http.MethodGet {
					Expect(req.Header.Get("If-None-Match")).To(Equal(etag))
				}
			}
		})

		It("fires on an ETag change even when the bytes are identical", func() {
			const body = "identical bytes in both versions"
			var calls atomic.Int64
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				etag := `"v1"`
				if calls.Add(1) >= 4 {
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

			By("seeding the etag baseline")
			first, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(first).To(Equal([]resource.Version{{Kind: resource.KindETag, Value: `"v1"`}}))

			By("staying silent while the etag is unchanged")
			got, err := resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(BeEmpty())

			By("firing one etag version on the republish")
			got, err = resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(Equal([]resource.Version{{Kind: resource.KindETag, Value: `"v2"`}}))

			Expect(srv.sentBodyBytes()).To(BeZero(), "metadata-only checks move no body")
		})

		It("falls back to the hash when there is no ETag and still exits cleanly", func() {
			var mu sync.Mutex
			body := "one"
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				b := body
				mu.Unlock()
				_, _ = w.Write([]byte(b))
			})

			src := resource.Source{URL: srv.URL + "/no-etag.bin", Strict: boolPtr(false)}

			By("seeding a hash baseline")
			first, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).NotTo(HaveOccurred(), "the fallback must never error (exit 0)")
			Expect(first).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("one")}}))

			By("firing when the hash changes")
			mu.Lock()
			body = "two"
			mu.Unlock()
			got, err := resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
			Expect(err).NotTo(HaveOccurred(), "the fallback must never error (exit 0)")
			Expect(got).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("two")}}))

			Expect(srv.sentBodyBytes()).NotTo(BeZero(), "hashing requires a body download")
		})

		It("treats weak ETags as unusable and falls back to the hash", func() {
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

			By("seeding a hash baseline instead of trusting the weak etag")
			first, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(first).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("abc")}}))

			By("staying silent while the bytes are unchanged")
			got, err := resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(BeEmpty())

			By("firing when the bytes change")
			mu.Lock()
			body = "abd"
			mu.Unlock()
			got, err = resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("abd")}}))
		})

		It("retries with a conditional GET when the server does not implement HEAD", func() {
			const body = "only the baseline sample may transfer it"
			etag := `"v1"`
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodHead {
					w.WriteHeader(http.StatusMethodNotAllowed)
					return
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

			By("seeding an etag baseline through the GET fallback")
			first, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(first).To(Equal([]resource.Version{{Kind: resource.KindETag, Value: etag}}))

			By("staying silent with a conditional GET and no further body transfer")
			transferred := srv.sentBodyBytes()
			got, err := resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(BeEmpty())
			Expect(srv.sentBodyBytes()).To(Equal(transferred),
				"the unchanged check must transfer no body")

			By("having actually attempted HEAD")
			var sawHEAD bool
			for _, req := range srv.all() {
				if req.Method == http.MethodHead {
					sawHEAD = true
				}
			}
			Expect(sawHEAD).To(BeTrue(), "HEAD must be attempted before the GET fallback")
		})

		It("treats a strong ETag that rotates per request as unusable", func() {
			var calls atomic.Int64
			var mu sync.Mutex
			body := "same-bytes"
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", fmt.Sprintf(`"rot-%d"`, calls.Add(1)))
				mu.Lock()
				b := body
				mu.Unlock()
				serveBody(w, r, []byte(b))
			})

			src := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}

			By("seeding a hash baseline, never trusting the rotating etag")
			first, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(first).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("same-bytes")}}))

			By("staying silent while the bytes are unchanged")
			got, err := resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(BeEmpty(), "a rotating etag must not fire a version on every check")

			By("firing one hash version when the bytes change")
			mu.Lock()
			body = "changed-bytes"
			mu.Unlock()
			got, err = resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("changed-bytes")}}))
		})

		It("errors when the server answers 304 without a stored etag", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNotModified)
			})
			prev := resource.Version{Kind: resource.KindHash, Value: sha256hex("x")}
			src := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}
			_, err := resource.Check(resource.CheckRequest{Source: src, Version: &prev}, io.Discard)
			Expect(err).To(MatchError(ContainSubstring("304")))
		})

		It("fails on a non-2xx probe", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "boom", http.StatusInternalServerError)
			})
			src := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}
			_, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).To(HaveOccurred())
		})

		It("fails when the GET fallback cannot reach the server", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodHead {
					w.WriteHeader(http.StatusMethodNotAllowed)
					return
				}
				panic(http.ErrAbortHandler)
			})
			src := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}
			_, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).To(HaveOccurred())
		})

		It("fails when the stability sample errors", func() {
			var calls atomic.Int64
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) >= 2 {
					http.Error(w, "boom", http.StatusInternalServerError)
					return
				}
				w.Header().Set("ETag", `"v1"`)
				serveBody(w, r, []byte("x"))
			})
			src := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}
			_, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).To(HaveOccurred(), "a failing stability sample must fail the check")
		})

		It("fails when the hash fallback GET returns an error status", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodHead {
					w.Header().Set("Content-Length", "0")
					return
				}
				http.Error(w, "gone", http.StatusNotFound)
			})
			src := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}
			_, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).To(HaveOccurred())
		})

		It("hashes the GET-fallback body in place when it offers no usable etag", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodHead {
					w.WriteHeader(http.StatusMethodNotAllowed)
					return
				}
				_, _ = w.Write([]byte("fallback-body"))
			})

			src := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}
			first, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(first).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("fallback-body")}}))
			Expect(srv.count()).To(Equal(2), "one HEAD (405) and one GET, hashed in place")
		})

		It("stays silent when a server ignores If-None-Match and repeats the etag", func() {
			etag := `"v1"`
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", etag)
				serveBody(w, r, []byte("x"))
			})

			src := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}
			first, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(first).To(Equal([]resource.Version{{Kind: resource.KindETag, Value: etag}}))

			got, err := resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(BeEmpty(), "a 200 repeating the stored etag means no change")
		})

		It("fails when the probe cannot connect", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				panic(http.ErrAbortHandler)
			})
			src := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}
			_, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).To(HaveOccurred())
		})

		It("fails when the stability sample cannot connect", func() {
			var calls atomic.Int64
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				if calls.Add(1) == 1 {
					w.Header().Set("ETag", `"v1"`)
					serveBody(w, r, []byte("x"))
					return
				}
				panic(http.ErrAbortHandler)
			})
			src := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}
			_, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).To(HaveOccurred())
		})

		It("fails when the hash fallback cannot connect", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodHead {
					w.Header().Set("Content-Length", "0")
					return
				}
				panic(http.ErrAbortHandler)
			})
			src := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}
			_, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).To(HaveOccurred())
		})

		It("fails when the hash fallback body is truncated", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodHead {
					w.Header().Set("Content-Length", "0")
					return
				}
				w.Header().Set("Content-Length", "100")
				_, _ = w.Write([]byte("short"))
			})
			src := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}
			_, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).To(MatchError(ContainSubstring("read body")))
		})

		Describe("kind flips", func() {
			It("falls back to hash when the ETag disappears", func() {
				var calls atomic.Int64
				srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
					if calls.Add(1) <= 2 {
						w.Header().Set("ETag", `"v1"`)
					}
					_, _ = w.Write([]byte("same-body"))
				})

				src := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}
				first, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
				Expect(err).NotTo(HaveOccurred())
				Expect(first).To(Equal([]resource.Version{{Kind: resource.KindETag, Value: `"v1"`}}))

				got, err := resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
				Expect(err).NotTo(HaveOccurred())
				Expect(got).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("same-body")}}),
					"a kind flip is a legitimate version change")
			})

			It("flips to etag when an ETag appears after a hash baseline", func() {
				var calls atomic.Int64
				srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
					if calls.Add(1) >= 2 {
						w.Header().Set("ETag", `"v1"`)
					}
					_, _ = w.Write([]byte("same-body"))
				})

				src := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}
				first, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
				Expect(err).NotTo(HaveOccurred())
				Expect(first).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("same-body")}}))

				got, err := resource.Check(resource.CheckRequest{Source: src, Version: &first[0]}, io.Discard)
				Expect(err).NotTo(HaveOccurred())
				Expect(got).To(Equal([]resource.Version{{Kind: resource.KindETag, Value: `"v1"`}}),
					"a kind flip is a legitimate version change")
			})

			It("flips to hash when strict is turned on between runs", func() {
				srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("ETag", `"v1"`)
					_, _ = w.Write([]byte("abc"))
				})

				nonStrict := resource.Source{URL: srv.URL + "/f.bin", Strict: boolPtr(false)}
				strict := resource.Source{URL: srv.URL + "/f.bin"}

				first, err := resource.Check(resource.CheckRequest{Source: nonStrict}, io.Discard)
				Expect(err).NotTo(HaveOccurred())
				Expect(first).To(Equal([]resource.Version{{Kind: resource.KindETag, Value: `"v1"`}}))

				got, err := resource.Check(resource.CheckRequest{Source: strict, Version: &first[0]}, io.Discard)
				Expect(err).NotTo(HaveOccurred())
				Expect(got).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("abc")}}),
					"flipping strict is a semantics change and legitimately flips the kind")
			})
		})
	})

	DescribeTable("fails the check on non-2xx responses",
		func(code int) {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "nope", code)
			})
			_, err := resource.Check(resource.CheckRequest{Source: resource.Source{URL: srv.URL + "/f"}}, io.Discard)
			Expect(err).To(HaveOccurred(), "HTTP %d must fail the check", code)
		},
		Entry("404", http.StatusNotFound),
		Entry("500", http.StatusInternalServerError),
	)
})
