// Package store persists engine state in SQLite (modernc.org/sqlite, no cgo).
// Secrets are encrypted with the master key before they touch the database.
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	_ "modernc.org/sqlite"

	"backupbro/engine/internal/model"
	"backupbro/engine/internal/secret"
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("tidak ditemukan")

// MaxRunLog caps the stored log of a single run or task.
const MaxRunLog = 256 << 10

// Store wraps the engine database.
type Store struct {
	db  *sql.DB
	box *secret.Box
}

const schema = `
CREATE TABLE IF NOT EXISTS destinations (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, type TEXT NOT NULL, config TEXT NOT NULL,
  secrets BLOB, created_at TEXT NOT NULL, check_json TEXT, stats_json TEXT);
CREATE TABLE IF NOT EXISTS jobs (
  id TEXT PRIMARY KEY, data TEXT NOT NULL, secrets BLOB, created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS runs (
  id TEXT PRIMARY KEY, job_id TEXT NOT NULL, status TEXT NOT NULL, created_at TEXT NOT NULL,
  finished_at TEXT, data TEXT NOT NULL, log TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS runs_job_created ON runs(job_id, created_at);
CREATE INDEX IF NOT EXISTS runs_created ON runs(created_at);
CREATE TABLE IF NOT EXISTS tasks (
  id TEXT PRIMARY KEY, kind TEXT NOT NULL, status TEXT NOT NULL, started_at TEXT NOT NULL,
  data TEXT NOT NULL, log TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS tasks_started ON tasks(started_at);
CREATE TABLE IF NOT EXISTS settings (id INTEGER PRIMARY KEY CHECK (id = 1), data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS notifications (id INTEGER PRIMARY KEY CHECK (id = 1), data TEXT NOT NULL, secrets BLOB);
CREATE TABLE IF NOT EXISTS kv (key TEXT PRIMARY KEY, value TEXT NOT NULL);
`

// Open opens (and migrates) the database at path.
func Open(path string, box *secret.Box) (*Store, error) {
	// SQLite copies the database file mode to its -wal/-shm files.
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		f.Close()
	}
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One connection: SQLite has a single writer anyway, and this keeps memory
	// flat. Callers must not run queries while iterating another result set.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrasi database: %w", err)
	}
	return &Store{db: db, box: box}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func parseTS(s sql.NullString) *time.Time {
	if !s.Valid || s.String == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, s.String)
	if err != nil {
		return nil
	}
	return &t
}

func jsonOrNull(v any) (any, error) {
	if v == nil {
		return nil, nil
	}
	b, err := json.Marshal(v)
	return string(b), err
}

// ---- destinations ----

func (s *Store) scanDestination(sc interface{ Scan(...any) error }) (model.Destination, error) {
	var d model.Destination
	var cfg, created string
	var sec []byte
	var chk, stats sql.NullString
	if err := sc.Scan(&d.ID, &d.Name, &d.Type, &cfg, &sec, &created, &chk, &stats); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return d, ErrNotFound
		}
		return d, err
	}
	if err := json.Unmarshal([]byte(cfg), &d.Config); err != nil {
		return d, err
	}
	d.Secrets = model.Secrets{}
	if err := s.box.OpenJSON(sec, &d.Secrets); err != nil {
		return d, err
	}
	d.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	if chk.Valid {
		d.Check = &model.CheckResult{}
		_ = json.Unmarshal([]byte(chk.String), d.Check)
	}
	if stats.Valid {
		d.Stats = &model.RepoStats{}
		_ = json.Unmarshal([]byte(stats.String), d.Stats)
	}
	return d, nil
}

const destCols = `id, name, type, config, secrets, created_at, check_json, stats_json`

