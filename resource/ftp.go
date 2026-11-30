package resource

import (
	"crypto/tls"
	"fmt"
	"net/url"
	"time"

	"github.com/jlaffaye/ftp"
)

// ftpFetcher fetches the file over FTP or FTPS (explicit TLS). It implements
// the hash-only model of PRD §13.1: the transport offers no usable cheap
// validator, so check always RETRs the body.
type ftpFetcher struct {
	conn    *ftp.ServerConn
	path    string
	timeout time.Duration
}

func newFTPFetcher(src Source) (*ftpFetcher, error) {
	u, _ := url.Parse(src.URL)

	timeout := time.Duration(src.TimeoutSeconds) * time.Second
	if src.TimeoutSeconds <= 0 {
		timeout = defaultTimeoutSeconds * time.Second
	}

	opts := []ftp.DialOption{ftp.DialWithTimeout(timeout)}
	if u.Scheme == "ftps" {
		opts = append(opts, ftp.DialWithExplicitTLS(&tls.Config{
			InsecureSkipVerify: src.SkipTLSVerify,
			ServerName:         u.Hostname(),
		}))
	}

	conn, err := ftp.Dial(withDefaultPort(u, "21"), opts...)
	if err != nil {
		return nil, err
	}

	user, pass := src.Username, src.Password
	if user == "" {
		user, pass = "anonymous", "anonymous"
	}
	if err := conn.Login(user, pass); err != nil {
		_ = conn.Quit()
		return nil, fmt.Errorf("ftp login: %w", err)
	}

	// The URL path is percent-encoded; FTP servers expect the decoded path.
	// validateSource has already rejected unparseable URLs, so this cannot
	// fail.
	path, _ := url.PathUnescape(u.Path)

	return &ftpFetcher{conn: conn, path: path, timeout: timeout}, nil
}

func (f *ftpFetcher) Fetch() (*fetchResult, error) {
	// SIZE is best-effort metadata: its absence must not fail the fetch.
	contentLength := int64(-1)
	if n, err := f.conn.FileSize(f.path); err == nil {
		contentLength = n
	}

	resp, err := f.conn.Retr(f.path)
	if err != nil {
		return nil, fmt.Errorf("ftp retr: %w", err)
	}
	_ = resp.SetDeadline(time.Now().Add(f.timeout))

	return &fetchResult{Body: resp, ContentLength: contentLength}, nil
}

func (f *ftpFetcher) Close() error {
	return f.conn.Quit()
}
