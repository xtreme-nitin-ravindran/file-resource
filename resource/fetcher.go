package resource

import (
	"fmt"
	"io"
	"net/http"
)

// fetchResult is one opened stream of the watched file plus whatever
// metadata the transport surfaced. Fields a transport cannot provide stay
// empty (ETag, LastModified) or -1 (ContentLength).
type fetchResult struct {
	Body          io.ReadCloser
	ContentLength int64
	ETag          string
	LastModified  string
}

// fileFetcher opens the configured file once. Implementations hold their
// transport connection and must be closed after use.
type fileFetcher interface {
	Fetch() (*fetchResult, error)
	Close() error
}

// newFileFetcher builds the transport for the source URL's scheme.
func newFileFetcher(src Source) (fileFetcher, error) {
	switch schemeOf(src.URL) {
	case "ftp", "ftps":
		return newFTPFetcher(src)
	case "sftp":
		return newSFTPFetcher(src)
	default:
		return &httpFetcher{getter: newHTTPGetter(src), url: src.URL}, nil
	}
}

// httpFetcher adapts the httpGetter to the fileFetcher contract: one
// unconditional GET.
type httpFetcher struct {
	getter *httpGetter
	url    string
}

func (f *httpFetcher) Fetch() (*fetchResult, error) {
	resp, err := f.getter.do(http.MethodGet, f.url, "")
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("unexpected HTTP status %s", resp.Status)
	}
	return &fetchResult{
		Body:          resp.Body,
		ContentLength: resp.ContentLength,
		ETag:          resp.Header.Get("ETag"),
		LastModified:  resp.Header.Get("Last-Modified"),
	}, nil
}

func (f *httpFetcher) Close() error { return nil }
