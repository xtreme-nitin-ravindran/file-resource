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

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"

	"github.com/xtreme-nitin-ravindran/file-resource/resource"
)

var _ = ginkgo.Describe("HTTP behaviour", func() {
	ginkgo.Describe("redirects", func() {
		ginkgo.It("reads validators from the final hop", func() {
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

			ginkgo.By("using the final ETag in non-strict mode")
			got, err := resource.Check(resource.CheckRequest{Source: resource.Source{URL: srv.URL + "/start", Strict: boolPtr(false)}}, io.Discard)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(got).To(gomega.Equal([]resource.Version{{Kind: resource.KindETag, Value: `"final-hop"`}}))

			ginkgo.By("hashing the final body in strict mode")
			got, err = resource.Check(resource.CheckRequest{Source: resource.Source{URL: srv.URL + "/start"}}, io.Discard)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(got).To(gomega.Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("body")}}))
		})

		ginkgo.It("does not trust an ETag that only the redirect hop issued", func() {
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
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(got).To(gomega.Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("payload")}}),
				"a validator the final hop did not issue must not be trusted")
		})

		ginkgo.It("stops after 10 hops and fails loudly", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "/loop", http.StatusFound)
			})

			_, err := resource.Check(resource.CheckRequest{Source: resource.Source{URL: srv.URL + "/loop"}}, io.Discard)
			gomega.Expect(err).To(gomega.HaveOccurred())
			gomega.Expect(srv.count()).To(gomega.Equal(11), "initial request plus 10 followed hops")
		})
	})

	ginkgo.Describe("configured headers", func() {
		ginkgo.It("ride every same-origin hop", func() {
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
			gomega.Expect(err).NotTo(gomega.HaveOccurred())

			var b *recordedRequest
			for i := range srv.all() {
				if srv.all()[i].Path == "/b" {
					b = &srv.all()[i]
					break
				}
			}
			gomega.Expect(b).NotTo(gomega.BeNil(), "the redirect should reach /b")
			gomega.Expect(b.Header.Get("Authorization")).To(gomega.Equal("Bearer tok"))
			gomega.Expect(b.Header.Get("X-Api-Key")).To(gomega.Equal("sekrit"))
		})

		ginkgo.It("are all dropped across origins", func() {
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
			gomega.Expect(err).NotTo(gomega.HaveOccurred())

			ginkgo.By("sending the headers on the first hop")
			reqs := a.all()
			gomega.Expect(reqs).To(gomega.HaveLen(1))
			gomega.Expect(reqs[0].Header.Get("Authorization")).To(gomega.Equal("Bearer tok"))

			ginkgo.By("dropping every configured header on the cross-origin hop")
			gomega.Expect(b.all()).To(gomega.HaveLen(1))
			tReq := b.all()[0]
			gomega.Expect(tReq.Header.Get("Authorization")).To(gomega.BeEmpty())
			gomega.Expect(tReq.Header.Get("X-Api-Key")).To(gomega.BeEmpty())
		})
	})

	ginkgo.Describe("TLS", func() {
		var srv *httptest.Server
		ginkgo.BeforeEach(func() {
			srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("tls-body"))
			}))
			ginkgo.DeferCleanup(srv.Close)
		})

		ginkgo.It("succeeds against a self-signed server when skip_tls_verify is true", func() {
			src := resource.Source{URL: srv.URL + "/f", SkipTLSVerify: true}
			got, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(got).To(gomega.Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("tls-body")}}))
		})

		ginkgo.It("fails against a self-signed server by default", func() {
			src := resource.Source{URL: srv.URL + "/f"}
			_, err := resource.Check(resource.CheckRequest{Source: src}, io.Discard)
			gomega.Expect(err).To(gomega.HaveOccurred())
		})
	})

	ginkgo.It("fails when the server exceeds timeout_seconds", func() {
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
		gomega.Expect(err).To(gomega.HaveOccurred())
		gomega.Expect(err.Error()).To(gomega.MatchRegexp("(?i)timeout|deadline"))
	})

	ginkgo.Describe("cost warnings", func() {
		ginkgo.It("warns on strict + skip_download but still runs as configured", func() {
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("x"))
			})

			stderr := new(strings.Builder)
			src := resource.Source{URL: srv.URL + "/f", SkipDownload: true} // strict by default
			got, err := resource.Check(resource.CheckRequest{Source: src}, stderr)
			gomega.Expect(err).NotTo(gomega.HaveOccurred(), "warnings must never stop the command")
			gomega.Expect(got).To(gomega.Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hex("x")}}),
				"the check still runs exactly as configured")
			gomega.Expect(stderr.String()).To(gomega.ContainSubstring("strict"))
			gomega.Expect(stderr.String()).To(gomega.ContainSubstring("skip_download"))
		})

		ginkgo.It("warns on a large Content-Length in strict mode", func() {
			if testing.Short() {
				ginkgo.Skip("transfers 100 MiB")
			}
			body := bytes.Repeat([]byte("x"), 104857600)
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(len(body)))
				_, _ = w.Write(body)
			})

			stderr := new(strings.Builder)
			got, err := resource.Check(resource.CheckRequest{Source: resource.Source{URL: srv.URL + "/big"}}, stderr)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(got).To(gomega.Equal([]resource.Version{{Kind: resource.KindHash, Value: sha256hexBytes(body)}}))
			gomega.Expect(strings.ToLower(stderr.String())).To(gomega.ContainSubstring("large"))
		})

		ginkgo.It("does not warn on a large Content-Length in non-strict mode", func() {
			if testing.Short() {
				ginkgo.Skip("serves 100 MiB of headers only")
			}
			body := bytes.Repeat([]byte("x"), 104857600)
			srv := newRecorder(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"v1"`)
				serveBody(w, r, body)
			})

			stderr := new(strings.Builder)
			src := resource.Source{URL: srv.URL + "/big", Strict: boolPtr(false)}
			_, err := resource.Check(resource.CheckRequest{Source: src}, stderr)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(stderr.String()).To(gomega.BeEmpty(), "the body cost is not implied in non-strict mode")
		})
	})
})
