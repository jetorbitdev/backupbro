// Package runner executes one backup run: hooks, file/database/remote
// snapshots, the BackupBro config snapshot, retention and copies.
package runner

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"backupbro/engine/internal/dump"
	"backupbro/engine/internal/model"
	"backupbro/engine/internal/restic"
)

// ConfigPath is where the BackupBro configuration lives inside its snapshot.
const ConfigPath = "/backupbro/config.json"

// ConfigRetention keeps a short history of config snapshots.
var ConfigRetention = model.Retention{KeepLast: 10, KeepDaily: 14}

// Deps are the services a run needs.
type Deps struct {
	Restic   *restic.Client
	HostRoot string
	DataDir  string
	TmpDir   string
	Hostname string
	// ConfigJSON returns the full configuration export (with secrets).
	ConfigJSON func() ([]byte, error)
	// ShouldPrune reports whether a prune is due for a destination; Pruned
	// records that one happened.
	ShouldPrune func(destID string) bool
	Pruned      func(destID string)
}

// Input is one run to execute.
type Input struct {
	Run     *model.Run
	Job     model.Job
	Secrets model.JobSecrets
	Primary model.Destination
	Copies  []model.Destination
}

type execution struct {
	d       Deps
	in      Input
	log     io.Writer
	fails   []string
	snapIDs []string
}