// ListDestinations returns all destinations ordered by creation time.
func (s *Store) ListDestinations() ([]model.Destination, error) {
	rows, err := s.db.Query(`SELECT ` + destCols + ` FROM destinations ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Destination{}
	for rows.Next() {
		d, err := s.scanDestination(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// GetDestination returns one destination.
func (s *Store) GetDestination(id string) (model.Destination, error) {
	return s.scanDestination(s.db.QueryRow(`SELECT `+destCols+` FROM destinations WHERE id = ?`, id))
}

// SaveDestination inserts or replaces a destination.
func (s *Store) SaveDestination(d model.Destination) error {
	cfg, _ := json.Marshal(d.Config)
	sec, err := s.box.SealJSON(d.Secrets)
	if err != nil {
		return err
	}
	var chk, stats any
	if d.Check != nil {
		chk, _ = jsonOrNull(d.Check)
	}
	if d.Stats != nil {
		stats, _ = jsonOrNull(d.Stats)
	}
	_, err = s.db.Exec(`INSERT INTO destinations (`+destCols+`) VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, type=excluded.type, config=excluded.config,
		secrets=excluded.secrets, check_json=excluded.check_json, stats_json=excluded.stats_json`,
		d.ID, d.Name, d.Type, string(cfg), sec, ts(d.CreatedAt), chk, stats)
	return err
}

// DeleteDestination removes a destination row.
func (s *Store) DeleteDestination(id string) error {
	_, err := s.db.Exec(`DELETE FROM destinations WHERE id = ?`, id)
	return err
}

// ---- jobs ----

// JobRecord is a job with its decrypted source secrets.
type JobRecord struct {
	Job     model.Job
	Secrets model.JobSecrets
}

func (s *Store) scanJob(sc interface{ Scan(...any) error }) (JobRecord, error) {
	var r JobRecord
	var data string
	var sec []byte
	if err := sc.Scan(&data, &sec); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return r, ErrNotFound
		}
		return r, err
	}
	if err := json.Unmarshal([]byte(data), &r.Job); err != nil {
		return r, err
	}
	if err := s.box.OpenJSON(sec, &r.Secrets); err != nil {
		return r, err
	}
	return r, nil
}

// ListJobs returns all jobs ordered by creation time.
func (s *Store) ListJobs() ([]JobRecord, error) {
	rows, err := s.db.Query(`SELECT data, secrets FROM jobs ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []JobRecord{}
	for rows.Next() {
		r, err := s.scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetJob returns one job.
func (s *Store) GetJob(id string) (JobRecord, error) {
	return s.scanJob(s.db.QueryRow(`SELECT data, secrets FROM jobs WHERE id = ?`, id))
}

// SaveJob inserts or replaces a job. Computed fields (last/next) are not stored.
func (s *Store) SaveJob(r JobRecord) error {
	j := r.Job
	j.Last, j.Next = nil, nil
	data, _ := json.Marshal(j)
	sec, err := s.box.SealJSON(r.Secrets)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO jobs (id, data, secrets, created_at) VALUES (?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data, secrets=excluded.secrets`,
		j.ID, string(data), sec, ts(j.CreatedAt))
	return err
}

// DeleteJob removes a job (its runs stay as history).
func (s *Store) DeleteJob(id string) error {
	_, err := s.db.Exec(`DELETE FROM jobs WHERE id = ?`, id)
	return err
}

// ---- runs ----

// InsertRun stores a new run.
func (s *Store) InsertRun(r model.Run, created time.Time) error {
	r.Log = nil
	data, _ := json.Marshal(r)
	_, err := s.db.Exec(`INSERT INTO runs (id, job_id, status, created_at, finished_at, data) VALUES (?,?,?,?,?,?)`,
		r.ID, r.JobID, r.Status, ts(created), finishedCol(r), string(data))
	return err
}

func finishedCol(r model.Run) any {
	if r.FinishedAt == nil {
		return nil
	}
	return ts(*r.FinishedAt)
}

// UpdateRun replaces run data and its log (log truncated to MaxRunLog).
func (s *Store) UpdateRun(r model.Run, log string) error {
	r.Log = nil
	if len(log) > MaxRunLog {
		log = "…(log dipotong)…\n" + log[len(log)-MaxRunLog:]
	}
	data, _ := json.Marshal(r)
	_, err := s.db.Exec(`UPDATE runs SET status=?, finished_at=?, data=?, log=? WHERE id=?`,
		r.Status, finishedCol(r), string(data), log, r.ID)
	return err
}

// GetRun returns a run including its log.
func (s *Store) GetRun(id string) (model.Run, error) {
	var r model.Run
	var data, log string
	err := s.db.QueryRow(`SELECT data, log FROM runs WHERE id = ?`, id).Scan(&data, &log)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal([]byte(data), &r); err != nil {
		return r, err
	}
	r.Log = &log
	return r, nil
}

func (s *Store) queryRuns(q string, args ...any) ([]model.Run, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Run{}
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var r model.Run
		if err := json.Unmarshal([]byte(data), &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListRuns returns runs newest first, optionally filtered by job.
func (s *Store) ListRuns(jobID string, limit int) ([]model.Run, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	if jobID != "" {
		return s.queryRuns(`SELECT data FROM runs WHERE job_id = ? ORDER BY created_at DESC LIMIT ?`, jobID, limit)
	}
	return s.queryRuns(`SELECT data FROM runs ORDER BY created_at DESC LIMIT ?`, limit)
}

// RunsSince returns runs created at or after t, oldest first.
func (s *Store) RunsSince(t time.Time) ([]model.Run, error) {
	return s.queryRuns(`SELECT data FROM runs WHERE created_at >= ? ORDER BY created_at`, ts(t))
}

// LastFinishedRuns returns the most recent finished run per job.
func (s *Store) LastFinishedRuns() (map[string]model.Run, error) {
	runs, err := s.queryRuns(`SELECT data FROM runs r WHERE finished_at IS NOT NULL AND created_at = (
		SELECT MAX(created_at) FROM runs r2 WHERE r2.job_id = r.job_id AND r2.finished_at IS NOT NULL)`)
	if err != nil {
		return nil, err
	}
	out := map[string]model.Run{}
	for _, r := range runs {
		out[r.JobID] = r
	}
	return out, nil
}

// FailUnfinished marks runs and tasks left queued/running by a previous
// process as failed.
func (s *Store) FailUnfinished(msg string) error {
	runs, err := s.queryRuns(`SELECT data FROM runs WHERE status IN ('queued','running')`)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, r := range runs {
		r.Status = model.RunFailed
		r.Error = msg
		r.FinishedAt = &now
		if r.StartedAt != nil {
			r.DurationMs = now.Sub(*r.StartedAt).Milliseconds()
		}
		var log string
		_ = s.db.QueryRow(`SELECT log FROM runs WHERE id=?`, r.ID).Scan(&log)
		if err := s.UpdateRun(r, log+"\n"+msg+"\n"); err != nil {
			return err
		}
	}
	tasks, err := s.queryTasks(`SELECT data, log FROM tasks WHERE status = 'running'`)
	if err != nil {
		return err
	}
	for _, t := range tasks {
		t.Status = model.TaskFailed
		t.Error = msg
		t.FinishedAt = &now
		if err := s.SaveTask(t); err != nil {
			return err
		}
	}
	return nil
}

// ---- tasks ----

// SaveTask inserts or replaces a task.
func (s *Store) SaveTask(t model.Task) error {
	log := t.Log
	if len(log) > MaxRunLog {
		log = "…(log dipotong)…\n" + log[len(log)-MaxRunLog:]
	}
	t.Log = ""
	data, _ := json.Marshal(t)
	_, err := s.db.Exec(`INSERT INTO tasks (id, kind, status, started_at, data, log) VALUES (?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET status=excluded.status, data=excluded.data, log=excluded.log`,
		t.ID, t.Kind, t.Status, ts(t.StartedAt), string(data), log)
	return err
}

func (s *Store) queryTasks(q string, args ...any) ([]model.Task, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Task{}
	for rows.Next() {
		var data, log string
		if err := rows.Scan(&data, &log); err != nil {
			return nil, err
		}
		var t model.Task
		if err := json.Unmarshal([]byte(data), &t); err != nil {
			return nil, err
		}
		t.Log = log
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetTask returns one task.
func (s *Store) GetTask(id string) (model.Task, error) {
	ts, err := s.queryTasks(`SELECT data, log FROM tasks WHERE id = ?`, id)
	if err != nil {
		return model.Task{}, err
	}
	if len(ts) == 0 {
		return model.Task{}, ErrNotFound
	}
	return ts[0], nil
}

// ListTasks returns tasks newest first, without logs.
func (s *Store) ListTasks(limit int) ([]model.Task, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	return s.queryTasks(`SELECT data, '' FROM tasks ORDER BY started_at DESC LIMIT ?`, limit)
}

// ---- settings, notifications, kv ----

// GetSettings returns stored settings or def when none are stored.
func (s *Store) GetSettings(def model.Settings) (model.Settings, error) {
	var data string
	err := s.db.QueryRow(`SELECT data FROM settings WHERE id = 1`).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return def, nil
	}
	if err != nil {
		return def, err
	}
	out := def
	err = json.Unmarshal([]byte(data), &out)
	return out, err
}

// SaveSettings stores settings.
func (s *Store) SaveSettings(v model.Settings) error {
	data, _ := json.Marshal(v)
	_, err := s.db.Exec(`INSERT INTO settings (id, data) VALUES (1, ?) ON CONFLICT(id) DO UPDATE SET data=excluded.data`, string(data))
	return err
}

// GetNotifications returns the notification config and its secrets.
func (s *Store) GetNotifications(def model.Notifications) (model.Notifications, model.NotifySecrets, error) {
	var data string
	var sec []byte
	var secrets model.NotifySecrets
	err := s.db.QueryRow(`SELECT data, secrets FROM notifications WHERE id = 1`).Scan(&data, &sec)
	if errors.Is(err, sql.ErrNoRows) {
		return def, secrets, nil
	}
	if err != nil {
		return def, secrets, err
	}
	out := def
	if err := json.Unmarshal([]byte(data), &out); err != nil {
		return def, secrets, err
	}
	err = s.box.OpenJSON(sec, &secrets)
	return out, secrets, err
}

// SaveNotifications stores the notification config and secrets.
func (s *Store) SaveNotifications(n model.Notifications, sec model.NotifySecrets) error {
	data, _ := json.Marshal(n)
	enc, err := s.box.SealJSON(sec)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO notifications (id, data, secrets) VALUES (1, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data=excluded.data, secrets=excluded.secrets`, string(data), enc)
	return err
}

// GetKV decodes the JSON value of key into v and reports whether it existed.
func (s *Store) GetKV(key string, v any) (bool, error) {
	var data string
	err := s.db.QueryRow(`SELECT value FROM kv WHERE key = ?`, key).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal([]byte(data), v)
}

// SetKV stores v as JSON under key.
func (s *Store) SetKV(key string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO kv (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, string(data))
	return err
}
