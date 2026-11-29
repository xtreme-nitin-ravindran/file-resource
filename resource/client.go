package resource

import (
	"crypto/tls"
	"fmt"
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
// cross-origin header drop, TLS skip, per-request timeout) hold everywhere.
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
		Transport: transport,
		Timeout:   time.Duration(timeout) * time.Second,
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