func (e *execution) logf(format string, args ...any) {
	fmt.Fprintf(e.log, "[%s] %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
}

// warn records a problem that does not make the backup itself incomplete.
func (e *execution) warn(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	e.in.Run.Warnings = append(e.in.Run.Warnings, msg)
	e.logf("PERINGATAN: %s", msg)
}

func (e *execution) fail(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	e.fails = append(e.fails, msg)
	e.logf("GAGAL: %s", msg)
}

// MapHostPath prefixes a host path with HOST_ROOT.
func MapHostPath(hostRoot, p string) string {
	if hostRoot == "" || hostRoot == "/" {
		return p
	}
	return filepath.Join(hostRoot, p)
}

func rootOrSlash(root string) string {
	if root == "" {
		return "/"
	}
	return root
}

// SnapshotRoot is the HOST_ROOT a files snapshot was taken under: its bb-root
// tag, or fallback for snapshots made before the tag existed.
func SnapshotRoot(s restic.Snapshot, fallback string) string {
	if r := s.Tag("bb-root"); r != "" {
		return r
	}
	return fallback
}

// Tags returns the restic tags for a snapshot of a run.
func Tags(jobID, runID, kind, trigger string) []string {
	return []string{"bb", "bb-job:" + jobID, "bb-run:" + runID, "bb-kind:" + kind, "bb-trigger:" + trigger}
}

// Execute runs the pipeline and fills in.Run (status, stats, snapshots,
// copies, error). It never returns early without setting a final status.
func Execute(ctx context.Context, d Deps, in Input, log io.Writer) {
	e := &execution{d: d, in: in, log: log}
	run := in.Run
	start := time.Now().UTC()
	run.StartedAt = &start
	run.Status = model.RunRunning
	run.Snapshots = []model.RunSnapshot{}
	run.Copies = []model.RunCopy{}
	run.Warnings = []string{}

	defer func() {
		end := time.Now().UTC()
		run.FinishedAt = &end
		run.DurationMs = end.Sub(start).Milliseconds()
		e.logf("Selesai dengan status %s dalam %s", run.Status, end.Sub(start).Round(time.Second))
	}()

	e.logf("Mulai backup %q (run %s, pemicu %s)", in.Job.Name, run.ID, run.Trigger)

	if h := in.Job.Hooks.Before; strings.TrimSpace(h) != "" {
		e.logf("Menjalankan langkah sebelum backup")
		if err := e.hook(ctx, h, ""); err != nil {
			run.Status = model.RunFailed
			run.Error = "Langkah sebelum backup gagal: " + err.Error()
			e.logf("%s", run.Error)
			return
		}
	}

	repo, err := d.Restic.Open(ctx, in.Primary, false)
	if err == nil {
		defer repo.Close()
		err = d.Restic.CatConfig(ctx, repo)
	}
	if err != nil {
		run.Status = model.RunFailed
		run.Error = fmt.Sprintf("Tidak bisa membuka repository di %s: %v", in.Primary.Name, err)
		e.logf("%s", run.Error)
		e.afterHook(ctx, model.RunFailed)
		return
	}

	e.backupFiles(ctx, repo)
	e.backupDatabases(ctx, repo)
	e.backupRemote(ctx, repo)

	switch {
	case len(run.Snapshots) == 0 && len(e.fails) == 0:
		run.Status = model.RunFailed
		e.fails = append(e.fails, "Jadwal ini belum punya sumber data untuk dibackup")
	case len(run.Snapshots) == 0:
		run.Status = model.RunFailed
	case len(e.fails) > 0:
		run.Status = model.RunPartial
	default:
		run.Status = model.RunSuccess
	}
	e.afterHook(ctx, run.Status)

	if cfgID := e.configSnapshot(ctx, repo); cfgID != "" {
		e.snapIDs = append(e.snapIDs, cfgID)
	}
	if len(run.Snapshots) > 0 {
		e.retention(ctx, in.Primary, repo)
		e.copies(ctx, repo)
	}
	if len(e.fails) > 0 {
		if run.Status == model.RunSuccess {
			run.Status = model.RunPartial
		}
		run.Error = strings.Join(e.fails, "; ")
	}
}

func (e *execution) hook(ctx context.Context, script, status string) error {
	cmd := exec.CommandContext(ctx, "sh", "-c", script)
	cmd.Env = append(os.Environ(),
		"BB_JOB_ID="+e.in.Job.ID, "BB_JOB_NAME="+e.in.Job.Name, "BB_RUN_ID="+e.in.Run.ID,
		"BB_HOST_ROOT="+e.d.HostRoot, "BB_STATUS="+status)
	cmd.Stdout, cmd.Stderr = e.log, e.log
	cmd.WaitDelay = 10 * time.Second
	return cmd.Run()
}

func (e *execution) afterHook(ctx context.Context, status string) {
	h := e.in.Job.Hooks.After
	if strings.TrimSpace(h) == "" {
		return
	}
	e.logf("Menjalankan langkah setelah backup")
	if err := e.hook(ctx, h, status); err != nil {
		e.fail("Langkah setelah backup gagal: %v", err)
	}
}

func (e *execution) record(kind, label string, sum *restic.Summary) {
	if sum == nil || sum.SnapshotID == "" {
		return
	}
	id := sum.SnapshotID
	short := id
	if len(short) > 8 {
		short = short[:8]
	}
	run := e.in.Run
	run.Snapshots = append(run.Snapshots, model.RunSnapshot{ID: short, Kind: kind, Label: label})
	run.BytesAdded += sum.DataAdded
	run.FilesNew += sum.FilesNew
	run.FilesChanged += sum.FilesChanged
	e.snapIDs = append(e.snapIDs, id)
	e.logf("Snapshot %s (%s) tersimpan, data baru %d byte", short, label, sum.DataAdded)
}

func (e *execution) backup(ctx context.Context, repo *restic.Repo, kind, label string, o restic.BackupOptions) {
	o.Host = e.d.Hostname
	o.Tags = Tags(e.in.Job.ID, e.in.Run.ID, kind, e.in.Run.Trigger)
	if kind == "files" {
		// The container mount point can differ on the VM that restores this
		// snapshot, so remember the one used here.
		o.Tags = append(o.Tags, "bb-root:"+rootOrSlash(e.d.HostRoot))
	}
	sum, err := e.d.Restic.Backup(ctx, repo, o, e.log)
	switch {
	case err == nil:
		e.record(kind, label, sum)
	case restic.Code(err) == restic.ExitIncomplete && sum != nil:
		e.record(kind, label, sum)
		e.fail("%s: sebagian file tidak terbaca (%v)", label, err)
	default:
		e.fail("%s: %v", label, err)
	}
}

func (e *execution) backupFiles(ctx context.Context, repo *restic.Repo) {
	src := e.in.Job.Sources
	if len(src.Paths) == 0 {
		return
	}
	var paths, excludes []string
	for _, p := range src.Paths {
		mapped := MapHostPath(e.d.HostRoot, p)
		if _, err := os.Lstat(mapped); err != nil {
			e.fail("Folder %s tidak ditemukan di host", p)
			continue
		}
		paths = append(paths, mapped)
	}
	for _, x := range src.Excludes {
		if strings.HasPrefix(x, "/") {
			x = MapHostPath(e.d.HostRoot, x)
		}
		excludes = append(excludes, x)
	}
	if len(paths) == 0 {
		return
	}
	e.logf("Membackup folder: %s", strings.Join(src.Paths, ", "))
	e.backup(ctx, repo, "files", "File", restic.BackupOptions{Paths: paths, Excludes: excludes})
}

// DBTarget builds a dump target for a job database, writing the SSH key (if
// any) to a temp file. The returned cleanup removes it.
func DBTarget(d Deps, db model.Database, sec model.JobSecrets) (dump.Target, func(), error) {
	t := dump.Target{
		Type: db.Type, Host: db.Host, Port: db.Port, User: db.User, Path: db.Path,
		Password: sec.Databases[db.Name]["password"], HostRoot: d.HostRoot, DataDir: d.DataDir,
	}
	cleanup := func() {}
	if db.SSH != nil && db.SSH.Host != "" {
		key := sec.DatabaseSSH[db.Name]["privateKey"]
		if key == "" {
			return t, cleanup, fmt.Errorf("koneksi SSH untuk database %s butuh private key", db.Name)
		}
		kf, err := restic.WriteKeyFile(d.TmpDir, key)
		if err != nil {
			return t, cleanup, err
		}
		t.SSH = &dump.SSH{Host: db.SSH.Host, Port: db.SSH.Port, User: db.SSH.User, KeyFile: kf}
		cleanup = func() { os.Remove(kf) }
	}
	return t, cleanup, nil
}

// ListDatabases runs the list script for t.
func ListDatabases(ctx context.Context, t dump.Target) ([]string, error) {
	script, err := dump.ListScript(t)
	if err != nil {
		return nil, err
	}
	argv := dump.Command(t, script)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdin = strings.NewReader(t.SecretLine() + "\n")
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
			msg = msg[i+1:]
		}
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("%s", msg)
	}
	names := []string{}
	for _, l := range strings.Split(out.String(), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			names = append(names, l)
		}
	}
	return names, nil
}

