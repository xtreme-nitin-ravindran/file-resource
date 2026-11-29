package resource_test

// Shared helpers for the file-resource spec suite.
//
// Everything a spec needs to observe about the resource is visible at the
// HTTP boundary (or on disk), so specs drive the resource through its public
// API against real local servers — no internal hooks, no test-only plumbing
// inside the implementation package.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
)

// recordedRequest is one request the server saw, as the spec observes it.
type recordedRequest struct {
	Method string
	Path   string
	Header http.Header
}

// recorder is an httptest server that records every request and the total
// number of response-body bytes it sent. The body-byte counter is how the
// specs pin "no full-body download".
type recorder struct {
	*httptest.Server

	mu        sync.Mutex
	requests  []recordedRequest
	bodyBytes atomic.Int64
}

type countingWriter struct {
	http.ResponseWriter
	n *atomic.Int64
}

func (w countingWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	w.n.Add(int64(n))
	return n, err
}

// newRecorder starts a recording server on 127.0.0.1, closed automatically
// when the current spec finishes.
func newRecorder(handler http.HandlerFunc) *recorder {
	return newRecorderOn("127.0.0.1", handler)
}

// newRecorderOn starts a recording server bound to a specific hostname. The
// hostname is meaningful: 127.0.0.1 vs localhost are different origins,
// which the cross-origin redirect spec relies on.
func newRecorderOn(host string, handler http.HandlerFunc) *recorder {
	l, err := net.Listen("tcp", host+":0")
	if err != nil {
		ginkgo.Fail("listen on " + host + ": " + err.Error())
	}

	r := &recorder{}
	r.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.requests = append(r.requests, recordedRequest{
			Method: req.Method,
			Path:   req.URL.Path,
			Header: req.Header.Clone(),
		})
		r.mu.Unlock()
		handler(countingWriter{w, &r.bodyBytes}, req)
	}))
	r.Server.Listener = l
	r.Server.Start()
	ginkgo.DeferCleanup(r.Server.Close)
	return r
}

// all returns a copy of every request the server has seen.
func (r *recorder) all() []recordedRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]recordedRequest(nil), r.requests...)
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.requests)
}

func (r *recorder) sentBodyBytes() int64 { return r.bodyBytes.Load() }

// sha256hexBytes pins the hash algorithm: SHA-256, lowercase hex.
func sha256hexBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func sha256hex(s string) string { return sha256hexBytes([]byte(s)) }

func boolPtr(b bool) *bool { return &b }

// serveBody writes the body to the response, honouring HEAD requests (which
// transfer no body bytes but still carry the metadata headers).
func serveBody(w http.ResponseWriter, r *http.Request, body []byte) {
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		return
	}
	_, _ = w.Write(body)
}

// readMetadata parses metadata.json as a raw JSON object so specs can pin
// the exact record shape (field names, types, and nullability).
func readMetadata(path string) map[string]any {
	b, err := os.ReadFile(path)
	gomega.Expect(err).NotTo(gomega.HaveOccurred(), "metadata.json should exist at %s", path)
	var m map[string]any
	gomega.Expect(json.Unmarshal(b, &m)).To(gomega.Succeed(), "metadata.json at %s should be valid JSON", path)
	return m
}

// listDir returns the sorted names of a directory's entries.
func listDir(dir string) []string {
	ents, err := os.ReadDir(dir)
	gomega.Expect(err).NotTo(gomega.HaveOccurred(), "read dir %s", dir)
	names := make([]string, 0, len(ents))
	for _, e := range ents {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}
