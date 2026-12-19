package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"backupbro/engine/internal/model"
)

const (
	smtpDialTimeout = 20 * time.Second
	smtpIOTimeout   = 60 * time.Second
)

// Attachment is a file attached to an email.
type Attachment struct {
	Name, ContentType string
	Data              []byte
}

// SendEmail sends one email via SMTP using cfg (smtpHost, smtpPort, smtpUser,
// from, to, tls = "starttls"|"tls"|"none") and password.
func SendEmail(ctx context.Context, cfg model.EmailConfig, password, subject, body string, attachments []Attachment) error {
	host := strings.TrimSpace(cfg.SMTPHost)
	if host == "" {
		return errors.New("Server SMTP belum diisi")
	}
	port := cfg.SMTPPort
	if port == 0 {
		port = 587
	}
	mode := strings.ToLower(strings.TrimSpace(cfg.TLS))
	if mode == "" {
		mode = "starttls"
	}
	if mode != "starttls" && mode != "tls" && mode != "none" {
		return errors.New("Mode keamanan SMTP tidak dikenal")
	}

	fromRaw := strings.TrimSpace(cfg.From)
	if fromRaw == "" {
		fromRaw = strings.TrimSpace(cfg.SMTPUser)
	}
	if fromRaw == "" {
		return errors.New("Alamat pengirim email belum diisi")
	}
	from, err := mail.ParseAddress(fromRaw)
	if err != nil {
		return errors.New("Alamat pengirim email tidak valid")
	}
	to, err := parseRecipients(cfg.To)
	if err != nil {
		return err
	}

	user := strings.TrimSpace(cfg.SMTPUser)
	wantAuth := user != "" && password != ""
	// net/smtp refuses to send credentials over an unencrypted connection
	// unless the server is local; fail early with a clear message instead.
	if wantAuth && mode == "none" && !isLocalhost(host) {
		return errors.New("Login SMTP tanpa enkripsi hanya diizinkan ke localhost; pilih STARTTLS atau TLS")
	}

	msg, err := buildMessage(from, to, subject, body, attachments, time.Now())
	if err != nil {
		return err
	}

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	dialer := net.Dialer{Timeout: smtpDialTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return smtpNetError(addr, err)
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	deadline := time.Now().Add(smtpIOTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)

	tlsCfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if mode == "tls" {
		tc := tls.Client(conn, tlsCfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			conn.Close()
			return fmt.Errorf("Gagal membuka koneksi TLS ke server SMTP (port %d): %v", port, err)
		}
		conn = tc
	}

	c, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return smtpStageError(ctx, "Server SMTP tidak merespons dengan benar", err)
	}
	defer c.Close()

	if mode == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("Server SMTP tidak mendukung STARTTLS; pilih mode TLS atau tanpa enkripsi")
		}
		if err := c.StartTLS(tlsCfg); err != nil {
			return smtpStageError(ctx, "STARTTLS gagal", err)
		}
	}

	if wantAuth {
		ok, mechs := c.Extension("AUTH")
		if !ok {
			return errors.New("Server SMTP tidak menyediakan login; kosongkan user SMTP atau periksa mode keamanan")
		}
		auth := pickAuth(mechs, user, password, host)
		if auth == nil {
			return errors.New("Metode login server SMTP tidak didukung")
		}
		if err := c.Auth(auth); err != nil {
			var te *textproto.Error
			if errors.As(err, &te) && te.Code == 535 {
				return errors.New("Login SMTP gagal: periksa user dan password")
			}
			return smtpStageError(ctx, "Login SMTP gagal", err)
		}
	}

	if err := c.Mail(from.Address); err != nil {
		return smtpStageError(ctx, "Server SMTP menolak alamat pengirim", err)
	}
	for _, r := range to {
		if err := c.Rcpt(r.Address); err != nil {
			return smtpStageError(ctx, "Server SMTP menolak alamat tujuan "+r.Address, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return smtpStageError(ctx, "Server SMTP menolak pesan", err)
	}
	if _, err := w.Write(msg); err != nil {
		return smtpStageError(ctx, "Gagal mengirim isi email", err)
	}
	if err := w.Close(); err != nil {
		return smtpStageError(ctx, "Server SMTP menolak pesan", err)
	}
	_ = c.Quit()
	return nil
}

func parseRecipients(raw string) ([]*mail.Address, error) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, ";", ","))
	if raw == "" {
		return nil, errors.New("Alamat email tujuan belum diisi")
	}
	list, err := mail.ParseAddressList(raw)
	if err != nil || len(list) == 0 {
		return nil, errors.New("Alamat email tujuan tidak valid")
	}
	return list, nil
}

func isLocalhost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func pickAuth(mechs, user, password, host string) smtp.Auth {
	has := map[string]bool{}
	for _, m := range strings.Fields(strings.ToUpper(mechs)) {
		has[m] = true
	}
	switch {
	case has["PLAIN"]:
		return smtp.PlainAuth("", user, password, host)
	case has["LOGIN"]:
		return &loginAuth{user: user, password: password}
	case has["CRAM-MD5"]:
		return smtp.CRAMMD5Auth(user, password)
	}
	return nil
}

