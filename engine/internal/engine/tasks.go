package engine

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"backupbro/engine/internal/ids"
	"backupbro/engine/internal/logbuf"
	"backupbro/engine/internal/model"
	"backupbro/engine/internal/notify"
	"backupbro/engine/internal/restic"
	"backupbro/engine/internal/restore"
	"backupbro/engine/internal/store"
)

// taskRun tracks one task and persists progress at most once per second.
type taskRun struct {
	e     *Engine
	mu    sync.Mutex
	t     model.Task
	log   *logbuf.Capped
	saved time.Time
}

func (e *Engine) newTask(kind, msg string) (*taskRun, error) {
	tr := &taskRun{e: e, log: logbuf.NewCapped(store.MaxRunLog),
		t: model.Task{ID: ids.New(), Kind: kind, Status: model.TaskRunning, StartedAt: time.Now().UTC(), Message: msg}}
	return tr, e.store.SaveTask(tr.t)
}

func (tr *taskRun) Write(p []byte) (int, error) {
	tr.log.Write(p)
	tr.mu.Lock()
	due := time.Since(tr.saved) > time.Second
	tr.mu.Unlock()
	if due {
		tr.save()
	}
	return len(p), nil
}

func (tr *taskRun) progress(frac float64, msg string) {
	tr.mu.Lock()
	tr.t.Progress, tr.t.Message = frac, msg
	tr.mu.Unlock()
	fmt.Fprintf(tr.log, "%s\n", msg)
	tr.save()
}

func (tr *taskRun) save() {
	tr.mu.Lock()
	t := tr.t
	t.Log = tr.log.String()
	tr.saved = time.Now()
	tr.mu.Unlock()
	if err := tr.e.store.SaveTask(t); err != nil {
		slog.Warn("gagal menyimpan task", "task", t.ID, "err", err)
	}
}

func (tr *taskRun) finish(err error, okMsg string) {
	now := time.Now().UTC()
	tr.mu.Lock()
	tr.t.FinishedAt = &now
	if err != nil {
		tr.t.Status, tr.t.Error, tr.t.Message = model.TaskFailed, err.Error(), "Gagal"
		fmt.Fprintf(tr.log, "GAGAL: %v\n", err)
	} else {
		tr.t.Status, tr.t.Progress, tr.t.Message = model.TaskSuccess, 1, okMsg
	}
	tr.mu.Unlock()
	tr.save()
}

// Task is GET /v1/tasks/:id.
func (e *Engine) Task(id string) (model.Task, error) {
	t, err := e.store.GetTask(id)
	if isNotFound(err) {
		return t, notFound("Task")
	}
	return t, err
}

// Tasks is GET /v1/tasks.
func (e *Engine) Tasks(limit int) ([]model.Task, error) { return e.store.ListTasks(limit) }

func (e *Engine) restoreDeps() restore.Deps {
	return restore.Deps{Restic: e.restic, HostRoot: e.cfg.HostRoot, DataDir: e.cfg.DataDir, TmpDir: filepath.Join(e.cfg.DataDir, "tmp")}
}

// Restore is POST /v1/restore. Restores run right away (not behind the backup
// queue) so a long backup never delays getting data back.
func (e *Engine) Restore(req restore.Request) (string, error) {
	if err := req.Normalize(time.Now().In(e.Location())); err != nil {
		return "", badRequest("%v", err)
	}
	d, err := e.store.GetDestination(req.DestinationID)
	if isNotFound(err) {
		return "", notFound("Tujuan")
	}
	if err != nil {
		return "", err
	}
	tr, err := e.newTask(model.TaskRestore, "Menyiapkan restore…")
	if err != nil {
		return "", err
	}
	e.background(func(ctx context.Context) {
		repo, err := e.restic.Open(ctx, d, false)
		if err != nil {
			tr.finish(err, "")
			return
		}
		defer repo.Close()
		err = restore.Run(ctx, e.restoreDeps(), repo, req, e.resolveDB, tr, tr.progress)
		tr.finish(err, "Restore selesai")
		slog.Info("restore selesai", "task", tr.t.ID, "err", err)
	})
	return tr.t.ID, nil
}

// resolveDB finds the job database a dump came from.
func (e *Engine) resolveDB(jobID, typ, name string) (model.Database, model.JobSecrets, bool) {
	rec, err := e.store.GetJob(jobID)
	if err != nil {
		return model.Database{}, model.JobSecrets{}, false
	}
	var fallback *model.Database
	for _, db := range rec.Job.Sources.Databases {
		if db.Type != typ {
			continue
		}
		if db.Database == name || (typ == "sqlite" && db.Name == name) {
			return db, rec.Secrets, true
		}
		if db.Database == "*" && fallback == nil {
			d := db
			fallback = &d
		}
	}
	if fallback != nil {
		return *fallback, rec.Secrets, true
	}
	return model.Database{}, model.JobSecrets{}, false
}

