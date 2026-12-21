// Package restic wraps the restic CLI. Every invocation runs with low CPU/IO
// priority, GOMAXPROCS=1 and the repository password in the environment.
package restic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"backupbro/engine/internal/model"
)

// retryLock is how long writers wait for a lock held by a concurrent
// reader (a restore or a user browsing snapshots).
const retryLock = "5m"

// Exit codes documented by restic >= 0.17.
const (
	ExitFatal       = 1
	ExitIncomplete  = 3
	ExitNoRepo      = 10
	ExitLocked      = 11
	ExitWrongPasswd = 12
)

// Client runs restic commands.
type Client struct {
	Bin       string
	RcloneBin string
	CacheDir  string
	TmpDir    string
	DataDir   string

	limitUp, limitDown atomic.Int64
	prefix             []string
}

// New returns a client and detects nice/ionice.
func New(bin, rcloneBin, cacheDir, tmpDir, dataDir string) *Client {
	c := &Client{Bin: bin, RcloneBin: rcloneBin, CacheDir: cacheDir, TmpDir: tmpDir, DataDir: dataDir}
	if p, err := exec.LookPath("ionice"); err == nil {
		c.prefix = append(c.prefix, p, "-c", "3")
	}
	if p, err := exec.LookPath("nice"); err == nil {
		c.prefix = append(c.prefix, p, "-n", "19")
	}
	return c
}

// SetLimits sets --limit-upload/--limit-download in KiB/s (0 = unlimited).
func (c *Client) SetLimits(upKiB, downKiB int) {
	c.limitUp.Store(int64(upKiB))
	c.limitDown.Store(int64(downKiB))
}

// Error is a failed restic invocation.
type Error struct {
	Code int
	Msg  string
}

func (e *Error) Error() string {
	switch e.Code {
	case ExitNoRepo:
		return "repository restic belum ada di tujuan ini"
	case ExitWrongPasswd:
		return "password repository salah"
	case ExitLocked:
		return "repository sedang dikunci proses lain, coba lagi nanti"
	}
	if e.Msg != "" {
		return e.Msg
	}
	return fmt.Sprintf("restic gagal (kode %d)", e.Code)
}

// Code returns the restic exit code of err, or -1.
func Code(err error) int {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return -1
}

var versionRe = regexp.MustCompile(`restic (\d+\.\d+\.\d+)`)

// Version returns the restic version, e.g. "0.18.1".
func (c *Client) Version(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, c.Bin, "version").Output()
	if err != nil {
		return "", err
	}
	m := versionRe.FindSubmatch(out)
	if m == nil {
		return "", fmt.Errorf("versi restic tidak dikenali: %q", out)
	}
	return string(m[1]), nil
}

// AtLeast reports whether version v >= major.minor.
func AtLeast(v string, major, minor int) bool {
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return false
	}
	ma, _ := strconv.Atoi(parts[0])
	mi, _ := strconv.Atoi(parts[1])
	return ma > major || (ma == major && mi >= minor)
}

func baseEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "RESTIC_") || strings.HasPrefix(k, "AWS_") || strings.HasPrefix(k, "RCLONE_CONFIG_") || k == "RCLONE_CONFIG" || k == "GOMAXPROCS" || k == "GOMEMLIMIT" {
			continue
		}
		env = append(env, kv)
	}
	return env
}

func (c *Client) env(r *Repo, extra []string) []string {
	env := baseEnv()
	env = append(env,
		"GOMAXPROCS=1",
		"RESTIC_CACHE_DIR="+c.CacheDir,
		"TMPDIR="+c.TmpDir,
		"RESTIC_PROGRESS_FPS=0.2",
	)
	if r != nil {
		env = append(env, "RESTIC_REPOSITORY="+r.URL, "RESTIC_PASSWORD="+r.Password)
		env = append(env, r.Env...)
	}
	return append(env, extra...)
}

func (c *Client) globalArgs(r *Repo) []string {
	var a []string
	if r != nil {
		a = append(a, r.Opts...)
	}
	if v := c.limitUp.Load(); v > 0 {
		a = append(a, "--limit-upload", strconv.FormatInt(v, 10))
	}
	if v := c.limitDown.Load(); v > 0 {
		a = append(a, "--limit-download", strconv.FormatInt(v, 10))
	}
	return a
}

// command builds an exec.Cmd for `restic <sub> <globals> <args...>`.
func (c *Client) command(ctx context.Context, r *Repo, extraEnv []string, sub string, args ...string) *exec.Cmd {
	argv := append([]string{}, c.prefix...)
	argv = append(argv, c.Bin, sub)
	argv = append(argv, c.globalArgs(r)...)
	argv = append(argv, args...)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = c.env(r, extraEnv)
	// SIGINT lets restic remove its lock before exiting.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 15 * time.Second
	return cmd
}

