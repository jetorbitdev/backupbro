package check

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"path"
	"strconv"
	"strings"

	"github.com/jlaffaye/ftp"

	"backupbro/engine/internal/model"
)

func probeFTP(ctx context.Context, cfg model.DestConfig, sec model.Secrets, opt Options, res *model.CheckResult) error {
	host := strings.TrimSpace(cfg.Host)
	switch {
	case host == "":
		return errors.New("Host FTP wajib diisi.")
	case strings.TrimSpace(cfg.User) == "":
		return errors.New("User FTP wajib diisi.")
	case strings.TrimSpace(cfg.Path) == "":
		return errors.New("Path di server FTP wajib diisi.")
	}
	port := cfg.Port
	if port == 0 {
		port = 21
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))

	opts := []ftp.DialOption{ftp.DialWithContext(ctx), ftp.DialWithTimeout(opt.Timeout)}
	if cfg.TLS {
		opts = append(opts, ftp.DialWithExplicitTLS(&tls.Config{
			ServerName: host,
			MinVersion: tls.VersionTLS12,
			// Servers like vsftpd require the data connection to resume the
			// control connection's TLS session.
			ClientSessionCache: tls.NewLRUClientSessionCache(0),
		}))
	}
	c, err := ftp.Dial(addr, opts...)
	if err != nil {
		return ftpErr(ctx, addr, err)
	}
	stop := context.AfterFunc(ctx, func() { _ = c.Quit() })
	defer func() {
		if stop() {
			_ = c.Quit()
		}
	}()

	if err := c.Login(cfg.User, sec["password"]); err != nil {
		var pe *textproto.Error
		if errors.As(err, &pe) && pe.Code == ftp.StatusNotLoggedIn {
			return errors.New("Login FTP ditolak. Periksa user dan password.")
		}
		return ftpErr(ctx, addr, err)
	}

	dir := cfg.Path
	ftpMkdirAll(c, dir)

	name := path.Join(dir, testFileName())
	content := testContent()
	if err := c.Stor(name, bytes.NewReader(content)); err != nil {
		if e := ctxErr(ctx); e != nil {
			return e
		}
		return fmt.Errorf("Tidak bisa menulis ke folder %s di server FTP: %s", dir, ftpReason(err))
	}
	res.CanWrite = true

	got, err := ftpRead(c, name)
	switch {
	case err != nil:
		if e := ctxErr(ctx); e != nil {
			return e
		}
		fail(res, "File uji tidak bisa dibaca: "+ftpReason(err))
	case !bytes.Equal(got, content):
		fail(res, "Isi file uji yang dibaca berbeda dari yang ditulis.")
	default:
		res.CanRead = true
	}

	if err := c.Delete(name); err == nil {
		res.CanDelete = true
	} else if e := ctxErr(ctx); e != nil {
		return e
	}

	res.RepoInitialized = ftpExists(c, path.Join(dir, "config"))

	res.Immutable = !res.CanDelete
	if res.CanDelete {
		say(res, "Akun FTP ini bisa menghapus file. FTP tidak tahan ransomware: penyerang yang menguasai VM bisa menghapus backup.")
	} else {
		say(res, "Akun FTP ini tidak bisa menghapus file. Bagus.")
		say(res, "File uji kecil tertinggal di %s karena tidak bisa dihapus. Ini aman.", name)
	}
	if !cfg.TLS {
		say(res, "Koneksi FTP tanpa TLS: password dikirim tanpa enkripsi. Aktifkan TLS jika server mendukung.")
	}
	return nil
}

// ftpMkdirAll creates each path component; errors are ignored because most
// servers report "already exists" as a generic 550, and a real problem will
// surface when the test file is written.
func ftpMkdirAll(c *ftp.ServerConn, dir string) {
	cur := ""
	if strings.HasPrefix(dir, "/") {
		cur = "/"
	}
	for _, part := range strings.Split(dir, "/") {
		if part == "" || part == "." {
			continue
		}
		cur = path.Join(cur, part)
		_ = c.MakeDir(cur)
	}
}

func ftpRead(c *ftp.ServerConn, name string) ([]byte, error) {
	r, err := c.Retr(name)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(r, 1<<20))
	if cerr := r.Close(); err == nil {
		err = cerr
	}
	return data, err
}

func ftpExists(c *ftp.ServerConn, name string) bool {
	if _, err := c.FileSize(name); err == nil {
		return true
	}
	entries, err := c.List(name)
	return err == nil && len(entries) > 0
}

func ftpReason(err error) string {
	var pe *textproto.Error
	if errors.As(err, &pe) {
		return fmt.Sprintf("server menjawab %d %s", pe.Code, strings.TrimSpace(pe.Msg))
	}
	return netReason(err)
}

func ftpErr(ctx context.Context, addr string, err error) error {
	if e := ctxErr(ctx); e != nil {
		return e
	}
	var pe *textproto.Error
	if errors.As(err, &pe) {
		return fmt.Errorf("Server FTP %s menolak koneksi: %s", addr, ftpReason(err))
	}
	return connectErr(ctx, addr, err)
}
