package engine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"backupbro/engine/internal/model"
	"backupbro/engine/internal/restore"
)

const defaultRestic = "/private/tmp/claude-501/-Volumes-Vibe-NVMe-D3V-backupBro/badba59b-a334-467a-89cd-72056e8b6517/scratchpad/bin/restic"

func resticBin(t *testing.T) string {
	t.Helper()
	bin := os.Getenv("RESTIC_BIN")
	if bin == "" {
		bin = defaultRestic
	}
	if _, err := exec.LookPath(bin); err != nil {
		t.Skipf("restic tidak tersedia (%s); set RESTIC_BIN", bin)
	}
	return bin
}

func newTestEngine(t *testing.T, hostRoot string) *Engine {
	t.Helper()
	e, err := New(Config{
		DataDir: t.TempDir(), HostRoot: hostRoot, TZ: "Asia/Jakarta",
		ResticBin: resticBin(t), RcloneBin: "rclone", Version: "test",
		HostnameOverride: "vps-uji", ConfigDebounce: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	e.Start()
	t.Cleanup(func() { e.Close() })
	return e
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func apiCode(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func localDest(t *testing.T, e *Engine, name, path, password string) DestinationView {
	t.Helper()
	d, err := e.CreateDestination(context.Background(), DestinationInput{
		Name: name, Type: model.DestLocal, Config: model.DestConfig{Path: path},
		Secrets: model.Secrets{"repoPassword": password},
	})
	if err != nil {
		t.Fatalf("membuat tujuan %s: %v", name, err)
	}
	return d
}

func waitTask(t *testing.T, e *Engine, id string) model.Task {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		task, err := e.Task(id)
		if err != nil {
			t.Fatal(err)
		}
		if task.Status != model.TaskRunning {
			return task
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("task %s tidak selesai", id)
	return model.Task{}
}

func runJob(t *testing.T, e *Engine, jobID string) model.Run {
	t.Helper()
	id, err := e.RunJob(jobID, "manual")
	if err != nil {
		t.Fatal(err)
	}
	e.WaitIdle()
	run, err := e.Run(id)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func TestLocalDestinationCreateAndCheck(t *testing.T) {
	e := newTestEngine(t, t.TempDir())
	repo := filepath.Join(t.TempDir(), "repo")
	d := localDest(t, e, "Disk lokal", repo, "")
	if !d.RepoPasswordSet || len(d.SecretsSet) != 0 {
		t.Fatalf("secretsSet/repoPasswordSet salah: %+v", d)
	}
	if d.Repository != repo {
		t.Fatalf("repository = %q", d.Repository)
	}
	c := d.Check
	if c == nil || !c.OK || !c.CanWrite || !c.CanRead || !c.CanDelete || c.Immutable || !c.RepoInitialized {
		t.Fatalf("hasil cek tidak sesuai: %+v", c)
	}
	if _, err := os.Stat(filepath.Join(repo, "config")); err != nil {
		t.Fatal("restic init tidak membuat repository")
	}
	// Existing repository with a wrong password is refused.
	_, err := e.CreateDestination(context.Background(), DestinationInput{
		Name: "Salah", Type: model.DestLocal, Config: model.DestConfig{Path: repo},
		Secrets: model.Secrets{"repoPassword": "bukan-password"},
	})
	if apiCode(err) != "wrong_repo_password" {
		t.Fatalf("butuh wrong_repo_password, dapat %v", err)
	}
	// Re-check through the API path.
	d2, err := e.CheckDestination(context.Background(), d.ID)
	if err != nil || d2.Check == nil || !d2.Check.OK || d2.Stats == nil {
		t.Fatalf("cek ulang gagal: %v %+v", err, d2)
	}
	res, err := e.TestDestination(context.Background(), DestinationInput{Type: model.DestLocal, Config: model.DestConfig{Path: repo}})
	if err != nil || !res.RepoInitialized {
		t.Fatalf("uji tujuan: %v %+v", err, res)
	}
}

func makeSQLite(t *testing.T, file string) {
	t.Helper()
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 tidak tersedia")
	}
	os.MkdirAll(filepath.Dir(file), 0o755)
	out, err := exec.Command("sqlite3", file, "CREATE TABLE produk(nama TEXT); INSERT INTO produk VALUES('kopi'),('teh');").CombinedOutput()
	if err != nil {
		t.Fatalf("sqlite3: %v %s", err, out)
	}
}

func sqliteQuery(t *testing.T, file, q string) string {
	t.Helper()
	out, err := exec.Command("sqlite3", file, q).CombinedOutput()
	if err != nil {
		t.Fatalf("sqlite3 %s: %v %s", file, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestBackupRestoreCopyRecoverFlow(t *testing.T) {
	ctx := context.Background()
	host := t.TempDir()
	write(t, filepath.Join(host, "var/www/toko/index.php"), "<?php echo 'toko';")
	write(t, filepath.Join(host, "var/www/toko/wp-content/uploads/logo.png"), "PNGDATA")
	write(t, filepath.Join(host, "var/www/toko/debug.log"), "abaikan")
	makeSQLite(t, filepath.Join(host, "var/lib/app/app.db"))

	e := newTestEngine(t, host)
	repoDir := t.TempDir()
	d1 := localDest(t, e, "Utama", filepath.Join(repoDir, "utama"), "")
	d2 := localDest(t, e, "Salinan", filepath.Join(repoDir, "salinan"), "")

	job, err := e.CreateJob(JobInput{Job: model.Job{
		Name: "Website & database", Template: "wordpress",
		Schedule:  model.Schedule{Cron: "0 2 * * *"},
		Retention: model.Retention{KeepLast: 2},
		Sources: model.Sources{
			Paths:     []string{"/var/www/toko"},
			Excludes:  []string{"*.log"},
			Databases: []model.Database{{Name: "app", Type: "sqlite", Path: "/var/lib/app/app.db"}},
		},
		DestinationID: d1.ID, CopyDestinationIDs: []string{d2.ID},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if job.Schedule.Label != "Setiap hari, 02:00" || job.Retention.Label != "2 backup terakhir" || !job.Enabled || job.Next == nil {
		t.Fatalf("job view: %+v", job)
	}

	run := runJob(t, e, job.ID)
	if run.Status != model.RunSuccess {
		t.Fatalf("run %s: %s\n%s", run.Status, run.Error, *run.Log)
	}
	if len(run.Snapshots) != 2 || run.Snapshots[0].Kind != "files" || run.Snapshots[1].Label != "app (SQLite)" {
		t.Fatalf("snapshots: %+v", run.Snapshots)
	}
	if len(run.Copies) != 1 || run.Copies[0].Status != model.RunSuccess {
		t.Fatalf("copies: %+v\n%s", run.Copies, *run.Log)
	}
	if run.BytesAdded == 0 || run.FilesNew == 0 {
		t.Fatalf("statistik run kosong: %+v", run)
	}

	// Restore points grouped by run.
	pts, err := e.JobPoints(ctx, job.ID, 50, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if pts.Total != 1 || len(pts.Points[0].Items) != 2 {
		t.Fatalf("points: %+v", pts)
	}
	p := pts.Points[0]
	if p.RunID != run.ID || p.Note != "Backup manual" || p.Trigger != "manual" {
		t.Fatalf("point: %+v", p)
	}
	dbItem, fileItem := p.Items[0], p.Items[1]
	if dbItem.Kind != "db" || dbItem.DBType != "sqlite" || dbItem.DBName != "app" || dbItem.Path != "/db/sqlite/app.sql" {
		t.Fatalf("item db: %+v", dbItem)
	}
	if fileItem.Kind != "files" || len(fileItem.Paths) != 1 || fileItem.Paths[0] != "/var/www/toko" {
		t.Fatalf("item file: %+v", fileItem)
	}

	// ls maps the HOST_ROOT prefix away.
	top, err := e.Ls(ctx, d1.ID, fileItem.SnapshotID, "")
	if err != nil {
		t.Fatal(err)
	}
	entries := top["entries"].([]Entry)
	if len(entries) != 1 || entries[0].Path != "/var/www/toko" || entries[0].Type != "dir" {
		t.Fatalf("ls atas: %+v", entries)
	}
	ls, err := e.Ls(ctx, d1.ID, fileItem.SnapshotID, "/var/www/toko")
	if err != nil {
		t.Fatal(err)
	}
	entries = ls["entries"].([]Entry)
	var names []string
	for _, en := range entries {
		names = append(names, en.Name+":"+en.Path)
	}
	if strings.Join(names, ",") != "wp-content:/var/www/toko/wp-content,index.php:/var/www/toko/index.php" {
		t.Fatalf("ls: %v", names)
	}
	found, err := e.Find(ctx, d1.ID, fileItem.SnapshotID, "LOGO")
	if err != nil {
		t.Fatal(err)
	}
	if fe := found["entries"].([]Entry); len(fe) != 1 || fe[0].Path != "/var/www/toko/wp-content/uploads/logo.png" {
		t.Fatalf("find: %+v", fe)
	}

	// Restore files and database to a new location.
	taskID, err := e.Restore(restore.Request{
		DestinationID: d1.ID, Target: "new", NewPath: "/root/pulihkan-uji",
		Items: []restore.Item{
			{SnapshotID: fileItem.SnapshotID, Kind: "files", Paths: []string{"/var/www/toko/wp-content"}},
			{SnapshotID: dbItem.SnapshotID, Kind: "db", DBName: "app"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if task := waitTask(t, e, taskID); task.Status != model.TaskSuccess {
		t.Fatalf("restore baru gagal: %s\n%s", task.Error, task.Log)
	}
	if got := read(t, filepath.Join(host, "root/pulihkan-uji/var/www/toko/wp-content/uploads/logo.png")); got != "PNGDATA" {
		t.Fatalf("isi file pulih: %q", got)
	}
	if _, err := os.Stat(filepath.Join(host, "root/pulihkan-uji/var/www/toko/index.php")); err == nil {
		t.Fatal("file di luar include ikut dipulihkan")
	}
	if got := sqliteQuery(t, filepath.Join(host, "root/pulihkan-uji/app.db"), "SELECT group_concat(nama) FROM produk"); got != "kopi,teh" {
		t.Fatalf("database pulih: %q", got)
	}

	// Restore to the original location overwrites the changed file.
	write(t, filepath.Join(host, "var/www/toko/index.php"), "RUSAK")
	taskID, err = e.Restore(restore.Request{
		DestinationID: d1.ID, Target: "original",
		Items: []restore.Item{{SnapshotID: fileItem.SnapshotID, Kind: "files", Paths: []string{"/var/www/toko/index.php"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if task := waitTask(t, e, taskID); task.Status != model.TaskSuccess {
		t.Fatalf("restore asli gagal: %s\n%s", task.Error, task.Log)
	}
	if got := read(t, filepath.Join(host, "var/www/toko/index.php")); got != "<?php echo 'toko';" {
		t.Fatalf("file asli tidak pulih: %q", got)
	}

	// Two more runs; keepLast 2 leaves two restore points on both repos.
	runJob(t, e, job.ID)
	if r := runJob(t, e, job.ID); r.Status != model.RunSuccess {
		t.Fatalf("run ketiga: %s %s", r.Status, r.Error)
	}
	pts, err = e.JobPoints(ctx, job.ID, 50, time.Time{})
	if err != nil || pts.Total != 2 {
		last, _ := e.store.ListRuns(job.ID, 1)
		full, _ := e.Run(last[0].ID)
		t.Fatalf("setelah forget: total=%d err=%v\n%s", pts.Total, err, *full.Log)
	}
	copySnaps, err := e.snapshots(ctx, d2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(e.groupPoints(copySnaps, job.ID)); n != 2 {
		t.Fatalf("salinan punya %d restore point, harap 2", n)
	}
	cfgSnaps := 0
	for _, s := range copySnaps {
		if s.Tag("bb-kind") == "config" {
			cfgSnaps++
		}
	}
	if cfgSnaps == 0 {
		t.Fatal("snapshot konfigurasi tidak ikut disalin")
	}

	// Verify + restore test feed the "0 error" rule.
	vid, err := e.VerifyDestination(d1.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.WaitIdle()
	if task := waitTask(t, e, vid); task.Status != model.TaskSuccess {
		t.Fatalf("verifikasi gagal: %s\n%s", task.Error, task.Log)
	}
	rid, err := e.RestoreTest(d1.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.WaitIdle()
	if task := waitTask(t, e, rid); task.Status != model.TaskSuccess {
		t.Fatalf("uji restore gagal: %s\n%s", task.Error, task.Log)
	}
	pts, _ = e.JobPoints(ctx, job.ID, 50, time.Time{})
	if pts.Points[0].Note != "Uji restore lolos" {
		t.Fatalf("catatan uji restore: %+v", pts.Points[0])
	}
	ov, err := e.Overview(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rule := ov["rule32110"].(Rule32110)
	got := map[string]bool{}
	for _, it := range rule.Items {
		got[it.Key] = it.OK
	}
	if !got["copies"] || got["media"] || got["offsite"] || got["immutable"] || !got["errors"] || rule.Score != 2 {
		t.Fatalf("3-2-1-1-0: %+v", rule)
	}
	if ov["protection"].(map[string]any)["state"] != "ok" {
		t.Fatalf("protection: %+v", ov["protection"])
	}

	// Recovery: kit text → parse → open → import on a fresh engine.
	kitView, err := e.RecoveryKit(d1.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(kitView.Text, "Password backup: "+kitView.RepoPassword) || kitView.Filename != "backupbro-recovery-kit-vps-uji.txt" {
		t.Fatalf("kit: %+v", kitView)
	}
	parsed, err := e.RecoverParse(RecoverInput{Text: kitView.Text})
	if err != nil || parsed["type"] != "local" || len(parsed["needsSecrets"].([]string)) != 0 {
		t.Fatalf("parse: %v %+v", err, parsed)
	}
	opened, err := e.RecoverOpen(ctx, RecoverInput{Text: kitView.Text})
	if err != nil {
		t.Fatal(err)
	}
	jobs := opened["jobs"].([]map[string]any)
	if opened["configFound"] != true || len(jobs) != 1 || jobs[0]["points"] != 2 || opened["points"] != 2 {
		t.Fatalf("open: %+v", opened)
	}

	fresh := newTestEngine(t, t.TempDir())
	imported, err := fresh.RecoverImport(ctx, RecoverInput{Text: kitView.Text})
	if err != nil {
		t.Fatal(err)
	}
	if imported["destinationId"] != d1.ID || len(imported["jobIds"].([]string)) != 1 {
		t.Fatalf("import: %+v", imported)
	}
	ij, err := fresh.Job(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ij.Enabled || ij.DestinationID != d1.ID || len(ij.CopyDestinationIDs) != 1 {
		t.Fatalf("job hasil import: %+v", ij)
	}
	if fp, err := fresh.JobPoints(ctx, job.ID, 50, time.Time{}); err != nil || fp.Total != 2 {
		t.Fatalf("points di VM baru: %v %+v", err, fp)
	}
	if fd, _ := fresh.store.GetDestination(d2.ID); fd.Secrets["repoPassword"] == "" {
		t.Fatal("tujuan salinan tidak ikut diimpor dengan password")
	}
}

func TestPartialRunWhenPathMissing(t *testing.T) {
	host := t.TempDir()
	write(t, filepath.Join(host, "etc/app.conf"), "a=1")
	e := newTestEngine(t, host)
	d := localDest(t, e, "Lokal", filepath.Join(t.TempDir(), "repo"), "")
	job, err := e.CreateJob(JobInput{Job: model.Job{Name: "Konfigurasi", Template: "config", DestinationID: d.ID,
		Sources: model.Sources{Paths: []string{"/etc", "/tidak/ada"}}}})
	if err != nil {
		t.Fatal(err)
	}
	run := runJob(t, e, job.ID)
	if run.Status != model.RunPartial || !strings.Contains(run.Error, "/tidak/ada") {
		t.Fatalf("harap partial: %s %s", run.Status, run.Error)
	}
	if _, err := e.RunJob("tidak-ada", "manual"); apiCode(err) != "not_found" {
		t.Fatalf("job tidak ada: %v", err)
	}
}

// A failed retention keeps the run successful but must not stay silent.
func TestRetentionFailureWarns(t *testing.T) {
	real, err := exec.LookPath(resticBin(t))
	if err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(t.TempDir(), "restic")
	script := "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = forget ]; then echo 'Fatal: storage menolak' >&2; exit 1; fi\ndone\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RESTIC_BIN", wrapper)

	host := t.TempDir()
	write(t, filepath.Join(host, "etc/app.conf"), "a=1")
	e := newTestEngine(t, host)
	d := localDest(t, e, "Lokal", filepath.Join(t.TempDir(), "repo"), "")
	job, err := e.CreateJob(JobInput{Job: model.Job{Name: "Konfigurasi", Template: "config", DestinationID: d.ID,
		Enabled: true, Retention: model.Retention{KeepLast: 1}, Sources: model.Sources{Paths: []string{"/etc"}}}})
	if err != nil {
		t.Fatal(err)
	}
	run := runJob(t, e, job.ID)
	if run.Status != model.RunSuccess || run.Error != "" || len(run.Warnings) != 1 ||
		!strings.Contains(run.Warnings[0], "Retention gagal di Lokal") || !strings.Contains(run.Warnings[0], "storage menolak") {
		t.Fatalf("harap sukses dengan peringatan: %s %q %q", run.Status, run.Error, run.Warnings)
	}
	if j, err := e.Job(job.ID); err != nil || j.Last == nil || len(j.Last.Warnings) != 1 {
		t.Fatalf("job.last tanpa peringatan: %v %+v", err, j.Last)
	}
	ov, err := e.Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if p := ov["protection"].(map[string]any); p["state"] != "warning" || p["title"] != "Retention tidak berjalan" {
		t.Fatalf("protection: %+v", p)
	}
}
