package check

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"backupbro/engine/internal/model"
)

// startSFTPServer runs an in-process SSH server with an SFTP subsystem
// rooted at root, accepting user "backup" with the given password.
func startSFTPServer(t *testing.T, root, password string) (host string, port int, hostKey ssh.PublicKey) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if c.User() == "backup" && string(pw) == password {
				return nil, nil
			}
			return nil, errors.New("denied")
		},
	}
	cfg.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSSH(nc, cfg, root)
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	return "127.0.0.1", addr.Port, signer.PublicKey()
}

func serveSSH(nc net.Conn, cfg *ssh.ServerConfig, root string) {
	defer nc.Close()
	conn, chans, reqs, err := ssh.NewServerConn(nc, cfg)
	if err != nil {
		return
	}
	defer conn.Close()
	go ssh.DiscardRequests(reqs)
	for newCh := range chans {
		if newCh.ChannelType() != "session" {
			_ = newCh.Reject(ssh.UnknownChannelType, "unsupported")
			continue
		}
		ch, chReqs, err := newCh.Accept()
		if err != nil {
			continue
		}
		go func() {
			for req := range chReqs {
				ok := req.Type == "subsystem" && len(req.Payload) > 4 &&
					string(req.Payload[4:4+binary.BigEndian.Uint32(req.Payload)]) == "sftp"
				_ = req.Reply(ok, nil)
			}
		}()
		go func() {
			defer ch.Close()
			srv, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(root))
			if err != nil {
				return
			}
			_ = srv.Serve()
		}()
	}
}

func TestSFTP(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(t.TempDir(), "data")
	host, port, hostKey := startSFTPServer(t, root, "rahasia")
	cfg := model.DestConfig{Host: host, Port: port, User: "backup", Path: "backups/toko"}
	sec := model.Secrets{"password": "rahasia"}
	opt := Options{DataDir: dataDir, Timeout: 10 * time.Second}

	res := Run(context.Background(), model.DestSFTP, cfg, sec, opt)
	if !res.OK || !res.CanWrite || !res.CanRead || !res.CanDelete || res.Error != "" {
		t.Fatalf("first run: %+v", res)
	}
	if res.Immutable || res.RepoInitialized {
		t.Fatalf("unexpected flags: %+v", res)
	}

	repo := filepath.Join(root, "backups", "toko")
	entries, err := os.ReadDir(repo)
	if err != nil || len(entries) != 0 {
		t.Fatalf("repo dir should exist and be empty: %v %v", entries, err)
	}

	khPath := filepath.Join(dataDir, "known_hosts")
	st, err := os.Stat(khPath)
	if err != nil {
		t.Fatalf("known_hosts not created: %v", err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("known_hosts mode %v", st.Mode().Perm())
	}
	kh, _ := os.ReadFile(khPath)
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	wantLine := knownhosts.Line([]string{knownhosts.Normalize(addr)}, hostKey) + "\n"
	if string(kh) != wantLine {
		t.Fatalf("known_hosts = %q; want %q", kh, wantLine)
	}

	if err := os.WriteFile(filepath.Join(repo, "config"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	res = Run(context.Background(), model.DestSFTP, cfg, sec, opt)
	if !res.OK || !res.RepoInitialized {
		t.Fatalf("second run: %+v", res)
	}
	if kh2, _ := os.ReadFile(khPath); string(kh2) != wantLine {
		t.Fatalf("known_hosts changed on second run: %q", kh2)
	}
}

func TestSFTPWrongPassword(t *testing.T) {
	host, port, _ := startSFTPServer(t, t.TempDir(), "rahasia")
	cfg := model.DestConfig{Host: host, Port: port, User: "backup", Path: "repo"}
	res := Run(context.Background(), model.DestSFTP, cfg, model.Secrets{"password": "salah"},
		Options{DataDir: t.TempDir(), Timeout: 10 * time.Second})
	if res.OK || !strings.Contains(res.Error, "Login SSH") {
		t.Fatalf("got %+v", res)
	}
}

func TestSFTPHostKeyMismatch(t *testing.T) {
	host, port, _ := startSFTPServer(t, t.TempDir(), "rahasia")
	dataDir := t.TempDir()
	other, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherKey, err := ssh.NewPublicKey(other)
	if err != nil {
		t.Fatal(err)
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	line := knownhosts.Line([]string{knownhosts.Normalize(addr)}, otherKey) + "\n"
	khPath := filepath.Join(dataDir, "known_hosts")
	if err := os.WriteFile(khPath, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := model.DestConfig{Host: host, Port: port, User: "backup", Path: "repo"}
	res := Run(context.Background(), model.DestSFTP, cfg, model.Secrets{"password": "rahasia"},
		Options{DataDir: dataDir, Timeout: 10 * time.Second})
	if res.OK || !strings.Contains(res.Error, "Kunci host SSH") || !strings.Contains(res.Error, "man-in-the-middle") {
		t.Fatalf("got %+v", res)
	}
	if kh, _ := os.ReadFile(khPath); string(kh) != line {
		t.Fatalf("known_hosts must not change on mismatch: %q", kh)
	}
}

func TestSFTPValidation(t *testing.T) {
	ok := model.DestConfig{Host: "h", User: "u", Path: "p"}
	cases := []struct {
		cfg  model.DestConfig
		sec  model.Secrets
		opt  Options
		want string
	}{
		{model.DestConfig{User: "u", Path: "p"}, model.Secrets{"password": "x"}, Options{DataDir: "/d"}, "Host SFTP"},
		{model.DestConfig{Host: "h", Path: "p"}, model.Secrets{"password": "x"}, Options{DataDir: "/d"}, "User SFTP"},
		{model.DestConfig{Host: "h", User: "u"}, model.Secrets{"password": "x"}, Options{DataDir: "/d"}, "Path"},
		{ok, nil, Options{DataDir: "/d"}, "password atau kunci privat"},
		{ok, model.Secrets{"privateKey": "garbage"}, Options{DataDir: "/d"}, "Kunci privat tidak valid"},
	}
	for _, c := range cases {
		res := Run(context.Background(), model.DestSFTP, c.cfg, c.sec, c.opt)
		if res.OK || !strings.Contains(res.Error, c.want) {
			t.Errorf("cfg %+v: got %q, want %q", c.cfg, res.Error, c.want)
		}
	}
}
