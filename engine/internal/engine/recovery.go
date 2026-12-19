package engine

import (
	"backupbro/engine/internal/check"
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"backupbro/engine/internal/ids"
	"backupbro/engine/internal/kit"
	"backupbro/engine/internal/model"
	"backupbro/engine/internal/notify"
	"backupbro/engine/internal/restic"
	"backupbro/engine/internal/runner"
	"backupbro/engine/internal/store"
)

// ConfigExport is /backupbro/config.json inside every config snapshot. It
// includes decrypted secrets: the restic repository is itself encrypted and
// a new VM needs them to resume backups.
type ConfigExport struct {
	V             int                 `json:"v"`
	ExportedAt    time.Time           `json:"exportedAt"`
	Hostname      string              `json:"hostname"`
	EngineVersion string              `json:"engineVersion"`
	Settings      model.Settings      `json:"settings"`
	Destinations  []ExportDestination `json:"destinations"`
	Jobs          []ExportJob         `json:"jobs"`
	Notifications model.Notifications `json:"notifications"`
	NotifySecrets model.NotifySecrets `json:"notifySecrets"`
}

// ExportDestination is a destination with its secrets.
type ExportDestination struct {
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	Type      string           `json:"type"`
	Config    model.DestConfig `json:"config"`
	Secrets   model.Secrets    `json:"secrets"`
	CreatedAt time.Time        `json:"createdAt"`
}

// ExportJob is a job with its secrets.
type ExportJob struct {
	Job     model.Job        `json:"job"`
	Secrets model.JobSecrets `json:"secrets"`
}

func (e *Engine) configExportJSON() ([]byte, error) {
	settings, _ := e.currentSettings()
	x := ConfigExport{V: 1, ExportedAt: time.Now().UTC(), Hostname: e.Hostname(), EngineVersion: e.cfg.Version, Settings: settings}
	ds, err := e.store.ListDestinations()
	if err != nil {
		return nil, err
	}
	for _, d := range ds {
		x.Destinations = append(x.Destinations, ExportDestination{d.ID, d.Name, d.Type, d.Config, d.Secrets, d.CreatedAt})
	}
	jobs, err := e.store.ListJobs()
	if err != nil {
		return nil, err
	}
	for _, j := range jobs {
		x.Jobs = append(x.Jobs, ExportJob{j.Job, j.Secrets})
	}
	if x.Notifications, x.NotifySecrets, err = e.store.GetNotifications(defaultNotifications()); err != nil {
		return nil, err
	}
	return json.MarshalIndent(x, "", "  ")
}

// configChanged schedules a config snapshot on every initialised repository
// after a quiet period, so a burst of edits produces one snapshot.
func (e *Engine) configChanged() {
	e.cfgMu.Lock()
	defer e.cfgMu.Unlock()
	if e.cfgTimer != nil {
		e.cfgTimer.Stop()
	}
	e.cfgTimer = time.AfterFunc(e.cfg.ConfigDebounce, func() {
		e.cfgMu.Lock()
		e.cfgTimer = nil
		e.cfgMu.Unlock()
		e.queue.Enqueue("config", e.writeConfigSnapshots)
	})
}

func (e *Engine) writeConfigSnapshots(ctx context.Context) {
	ds, err := e.store.ListDestinations()
	if err != nil {
		return
	}
	deps := e.runnerDeps()
	for _, d := range ds {
		if d.Check == nil || !d.Check.RepoInitialized {
			continue
		}
		repo, err := e.restic.Open(ctx, d, false)
		if err != nil {
			continue
		}
		var log bytes.Buffer
		if _, err := runner.WriteConfigSnapshot(ctx, deps, repo, "", &log); err != nil {
			slog.Warn("gagal menyimpan snapshot konfigurasi", "dest", d.Name, "err", err)
		} else {
			e.points.invalidate(d.ID)
		}
		repo.Close()
	}
}

