// Package restore restores files and databases from snapshots, and runs the
// periodic restore test.
package restore

import (
	"context"
	"errors"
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
	"backupbro/engine/internal/runner"
)

// Item is one thing to restore.
type Item struct {
	SnapshotID string   `json:"snapshotId"`
	Kind       string   `json:"kind"`
	DBName     string   `json:"dbName"`
	Paths      []string `json:"paths"`
}

// Override replaces connection settings of a database at restore time.
type Override struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
}

// Request is the body of POST /v1/restore.
type Request struct {
	DestinationID     string              `json:"destinationId"`
	Items             []Item              `json:"items"`
	Target            string              `json:"target"`
	NewPath           string              `json:"newPath"`
	DBSuffix          string              `json:"dbSuffix"`
	DatabaseOverrides map[string]Override `json:"databaseOverrides"`
}

// DBResolver finds the database definition (and secrets) a dump came from.
type DBResolver func(jobID, dbType, dbName string) (model.Database, model.JobSecrets, bool)

// Deps are the services a restore needs.
type Deps struct {
	Restic   *restic.Client
	HostRoot string
	DataDir  string
	TmpDir   string
}

// Progress reports completion (0..1) and a status message.
type Progress func(frac float64, msg string)

// DefaultNewPath is the default host folder for target "new".
func DefaultNewPath(now time.Time) string {
	months := []string{"jan", "feb", "mar", "apr", "mei", "jun", "jul", "agu", "sep", "okt", "nov", "des"}
	return fmt.Sprintf("/root/pulihkan-%d%s", now.Day(), months[now.Month()-1])
}

// Normalize fills defaults and validates the request.
func (r *Request) Normalize(now time.Time) error {
	if len(r.Items) == 0 {
		return errors.New("pilih minimal satu file, folder, atau database")
	}
	switch r.Target {
	case "", "original":
		r.Target = "original"
	case "new":
	default:
		return errors.New("target harus original atau new")
	}
	if r.NewPath == "" {
		r.NewPath = DefaultNewPath(now)
	}
	if !strings.HasPrefix(r.NewPath, "/") {
		return errors.New("lokasi baru harus path absolut, misalnya /root/pulihkan")
	}
	r.NewPath = path.Clean(r.NewPath)
	if r.DBSuffix == "" {
		r.DBSuffix = "_pulih"
	}
	return nil
}

func findSnapshot(snaps []restic.Snapshot, id string) (restic.Snapshot, bool) {
	for _, s := range snaps {
		if s.ID == id || s.ShortID == id || (len(id) >= 8 && strings.HasPrefix(s.ID, id)) {
			return s, true
		}
	}
	return restic.Snapshot{}, false
}

