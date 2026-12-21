// Package check probes what a destination's credentials are allowed to do,
// so the panel can tell whether backups survive a compromised VM.
package check

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"syscall"
	"time"

	"backupbro/engine/internal/model"
)

// Options tunes a probe.
type Options struct {
	DataDir   string        // known_hosts lives at DataDir/known_hosts
	TmpDir    string        // temporary files (rclone config); default os.TempDir()
	RcloneBin string        // default "rclone"
	Timeout   time.Duration // overall probe timeout; default 30s if zero
}

const defaultTimeout = 30 * time.Second

// prober fills res and returns an error (with an Indonesian message) when the
// probe cannot continue. Non-fatal problems go straight into res.
type prober func(ctx context.Context, cfg model.DestConfig, sec model.Secrets, opt Options, res *model.CheckResult) error

var probers = map[string]prober{
	model.DestLocal:  probeLocal,
	model.DestS3:     probeS3,
	model.DestSFTP:   probeSFTP,
	model.DestFTP:    probeFTP,
	model.DestRest:   probeRest,
	model.DestGDrive: probeGDrive,
}

// Run probes the destination. It never panics and always returns within
// roughly opt.Timeout; failures are reported in the result's Error field.
func Run(ctx context.Context, typ string, cfg model.DestConfig, sec model.Secrets, opt Options) model.CheckResult {
	if opt.Timeout <= 0 {
		opt.Timeout = defaultTimeout
		if typ == model.DestGDrive {
			opt.Timeout = gdriveTimeout
		}
	}
	probe := probers[typ]
	if probe == nil {
		return finish(model.CheckResult{Error: "Jenis tujuan tidak dikenal"})
	}
	if sec == nil {
		sec = model.Secrets{}
	}

	ctx, cancel := context.WithTimeout(ctx, opt.Timeout)
	defer cancel()

	// The probe runs in its own goroutine so a library that ignores the
	// context (FTP data connections, for one) cannot hold Run past the timeout.
	done := make(chan model.CheckResult, 1)
	go func() {
		res := model.CheckResult{Messages: []string{}}
		defer func() {
			if r := recover(); r != nil {
				res.Error = "Pemeriksaan gagal karena kesalahan internal."
			}
			done <- res
		}()
		if err := probe(ctx, cfg, sec, opt, &res); err != nil {
			res.Error = err.Error()
		}
	}()

	select {
	case res := <-done:
		return finish(res)
	case <-ctx.Done():
		// Give the probe a moment to notice the cancellation and report
		// what it already learned.
		select {
		case res := <-done:
			return finish(res)
		case <-time.After(time.Second):
			return finish(model.CheckResult{Error: ctxErr(ctx).Error()})
		}
	}
}

func finish(res model.CheckResult) model.CheckResult {
	res.At = time.Now().UTC()
	if res.Messages == nil {
		res.Messages = []string{}
	}
	res.OK = res.CanWrite && res.CanRead && res.Error == ""
	return res
}

// fail records a non-fatal error, keeping the first one.
func fail(res *model.CheckResult, msg string) {
	if res.Error == "" {
		res.Error = msg
	}
}

func say(res *model.CheckResult, format string, args ...any) {
	res.Messages = append(res.Messages, fmt.Sprintf(format, args...))
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func testFileName() string {
	return ".backupbro-check-" + randomHex(8)
}

func testContent() []byte {
	return []byte("backupbro check " + randomHex(16) + "\n")
}

// ctxErr returns an Indonesian error if the context is finished.
func ctxErr(ctx context.Context) error {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return errors.New("Waktu pemeriksaan habis; tujuan tidak merespons.")
	case ctx.Err() != nil:
		return errors.New("Pemeriksaan dibatalkan.")
	}
	return nil
}

func connectErr(ctx context.Context, target string, err error) error {
	if e := ctxErr(ctx); e != nil {
		return e
	}
	return fmt.Errorf("Tidak bisa terhubung ke %s: %s", target, netReason(err))
}

// netReason turns common network errors into Indonesian text.
func netReason(err error) string {
	var dnsErr *net.DNSError
	var certErr *tls.CertificateVerificationError
	var unknownCA x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var netErr net.Error
	switch {
	case errors.As(err, &dnsErr):
		return fmt.Sprintf("nama host %s tidak ditemukan", dnsErr.Name)
	case errors.Is(err, syscall.ECONNREFUSED):
		return "koneksi ditolak (port tertutup atau layanan tidak berjalan)"
	case errors.As(err, &unknownCA), errors.As(err, &hostErr), errors.As(err, &certErr):
		return "sertifikat TLS tidak valid: " + err.Error()
	case errors.As(err, &netErr) && netErr.Timeout():
		return "waktu koneksi habis"
	}
	return err.Error()
}

// fsReason turns common file errors into Indonesian text.
func fsReason(err error) string {
	switch {
	case errors.Is(err, fs.ErrPermission):
		return "izin ditolak"
	case errors.Is(err, fs.ErrNotExist):
		return "tidak ditemukan"
	}
	return err.Error()
}