// tailWriter keeps the last n bytes written, for error messages.
type tailWriter struct {
	mu  sync.Mutex
	buf []byte
	n   int
	w   io.Writer
}

func (t *tailWriter) Write(p []byte) (int, error) {
	t.mu.Lock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.n {
		t.buf = t.buf[len(t.buf)-t.n:]
	}
	t.mu.Unlock()
	if t.w != nil {
		t.w.Write(p)
	}
	return len(p), nil
}

func (t *tailWriter) lastLine() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := strings.Split(strings.TrimSpace(string(t.buf)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if l != "" {
			return friendlyMessage(l)
		}
	}
	return ""
}

// friendlyMessage unwraps restic's JSON error lines and adds an Indonesian
// hint for the failures users can fix themselves.
func friendlyMessage(l string) string {
	if strings.HasPrefix(l, "{") {
		var m struct {
			Message string `json:"message"`
		}
		if json.Unmarshal([]byte(l), &m) == nil && m.Message != "" {
			l = m.Message
		}
	}
	l = strings.TrimPrefix(l, "Fatal: ")
	low := strings.ToLower(l)
	hints := []struct{ needle, hint string }{
		{"wrong password", "Password backup salah"},
		{"no credentials found", "Kredensial storage belum diisi"},
		{"access denied", "Kredensial storage ditolak (Access Denied)"},
		{"invalidaccesskeyid", "Key ID storage tidak dikenal"},
		{"signaturedoesnotmatch", "Secret key storage salah"},
		{"nosuchbucket", "Bucket tidak ditemukan"},
		{"repository does not exist", "Repository backup belum ada di alamat ini"},
		{"no such host", "Nama host tidak ditemukan"},
		{"connection refused", "Koneksi ditolak oleh server tujuan"},
		{"i/o timeout", "Server tujuan tidak menjawab (timeout)"},
		{"permission denied", "Akses ditolak"},
		{"no space left", "Disk penuh"},
		{"invalid_grant", "Token Google Drive ditolak atau sudah dicabut. Hubungkan ulang akun Google"},
		{"storagequotaexceeded", "Ruang Google Drive penuh"},
		{"userratelimitexceeded", "Google Drive membatasi permintaan (rate limit), coba lagi nanti"},
	}
	for _, h := range hints {
		if strings.Contains(low, h.needle) {
			return h.hint + ". Detail: " + l
		}
	}
	return l
}

// exec runs cmd, streaming stderr to log, and converts failures to *Error.
func runCmd(cmd *exec.Cmd, log io.Writer) error {
	tw := &tailWriter{n: 4096, w: log}
	if cmd.Stderr == nil {
		cmd.Stderr = tw
	} else {
		cmd.Stderr = io.MultiWriter(cmd.Stderr, tw)
	}
	err := cmd.Run()
	return wrapErr(err, tw.lastLine())
}

func wrapErr(err error, msg string) error {
	if err == nil {
		return nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return &Error{Code: ee.ExitCode(), Msg: msg}
	}
	if errors.Is(err, exec.ErrNotFound) {
		return &Error{Code: -1, Msg: "program restic tidak ditemukan"}
	}
	return &Error{Code: -1, Msg: err.Error()}
}

// Run executes an arbitrary restic subcommand, sending stdout and stderr to log.
func (c *Client) Run(ctx context.Context, r *Repo, log io.Writer, sub string, args ...string) error {
	cmd := c.command(ctx, r, nil, sub, args...)
	cmd.Stdout = log
	return runCmd(cmd, log)
}

// Init creates the repository.
func (c *Client) Init(ctx context.Context, r *Repo, log io.Writer) error {
	return c.Run(ctx, r, log, "init")
}

// InitFrom creates r with the chunker parameters of from, so restic copy
// between them deduplicates well.
func (c *Client) InitFrom(ctx context.Context, r, from *Repo, log io.Writer) error {
	cmd := c.command(ctx, r, fromEnv(from), "init", "--copy-chunker-params")
	cmd.Stdout = log
	return runCmd(cmd, log)
}

func fromEnv(from *Repo) []string {
	env := []string{"RESTIC_FROM_REPOSITORY=" + from.URL, "RESTIC_FROM_PASSWORD=" + from.Password}
	return append(env, from.Env...)
}

// CatConfig opens the repository; it fails with ExitNoRepo or
// ExitWrongPasswd when appropriate.
func (c *Client) CatConfig(ctx context.Context, r *Repo) error {
	cmd := c.command(ctx, r, nil, "cat", "--no-lock", "config")
	cmd.Stdout = io.Discard
	return runCmd(cmd, nil)
}