// Run executes a restore request.
func Run(ctx context.Context, d Deps, repo *restic.Repo, req Request, resolve DBResolver, log io.Writer, progress Progress) error {
	snaps, err := d.Restic.Snapshots(ctx, repo, "bb")
	if err != nil {
		return err
	}
	var errs []string
	for i, it := range req.Items {
		frac := float64(i) / float64(len(req.Items))
		snap, ok := findSnapshot(snaps, it.SnapshotID)
		if !ok {
			errs = append(errs, fmt.Sprintf("snapshot %s tidak ditemukan", it.SnapshotID))
			continue
		}
		switch it.Kind {
		case "files":
			progress(frac, "Memulihkan file…")
			err = restoreFiles(ctx, d, repo, snap, it.Paths, req, log)
		case "db":
			err = restoreDB(ctx, d, repo, snap, req, resolve, log, func(msg string) { progress(frac, msg) })
		case "remote":
			progress(frac, "Memulihkan arsip server lain…")
			err = restoreRemote(ctx, d, repo, snap, req, log)
		default:
			err = fmt.Errorf("jenis item tidak dikenal: %s", it.Kind)
		}
		if err != nil {
			fmt.Fprintf(log, "GAGAL: %v\n", err)
			errs = append(errs, err.Error())
		}
	}
	progress(1, "Selesai")
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func underRoot(snap restic.Snapshot, hostRoot string) bool {
	if hostRoot == "" || hostRoot == "/" {
		return false
	}
	for _, p := range snap.Paths {
		if p != hostRoot && !strings.HasPrefix(p, hostRoot+"/") {
			return false
		}
	}
	return len(snap.Paths) > 0
}

func restoreFiles(ctx context.Context, d Deps, repo *restic.Repo, snap restic.Snapshot, paths []string, req Request, log io.Writer) error {
	target := runner.MapHostPath(d.HostRoot, "/")
	if req.Target == "new" {
		target = runner.MapHostPath(d.HostRoot, req.NewPath)
		if err := os.MkdirAll(target, 0o755); err != nil {
			return err
		}
	}
	ref := snap.ID
	includes := paths
	srcRoot := runner.SnapshotRoot(snap, d.HostRoot)
	if underRoot(snap, srcRoot) {
		// Restoring the root subfolder strips the prefix, so files land at
		// <target>/<original host path>.
		ref = snap.ID + ":" + srcRoot
	} else if srcRoot != "" && srcRoot != "/" {
		includes = nil
		for _, p := range paths {
			includes = append(includes, runner.MapHostPath(srcRoot, p))
		}
	}
	fmt.Fprintf(log, "Memulihkan %s dari snapshot %s ke %s\n", strings.Join(paths, ", "), snap.ShortID, target)
	if err := d.Restic.Restore(ctx, repo, ref, target, includes, false, log); err != nil {
		return err
	}
	// restic exits 0 when the includes match nothing; say so instead of
	// reporting a restore that did not happen.
	stripped := ref == snap.ID+":"+srcRoot
	for _, p := range paths {
		if !stripped {
			p = runner.MapHostPath(srcRoot, p)
		}
		if _, err := os.Lstat(filepath.Join(target, p)); err == nil {
			return nil
		}
	}
	if len(paths) > 0 {
		return fmt.Errorf("tidak ada file yang dipulihkan dari %s; periksa path yang dipilih", strings.Join(paths, ", "))
	}
	return nil
}

func restoreRemote(ctx context.Context, d Deps, repo *restic.Repo, snap restic.Snapshot, req Request, log io.Writer) error {
	if len(snap.Paths) == 0 {
		return errors.New("snapshot kosong")
	}
	dir := runner.MapHostPath(d.HostRoot, req.NewPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	file := filepath.Join(dir, path.Base(snap.Paths[0]))
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	fmt.Fprintf(log, "Arsip tar server lain disimpan di %s (ekstrak manual di server tujuan)\n", path.Join(req.NewPath, path.Base(snap.Paths[0])))
	return d.Restic.Dump(ctx, repo, snap.ID, snap.Paths[0], f)
}

func restoreDB(ctx context.Context, d Deps, repo *restic.Repo, snap restic.Snapshot, req Request, resolve DBResolver, log io.Writer, status func(string)) error {
	if len(snap.Paths) != 1 {
		return errors.New("snapshot database tidak valid")
	}
	typ, name, ok := dump.ParseSnapshotPath(snap.Paths[0])
	if !ok {
		return fmt.Errorf("path dump tidak dikenal: %s", snap.Paths[0])
	}
	db, sec, found := resolve(snap.Tag("bb-job"), typ, name)
	ov, hasOv := req.DatabaseOverrides[name]
	if !found && !hasOv {
		return fmt.Errorf("pengaturan koneksi database %s tidak ditemukan; isi databaseOverrides", name)
	}
	if !found {
		db = model.Database{Name: name, Type: typ}
	}
	t, cleanup, err := runner.DBTarget(runner.Deps{HostRoot: d.HostRoot, DataDir: d.DataDir, TmpDir: d.TmpDir}, db, sec)
	if err != nil {
		return err
	}
	defer cleanup()
	if hasOv {
		if ov.Host != "" {
			t.Host = ov.Host
		}
		if ov.Port > 0 {
			t.Port = ov.Port
		}
		if ov.User != "" {
			t.User = ov.User
		}
		if ov.Password != "" {
			t.Password = ov.Password
		}
	}
	original := req.Target == "original"
	target := name
	if typ == "sqlite" {
		target = db.Path
		if !original || target == "" {
			target = path.Join(req.NewPath, path.Base(strings.TrimSuffix(snap.Paths[0], ".sql"))+".db")
		}
	} else if !original {
		target = name + req.DBSuffix
	}
	script, err := dump.RestoreScript(t, name, target, original)
	if err != nil {
		return err
	}
	label := name + " (" + dump.TypeLabel(typ) + ")"
	status("Memulihkan " + label + "…")
	fmt.Fprintf(log, "Memulihkan database %s ke %s\n", label, target)

	pr, pw := io.Pipe()
	go func() {
		pw.CloseWithError(d.Restic.Dump(ctx, repo, snap.ID, snap.Paths[0], pw))
	}()
	argv := dump.Command(t, script)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdin = io.MultiReader(strings.NewReader(t.SecretLine()+"\n"), pr)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.WaitDelay = 10 * time.Second
	err = cmd.Run()
	pr.CloseWithError(io.ErrClosedPipe)
	if err != nil {
		return fmt.Errorf("memulihkan %s gagal: %v", label, err)
	}
	return nil
}

// TestLimit bounds how much data a restore test reads back.
const TestLimit = 64 << 20

// Test restores a sample of snap into a temp folder with --verify and removes it.
func Test(ctx context.Context, d Deps, repo *restic.Repo, snap restic.Snapshot, log io.Writer) error {
	var includes []string
	var budget int64 = TestLimit
	var firstFile string
	err := d.Restic.Ls(ctx, repo, snap.ID, "", true, func(n restic.Node) bool {
		if n.Type != "file" {
			return true
		}
		if firstFile == "" {
			firstFile = n.Path
		}
		if n.Size <= budget {
			includes = append(includes, n.Path)
			budget -= n.Size
		}
		return len(includes) < 100 && budget > 0
	})
	if err != nil {
		return err
	}
	if firstFile == "" {
		return errors.New("snapshot tidak berisi file")
	}
	if len(includes) == 0 {
		fmt.Fprintf(log, "File terlalu besar untuk dipulihkan penuh; membaca %s sampai habis untuk verifikasi\n", firstFile)
		return d.Restic.Dump(ctx, repo, snap.ID, firstFile, io.Discard)
	}
	dir, err := os.MkdirTemp(d.TmpDir, "uji-restore-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	fmt.Fprintf(log, "Uji restore %d file dari snapshot %s\n", len(includes), snap.ShortID)
	return d.Restic.Restore(ctx, repo, snap.ID, dir, includes, true, log)
}
