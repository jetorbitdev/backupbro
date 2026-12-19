// Package supervisor keeps the panel process running next to the engine.
package supervisor

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// Run starts bin and restarts it with exponential backoff until ctx is
// cancelled, then sends SIGTERM and waits up to 10s before killing it.
func Run(ctx context.Context, bin string, env []string) {
	backoff := time.Second
	for {
		started := time.Now()
		cmd := exec.Command(bin)
		cmd.Env = env
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Start(); err != nil {
			slog.Error("panel gagal dijalankan", "bin", bin, "err", err)
		} else {
			slog.Info("panel berjalan", "pid", cmd.Process.Pid)
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			select {
			case err := <-done:
				slog.Warn("panel berhenti", "err", err)
			case <-ctx.Done():
				_ = cmd.Process.Signal(syscall.SIGTERM)
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					_ = cmd.Process.Kill()
					<-done
				}
				slog.Info("panel dihentikan")
				return
			}
		}
		if time.Since(started) > time.Minute {
			backoff = time.Second
		}
		slog.Info("menjalankan ulang panel", "dalam", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}