func (e *execution) backupDatabases(ctx context.Context, repo *restic.Repo) {
	for _, db := range e.in.Job.Sources.Databases {
		label := db.Name + " (" + dump.TypeLabel(db.Type) + ")"
		t, cleanup, err := DBTarget(e.d, db, e.in.Secrets)
		if err != nil {
			e.fail("%s: %v", label, err)
			continue
		}
		type item struct{ db, name string }
		var items []item
		switch {
		case db.Type == "sqlite":
			items = []item{{"", db.Name}}
		case db.Database == "*" && db.Type == "mongo":
			items = []item{{"*", dump.AllMongo}}
		case db.Database == "*":
			names, err := ListDatabases(ctx, t)
			if err != nil {
				e.fail("%s: gagal membaca daftar database: %v", label, err)
				cleanup()
				continue
			}
			for _, n := range names {
				if !dump.SystemDatabase(db.Type, n) {
					items = append(items, item{n, n})
				}
			}
			if len(items) == 0 {
				e.logf("%s: tidak ada database untuk dibackup", label)
			}
		default:
			name := db.Database
			if name == "" {
				name = db.Name
			}
			items = []item{{name, name}}
		}
		for _, it := range items {
			script, err := dump.DumpScript(t, it.db)
			if err != nil {
				e.fail("%s: %v", label, err)
				continue
			}
			l := it.name + " (" + dump.TypeLabel(db.Type) + ")"
			if it.name == dump.AllMongo {
				l = "Semua database (MongoDB)"
			}
			e.logf("Dump database %s", l)
			e.backup(ctx, repo, "db", l, restic.BackupOptions{
				StdinCommand:  dump.Piped(t, script),
				StdinFilename: dump.SnapshotPath(db.Type, it.name),
				Env:           []string{"BB_SECRET=" + t.SecretLine()},
			})
		}
		cleanup()
	}
}

// RemotePath is the snapshot path of a remote SSH source.
func RemotePath(name string) string {
	n := strings.NewReplacer("/", "_", " ", "_").Replace(name)
	return path.Join("/remote", n, n+".tar")
}

func (e *execution) backupRemote(ctx context.Context, repo *restic.Repo) {
	for _, rs := range e.in.Job.Sources.Remote {
		label := rs.Name + " (SSH)"
		key := e.in.Secrets.Remote[rs.Name]["privateKey"]
		if key == "" {
			e.fail("%s: butuh private key SSH (login dengan password belum didukung)", label)
			continue
		}
		if len(rs.Paths) == 0 {
			e.fail("%s: belum ada folder yang dipilih", label)
			continue
		}
		kf, err := restic.WriteKeyFile(e.d.TmpDir, key)
		if err != nil {
			e.fail("%s: %v", label, err)
			continue
		}
		var rel []string
		for _, p := range rs.Paths {
			rel = append(rel, dump.Q(strings.TrimPrefix(path.Clean("/"+p), "/")))
		}
		script := "tar -C / -cf - -- " + strings.Join(rel, " ")
		t := dump.Target{SSH: &dump.SSH{Host: rs.Host, Port: rs.Port, User: rs.User, KeyFile: kf}, DataDir: e.d.DataDir}
		e.logf("Menarik folder %s dari %s", strings.Join(rs.Paths, ", "), rs.Host)
		e.backup(ctx, repo, "remote", label, restic.BackupOptions{
			StdinCommand:  dump.Command(t, script),
			StdinFilename: RemotePath(rs.Name),
		})
		os.Remove(kf)
	}
}

