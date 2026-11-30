package resource_test

// An in-process SFTP server: an SSH server hosting the sftp subsystem from
// pkg/sftp, serving a working directory. Auth policy, the host key, and
// subsystem refusal are configurable so specs can pin failure modes.

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"net"
	"strings"
	"sync"
	"sync/atomic"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type sftpTestServer struct {
	listener   net.Listener
	mu         sync.Mutex // guards cfg callbacks and rejectSubsystem
	cfg        *ssh.ServerConfig
	workDir    string
	authorized string // authorized_keys line of the server host key

	rejectSubsystem bool

	conns atomic.Int64
}

func newSFTPServer(workDir string) *sftpTestServer {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	Expect(err).NotTo(HaveOccurred())
	signer, err := ssh.NewSignerFromKey(priv)
	Expect(err).NotTo(HaveOccurred())

	s := &sftpTestServer{
		workDir:    workDir,
		authorized: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))),
	}
	s.cfg = &ssh.ServerConfig{
		// Accept any credentials by default; specs that need rejection swap
		// these callbacks before connecting.
		PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
			return nil, nil
		},
		PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
			return nil, nil
		},
	}
	s.cfg.AddHostKey(signer)

	l, err := net.Listen("tcp", "127.0.0.1:0")
	Expect(err).NotTo(HaveOccurred())
	s.listener = l
	DeferCleanup(s.Close)
	go s.serve()
	return s
}

func (s *sftpTestServer) Addr() string     { return s.listener.Addr().String() }
func (s *sftpTestServer) Close()           { _ = s.listener.Close() }
func (s *sftpTestServer) HostKey() string  { return s.authorized }
func (s *sftpTestServer) connCount() int64 { return s.conns.Load() }

func (s *sftpTestServer) serve() {
	for {
		c, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.conns.Add(1)
		go s.handle(c)
	}
}

// setPasswordAuth and setPublicKeyAuth replace the auth callbacks before a
// connection arrives; handle() snapshots the config under the same lock.
func (s *sftpTestServer) setPasswordAuth(cb func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.PasswordCallback = cb
}

func (s *sftpTestServer) setPublicKeyAuth(cb func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.PublicKeyCallback = cb
}

func (s *sftpTestServer) setRejectSubsystem(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rejectSubsystem = v
}

func (s *sftpTestServer) handle(netConn net.Conn) {
	s.mu.Lock()
	cfg := *s.cfg
	s.mu.Unlock()
	_, chans, reqs, err := ssh.NewServerConn(netConn, &cfg)
	if err != nil {
		_ = netConn.Close()
		return
	}
	go ssh.DiscardRequests(reqs)
	for ch := range chans {
		go s.handleChannel(ch)
	}
}

func (s *sftpTestServer) handleChannel(ch ssh.NewChannel) {
	if ch.ChannelType() != "session" {
		_ = ch.Reject(ssh.UnknownChannelType, "only session channels are supported")
		return
	}
	channel, requests, err := ch.Accept()
	if err != nil {
		return
	}
	defer channel.Close()
	go func() {
		s.mu.Lock()
		reject := s.rejectSubsystem
		s.mu.Unlock()
		for req := range requests {
			ok := req.Type == "subsystem" && !reject
			_ = req.Reply(ok, nil)
		}
	}()
	server, err := sftp.NewServer(channel)
	if err != nil {
		return
	}
	_ = server.Serve()
}

// newClientKeyPair generates a throwaway ed25519 keypair: the PEM-encoded
// private key for sftp_private_key and the authorized_keys line for the
// server's PublicKeyCallback.
func newClientKeyPair() (privatePEM, authorizedLine string) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	Expect(err).NotTo(HaveOccurred())
	block, err := ssh.MarshalPrivateKey(priv, "")
	Expect(err).NotTo(HaveOccurred())
	signer, err := ssh.NewSignerFromKey(priv)
	Expect(err).NotTo(HaveOccurred())
	return string(pem.EncodeToMemory(block)), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
}