// VerifyDestination is POST /v1/destinations/:id/verify.
func (e *Engine) VerifyDestination(id string) (string, error) {
	d, err := e.store.GetDestination(id)
	if isNotFound(err) {
		return "", notFound("Tujuan")
	}
	if err != nil {
		return "", err
	}
	key := "verify:" + id
	if e.queue.Has(key) {
		return "", errf(409, "already_queued", "Verifikasi tujuan ini sedang berjalan atau di antrean.")
	}
	tr, err := e.newTask(model.TaskVerify, "Menunggu antrean…")
	if err != nil {
		return "", err
	}
	settings, _ := e.currentSettings()
	e.queue.Enqueue(key, func(ctx context.Context) {
		tr.progress(0.05, "Memeriksa repository di "+d.Name+"…")
		repo, err := e.restic.Open(ctx, d, false)
		if err == nil {
			noLock := d.Check != nil && !d.Check.CanDelete
			err = e.restic.Check(ctx, repo, settings.Verify.CheckSubsetPercent, noLock, tr)
			repo.Close()
		}
		e.recordResult("verify:"+id, err)
		tr.finish(err, "Repository utuh")
		if err != nil {
			e.notifyEvent("verify", false, "Verifikasi backup gagal: "+d.Name, fmt.Sprintf("Server: %s\nTujuan: %s\nPenyebab: %v", e.Hostname(), d.Name, err))
		}
	})
	return tr.t.ID, nil
}

// checkResult is the stored outcome of a verify or restore test.
type checkResult struct {
	At    time.Time `json:"at"`
	OK    bool      `json:"ok"`
	Error string    `json:"error"`
	RunID string    `json:"runId,omitempty"`
}

func (e *Engine) recordResult(key string, err error) {
	r := checkResult{At: time.Now().UTC(), OK: err == nil}
	if err != nil {
		r.Error = err.Error()
	}
	_ = e.store.SetKV(key, r)
}

// RestoreTest is POST /v1/destinations/:id/restore-test.
func (e *Engine) RestoreTest(id string) (string, error) {
	d, err := e.store.GetDestination(id)
	if isNotFound(err) {
		return "", notFound("Tujuan")
	}
	if err != nil {
		return "", err
	}
	key := "restoretest:" + id
	if e.queue.Has(key) {
		return "", errf(409, "already_queued", "Uji restore tujuan ini sedang berjalan atau di antrean.")
	}
	tr, err := e.newTask(model.TaskRestoreTest, "Menunggu antrean…")
	if err != nil {
		return "", err
	}
	e.queue.Enqueue(key, func(ctx context.Context) {
		runID, err := e.restoreTest(ctx, d, tr)
		r := checkResult{At: time.Now().UTC(), OK: err == nil, RunID: runID}
		if err != nil {
			r.Error = err.Error()
		} else if runID != "" {
			var runs []string
			_, _ = e.store.GetKV("restoreTestedRuns", &runs)
			runs = append(runs, runID)
			if len(runs) > 100 {
				runs = runs[len(runs)-100:]
			}
			_ = e.store.SetKV("restoreTestedRuns", runs)
		}
		_ = e.store.SetKV("restoretest:"+id, r)
		tr.finish(err, "Uji restore lolos")
		n, _, _ := e.store.GetNotifications(defaultNotifications())
		if n.Events.RestoreTest || err != nil {
			title := "Uji restore lolos: " + d.Name
			text := fmt.Sprintf("Server: %s\nTujuan: %s", e.Hostname(), d.Name)
			if err != nil {
				title = "Uji restore gagal: " + d.Name
				text += "\nPenyebab: " + err.Error()
			}
			e.notifyEvent("restore-test", err == nil, title, text)
		}
	})
	return tr.t.ID, nil
}

func (e *Engine) restoreTest(ctx context.Context, d model.Destination, tr *taskRun) (string, error) {
	e.points.invalidate(d.ID)
	snaps, err := e.snapshots(ctx, d.ID)
	if err != nil {
		return "", err
	}
	var latest *restic.Snapshot
	for i := len(snaps) - 1; i >= 0; i-- {
		if k := snaps[i].Tag("bb-kind"); k != "config" && k != "" {
			latest = &snaps[i]
			break
		}
	}
	if latest == nil {
		return "", fmt.Errorf("belum ada titik pemulihan di %s", d.Name)
	}
	tr.progress(0.1, "Memulihkan sampel dari snapshot "+latest.ShortID+"…")
	repo, err := e.restic.Open(ctx, d, false)
	if err != nil {
		return "", err
	}
	defer repo.Close()
	return latest.Tag("bb-run"), restore.Test(ctx, e.restoreDeps(), repo, *latest, tr)
}

func (e *Engine) notifyEvent(event string, ok bool, title, text string) {
	n, sec, err := e.store.GetNotifications(defaultNotifications())
	if err != nil {
		return
	}
	msg := notify.Message{Event: event, Success: ok, Title: title, Text: text}
	e.background(func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		for _, r := range notify.Send(ctx, n, sec, msg, nil, true) {
			if !r.OK {
				slog.Warn("notifikasi gagal", "channel", r.Channel, "err", r.Error)
			}
		}
	})
}