// RecoveryKitView is GET /v1/recovery-kit.
type RecoveryKitView struct {
	DestinationID       string    `json:"destinationId"`
	Repository          string    `json:"repository"`
	StorageLabel        string    `json:"storageLabel"`
	RepoPassword        string    `json:"repoPassword"`
	CreatedAt           time.Time `json:"createdAt"`
	Hostname            string    `json:"hostname"`
	IncludesCredentials bool      `json:"includesCredentials"`
	Text                string    `json:"text"`
	Filename            string    `json:"filename"`
}

func (e *Engine) kitDestination(destID string) (model.Destination, error) {
	if destID != "" {
		d, err := e.store.GetDestination(destID)
		if isNotFound(err) {
			return d, notFound("Tujuan")
		}
		return d, err
	}
	jobs, err := e.store.ListJobs()
	if err != nil {
		return model.Destination{}, err
	}
	if len(jobs) > 0 {
		if d, err := e.store.GetDestination(jobs[0].Job.DestinationID); err == nil {
			return d, nil
		}
	}
	ds, err := e.store.ListDestinations()
	if err != nil {
		return model.Destination{}, err
	}
	if len(ds) == 0 {
		return model.Destination{}, errf(404, "no_destination", "Belum ada tujuan backup")
	}
	return ds[0], nil
}

// RecoveryKit is GET /v1/recovery-kit.
func (e *Engine) RecoveryKit(destID string, includeCredentials bool) (RecoveryKitView, error) {
	d, err := e.kitDestination(destID)
	if err != nil {
		return RecoveryKitView{}, err
	}
	k := kit.Kit{Type: d.Type, Config: d.Config, RepoPassword: d.Secrets["repoPassword"], Hostname: e.Hostname(), CreatedAt: time.Now().UTC()}
	if includeCredentials {
		k.Secrets = model.Secrets{}
		for key, v := range d.Secrets {
			if key != "repoPassword" && v != "" {
				k.Secrets[key] = v
			}
		}
		if len(k.Secrets) == 0 {
			k.Secrets = nil
		}
	}
	repo := restic.Address(d.Type, d.Config)
	text, err := kit.Text(k, repo, d.Check, e.Location())
	if err != nil {
		return RecoveryKitView{}, err
	}
	return RecoveryKitView{
		DestinationID: d.ID, Repository: repo, StorageLabel: kit.StorageLabel(d.Type, d.Config, d.Check),
		RepoPassword: k.RepoPassword, CreatedAt: k.CreatedAt, Hostname: k.Hostname,
		IncludesCredentials: len(k.Secrets) > 0, Text: text,
		Filename: "backupbro-recovery-kit-" + safeName(k.Hostname) + ".txt",
	}, nil
}

func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	if b.Len() == 0 {
		return "vps"
	}
	return b.String()
}

type kitState struct {
	ConfirmedAt *time.Time `json:"confirmedAt"`
}

func (e *Engine) kitConfirmedAt() *time.Time {
	var st kitState
	_, _ = e.store.GetKV("recoveryKit", &st)
	return st.ConfirmedAt
}

// ConfirmRecoveryKit is POST /v1/recovery-kit/confirm.
func (e *Engine) ConfirmRecoveryKit() (map[string]any, error) {
	now := time.Now().UTC()
	if err := e.store.SetKV("recoveryKit", kitState{ConfirmedAt: &now}); err != nil {
		return nil, err
	}
	return map[string]any{"confirmedAt": now}, nil
}

// EmailRecoveryKit is POST /v1/recovery-kit/email.
func (e *Engine) EmailRecoveryKit(ctx context.Context, includeCredentials bool) error {
	n, sec, err := e.store.GetNotifications(defaultNotifications())
	if err != nil {
		return err
	}
	if n.Email.SMTPHost == "" || n.Email.To == "" {
		return errf(400, "smtp_not_configured", "Email belum diatur. Isi SMTP di halaman Notifikasi dulu.")
	}
	k, err := e.RecoveryKit("", includeCredentials)
	if err != nil {
		return err
	}
	body := "Recovery Kit BackupBro untuk " + k.Hostname + " terlampir.\n\n" +
		"Simpan email ini di tempat aman. Tanpa Recovery Kit, backup tidak bisa dibuka saat VM rusak.\n\n" + k.Text
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	err = notify.SendEmail(ctx, n.Email, sec.Email["smtpPassword"], "Recovery Kit BackupBro · "+k.Hostname, body,
		[]notify.Attachment{{Name: k.Filename, ContentType: "text/plain; charset=utf-8", Data: []byte(k.Text)}})
	if err != nil {
		return errf(502, "email_failed", "Gagal mengirim email: %v", err)
	}
	return nil
}

