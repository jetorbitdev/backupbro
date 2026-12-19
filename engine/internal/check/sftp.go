package check

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"backupbro/engine/internal/model"
)

func probeSFTP(ctx context.Context, cfg model.DestConfig, sec model.Secrets, opt Options, res *model.CheckResult) error {
	host := strings.TrimSpace(cfg.Host)
	switch {
	case host == "":
		return errors.New("Host SFTP wajib diisi.")
	case strings.TrimSpace(cfg.User) == "":
		return errors.New("User SFTP wajib diisi.")
	case strings.TrimSpace(cfg.Path) == "":
		return errors.New("Path di server SFTP wajib diisi.")
	case opt.DataDir == "":
		return errors.New("Folder data engine belum diatur, known_hosts tidak bisa disimpan.")
	}
	auth, err := sshAuth(sec)
	if err != nil {
		return err
	}
	port := cfg.Port
	if port == 0 {
		port = 22
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))

	knownHostsPath := filepath.Join(opt.DataDir, "known_hosts")
	hostKeyCallback, algos, err := tofu(knownHostsPath, addr)
	if err != nil {
		return err
	}
	client, err := dialSSH(ctx, addr, &ssh.ClientConfig{
		User:              cfg.User,
		Auth:              auth,
		HostKeyCallback:   hostKeyCallback,
		HostKeyAlgorithms: algos,
		Timeout:           opt.Timeout,
	}, knownHostsPath)
	if err != nil {
		return err
	}
	defer client.Close()

	sc, err := sftp.NewClient(client)
	if err != nil {
		return fmt.Errorf("Server %s tidak menyediakan SFTP: %v", addr, err)
	}
	defer sc.Close()

	dir := cfg.Path
	if err := sc.MkdirAll(dir); err != nil {
		return sftpErr(ctx, fmt.Sprintf("Folder %s di server tidak bisa dibuat", dir), err)
	}

	name := path.Join(dir, testFileName())
	content := testContent()
	if err := writeSFTPFile(sc, name, content); err != nil {
		return sftpErr(ctx, fmt.Sprintf("Tidak bisa menulis ke folder %s di server", dir), err)
	}
	res.CanWrite = true

	got, err := readSFTPFile(sc, name)
	switch {
	case err != nil:
		if e := ctxErr(ctx); e != nil {
			return e
		}
		fail(res, "File uji tidak bisa dibaca: "+fsReason(err))
	case !bytes.Equal(got, content):
		fail(res, "Isi file uji yang dibaca berbeda dari yang ditulis.")
	default:
		res.CanRead = true
	}

	if err := sc.Remove(name); err == nil {
		res.CanDelete = true
	} else if e := ctxErr(ctx); e != nil {
		return e
	}

	if _, err := sc.Stat(path.Join(dir, "config")); err == nil {
		res.RepoInitialized = true
	}

	res.Immutable = !res.CanDelete
	if res.CanDelete {
		say(res, "Akun SFTP ini bisa menghapus file. Tujuan ini tidak tahan ransomware: penyerang yang menguasai VM bisa menghapus backup.")
	} else {
		say(res, "Akun SFTP ini tidak bisa menghapus file. Bagus.")
		say(res, "File uji kecil tertinggal di %s karena tidak bisa dihapus. Ini aman.", name)
	}
	return nil
}

// sshAuth builds auth methods; the private key is tried before the password.
func sshAuth(sec model.Secrets) ([]ssh.AuthMethod, error) {
	var methods []ssh.AuthMethod
	if key := sec["privateKey"]; strings.TrimSpace(key) != "" {
		signer, err := ssh.ParsePrivateKey([]byte(key))
		var missing *ssh.PassphraseMissingError
		switch {
		case errors.As(err, &missing):
			return nil, errors.New("Kunci privat dilindungi passphrase. Gunakan kunci tanpa passphrase.")
		case err != nil:
			return nil, fmt.Errorf("Kunci privat tidak valid: %v", err)
		}
		methods = append(methods, ssh.PublicKeys(signer))
	}
	if pw := sec["password"]; pw != "" {
		methods = append(methods,
			ssh.Password(pw),
			// Many servers only enable keyboard-interactive for passwords.
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = pw
				}
				return answers, nil
			}))
	}
	if len(methods) == 0 {
		return nil, errors.New("Isi password atau kunci privat untuk SFTP.")
	}
	return methods, nil
}

func dialSSH(ctx context.Context, addr string, cfg *ssh.ClientConfig, knownHostsPath string) (*ssh.Client, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, connectErr(ctx, addr, err)
	}
	// Closing the connection is the only way to abort pending SSH/SFTP calls.
	context.AfterFunc(ctx, func() { conn.Close() })

	c, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		conn.Close()
		var ue *userError
		switch {
		case errors.As(err, &ue):
			return nil, ue
		case ctxErr(ctx) != nil:
			return nil, ctxErr(ctx)
		case strings.Contains(err.Error(), "unable to authenticate"):
			return nil, fmt.Errorf("Login SSH ke %s ditolak. Periksa user dan password atau kunci privat.", addr)
		case strings.Contains(err.Error(), "no common algorithm for host key"):
			// We only offer the key types on file; a server without any of
			// them has replaced its host keys.
			return nil, hostKeyChanged(addr, knownHostsPath)
		}
		return nil, fmt.Errorf("Koneksi SSH ke %s gagal: %s", addr, netReason(err))
	}
	return ssh.NewClient(c, chans, reqs), nil
}

func writeSFTPFile(sc *sftp.Client, name string, content []byte) error {
	f, err := sc.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return err
	}
	_, err = f.Write(content)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func readSFTPFile(sc *sftp.Client, name string) ([]byte, error) {
	f, err := sc.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 1<<20))
}

func sftpErr(ctx context.Context, what string, err error) error {
	if e := ctxErr(ctx); e != nil {
		return e
	}
	return fmt.Errorf("%s: %s", what, fsReason(err))
}
