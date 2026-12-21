// Package engine ties storage, restic, the scheduler and notifications
// together. The HTTP layer (internal/api) is a thin wrapper around it.
package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"backupbro/engine/internal/gdrive"
	"backupbro/engine/internal/hostinfo"
	"backupbro/engine/internal/logbuf"
	"backupbro/engine/internal/model"
	"backupbro/engine/internal/restic"
	"backupbro/engine/internal/runner"
	"backupbro/engine/internal/sched"
	"backupbro/engine/internal/secret"
	"backupbro/engine/internal/store"
)

// Config is the process environment relevant to the engine.
type Config struct {
	DataDir          string
	HostRoot         string
	HostnameOverride string
	TZ               string
	ResticBin        string
	RcloneBin        string
	Version          string
	// ConfigDebounce delays the config snapshot after a change (default 1m).
	ConfigDebounce time.Duration
}

// Error is an API-level error with an HTTP status and machine code.
type Error struct {
	Status int
	Code   string
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

func errf(status int, code, format string, args ...any) *Error {
	return &Error{Status: status, Code: code, Msg: fmt.Sprintf(format, args...)}
}

func notFound(what string) *Error { return errf(404, "not_found", "%s tidak ditemukan", what) }

func badRequest(format string, args ...any) *Error {
	return errf(400, "invalid_request", format, args...)
}

// Engine is the running backup engine.
type Engine struct {
	cfg    Config
	store  *store.Store
	restic *restic.Client
	queue  *runner.Queue
	sched  *sched.Scheduler
	Ring   *logbuf.Ring

	resticVersion string
	osName        string

	mu       sync.Mutex
	settings model.Settings
	loc      *time.Location

	points pointsCache
	gauth  *gdrive.Authorizer

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	cfgMu    sync.Mutex
	cfgTimer *time.Timer
}

// New opens the data directory, database and master key.
func New(cfg Config) (*Engine, error) {
	if cfg.ResticBin == "" {
		cfg.ResticBin = "restic"
	}
	if cfg.RcloneBin == "" {
		cfg.RcloneBin = "rclone"
	}
	if cfg.ConfigDebounce == 0 {
		cfg.ConfigDebounce = time.Minute
	}
	for _, d := range []string{cfg.DataDir, filepath.Join(cfg.DataDir, "run"), filepath.Join(cfg.DataDir, "cache"), filepath.Join(cfg.DataDir, "tmp")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	key, err := secret.LoadOrCreateKey(filepath.Join(cfg.DataDir, "master.key"))
	if err != nil {
		return nil, err
	}
	box, err := secret.New(key)
	if err != nil {
		return nil, err
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, "engine.db"), box)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &Engine{
		cfg:    cfg,
		store:  st,
		restic: restic.New(cfg.ResticBin, cfg.RcloneBin, filepath.Join(cfg.DataDir, "cache"), filepath.Join(cfg.DataDir, "tmp"), cfg.DataDir),
		queue:  runner.NewQueue(),
		sched:  sched.New(),
		osName: hostinfo.OS(cfg.HostRoot),
		gauth:  &gdrive.Authorizer{Bin: cfg.RcloneBin},
		ctx:    ctx,
		cancel: cancel,
	}
	e.points.entries = map[string]*pointsEntry{}
	cleanTmp(filepath.Join(cfg.DataDir, "tmp"))
	if err := st.FailUnfinished("Engine berhenti sebelum proses ini selesai."); err != nil {
		slog.Warn("gagal menandai run yang terputus", "err", err)
	}
	s, err := st.GetSettings(e.defaultSettings())
	if err != nil {
		return nil, err
	}
	if err := e.applySettings(s); err != nil {
		slog.Warn("pengaturan tidak valid, memakai bawaan", "err", err)
		_ = e.applySettings(e.defaultSettings())
	}
	return e, nil
}

// cleanTmp removes leftovers (SSH key copies, restore tests) from a crash.
func cleanTmp(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, en := range entries {
		os.RemoveAll(filepath.Join(dir, en.Name()))
	}
}

// Start checks the restic version, starts the queue and the scheduler.
func (e *Engine) Start() {
	vctx, cancel := context.WithTimeout(e.ctx, 10*time.Second)
	v, err := e.restic.Version(vctx)
	cancel()
	if err != nil {
		slog.Warn("restic tidak bisa dijalankan", "bin", e.cfg.ResticBin, "err", err)
	} else {
		e.resticVersion = v
		if !restic.AtLeast(v, 0, 17) {
			slog.Warn("restic terlalu lama: dump database butuh restic >= 0.17 (--stdin-from-command)", "version", v)
		}
		slog.Info("restic siap", "version", v)
	}
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		e.queue.Run(e.ctx)
	}()
	e.reloadSchedule()
}

