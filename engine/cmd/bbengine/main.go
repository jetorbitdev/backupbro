// Command bbengine is the BackupBro engine: scheduler, restic runner and the
// HTTP API the panel talks to over a unix socket. It also supervises the
// panel process inside the container.
package main

import (
	"backupbro/engine/internal/tlscert"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata"

	"backupbro/engine/internal/api"
	"backupbro/engine/internal/engine"
	"backupbro/engine/internal/logbuf"
	"backupbro/engine/internal/supervisor"
)

var version = "dev"

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	switch cmd {
	case "serve":
		os.Exit(serve())
	case "healthcheck":
		os.Exit(healthcheck())
	case "version", "--version", "-v":
		fmt.Println(version)
	case "tls-fingerprint":
		fp := tlscert.Fingerprint(filepath.Join(dataDir(), "tls", "cert.pem"))
		if fp == "" {
			os.Exit(1)
		}
		fmt.Println(fp)
	default:
		fmt.Fprintf(os.Stderr, "pemakaian: bbengine [serve|healthcheck|version|tls-fingerprint]\n")
		os.Exit(2)
	}
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func dataDir() string { return env("BB_DATA", "/data") }

func socketPath() string { return filepath.Join(dataDir(), "run", "engine.sock") }

func serve() int {
	ring := logbuf.NewRing(2000)
	level := slog.LevelInfo
	if os.Getenv("BB_LOG_LEVEL") == "debug" {
		level = slog.LevelDebug
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(io.MultiWriter(os.Stderr, ring), &slog.HandlerOptions{Level: level})))

	data := dataDir()
	e, err := engine.New(engine.Config{
		DataDir:          data,
		HostRoot:         env("BB_HOST_ROOT", "/host"),
		HostnameOverride: os.Getenv("BB_HOSTNAME"),
		TZ:               os.Getenv("TZ"),
		ResticBin:        env("RESTIC_BIN", "restic"),
		RcloneBin:        env("RCLONE_BIN", "rclone"),
		Version:          version,
	})
	if err != nil {
		slog.Error("engine gagal dimulai", "err", err)
		return 1
	}
	e.Ring = ring
	token, err := loadOrCreateToken(filepath.Join(data, "engine.token"))
	if err != nil {
		slog.Error("token engine", "err", err)
		return 1
	}
	e.Start()

	handler := api.New(e, token)
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}

	errc := make(chan error, 2)
	ln, err := listenUnix(socketPath())
	switch {
	case err == nil:
		go func() { errc <- srv.Serve(ln) }()
		slog.Info("engine siap", "version", version, "socket", socketPath())
	case os.Getenv("BB_ENGINE_ADDR") != "":
		// Long paths (macOS limits socket paths to 104 bytes) break the
		// socket in development; TCP is enough there.
		slog.Warn("socket tidak bisa dibuka, hanya memakai TCP", "path", socketPath(), "err", err)
	default:
		slog.Error("gagal membuka socket", "path", socketPath(), "err", err)
		return 1
	}

	if addr := os.Getenv("BB_ENGINE_ADDR"); addr != "" {
		tln, err := net.Listen("tcp", addr)
		if err != nil {
			slog.Error("gagal membuka BB_ENGINE_ADDR", "addr", addr, "err", err)
			return 1
		}
		go func() { errc <- srv.Serve(tln) }()
		slog.Info("engine juga mendengarkan TCP (mode pengembangan)", "addr", addr)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	var panelWG sync.WaitGroup
	if bin := os.Getenv("BB_PANEL_BIN"); bin != "" {
		penv := append(os.Environ(), "BB_DATA="+data, "BB_ENGINE_SOCKET="+socketPath())
		if strings.EqualFold(os.Getenv("BB_TLS"), "self-signed") {
			cert, key, err := tlscert.Ensure(filepath.Join(data, "tls"), strings.Split(os.Getenv("BB_TLS_HOSTS"), ","))
			if err != nil {
				slog.Error("gagal membuat sertifikat self-signed", "err", err)
				return 1
			}
			slog.Info("panel memakai HTTPS self-signed", "sidik_jari_sha256", tlscert.Fingerprint(cert))
			penv = append(penv, "BB_TLS_CERT="+cert, "BB_TLS_KEY="+key)
		}
		panelWG.Add(1)
		go func() {
			defer panelWG.Done()
			supervisor.Run(ctx, bin, penv)
		}()
	}

	code := 0
	select {
	case <-ctx.Done():
		slog.Info("menerima sinyal berhenti")
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server HTTP berhenti", "err", err)
			code = 1
		}
		stop()
	}
	panelWG.Wait()
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutCtx)
	if err := e.Close(); err != nil {
		slog.Warn("menutup engine", "err", err)
	}
	os.Remove(socketPath())
	slog.Info("engine berhenti")
	return code
}

// listenUnix removes a stale socket (one nobody answers on) and listens.
func listenUnix(path string) (net.Listener, error) {
	if _, err := os.Stat(path); err == nil {
		if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
			c.Close()
			return nil, fmt.Errorf("engine lain sudah berjalan di %s", path)
		}
		os.Remove(path)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o660); err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

func loadOrCreateToken(path string) (string, error) {
	if b, err := os.ReadFile(path); err == nil {
		if t := strings.TrimSpace(string(b)); t != "" {
			return t, nil
		}
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	t := hex.EncodeToString(buf)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(t+"\n"), 0o600); err != nil {
		return "", err
	}
	return t, os.Rename(tmp, path)
}

func healthcheck() int {
	b, err := os.ReadFile(filepath.Join(dataDir(), "engine.token"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "token engine tidak terbaca:", err)
		return 1
	}
	client := &http.Client{
		Timeout: 4 * time.Second,
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath())
		}},
	}
	req, _ := http.NewRequest(http.MethodGet, "http://engine/v1/health", nil)
	req.Header.Set("X-Engine-Token", strings.TrimSpace(string(b)))
	resp, err := client.Do(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, "engine tidak menjawab:", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "engine menjawab status", resp.StatusCode)
		return 1
	}
	return 0
}
