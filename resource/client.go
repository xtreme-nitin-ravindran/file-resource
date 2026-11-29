package resource

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const (
	defaultTimeoutSeconds = 30
	maxRedirects          = 10
)

// httpGetter issues requests with the source's headers, timeout, TLS and
// redirect policy. Every command shares it, so the policies (hop limit,
// cross-origin header drop, TLS skip, per-hop timeout) hold everywhere.
type httpGetter struct {
	client  *http.Client
	headers map[string]string
}

func newHTTPGetter(src Source) *httpGetter {
	timeout := src.TimeoutSeconds
	if timeout <= 0 {
		timeout = defaultTimeoutSeconds
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: src.SkipTLSVerify}

	headerNames := make([]string, 0, len(src.Headers))
	for name := range src.Headers {
		headerNames = append(headerNames, name)
	}

	client := &http.Client{
		Transport: &perHopTransport{base: transport, timeout: time.Duration(timeout) * time.Second},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// Follow up to maxRedirects redirects; once that many have been
			// followed, fail the request loudly.
			if len(via) > maxRedirects {
				return fmt.Errorf("stopped after %d redirects", maxRedirects)
			}
			// Drop every configured header across origins. Go's stdlib
			// already drops its own sensitive set; custom headers must be
			// dropped here.
			if len(via) > 0 && !sameOrigin(req.URL, via[len(via)-1].URL) {
				for _, name := range headerNames {
					req.Header.Del(name)
				}
			}
			return nil
		},
	}

	return &httpGetter{client: client, headers: src.Headers}
}

// perHopTransport applies the configured timeout independently to each
// request/hop: http.Client issues a fresh RoundTrip per redirect hop, so
// every hop — including the final response's body read — gets its own budget
// instead of the whole chain sharing one.
type perHopTransport struct {
	base    http.RoundTripper
	timeout time.Duration
}

func (t perHopTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(req.Context(), t.timeout)
	resp, err := t.base.RoundTrip(req.WithContext(ctx))
	if err != nil {
		cancel()
		return nil, err
	}
	if resp.Body == nil {
		cancel()
		return resp, nil
	}
	// Keep the deadline armed until the caller finishes reading the body:
	// cancelling earlier would abort the body read. Closing the body (after
	// EOF, or early) releases the timer.
	resp.Body = &cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

// cancelOnClose releases the per-hop deadline timer when the body is closed.
// After EOF the request is already complete, so the cancel is a no-op; when
// the caller closes early it aborts the in-flight body as closing implies.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	c.cancel()
	return c.ReadCloser.Close()
}

// do sends a request carrying the configured headers (and an optional
// conditional If-None-Match).
func (g *httpGetter) do(method, rawURL, ifNoneMatch string) (*http.Response, error) {
	req, err := http.NewRequest(method, rawURL, nil)
	if err != nil {
		return nil, err
	}
	for name, value := range g.headers {
		req.Header.Set(name, value)
	}
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}
	return g.client.Do(req)
}

// sameOrigin reports whether two URLs share a scheme, host and port.
func sameOrigin(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && a.Host == b.Host
}