// Summary is the final message of `restic backup --json`.
type Summary struct {
	FilesNew            int64  `json:"files_new"`
	FilesChanged        int64  `json:"files_changed"`
	DataAdded           int64  `json:"data_added"`
	TotalBytesProcessed int64  `json:"total_bytes_processed"`
	SnapshotID          string `json:"snapshot_id"`
}

// BackupOptions describes one snapshot.
type BackupOptions struct {
	Paths         []string
	Excludes      []string
	Tags          []string
	Host          string
	StdinCommand  []string // with StdinFilename: --stdin-from-command
	StdinFilename string
	Stdin         io.Reader // with StdinFilename: --stdin
	Env           []string  // extra environment (visible to StdinCommand)
}

type backupMsg struct {
	MessageType string `json:"message_type"`
	Summary
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
	Item    string `json:"item"`
	Message string `json:"message"`
	Code    int    `json:"code"`
}

// Backup creates one snapshot. On exit code 3 (some files unreadable) the
// summary is returned together with an *Error.
func (c *Client) Backup(ctx context.Context, r *Repo, o BackupOptions, log io.Writer) (*Summary, error) {
	args := []string{"--json", "--retry-lock", retryLock}
	if o.Host != "" {
		args = append(args, "--host", o.Host)
	}
	if len(o.Tags) > 0 {
		args = append(args, "--tag", strings.Join(o.Tags, ","))
	}
	for _, e := range o.Excludes {
		args = append(args, "--exclude", e)
	}
	switch {
	case len(o.StdinCommand) > 0:
		args = append(args, "--stdin-filename", o.StdinFilename, "--stdin-from-command", "--")
		args = append(args, o.StdinCommand...)
	case o.Stdin != nil:
		args = append(args, "--stdin-filename", o.StdinFilename, "--stdin")
	default:
		args = append(args, "--")
		args = append(args, o.Paths...)
	}
	cmd := c.command(ctx, r, o.Env, "backup", args...)
	if o.Stdin != nil && len(o.StdinCommand) == 0 {
		cmd.Stdin = o.Stdin
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	tw := &tailWriter{n: 4096, w: log}
	cmd.Stderr = tw
	if err := cmd.Start(); err != nil {
		return nil, wrapErr(err, "")
	}
	var sum *Summary
	var lastErr string
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var m backupMsg
		if json.Unmarshal(line, &m) != nil {
			continue
		}
		switch m.MessageType {
		case "summary":
			s := m.Summary
			sum = &s
		case "error":
			if m.Error != nil {
				lastErr = m.Error.Message
				fmt.Fprintf(log, "galat: %s\n", m.Error.Message)
			}
		case "exit_error":
			lastErr = friendlyMessage(m.Message)
		}
	}
	io.Copy(io.Discard, stdout)
	werr := cmd.Wait()
	msg := lastErr
	if msg == "" {
		msg = tw.lastLine()
	}
	return sum, wrapErr(werr, msg)
}

// Snapshot is an entry of `restic snapshots --json`.
type Snapshot struct {
	ID       string    `json:"id"`
	ShortID  string    `json:"short_id"`
	Time     time.Time `json:"time"`
	Paths    []string  `json:"paths"`
	Tags     []string  `json:"tags"`
	Hostname string    `json:"hostname"`
	Summary  *struct {
		DataAdded           int64 `json:"data_added"`
		TotalBytesProcessed int64 `json:"total_bytes_processed"`
		FilesNew            int64 `json:"files_new"`
		FilesChanged        int64 `json:"files_changed"`
	} `json:"summary"`
}

// Tag returns the value of the first "<key>:<value>" tag.
func (s Snapshot) Tag(key string) string {
	for _, t := range s.Tags {
		if v, ok := strings.CutPrefix(t, key+":"); ok {
			return v
		}
	}
	return ""
}

// HasTag reports whether the snapshot carries tag t.
func (s Snapshot) HasTag(t string) bool {
	for _, x := range s.Tags {
		if x == t {
			return true
		}
	}
	return false
}

// Snapshots lists snapshots that carry all of tags.
func (c *Client) Snapshots(ctx context.Context, r *Repo, tags ...string) ([]Snapshot, error) {
	args := []string{"--json", "--no-lock"}
	if len(tags) > 0 {
		args = append(args, "--tag", strings.Join(tags, ","))
	}
	var out bytes.Buffer
	cmd := c.command(ctx, r, nil, "snapshots", args...)
	cmd.Stdout = &out
	if err := runCmd(cmd, nil); err != nil {
		return nil, err
	}
	var snaps []Snapshot
	if err := json.Unmarshal(out.Bytes(), &snaps); err != nil {
		return nil, fmt.Errorf("membaca daftar snapshot: %w", err)
	}
	return snaps, nil
}

// Node is one entry of `restic ls --json`.
type Node struct {
	Name  string    `json:"name"`
	Type  string    `json:"type"`
	Path  string    `json:"path"`
	Size  int64     `json:"size"`
	Mtime time.Time `json:"mtime"`
}