// RecoverInput is the body of /v1/recover/*.
type RecoverInput struct {
	Text    string        `json:"text"`
	Secrets model.Secrets `json:"secrets"`
}

func parseKit(text string) (kit.Kit, error) {
	k, err := kit.Parse(text)
	if err != nil {
		return k, errf(400, "invalid_kit", "%v", err)
	}
	return k, nil
}

// RecoverParse is POST /v1/recover/parse.
func (e *Engine) RecoverParse(in RecoverInput) (map[string]any, error) {
	k, err := parseKit(in.Text)
	if err != nil {
		return nil, err
	}
	var created any
	if !k.CreatedAt.IsZero() {
		created = k.CreatedAt
	}
	return map[string]any{
		"ok": true, "type": k.Type, "config": k.Config.View(k.Type),
		"repository": restic.Address(k.Type, k.Config), "storageLabel": kit.StorageName(k.Type, k.Config),
		"hostname": k.Hostname, "createdAt": created,
		"hasCredentials": len(k.Secrets) > 0, "needsSecrets": kit.NeedsSecrets(k),
	}, nil
}

type openedRepo struct {
	dest   model.Destination
	snaps  []restic.Snapshot
	export *ConfigExport
	latest time.Time
}

func (e *Engine) openKit(ctx context.Context, in RecoverInput) (*openedRepo, error) {
	k, err := parseKit(in.Text)
	if err != nil {
		return nil, err
	}
	sec := mergeSecrets(k.Secrets, in.Secrets)
	sec["repoPassword"] = k.RepoPassword
	d := model.Destination{ID: ids.New(), Name: kit.StorageName(k.Type, k.Config), Type: k.Type, Config: k.Config, Secrets: sec, CreatedAt: time.Now().UTC()}
	if err := check.CanOpen(ctx, d.Type, d.Config, sec); err != nil {
		return nil, errf(400, "repo_error", "Backup tidak bisa dibuka: %v", err)
	}
	repo, err := e.restic.Open(ctx, d, false)
	if err != nil {
		return nil, badRequest("%v", err)
	}
	defer repo.Close()
	snaps, err := e.restic.Snapshots(ctx, repo, "bb")
	if err != nil {
		switch restic.Code(err) {
		case restic.ExitWrongPasswd:
			return nil, errf(409, "wrong_repo_password", "Password backup di Recovery Kit tidak cocok dengan repository ini.")
		case restic.ExitNoRepo:
			return nil, errf(404, "repo_not_found", "Tidak ada backup di alamat ini.")
		}
		return nil, errf(502, "repo_error", "Backup tidak bisa dibuka: %v", err)
	}
	o := &openedRepo{dest: d, snaps: snaps}
	var cfgSnap *restic.Snapshot
	for i := range snaps {
		s := snaps[i]
		if s.Tag("bb-kind") == "config" {
			if cfgSnap == nil || s.Time.After(cfgSnap.Time) {
				cfgSnap = &snaps[i]
			}
		} else if s.Time.After(o.latest) {
			o.latest = s.Time
		}
	}
	if cfgSnap != nil {
		var buf bytes.Buffer
		if err := e.restic.Dump(ctx, repo, cfgSnap.ID, runner.ConfigPath, &buf); err != nil {
			slog.Warn("gagal membaca config.json", "err", err)
		} else {
			var x ConfigExport
			if err := json.Unmarshal(buf.Bytes(), &x); err == nil {
				o.export = &x
			}
		}
	}
	return o, nil
}