// Close stops background work and closes the database.
func (e *Engine) Close() error {
	e.sched.Stop()
	e.gauth.Close()
	e.cancel()
	e.wg.Wait()
	return e.store.Close()
}

// Store exposes the underlying store (tests).
func (e *Engine) Store() *store.Store { return e.store }

// WaitIdle blocks until the job queue is empty (tests).
func (e *Engine) WaitIdle() { e.queue.WaitIdle() }

func (e *Engine) defaultSettings() model.Settings {
	tz := e.cfg.TZ
	if tz == "" {
		tz = "Asia/Jakarta"
	}
	if _, err := time.LoadLocation(tz); err != nil {
		tz = "Asia/Jakarta"
	}
	return model.Settings{
		Timezone: tz,
		Verify:   model.VerifySettings{CheckCron: "0 4 * * 0", CheckSubsetPercent: 5, RestoreTestCron: "0 5 1 * *"},
	}
}

func (e *Engine) applySettings(s model.Settings) error {
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return badRequest("zona waktu %q tidak dikenal", s.Timezone)
	}
	if s.Verify.CheckCron != "" {
		if err := sched.Validate(s.Verify.CheckCron); err != nil {
			return badRequest("%v", err)
		}
	}
	if s.Verify.RestoreTestCron != "" {
		if err := sched.Validate(s.Verify.RestoreTestCron); err != nil {
			return badRequest("%v", err)
		}
	}
	if s.Verify.CheckSubsetPercent < 0 || s.Verify.CheckSubsetPercent > 100 {
		return badRequest("persentase verifikasi harus 0–100")
	}
	if s.LimitUploadKiB < 0 || s.LimitDownloadKiB < 0 {
		return badRequest("batas kecepatan tidak boleh negatif")
	}
	e.mu.Lock()
	e.settings = s
	e.loc = loc
	e.mu.Unlock()
	e.restic.SetLimits(s.LimitUploadKiB, s.LimitDownloadKiB)
	return nil
}

func (e *Engine) currentSettings() (model.Settings, *time.Location) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.settings, e.loc
}

// Hostname is the effective host name (settings, BB_HOSTNAME, host files).
func (e *Engine) Hostname() string {
	s, _ := e.currentSettings()
	if s.Hostname != "" {
		return s.Hostname
	}
	return hostinfo.Hostname(e.cfg.HostnameOverride, e.cfg.HostRoot)
}

// Location returns the settings time zone.
func (e *Engine) Location() *time.Location {
	_, loc := e.currentSettings()
	return loc
}

// Health is GET /v1/health.
func (e *Engine) Health() map[string]any {
	return map[string]any{
		"ok": true, "version": e.cfg.Version, "resticVersion": e.resticVersion,
		"hostname": e.Hostname(), "os": e.osName,
		"time": time.Now().UTC(), "timezone": e.Location().String(),
	}
}

// Settings is GET /v1/settings.
func (e *Engine) Settings() model.Settings {
	s, _ := e.currentSettings()
	s.Hostname = e.Hostname()
	return s
}

// UpdateSettings is PUT /v1/settings.
func (e *Engine) UpdateSettings(s model.Settings) (model.Settings, error) {
	if s.Timezone == "" {
		s.Timezone = e.defaultSettings().Timezone
	}
	if s.Verify.CheckSubsetPercent == 0 {
		s.Verify.CheckSubsetPercent = 5
	}
	// Store an empty hostname when it equals the detected one, so a later
	// change of the host name is picked up automatically.
	if s.Hostname == hostinfo.Hostname(e.cfg.HostnameOverride, e.cfg.HostRoot) {
		s.Hostname = ""
	}
	if err := e.applySettings(s); err != nil {
		return model.Settings{}, err
	}
	if err := e.store.SaveSettings(s); err != nil {
		return model.Settings{}, err
	}
	e.reloadSchedule()
	e.configChanged()
	return e.Settings(), nil
}

func (e *Engine) runnerDeps() runner.Deps {
	return runner.Deps{
		Restic:   e.restic,
		HostRoot: e.cfg.HostRoot,
		DataDir:  e.cfg.DataDir,
		TmpDir:   filepath.Join(e.cfg.DataDir, "tmp"),
		Hostname: e.Hostname(),
		ConfigJSON: func() ([]byte, error) {
			return e.configExportJSON()
		},
		ShouldPrune: func(destID string) bool {
			var last time.Time
			ok, _ := e.store.GetKV("prune:"+destID, &last)
			return !ok || time.Since(last) > 7*24*time.Hour
		},
		Pruned: func(destID string) { _ = e.store.SetKV("prune:"+destID, time.Now().UTC()) },
	}
}

// background runs fn in a tracked goroutine.
func (e *Engine) background(fn func(ctx context.Context)) {
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		fn(e.ctx)
	}()
}

func isNotFound(err error) bool { return errors.Is(err, store.ErrNotFound) }
