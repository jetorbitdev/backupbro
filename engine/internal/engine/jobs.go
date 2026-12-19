package engine

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"path"
	"sort"
	"strings"
	"time"

	"backupbro/engine/internal/discover"
	"backupbro/engine/internal/dump"
	"backupbro/engine/internal/ids"
	"backupbro/engine/internal/labels"
	"backupbro/engine/internal/logbuf"
	"backupbro/engine/internal/model"
	"backupbro/engine/internal/runner"
	"backupbro/engine/internal/sched"
	"backupbro/engine/internal/store"
)

// JobInput is the body of POST/PUT /v1/jobs.
type JobInput struct {
	model.Job
	Enabled *bool             `json:"enabled"`
	Secrets *model.JobSecrets `json:"secrets"`
}

func secretKeys(s model.Secrets, prefix string) []string {
	var out []string
	for _, k := range []string{"password", "privateKey"} {
		if s[k] != "" {
			if prefix != "" {
				k = prefix + strings.ToUpper(k[:1]) + k[1:]
			}
			out = append(out, k)
		}
	}
	return out
}

func (e *Engine) jobView(r store.JobRecord, last map[string]model.Run) model.Job {
	j := r.Job
	j.Sources.Paths = nonNil(j.Sources.Paths)
	j.Sources.Excludes = nonNil(j.Sources.Excludes)
	j.CopyDestinationIDs = nonNil(j.CopyDestinationIDs)
	remote := make([]model.RemoteSource, len(j.Sources.Remote))
	for i, rs := range j.Sources.Remote {
		rs.SecretsSet = nonNil(secretKeys(r.Secrets.Remote[rs.Name], ""))
		rs.Paths = nonNil(rs.Paths)
		remote[i] = rs
	}
	j.Sources.Remote = remote
	dbs := make([]model.Database, len(j.Sources.Databases))
	for i, db := range j.Sources.Databases {
		set := secretKeys(model.Secrets{"password": r.Secrets.Databases[db.Name]["password"]}, "")
		set = append(set, secretKeys(model.Secrets{"privateKey": r.Secrets.DatabaseSSH[db.Name]["privateKey"]}, "ssh")...)
		db.SecretsSet = nonNil(set)
		dbs[i] = db
	}
	j.Sources.Databases = dbs
	if run, ok := last[j.ID]; ok && run.FinishedAt != nil {
		j.Last = &model.JobLast{RunID: run.ID, Status: run.Status, At: *run.FinishedAt, DurationMs: run.DurationMs}
	}
	if j.Enabled {
		if t, ok := e.sched.NextRun("job:" + j.ID); ok {
			t = t.UTC()
			j.Next = &t
		}
	}
	return j
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// Jobs is GET /v1/jobs.
func (e *Engine) Jobs() ([]model.Job, error) {
	recs, err := e.store.ListJobs()
	if err != nil {
		return nil, err
	}
	last, err := e.store.LastFinishedRuns()
	if err != nil {
		return nil, err
	}
	out := []model.Job{}
	for _, r := range recs {
		out = append(out, e.jobView(r, last))
	}
	return out, nil
}

// Job is GET /v1/jobs/:id.
func (e *Engine) Job(id string) (model.Job, error) {
	r, err := e.store.GetJob(id)
	if isNotFound(err) {
		return model.Job{}, notFound("Jadwal")
	}
	if err != nil {
		return model.Job{}, err
	}
	last, err := e.store.LastFinishedRuns()
	if err != nil {
		return model.Job{}, err
	}
	return e.jobView(r, last), nil
}

var dbTypes = map[string]bool{"mysql": true, "postgres": true, "mongo": true, "sqlite": true}

func (e *Engine) validateJob(j *model.Job) error {
	j.Name = strings.TrimSpace(j.Name)
	if j.Name == "" {
		return badRequest("Nama jadwal wajib diisi")
	}
	if j.Template == "" {
		j.Template = "files"
	}
	if j.Schedule.Cron = strings.TrimSpace(j.Schedule.Cron); j.Schedule.Cron == "" {
		j.Schedule.Cron = "0 2 * * *"
	}
	if err := sched.Validate(j.Schedule.Cron); err != nil {
		return badRequest("%v", err)
	}
	j.Schedule.Label = labels.Cron(j.Schedule.Cron)
	r := j.Retention
	if r.KeepLast < 0 || r.KeepHourly < 0 || r.KeepDaily < 0 || r.KeepWeekly < 0 || r.KeepMonthly < 0 {
		return badRequest("Aturan simpan tidak boleh negatif")
	}
	j.Retention.Label = labels.Retention(j.Retention)
	if _, err := e.store.GetDestination(j.DestinationID); err != nil {
		return badRequest("Tujuan utama tidak ditemukan")
	}
	var copies []string
	for _, id := range j.CopyDestinationIDs {
		if id == j.DestinationID || contains(copies, id) {
			continue
		}
		if _, err := e.store.GetDestination(id); err != nil {
			return badRequest("Tujuan salinan %s tidak ditemukan", id)
		}
		copies = append(copies, id)
	}
	j.CopyDestinationIDs = nonNil(copies)

	src := &j.Sources
	clean := func(ps []string, what string) ([]string, error) {
		out := []string{}
		for _, p := range ps {
			if p = strings.TrimSpace(p); p == "" {
				continue
			}
			if !strings.HasPrefix(p, "/") {
				return nil, badRequest("%s harus path absolut: %s", what, p)
			}
			out = append(out, path.Clean(p))
		}
		return out, nil
	}
	var err error
	if src.Paths, err = clean(src.Paths, "Folder"); err != nil {
		return err
	}
	src.Excludes = nonNil(src.Excludes)
	names := map[string]bool{}
	for i := range src.Databases {
		db := &src.Databases[i]
		db.Name = strings.TrimSpace(db.Name)
		if !dbTypes[db.Type] {
			return badRequest("Jenis database tidak dikenal: %s", db.Type)
		}
		if db.Name == "" {
			db.Name = db.Database
			if db.Type == "sqlite" {
				db.Name = strings.TrimSuffix(path.Base(db.Path), path.Ext(db.Path))
			}
		}
		if db.Name == "" || db.Name == "*" {
			db.Name = db.Type
		}
		if names[db.Name] {
			return badRequest("Nama database %q dipakai dua kali", db.Name)
		}
		names[db.Name] = true
		if db.Type == "sqlite" && !strings.HasPrefix(db.Path, "/") {
			return badRequest("Path file SQLite harus absolut")
		}
		if db.Type != "sqlite" && db.Database == "" {
			db.Database = "*"
		}
		if db.SSH != nil && db.SSH.Host == "" {
			db.SSH = nil
		}
		db.SecretsSet = nil
	}
	rnames := map[string]bool{}
	for i := range src.Remote {
		rs := &src.Remote[i]
		rs.Name = strings.TrimSpace(rs.Name)
		if rs.Name == "" {
			rs.Name = rs.Host
		}
		if rs.Host == "" || rnames[rs.Name] {
			return badRequest("Server SSH %q tidak valid atau dipakai dua kali", rs.Name)
		}
		rnames[rs.Name] = true
		if rs.Paths, err = clean(rs.Paths, "Folder server lain"); err != nil {
			return err
		}
		if rs.Port == 0 {
			rs.Port = 22
		}
		rs.SecretsSet = nil
	}
	return nil
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func mergeJobSecrets(old model.JobSecrets, in *model.JobSecrets, j model.Job) model.JobSecrets {
	merge := func(oldM map[string]model.Secrets, inM map[string]model.Secrets, keep map[string]bool) map[string]model.Secrets {
		out := map[string]model.Secrets{}
		for name := range keep {
			var newS model.Secrets
			if inM != nil {
				newS = inM[name]
			}
			if m := mergeSecrets(oldM[name], newS); len(m) > 0 {
				out[name] = m
			}
		}
		return out
	}
	dbNames, remNames := map[string]bool{}, map[string]bool{}
	for _, db := range j.Sources.Databases {
		dbNames[db.Name] = true
	}
	for _, r := range j.Sources.Remote {
		remNames[r.Name] = true
	}
	var src model.JobSecrets
	if in != nil {
		src = *in
	}
	return model.JobSecrets{
		Databases:   merge(old.Databases, src.Databases, dbNames),
		Remote:      merge(old.Remote, src.Remote, remNames),
		DatabaseSSH: merge(old.DatabaseSSH, src.DatabaseSSH, dbNames),
	}
}

// CreateJob is POST /v1/jobs.
func (e *Engine) CreateJob(in JobInput) (model.Job, error) {
	j := in.Job
	j.ID = ids.New()
	j.Enabled = in.Enabled == nil || *in.Enabled
	j.CreatedAt = time.Now().UTC()
	if err := e.validateJob(&j); err != nil {
		return model.Job{}, err
	}
	rec := store.JobRecord{Job: j, Secrets: mergeJobSecrets(model.JobSecrets{}, in.Secrets, j)}
	if err := e.store.SaveJob(rec); err != nil {
		return model.Job{}, err
	}
	e.reloadSchedule()
	e.configChanged()
	return e.Job(j.ID)
}

// UpdateJob is PUT /v1/jobs/:id.
func (e *Engine) UpdateJob(id string, in JobInput) (model.Job, error) {
	old, err := e.store.GetJob(id)
	if isNotFound(err) {
		return model.Job{}, notFound("Jadwal")
	}
	if err != nil {
		return model.Job{}, err
	}
	j := in.Job
	j.ID, j.CreatedAt = id, old.Job.CreatedAt
	j.Enabled = old.Job.Enabled
	if in.Enabled != nil {
		j.Enabled = *in.Enabled
	}
	if err := e.validateJob(&j); err != nil {
		return model.Job{}, err
	}
	rec := store.JobRecord{Job: j, Secrets: mergeJobSecrets(old.Secrets, in.Secrets, j)}
	if err := e.store.SaveJob(rec); err != nil {
		return model.Job{}, err
	}
	e.reloadSchedule()
	e.configChanged()
	return e.Job(id)
}

// DeleteJob is DELETE /v1/jobs/:id.
func (e *Engine) DeleteJob(id string) error {
	if _, err := e.store.GetJob(id); isNotFound(err) {
		return notFound("Jadwal")
	}
	if err := e.store.DeleteJob(id); err != nil {
		return err
	}
	e.reloadSchedule()
	e.configChanged()
	return nil
}

// RunJob queues a run and returns its id.
func (e *Engine) RunJob(id, trigger string) (string, error) {
	rec, err := e.store.GetJob(id)
	if isNotFound(err) {
		return "", notFound("Jadwal")
	}
	if err != nil {
		return "", err
	}
	key := "job:" + id
	if e.queue.Has(key) {
		return "", errf(409, "already_queued", "Jadwal ini sedang berjalan atau sudah di antrean.")
	}
	now := time.Now().UTC()
	run := model.Run{ID: ids.New(), JobID: id, JobName: rec.Job.Name, Trigger: trigger, Status: model.RunQueued,
		Snapshots: []model.RunSnapshot{}, Copies: []model.RunCopy{}}
	if err := e.store.InsertRun(run, now); err != nil {
		return "", err
	}
	if !e.queue.Enqueue(key, func(ctx context.Context) { e.executeRun(ctx, run) }) {
		run.Status, run.Error, run.FinishedAt = model.RunFailed, "Jadwal ini sudah di antrean.", &now
		_ = e.store.UpdateRun(run, "")
		return "", errf(409, "already_queued", "Jadwal ini sedang berjalan atau sudah di antrean.")
	}
	return run.ID, nil
}

func (e *Engine) executeRun(ctx context.Context, run model.Run) {
	log := logbuf.NewCapped(store.MaxRunLog)
	finish := func() {
		if err := e.store.UpdateRun(run, log.String()); err != nil {
			slog.Error("gagal menyimpan run", "run", run.ID, "err", err)
		}
	}
	rec, err := e.store.GetJob(run.JobID)
	if err != nil {
		now := time.Now().UTC()
		run.Status, run.Error, run.FinishedAt = model.RunFailed, "Jadwal sudah dihapus.", &now
		finish()
		return
	}
	primary, err := e.store.GetDestination(rec.Job.DestinationID)
	if err != nil {
		now := time.Now().UTC()
		run.StartedAt, run.FinishedAt = &now, &now
		run.Status, run.Error = model.RunFailed, "Tujuan utama tidak ditemukan."
		finish()
		e.afterRun(ctx, rec.Job, run, nil)
		return
	}
	var copies []model.Destination
	for _, id := range rec.Job.CopyDestinationIDs {
		if d, err := e.store.GetDestination(id); err == nil {
			copies = append(copies, d)
		}
	}
	now := time.Now().UTC()
	run.Status, run.StartedAt = model.RunRunning, &now
	_ = e.store.UpdateRun(run, "")
	slog.Info("backup dimulai", "job", rec.Job.Name, "run", run.ID)

	runner.Execute(ctx, e.runnerDeps(), runner.Input{Run: &run, Job: rec.Job, Secrets: rec.Secrets, Primary: primary, Copies: copies}, log)
	finish()
	slog.Info("backup selesai", "job", rec.Job.Name, "run", run.ID, "status", run.Status, "error", run.Error)

	e.cfgMu.Lock()
	if e.cfgTimer != nil && run.Status != model.RunFailed {
		// The run just wrote a fresh config snapshot.
		e.cfgTimer.Stop()
		e.cfgTimer = nil
	}
	e.cfgMu.Unlock()

	dests := append([]model.Destination{primary}, copies...)
	for _, d := range dests {
		e.points.invalidate(d.ID)
	}
	e.afterRun(ctx, rec.Job, run, dests)
}

func (e *Engine) afterRun(ctx context.Context, job model.Job, run model.Run, dests []model.Destination) {
	e.notifyRun(job, run)
	for _, d := range dests {
		e.saveStats(ctx, d.ID)
	}
	if len(dests) > 0 {
		// Warm the restore point cache so the panel shows the new point at once.
		_, _ = e.snapshots(ctx, dests[0].ID)
	}
}

// reloadSchedule rebuilds all cron entries from jobs and settings.
func (e *Engine) reloadSchedule() {
	recs, err := e.store.ListJobs()
	if err != nil {
		slog.Error("gagal memuat jadwal", "err", err)
		return
	}
	settings, loc := e.currentSettings()
	var entries []sched.Entry
	for _, r := range recs {
		if !r.Job.Enabled {
			continue
		}
		id := r.Job.ID
		entries = append(entries, sched.Entry{Key: "job:" + id, Spec: r.Job.Schedule.Cron, Fn: func() {
			if _, err := e.RunJob(id, "schedule"); err != nil {
				slog.Warn("jadwal dilewati", "job", id, "err", err)
			}
		}})
	}
	if settings.Verify.CheckCron != "" {
		entries = append(entries, sched.Entry{Key: "verify", Spec: settings.Verify.CheckCron, Fn: e.scheduledVerify})
	}
	if settings.Verify.RestoreTestCron != "" {
		entries = append(entries, sched.Entry{Key: "restoretest", Spec: settings.Verify.RestoreTestCron, Fn: e.scheduledRestoreTest})
	}
	for _, err := range e.sched.Load(loc, entries) {
		slog.Warn("jadwal tidak valid", "err", err)
	}
}

// activeDestinations returns destination ids used by enabled jobs;
// primaryOnly limits it to primary destinations.
func (e *Engine) activeDestinations(primaryOnly bool) []string {
	recs, err := e.store.ListJobs()
	if err != nil {
		return nil
	}
	var out []string
	for _, r := range recs {
		if !r.Job.Enabled {
			continue
		}
		ids := []string{r.Job.DestinationID}
		if !primaryOnly {
			ids = append(ids, r.Job.CopyDestinationIDs...)
		}
		for _, id := range ids {
			if id != "" && !contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out
}

func (e *Engine) scheduledVerify() {
	for _, id := range e.activeDestinations(false) {
		if _, err := e.VerifyDestination(id); err != nil {
			slog.Warn("verifikasi terjadwal dilewati", "dest", id, "err", err)
		}
	}
}

func (e *Engine) scheduledRestoreTest() {
	for _, id := range e.activeDestinations(true) {
		if _, err := e.RestoreTest(id); err != nil {
			slog.Warn("uji restore terjadwal dilewati", "dest", id, "err", err)
		}
	}
}

// Template is one entry of GET /v1/templates.
type Template struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Available   bool   `json:"available"`
}

func have(bins ...string) bool {
	for _, b := range bins {
		if _, err := exec.LookPath(b); err == nil {
			return true
		}
	}
	return false
}

// Templates is GET /v1/templates.
func (e *Engine) Templates() []Template {
	mysql := have("mariadb-dump", "mysqldump")
	return []Template{
		{"wordpress", "WordPress", "Cari lokasi instalasi, dump database, simpan wp-content dan wp-config.php", mysql},
		{"mysql", "MySQL / MariaDB", "Dump semua database atau yang Anda pilih", mysql},
		{"files", "Folder biasa", "Pilih folder sendiri, tanpa langkah tambahan", true},
		{"postgres", "PostgreSQL", "pg_dump per database", have("pg_dump")},
		{"mongo", "MongoDB", "mongodump per database", have("mongodump")},
		{"sqlite", "SQLite", "Salinan konsisten file .db", have("sqlite3")},
		{"docker", "Volume Docker", "Daftar volume di /var/lib/docker/volumes", true},
		{"config", "Konfigurasi server", "/etc, crontab, Nginx atau Apache", true},
		{"remote", "Server lain lewat SSH", "Tarik folder dan database dari server lain", have("ssh")},
	}
}

// Discover is GET /v1/discover.
func (e *Engine) Discover() discover.Result { return discover.Scan(e.cfg.HostRoot) }

// DatabaseTestInput is the body of POST /v1/databases/test.
type DatabaseTestInput struct {
	model.Database
	Secrets struct {
		Password      string `json:"password"`
		SSHPrivateKey string `json:"sshPrivateKey"`
	} `json:"secrets"`
}

// TestDatabase is POST /v1/databases/test.
func (e *Engine) TestDatabase(ctx context.Context, in DatabaseTestInput) map[string]any {
	db := in.Database
	if !dbTypes[db.Type] {
		return map[string]any{"ok": false, "databases": []string{}, "error": "Jenis database tidak dikenal"}
	}
	if db.Name == "" {
		db.Name = "test"
	}
	sec := model.JobSecrets{
		Databases:   map[string]model.Secrets{db.Name: {"password": in.Secrets.Password}},
		DatabaseSSH: map[string]model.Secrets{db.Name: {"privateKey": in.Secrets.SSHPrivateKey}},
	}
	t, cleanup, err := runner.DBTarget(e.runnerDeps(), db, sec)
	if err != nil {
		return map[string]any{"ok": false, "databases": []string{}, "error": err.Error()}
	}
	defer cleanup()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	names, err := runner.ListDatabases(ctx, t)
	if err != nil {
		return map[string]any{"ok": false, "databases": []string{}, "error": fmt.Sprintf("Tidak bisa terhubung ke database: %v", err)}
	}
	visible := []string{}
	for _, n := range names {
		if !dump.SystemDatabase(db.Type, n) {
			visible = append(visible, n)
		}
	}
	if db.Type == "mongo" && db.Database != "" && db.Database != "*" {
		visible = []string{db.Database}
	}
	sort.Strings(visible)
	return map[string]any{"ok": true, "databases": visible, "error": ""}
}

// sourcesLabel summarises what a job backs up, e.g. "/etc, crontab, Nginx".
func sourcesLabel(j model.Job) string {
	if j.Template == "docker" && len(j.Sources.Paths) > 0 && len(j.Sources.Databases) == 0 {
		return fmt.Sprintf("%d volume", len(j.Sources.Paths))
	}
	var parts []string
	for _, p := range j.Sources.Paths {
		switch {
		case p == "/var/spool/cron" || strings.HasPrefix(p, "/var/spool/cron/") || p == "/etc/crontab":
			parts = appendUnique(parts, "crontab")
		case strings.HasPrefix(p, "/etc/nginx"):
			parts = appendUnique(parts, "Nginx")
		case strings.HasPrefix(p, "/etc/apache2") || strings.HasPrefix(p, "/etc/httpd"):
			parts = appendUnique(parts, "Apache")
		default:
			parts = appendUnique(parts, p)
		}
	}
	for _, db := range j.Sources.Databases {
		parts = appendUnique(parts, db.Name)
	}
	for _, r := range j.Sources.Remote {
		parts = appendUnique(parts, r.Name)
	}
	if len(parts) > 4 {
		return strings.Join(parts[:3], ", ") + fmt.Sprintf(" +%d lainnya", len(parts)-3)
	}
	return strings.Join(parts, ", ")
}

func appendUnique(s []string, v string) []string {
	if contains(s, v) {
		return s
	}
	return append(s, v)
}

// Run is GET /v1/runs/:id (with log).
func (e *Engine) Run(id string) (model.Run, error) {
	r, err := e.store.GetRun(id)
	if isNotFound(err) {
		return r, notFound("Run")
	}
	return r, err
}