// loginAuth implements AUTH LOGIN, which net/smtp lacks but some providers
// (older Exchange / Office 365 setups) still require. The unencrypted-host
// check is done by SendEmail before connecting.
type loginAuth struct{ user, password string }

func (a *loginAuth) Start(*smtp.ServerInfo) (string, []byte, error) { return "LOGIN", nil, nil }

func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	prompt := strings.ToLower(string(fromServer))
	switch {
	case strings.Contains(prompt, "user"):
		return []byte(a.user), nil
	case strings.Contains(prompt, "pass"):
		return []byte(a.password), nil
	}
	return nil, errors.New("unexpected AUTH LOGIN prompt")
}

func smtpNetError(addr string, err error) error {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("Waktu habis saat menghubungi server SMTP %s", addr)
	}
	if errors.Is(err, context.Canceled) {
		return errors.New("Pengiriman email dibatalkan")
	}
	return fmt.Errorf("Tidak dapat terhubung ke server SMTP %s", addr)
}

func smtpStageError(ctx context.Context, what string, err error) error {
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return errors.New("Pengiriman email dibatalkan")
		}
		return errors.New("Waktu habis saat mengirim email")
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return errors.New("Waktu habis saat mengirim email")
	}
	var te *textproto.Error
	if errors.As(err, &te) {
		return fmt.Errorf("%s: %d %s", what, te.Code, te.Msg)
	}
	return fmt.Errorf("%s: %v", what, err)
}

// buildMessage renders a complete RFC 5322 message with CRLF line endings.
func buildMessage(from *mail.Address, to []*mail.Address, subject, body string, attachments []Attachment, now time.Time) ([]byte, error) {
	var buf bytes.Buffer
	toList := make([]string, len(to))
	for i, a := range to {
		toList[i] = a.String()
	}
	subject = strings.Join(strings.Fields(subject), " ")

	header := func(k, v string) { fmt.Fprintf(&buf, "%s: %s\r\n", k, v) }
	header("From", from.String())
	header("To", strings.Join(toList, ", "))
	header("Subject", mime.QEncoding.Encode("utf-8", subject))
	header("Date", now.Format(time.RFC1123Z))
	header("Message-ID", messageID(from.Address))
	header("MIME-Version", "1.0")
	header("X-Mailer", "BackupBro")

	if len(attachments) == 0 {
		header("Content-Type", "text/plain; charset=utf-8")
		header("Content-Transfer-Encoding", "quoted-printable")
		buf.WriteString("\r\n")
		if err := writeQP(&buf, body); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}

	mw := multipart.NewWriter(&buf)
	header("Content-Type", mime.FormatMediaType("multipart/mixed", map[string]string{"boundary": mw.Boundary()}))
	buf.WriteString("\r\n")

	pw, err := mw.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {"text/plain; charset=utf-8"},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	if err != nil {
		return nil, err
	}
	var text bytes.Buffer
	if err := writeQP(&text, body); err != nil {
		return nil, err
	}
	if _, err := pw.Write(text.Bytes()); err != nil {
		return nil, err
	}

	for _, a := range attachments {
		name := a.Name
		if name == "" {
			name = "lampiran"
		}
		ct := mime.FormatMediaType(a.ContentType, map[string]string{"name": name})
		if ct == "" {
			ct = mime.FormatMediaType("application/octet-stream", map[string]string{"name": name})
		}
		aw, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {ct},
			"Content-Disposition":       {mime.FormatMediaType("attachment", map[string]string{"filename": name})},
			"Content-Transfer-Encoding": {"base64"},
		})
		if err != nil {
			return nil, err
		}
		if _, err := aw.Write(wrapBase64(a.Data)); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeQP(buf *bytes.Buffer, body string) error {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	qw := quotedprintable.NewWriter(buf)
	if _, err := qw.Write([]byte(body)); err != nil {
		return err
	}
	return qw.Close()
}

func wrapBase64(data []byte) []byte {
	enc := base64.StdEncoding.EncodeToString(data)
	var out bytes.Buffer
	out.Grow(len(enc) + len(enc)/76*2 + 2)
	for len(enc) > 76 {
		out.WriteString(enc[:76])
		out.WriteString("\r\n")
		enc = enc[76:]
	}
	out.WriteString(enc)
	out.WriteString("\r\n")
	return out.Bytes()
}

func messageID(fromAddr string) string {
	domain := "backupbro.local"
	if i := strings.LastIndexByte(fromAddr, '@'); i >= 0 && i < len(fromAddr)-1 {
		domain = fromAddr[i+1:]
	}
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "<" + hex.EncodeToString(b) + "." + strconv.FormatInt(time.Now().UnixNano(), 36) + "@" + domain + ">"
}