func (e *execution) configSnapshot(ctx context.Context, repo *restic.Repo) string {
	if e.d.ConfigJSON == nil {
		return ""
	}
	id, err := WriteConfigSnapshot(ctx, e.d, repo, e.in.Run.ID, e.log)
	if err != nil {
		e.logf("Peringatan: gagal menyimpan konfigurasi BackupBro: %v", err)
		return ""
	}
	return id
}

// WriteConfigSnapshot stores the configuration export as a snapshot tagged
// bb-kind:config and returns its id.
func WriteConfigSnapshot(ctx context.Context, d Deps, repo *restic.Repo, runID string, log io.Writer) (string, error) {
	data, err := d.ConfigJSON()
	if err != nil {
		return "", err
	}
	tags := []string{"bb", "bb-kind:config"}
	if runID != "" {
		tags = append(tags, "bb-run:"+runID)
	}
	sum, err := d.Restic.Backup(ctx, repo, restic.BackupOptions{
		Host: d.Hostname, Tags: tags, StdinFilename: ConfigPath, Stdin: bytes.NewReader(data),
	}, log)
	if err != nil {
		return "", err
	}
	if sum == nil {
		return "", fmt.Errorf("restic tidak mengembalikan ringkasan")
	}
	return sum.SnapshotID, nil
}

func (e *execution) retention(ctx context.Context, dest model.Destination, repo *restic.Repo) {
	ret := e.in.Job.Retention
	if ret.Empty() {
		return
	}
	if c := dest.Check; c != nil && c.Error != "" {
		// A failed probe says nothing about delete rights, and forget would
		// leave an unremovable exclusive lock on an immutable repository.
		e.warn("Retention di %s dilewati karena cek tujuan terakhir gagal: %s. Uji ulang di halaman Tujuan backup.", dest.Name, strings.TrimRight(c.Error, "."))
		return
	} else if c != nil && (!c.CanDelete || c.AppendOnly) {
		e.logf("Retention tidak dijalankan di %s karena VM ini tidak bisa menghapus di sana (tahan ransomware).", dest.Name)
		return
	}
	prune := e.d.ShouldPrune != nil && e.d.ShouldPrune(dest.ID)
	e.logf("Menjalankan retention di %s%s", dest.Name, map[bool]string{true: " (dengan prune mingguan)", false: ""}[prune])
	if err := e.d.Restic.Forget(ctx, repo, []string{"bb-job:" + e.in.Job.ID}, ret, prune, e.log); err != nil {
		e.warn("Retention gagal di %s, restore point lama belum terhapus: %v", dest.Name, err)
		return
	}
	if err := e.d.Restic.Forget(ctx, repo, []string{"bb-kind:config"}, ConfigRetention, false, e.log); err != nil {
		e.logf("Peringatan: retention snapshot konfigurasi gagal: %v", err)
	}
	if prune && e.d.Pruned != nil {
		e.d.Pruned(dest.ID)
	}
}

func (e *execution) copies(ctx context.Context, src *restic.Repo) {
	for _, dst := range e.in.Copies {
		rc := model.RunCopy{DestinationID: dst.ID, Status: model.RunSuccess}
		if err := e.copyTo(ctx, src, dst); err != nil {
			rc.Status = model.RunFailed
			rc.Error = err.Error()
			e.fail("Salinan ke %s: %v", dst.Name, err)
		}
		e.in.Run.Copies = append(e.in.Run.Copies, rc)
	}
}

func (e *execution) copyTo(ctx context.Context, src *restic.Repo, dst model.Destination) error {
	repo, err := e.d.Restic.Open(ctx, dst, true)
	if err != nil {
		return err
	}
	defer repo.Close()
	if err := e.d.Restic.CatConfig(ctx, repo); err != nil {
		if restic.Code(err) != restic.ExitNoRepo {
			return err
		}
		e.logf("Membuat repository salinan di %s", dst.Name)
		if err := e.d.Restic.InitFrom(ctx, repo, src, e.log); err != nil {
			return fmt.Errorf("gagal membuat repository: %w", err)
		}
	}
	e.logf("Menyalin %d snapshot ke %s", len(e.snapIDs), dst.Name)
	if err := e.d.Restic.Copy(ctx, repo, src, e.snapIDs, e.log); err != nil {
		return err
	}
	e.retention(ctx, dst, repo)
	return nil
}
