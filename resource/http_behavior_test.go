package resource_test

// HTTP behaviour shared by every command: redirects (hop limit, final-hop
// metadata), header forwarding policy, TLS, timeouts, and cost warnings.

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/xtreme-nitin-ravindran/file-resource/resource"
)

var _ = Describe("HTTP behaviour", func() {
	Describe("redirects", func() {
		It("reads validators from the final hop", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/start":
					w.Header().Set("ETag", `"start-hop"`)
					http.Redirect(w, r, "/final", http.StatusFound)
				case "/final":
					w.Header().Set("ETag", `"final-hop"`)
					serveBody(w, r, []byte("body"))
				}
			})

			By("using the final ETag in non-strict mode")
			got, err := resource.Check(resource.CheckRequest{Source: resource.Source{URL: srv.URL + "/start", Strict: boolPtr(false)}}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(Equal([]resource.Version{{Kind: resource.KindETag, Value: `"final-hop"`}}))

			By("hashing the final body in strict mode")
			got, err = resource.Check(resource.CheckRequest{Source: resource.Source{URL: srv.URL + "/start"}}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("body")}}))
		})

		It("does not trust an ETag that only the redirect hop issued", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/start":
					w.Header().Set("ETag", `"start-hop"`)
					http.Redirect(w, r, "/final", http.StatusFound)
				case "/final":
					serveBody(w, r, []byte("payload"))
				}
			})

			got, err := resource.Check(resource.CheckRequest{Source: resource.Source{URL: srv.URL + "/start", Strict: boolPtr(false)}}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("payload")}}),
				"a validator the final hop did not issue must not be trusted")
		})

		It("stops after 10 hops and fails loudly", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "/loop", http.StatusFound)
			})

			_, err := resource.Check(resource.CheckRequest{Source: resource.Source{URL: srv.URL + "/loop"}}, io.Discard)
			Expect(err).To(HaveOccurred())
			Expect(srv.count()).To(Equal(11), "initial request plus 10 followed hops")
		})
	})

	Describe("configured headers", func() {
		It("ride every same-origin hop", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/a":
					http.Redirect(w, r, "/b", http.StatusFound)
				case "/b":
					w.Header().Set("ETag", `"v1"`)
					serveBody(w, r, []byte("x"))
				}
			})

			src := resource.Source{
				URL:    srv.URL + "/a",
				Strict: boolPtr(false),
				Headers: map[string]string{
					"Authorization": "Bearer tok",
					"X-Api-Key":     "sekrit",
				},
			}
			_, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).NotTo(HaveOccurred())

			var b *recordedRequest
			for i := range srv.all() {
				if srv.all()[i].Path == "/b" {
					b = &srv.all()[i]
					break
				}
			}
			Expect(b).NotTo(BeNil(), "the redirect should reach /b")
			Expect(b.Header.Get("Authorization")).To(Equal("Bearer tok"))
			Expect(b.Header.Get("X-Api-Key")).To(Equal("sekrit"))
		})

		It("are all dropped across origins", func() {
			var b *recorder
			a := newRecorderOn("127.0.0.1", func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, b.URL+"/t", http.StatusFound)
			})
			b = newRecorderOn("localhost", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"v1"`)
				serveBody(w, r, []byte("x"))
			})

			src := resource.Source{
				URL:    a.URL + "/r",
				Strict: boolPtr(false),
				Headers: map[string]string{
					"Authorization": "Bearer tok",
					"X-Api-Key":     "sekrit",
				},
			}
			_, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).NotTo(HaveOccurred())

			By("sending the headers on every first-origin hop")
			reqs := a.all()
			Expect(reqs).To(HaveLen(2), "baseline sample plus stability sample")
			for _, r := range reqs {
				Expect(r.Header.Get("Authorization")).To(Equal("Bearer tok"))
			}

			By("dropping every configured header on every cross-origin hop")
			tReqs := b.all()
			Expect(tReqs).To(HaveLen(2))
			for _, r := range tReqs {
				Expect(r.Header.Get("Authorization")).To(BeEmpty())
				Expect(r.Header.Get("X-Api-Key")).To(BeEmpty())
			}
		})
	})

	Describe("TLS", func() {
		var srv *httptest.Server
		BeforeEach(func() {
			srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("tls-body"))
			}))
			DeferCleanup(srv.Close)
		})

		It("succeeds against a self-signed server when skip_tls_verify is true", func() {
			src := resource.Source{URL: srv.URL + "/f", SkipTLSVerify: true}
			got, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("tls-body")}}))
		})

		It("fails against a self-signed server by default", func() {
			src := resource.Source{URL: srv.URL + "/f"}
			_, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			Expect(err).To(HaveOccurred())
		})
	})

	It("fails when the server exceeds timeout_seconds", func() {
		srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(3 * time.Second):
			}
			_, _ = w.Write([]byte("too late"))
		})

		src := resource.Source{URL: srv.URL + "/slow", TimeoutSeconds: 1}
		_, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(MatchRegexp("(?i)timeout|deadline"))
	})

	It("applies timeout_seconds to each hop, not to the whole chain", func() {
		var target *recorder
		start := newRecorder(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(2 * time.Second)
			http.Redirect(w, r, target.URL+"/final", http.StatusFound)
		})
		target = newRecorder(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(2 * time.Second)
			_, _ = w.Write([]byte("hop-body"))
		})

		src := resource.Source{URL: start.URL + "/start", TimeoutSeconds: 3}
		got, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
		Expect(err).NotTo(HaveOccurred(),
			"each hop must get its own timeout budget instead of the chain sharing one")
		Expect(got).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("hop-body")}}))
	})

	Describe("cost warnings", func() {
		It("warns on strict + skip_download but still runs as configured", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("x"))
			})

			stderr := new(strings.Builder)
			src := resource.Source{URL: srv.URL + "/f", SkipDownload: true} // strict by default
			got, err := resource.Check(resource.CheckRequest{Source: src}, stderr)
			Expect(err).NotTo(HaveOccurred(), "warnings must never stop the command")
			Expect(got).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("x")}}),
				"the check still runs exactly as configured")
			Expect(stderr.String()).To(ContainSubstring("strict"))
			Expect(stderr.String()).To(ContainSubstring("skip_download"))
		})

		It("warns on a large Content-Length in strict mode", func() {
			if testing.Short() {
				Skip("transfers 100 MiB")
			}
			body := bytes.Repeat([]byte("x"), 104857600)
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(len(body)))
				_, _ = w.Write(body)
			})

			stderr := new(strings.Builder)
			got, err := resource.Check(resource.CheckRequest{Source: resource.Source{URL: srv.URL + "/big"}}, stderr)
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hexBytes(body)}}))
			Expect(strings.ToLower(stderr.String())).To(ContainSubstring("large"))
		})

		It("does not warn on a large Content-Length in non-strict mode", func() {
			if testing.Short() {
				Skip("serves 100 MiB of headers only")
			}
			body := bytes.Repeat([]byte("x"), 104857600)
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"v1"`)
				serveBody(w, r, body)
			})

			stderr := new(strings.Builder)
			src := resource.Source{URL: srv.URL + "/big", Strict: boolPtr(false)}
			_, err := resource.Check(resource.CheckRequest{Source: src}, stderr)
			Expect(err).NotTo(HaveOccurred())
			Expect(stderr.String()).To(BeEmpty(), "the body cost is not implied in non-strict mode")
		})
	})
})