// Ls streams the nodes of a snapshot below dir (all of it when dir is
// empty). fn returning false stops the listing early.
func (c *Client) Ls(ctx context.Context, r *Repo, snapID, dir string, recursive bool, fn func(Node) bool) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	args := []string{"--json", "--no-lock"}
	if recursive {
		args = append(args, "--recursive")
	}
	args = append(args, snapID)
	if dir != "" {
		args = append(args, dir)
	}
	cmd := c.command(ctx, r, nil, "ls", args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	tw := &tailWriter{n: 2048}
	cmd.Stderr = tw
	if err := cmd.Start(); err != nil {
		return wrapErr(err, "")
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	stopped := false
	for sc.Scan() {
		var n struct {
			Node
			StructType string `json:"struct_type"`
		}
		if json.Unmarshal(sc.Bytes(), &n) != nil || n.StructType != "node" {
			continue
		}
		if !fn(n.Node) {
			stopped = true
			cancel()
			break
		}
	}
	io.Copy(io.Discard, stdout)
	err = cmd.Wait()
	if stopped {
		return nil
	}
	return wrapErr(err, tw.lastLine())
}

// Dump writes one file of a snapshot to w.
func (c *Client) Dump(ctx context.Context, r *Repo, snapID, path string, w io.Writer) error {
	cmd := c.command(ctx, r, nil, "dump", snapID, path)
	cmd.Stdout = w
	return runCmd(cmd, nil)
}

// Restore restores snapRef (may be "<id>:<subfolder>") into target.
func (c *Client) Restore(ctx context.Context, r *Repo, snapRef, target string, includes []string, verify bool, log io.Writer) error {
	args := []string{snapRef, "--target", target}
	for _, inc := range includes {
		args = append(args, "--include", inc)
	}
	if verify {
		args = append(args, "--verify")
	}
	return c.Run(ctx, r, log, "restore", args...)
}

// Forget applies a retention policy to snapshots carrying all of tags,
// grouped by host and paths so every source item keeps its own history.
func (c *Client) Forget(ctx context.Context, r *Repo, tags []string, ret model.Retention, prune bool, log io.Writer) error {
	if ret.Empty() {
		return nil
	}
	args := []string{"--retry-lock", retryLock, "--tag", strings.Join(tags, ","), "--group-by", "host,paths"}
	add := func(flag string, n int) {
		if n > 0 {
			args = append(args, flag, strconv.Itoa(n))
		}
	}
	add("--keep-last", ret.KeepLast)
	add("--keep-hourly", ret.KeepHourly)
	add("--keep-daily", ret.KeepDaily)
	add("--keep-weekly", ret.KeepWeekly)
	add("--keep-monthly", ret.KeepMonthly)
	if prune {
		args = append(args, "--prune")
	}
	return c.Run(ctx, r, log, "forget", args...)
}

// Copy copies snapshots from src into dst.
func (c *Client) Copy(ctx context.Context, dst, src *Repo, snapIDs []string, log io.Writer) error {
	cmd := c.command(ctx, dst, fromEnv(src), "copy", append([]string{"--retry-lock", retryLock}, snapIDs...)...)
	cmd.Stdout = log
	return runCmd(cmd, log)
}

// Check runs `restic check`, reading subsetPercent of the data (0 = metadata only).
// Check verifies the repository. noLock is for repositories this VM cannot
// delete from: their stale locks can never be removed, so an exclusive lock
// would wait forever. Running without one is safe there because nothing on
// this VM prunes such a repository and the job queue keeps runs serial.
func (c *Client) Check(ctx context.Context, r *Repo, subsetPercent int, noLock bool, log io.Writer) error {
	args := []string{"--retry-lock", retryLock}
	if noLock {
		args = []string{"--no-lock"}
	}
	if subsetPercent > 0 {
		args = append(args, fmt.Sprintf("--read-data-subset=%d%%", subsetPercent))
	}
	return c.Run(ctx, r, log, "check", args...)
}

// Stats returns the packed repository size and the number of snapshots.
func (c *Client) Stats(ctx context.Context, r *Repo) (int64, int, error) {
	var out bytes.Buffer
	cmd := c.command(ctx, r, nil, "stats", "--json", "--no-lock", "--mode", "raw-data")
	cmd.Stdout = &out
	if err := runCmd(cmd, nil); err != nil {
		return 0, 0, err
	}
	var s struct {
		TotalSize      int64 `json:"total_size"`
		SnapshotsCount int   `json:"snapshots_count"`
	}
	if err := json.Unmarshal(out.Bytes(), &s); err != nil {
		return 0, 0, err
	}
	return s.TotalSize, s.SnapshotsCount, nil
}
