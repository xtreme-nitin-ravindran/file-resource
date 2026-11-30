package resource_test

// A minimal in-process FTP server sufficient for the jlaffaye/ftp client:
// 220 greeting, USER/PASS, TYPE, PASV, RETR, SIZE, QUIT, and — for FTPS —
// AUTH TLS with PROT P over TLS-wrapped data connections. It is deliberately
// strict about what it serves so specs can pin failure modes.

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"math/big"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type ftpTestServer struct {
	listener net.Listener

	mu  sync.Mutex // guards the configurable fields below
	tls *tls.Config

	authUser string // empty accepts any login
	authPass string

	filePath  string
	file      []byte
	abortData bool // reset the data connection mid-transfer
	sizeFails bool // SIZE answers 550

	conns atomic.Int64
}

// Setter helpers: session goroutines read the configurable fields, so the
// specs must publish changes through the same lock the sessions use.
func (s *ftpTestServer) requireLogin(user, pass string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.authUser, s.authPass = user, pass
}

func (s *ftpTestServer) setFile(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.file = append([]byte(nil), b...)
}

func (s *ftpTestServer) setAbortData(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.abortData = v
}

func (s *ftpTestServer) setSizeFails(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sizeFails = v
}

func (s *ftpTestServer) enableTLS(cert tls.Certificate) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tls = &tls.Config{Certificates: []tls.Certificate{cert}}
}

func newFTPTestServer() *ftpTestServer {
	s := &ftpTestServer{filePath: "/feed.bin", file: []byte("ftp-content")}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	Expect(err).NotTo(HaveOccurred())
	s.listener = l
	DeferCleanup(s.Close)
	go s.serve()
	return s
}

func (s *ftpTestServer) Addr() string     { return s.listener.Addr().String() }
func (s *ftpTestServer) Close()           { _ = s.listener.Close() }
func (s *ftpTestServer) connCount() int64 { return s.conns.Load() }

func (s *ftpTestServer) serve() {
	for {
		c, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.conns.Add(1)
		go s.session(c)
	}
}

func (s *ftpTestServer) session(ctrl net.Conn) {
	defer ctrl.Close()

	write := func(line string) { _, _ = fmt.Fprint(ctrl, line+"\r\n") }
	write("220 test-ftp ready")

	br := bufio.NewReader(ctrl)
	var user string
	var dataListener net.Listener // pending PASV listener
	var protectData bool

	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return
		}
		fields := strings.Fields(strings.ToUpper(strings.TrimSpace(line)))
		if len(fields) == 0 {
			continue
		}
		switch fields[0] {
		case "USER":
			user = strings.TrimSpace(line[len("USER"):])
			write("331 Password required")
		case "PASS":
			pass := strings.TrimSpace(line[len("PASS"):])
			s.mu.Lock()
			authUser, authPass := s.authUser, s.authPass
			s.mu.Unlock()
			if authUser != "" && (user != authUser || pass != authPass) {
				write("530 Login incorrect")
				continue
			}
			write("230 Login successful")
		case "FEAT":
			write("502 Command not implemented")
		case "TYPE":
			write("200 Type set to I")
		case "SYST":
			write("215 UNIX Type: L8")
		case "PBSZ":
			write("200 PBSZ 0")
		case "PROT":
			protectData = true
			write("200 PROT P accepted")
		case "PASV":
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				write("425 Cannot open data connection")
				continue
			}
			dataListener = l
			port := l.Addr().(*net.TCPAddr).Port
			write(fmt.Sprintf("227 Entering Passive Mode (127,0,0,1,%d,%d)", port/256, port%256))
		case "RETR":
			if len(fields) < 2 || fields[1] != strings.ToUpper(s.filePath) {
				write("550 File unavailable")
				continue
			}
			if dataListener == nil {
				write("425 Use PASV first")
				continue
			}
			write("150 Opening data connection")
			dconn, err := dataListener.Accept()
			dataListener = nil
			if err != nil {
				write("425 Cannot open data connection")
				continue
			}
			s.mu.Lock()
			data := append([]byte(nil), s.file...)
			abort, tlsCfg := s.abortData, s.tls
			s.mu.Unlock()
			s.serveData(dconn, protectData, tlsCfg, data, abort)
			write("226 Transfer complete")
		case "SIZE":
			s.mu.Lock()
			sizeFails, size := s.sizeFails, len(s.file)
			s.mu.Unlock()
			if len(fields) < 2 || sizeFails || fields[1] != strings.ToUpper(s.filePath) {
				write("550 SIZE not available")
				continue
			}
			write(fmt.Sprintf("213 %d", size))
		case "AUTH":
			s.mu.Lock()
			tlsCfg := s.tls
			s.mu.Unlock()
			if tlsCfg == nil {
				write("502 AUTH TLS not supported")
				continue
			}
			write("234 Proceed with negotiation")
			tconn := tls.Server(ctrl, tlsCfg)
			if err := tconn.Handshake(); err != nil {
				return
			}
			ctrl = tconn
			br = bufio.NewReader(tconn)
		case "QUIT":
			write("221 Goodbye")
			return
		default:
			write("500 Unknown command")
		}
	}
}

func (s *ftpTestServer) serveData(dconn net.Conn, protect bool, tlsCfg *tls.Config, data []byte, abort bool) {
	defer dconn.Close()
	var w net.Conn = dconn
	if protect && tlsCfg != nil {
		tconn := tls.Server(dconn, tlsCfg)
		if err := tconn.Handshake(); err != nil {
			return
		}
		w = tconn
	}
	if abort && len(data) > 1 {
		_, _ = w.Write(data[:len(data)/2])
		// Linger 0 turns the close into a TCP RST, so the client's read
		// fails mid-body instead of seeing a clean EOF.
		if tcp, ok := dconn.(*net.TCPConn); ok {
			_ = tcp.SetLinger(0)
		}
		return
	}
	_, _ = w.Write(data)
}

// newSelfSignedCert builds a certificate valid for 127.0.0.1, for the FTPS
// server side.
func newSelfSignedCert() tls.Certificate {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	Expect(err).NotTo(HaveOccurred())
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	Expect(err).NotTo(HaveOccurred())
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}
}
