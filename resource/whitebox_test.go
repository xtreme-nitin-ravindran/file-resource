package resource

// White-box coverage for the two branches that cannot be reached through
// the public API with a real server: a URL that passes source validation
// but fails http.NewRequest, and a nil response body, which http.Client.Do
// guarantees against. These are plain testing tests using a local Gomega so
// they coexist with the resource_test Ginkgo suite (RunSpecs can only run
// once per package).

import (
	"net/http"
	"testing"
	"time"

	. "github.com/onsi/gomega"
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
