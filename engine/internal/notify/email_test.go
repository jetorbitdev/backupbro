package notify

import (
	"bufio"
	"context"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/mail"
	"strconv"
	"strings"
	"testing"
	"time"

	"backupbro/engine/internal/model"
)

type smtpSession struct {
	cmds []string
	data string
}

// fakeSMTP accepts one connection and records the dialogue. ext lists the
// EHLO extensions to advertise.
func fakeSMTP(t *testing.T, ext ...string) (port int, done <-chan smtpSession) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	ch := make(chan smtpSession, 1)

	go func() {
		var s smtpSession
		defer func() { ch <- s }()
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		r := bufio.NewReader(conn)
		reply := func(line string) { io.WriteString(conn, line+"\r\n") }

		reply("220 localhost ESMTP fake")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			s.cmds = append(s.cmds, line)
			verb := strings.ToUpper(strings.SplitN(line, " ", 2)[0])
			switch verb {
			case "EHLO", "HELO":
				all := append([]string{"localhost"}, ext...)
				for i, e := range all {
					sep := "-"
					if i == len(all)-1 {
						sep = " "
					}
					reply("250" + sep + e)
				}
			case "MAIL", "RCPT", "RSET", "NOOP":
				reply("250 OK")
			case "DATA":
				reply("354 go ahead")
				var b strings.Builder
				for {
					l, err := r.ReadString('\n')
					if err != nil {
						return
					}
					if l == ".\r\n" {
						break
					}
					b.WriteString(l)
				}
				s.data = b.String()
				reply("250 queued")
			case "QUIT":
				reply("221 bye")
				return
			default:
				reply("502 not implemented")
			}
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, ch
}

func TestSendEmailPlain(t *testing.T) {
	port, done := fakeSMTP(t, "8BITMIME")
	cfg := model.EmailConfig{
		SMTPHost: "127.0.0.1",
		SMTPPort: port,
		From:     "BackupBro <backup@toko.id>",
		To:       "a@toko.id, b@toko.id",
		TLS:      "none",
	}
	subject := "Backup gagal: Situs utama — ❌"
	body := "Server: vps-toko-01\nPenyebab: kuota penuh"
	att := []Attachment{{Name: "recovery-kit.txt", ContentType: "text/plain", Data: []byte(strings.Repeat("BackupBro kit ", 20))}}

	if err := SendEmail(context.Background(), cfg, "", subject, body, att); err != nil {
		t.Fatal(err)
	}
	s := <-done

	var rcpts []string
	for _, c := range s.cmds {
		if strings.HasPrefix(c, "MAIL FROM:") && c != "MAIL FROM:<backup@toko.id> BODY=8BITMIME" && c != "MAIL FROM:<backup@toko.id>" {
			t.Errorf("unexpected MAIL command %q", c)
		}
		if strings.HasPrefix(c, "RCPT TO:") {
			rcpts = append(rcpts, c)
		}
		if strings.HasPrefix(c, "AUTH") {
			t.Errorf("unexpected AUTH without credentials")
		}
	}
	if len(rcpts) != 2 {
		t.Errorf("rcpts = %v", rcpts)
	}

	encSubject := mime.QEncoding.Encode("utf-8", subject)
	if !strings.Contains(s.data, "Subject: "+encSubject+"\r\n") {
		t.Errorf("encoded subject missing; data:\n%s", s.data)
	}

	msg, err := mail.ReadMessage(strings.NewReader(s.data))
	if err != nil {
		t.Fatal(err)
	}
	dec := new(mime.WordDecoder)
	if got, _ := dec.DecodeHeader(msg.Header.Get("Subject")); got != subject {
		t.Errorf("decoded subject = %q", got)
	}
	for _, h := range []string{"Date", "Message-Id", "From", "To"} {
		if msg.Header.Get(h) == "" {
			t.Errorf("missing header %s", h)
		}
	}
	mt, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/mixed" || params["boundary"] == "" {
		t.Fatalf("content-type = %q", msg.Header.Get("Content-Type"))
	}
	if !strings.Contains(s.data, "--"+params["boundary"]+"\r\n") || !strings.Contains(s.data, "--"+params["boundary"]+"--") {
		t.Error("attachment boundary missing")
	}

	mr := multipart.NewReader(msg.Body, params["boundary"])
	text, err := mr.NextPart() // decodes quoted-printable transparently
	if err != nil {
		t.Fatal(err)
	}
	tb, _ := io.ReadAll(text)
	if got := strings.ReplaceAll(string(tb), "\r\n", "\n"); got != body+"\n" {
		t.Errorf("body = %q", got)
	}
	part, err := mr.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	if part.FileName() != "recovery-kit.txt" {
		t.Errorf("filename = %q", part.FileName())
	}
	raw, _ := io.ReadAll(part)
	for _, l := range strings.Split(strings.TrimRight(string(raw), "\r\n"), "\r\n") {
		if len(l) > 76 {
			t.Errorf("base64 line longer than 76: %d", len(l))
		}
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(string(raw), "\r\n", ""))
	if err != nil || string(decoded) != string(att[0].Data) {
		t.Errorf("attachment mismatch: %v", err)
	}
}

func TestSendEmailRequiresSTARTTLS(t *testing.T) {
	port, _ := fakeSMTP(t, "8BITMIME")
	cfg := model.EmailConfig{SMTPHost: "127.0.0.1", SMTPPort: port, From: "a@b.id", To: "c@d.id", TLS: "starttls"}
	err := SendEmail(context.Background(), cfg, "", "s", "b", nil)
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("err = %v", err)
	}
}

func TestSendEmailRefusesPlaintextAuthToRemote(t *testing.T) {
	cfg := model.EmailConfig{SMTPHost: "smtp.example.com", SMTPPort: 25, SMTPUser: "u", From: "a@b.id", To: "c@d.id", TLS: "none"}
	err := SendEmail(context.Background(), cfg, "pw", "s", "b", nil)
	if err == nil || !strings.Contains(err.Error(), "localhost") {
		t.Fatalf("err = %v", err)
	}
}

func TestSendEmailValidation(t *testing.T) {
	base := model.EmailConfig{SMTPHost: "127.0.0.1", SMTPPort: 1, From: "a@b.id", To: "c@d.id", TLS: "none"}
	cases := map[string]func(*model.EmailConfig){
		"Server SMTP belum diisi":           func(c *model.EmailConfig) { c.SMTPHost = "" },
		"Alamat email tujuan tidak valid":   func(c *model.EmailConfig) { c.To = "bukan email" },
		"Alamat pengirim email tidak valid": func(c *model.EmailConfig) { c.From = "@@" },
		"Mode keamanan SMTP tidak dikenal":  func(c *model.EmailConfig) { c.TLS = "ssl3" },
	}
	for want, mut := range cases {
		cfg := base
		mut(&cfg)
		if err := SendEmail(context.Background(), cfg, "", "s", "b", nil); err == nil || err.Error() != want {
			t.Errorf("got %v, want %q", err, want)
		}
	}
}

func TestSendEmailConnectionRefused(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	cfg := model.EmailConfig{SMTPHost: "127.0.0.1", SMTPPort: port, From: "a@b.id", To: "c@d.id", TLS: "none"}
	err := SendEmail(context.Background(), cfg, "", "s", "b", nil)
	if err == nil || !strings.Contains(err.Error(), "127.0.0.1:"+strconv.Itoa(port)) {
		t.Fatalf("err = %v", err)
	}
}