// RecoverOpen is POST /v1/recover/open.
func (e *Engine) RecoverOpen(ctx context.Context, in RecoverInput) (map[string]any, error) {
	o, err := e.openKit(ctx, in)
	if err != nil {
		return nil, err
	}
	runs := map[string]bool{}
	perJob := map[string]map[string]bool{}
	for _, s := range o.snaps {
		if s.Tag("bb-kind") == "config" {
			continue
		}
		runs[s.Tag("bb-run")] = true
		j := s.Tag("bb-job")
		if perJob[j] == nil {
			perJob[j] = map[string]bool{}
		}
		perJob[j][s.Tag("bb-run")] = true
	}
	jobs := []map[string]any{}
	if o.export != nil {
		for _, j := range o.export.Jobs {
			jobs = append(jobs, map[string]any{
				"id": j.Job.ID, "name": j.Job.Name,
				"schedule": map[string]any{"cron": j.Job.Schedule.Cron, "label": j.Job.Schedule.Label},
				"points":   len(perJob[j.Job.ID]),
			})
		}
	}
	var latest any
	if !o.latest.IsZero() {
		latest = o.latest.UTC()
	}
	return map[string]any{"ok": true, "jobs": jobs, "points": len(runs), "latest": latest, "configFound": o.export != nil}, nil
}

// RecoverImport is POST /v1/recover/import.
func (e *Engine) RecoverImport(ctx context.Context, in RecoverInput) (map[string]any, error) {
	o, err := e.openKit(ctx, in)
	if err != nil {
		return nil, err
	}
	kitDest := o.dest
	addr := restic.Address(kitDest.Type, kitDest.Config)
	jobIDs := []string{}
	if x := o.export; x != nil {
		for _, xd := range x.Destinations {
			d := model.Destination{ID: xd.ID, Name: xd.Name, Type: xd.Type, Config: xd.Config, Secrets: xd.Secrets, CreatedAt: xd.CreatedAt}
			if d.Secrets == nil {
				d.Secrets = model.Secrets{}
			}
			if restic.Address(d.Type, d.Config) == addr {
				// The credentials typed in during recovery are known to work.
				d.Secrets = mergeSecrets(d.Secrets, kitDest.Secrets)
				kitDest.ID, kitDest.Name, kitDest.CreatedAt = d.ID, d.Name, d.CreatedAt
				kitDest.Secrets = d.Secrets
				continue
			}
			if old, err := e.store.GetDestination(d.ID); err == nil {
				d.Check, d.Stats = old.Check, old.Stats
			}
			if err := e.store.SaveDestination(d); err != nil {
				return nil, err
			}
		}
	}
	chk := e.runCheck(ctx, kitDest.Type, kitDest.Config, kitDest.Secrets)
	kitDest.Check = &chk
	if err := e.store.SaveDestination(kitDest); err != nil {
		return nil, err
	}
	if x := o.export; x != nil {
		for _, xj := range x.Jobs {
			j := xj.Job
			j.Enabled = false
			if _, err := e.store.GetDestination(j.DestinationID); err != nil {
				j.DestinationID = kitDest.ID
			}
			if err := e.store.SaveJob(store.JobRecord{Job: j, Secrets: xj.Secrets}); err != nil {
				return nil, err
			}
			jobIDs = append(jobIDs, j.ID)
		}
		// Keep notifications already set up on this VM; otherwise take the old ones.
		if n, _, err := e.store.GetNotifications(defaultNotifications()); err == nil && !n.Telegram.Enabled && !n.Email.Enabled && !n.Healthchecks.Enabled {
			_ = e.store.SaveNotifications(x.Notifications, x.NotifySecrets)
		}
		s, _ := e.currentSettings()
		s.Timezone, s.LimitUploadKiB, s.LimitDownloadKiB, s.Verify = x.Settings.Timezone, x.Settings.LimitUploadKiB, x.Settings.LimitDownloadKiB, x.Settings.Verify
		if err := e.applySettings(s); err == nil {
			_ = e.store.SaveSettings(s)
		}
	}
	e.points.invalidate(kitDest.ID)
	e.reloadSchedule()
	return map[string]any{"destinationId": kitDest.ID, "jobIds": jobIDs}, nil
}
