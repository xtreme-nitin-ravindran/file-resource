package resource

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// sftpFetcher fetches the file over SFTP. Like ftpFetcher it implements the
// hash-only model of PRD §13.1.
type sftpFetcher struct {
	client  *sftp.Client
	ssh     *ssh.Client
	netConn net.Conn
	path    string
	timeout time.Duration
}

func newSFTPFetcher(src Source) (*sftpFetcher, error) {
	u, _ := url.Parse(src.URL)

	timeout := time.Duration(src.TimeoutSeconds) * time.Second
	if src.TimeoutSeconds <= 0 {
		timeout = defaultTimeoutSeconds * time.Second
	}

	auth, err := sftpAuthMethods(src)
	if err != nil {
		return nil, err
	}

	hostKeyCallback, err := sftpHostKeyCallback(src.SFTPKnownHosts)
	if err != nil {
		return nil, err
	}

	cfg := &ssh.ClientConfig{
		User:            src.Username,
		Auth:            auth,
		HostKeyCallback: hostKeyCallback,
		Timeout:         timeout,
	}
	addr := withDefaultPort(u, "22")
	// Dial the TCP connection explicitly so per-operation deadlines can be
	// applied to it (ssh.Dial hides the net.Conn behind ssh.Conn).
	netConn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return nil, err
	}
	conn, chans, reqs, err := ssh.NewClientConn(netConn, addr, cfg)
	if err != nil {
		_ = netConn.Close()
		return nil, err
	}
	client := ssh.NewClient(conn, chans, reqs)
	sc, err := sftp.NewClient(client)
	if err != nil {
		_ = client.Close()
		return nil, err
	}

	// The URL path is percent-encoded; SFTP expects the decoded path.
	// validateSource has already rejected unparseable URLs, so this cannot
	// fail.
	path, _ := url.PathUnescape(u.Path)

	return &sftpFetcher{client: sc, ssh: client, netConn: netConn, path: path, timeout: timeout}, nil
}

// sftpAuthMethods builds the SSH auth methods from the source credentials.
func sftpAuthMethods(src Source) ([]ssh.AuthMethod, error) {
	var auth []ssh.AuthMethod
	if src.Password != "" {
		auth = append(auth, ssh.Password(src.Password))
	}
	if src.SFTPPrivateKey != "" {
		signer, err := ssh.ParsePrivateKey([]byte(src.SFTPPrivateKey))
		if err != nil {
			return nil, fmt.Errorf("sftp_private_key: %v", err)
		}
		auth = append(auth, ssh.PublicKeys(signer))
	}
	if len(auth) == 0 {
		return nil, fmt.Errorf("sftp sources require password or sftp_private_key")
	}
	return auth, nil
}

// sftpHostKeyCallback verifies the server key against the pinned keys, or
// skips verification entirely when none are pinned (warnCosts warns in that
// case).
func sftpHostKeyCallback(pinned string) (ssh.HostKeyCallback, error) {
	if pinned == "" {
		return ssh.InsecureIgnoreHostKey(), nil
	}
	keys, err := parsePinnedHostKeys(pinned)
	if err != nil {
		return nil, err
	}
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		for _, p := range keys {
			if bytes.Equal(p.Marshal(), key.Marshal()) {
				return nil
			}
		}
		return fmt.Errorf("sftp host key does not match sftp_known_hosts")
	}, nil
}

// parsePinnedHostKeys parses inline authorized_keys-format entries: one
// "<type> <base64-key> [comment]" line each.
func parsePinnedHostKeys(pinned string) ([]ssh.PublicKey, error) {
	var keys []ssh.PublicKey
	for i, line := range strings.Split(pinned, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return nil, fmt.Errorf("sftp_known_hosts line %d: expected \"<type> <base64-key>\"", i+1)
		}
		blob, err := base64.StdEncoding.DecodeString(fields[1])
		if err != nil {
			return nil, fmt.Errorf("sftp_known_hosts line %d: invalid base64: %v", i+1, err)
		}
		key, err := ssh.ParsePublicKey(blob)
		if err != nil {
			return nil, fmt.Errorf("sftp_known_hosts line %d: invalid key: %v", i+1, err)
		}
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("sftp_known_hosts contains no keys")
	}
	return keys, nil
}

func (f *sftpFetcher) Fetch() (*fetchResult, error) {
	_ = f.netConn.SetDeadline(time.Now().Add(f.timeout))

	// Stat is best-effort size metadata: a missing stat must not mask the
	// authoritative Open error below.
	contentLength := int64(-1)
	if fi, err := f.client.Stat(f.path); err == nil {
		contentLength = fi.Size()
	}

	r, err := f.client.Open(f.path)
	if err != nil {
		return nil, fmt.Errorf("sftp open: %w", err)
	}
	return &fetchResult{Body: r, ContentLength: contentLength}, nil
}

func (f *sftpFetcher) Close() error {
	_ = f.client.Close()
	return f.ssh.Close()
}
