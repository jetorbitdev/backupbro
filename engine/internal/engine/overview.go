package engine

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"backupbro/engine/internal/kit"
	"backupbro/engine/internal/labels"
	"backupbro/engine/internal/model"
	"backupbro/engine/internal/restic"
	"backupbro/engine/internal/sched"
)

// State is GET /v1/state.
func (e *Engine) State() (map[string]any, error) {
	ds, err := e.store.ListDestinations()
	if err != nil {
		return nil, err
	}
	jobs, err := e.store.ListJobs()
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"configured":             len(ds) > 0 && len(jobs) > 0,
		"destinations":           len(ds),
		"jobs":                   len(jobs),
		"recoveryKitConfirmedAt": e.kitConfirmedAt(),
	}, nil
}

// RuleItem is one letter of 3-2-1-1-0.
type RuleItem struct {
	Key    string `json:"key"`
	OK     bool   `json:"ok"`
	Label  string `json:"label"`
	Detail string `json:"detail"`
}

// Rule32110 is the 3-2-1-1-0 evaluation.
type Rule32110 struct {
	Score int        `json:"score"`
	Max   int        `json:"max"`
	Items []RuleItem `json:"items"`
}

var typeNames = map[string]string{model.DestS3: "S3", model.DestSFTP: "SFTP", model.DestFTP: "FTP", model.DestRest: "rest-server", model.DestLocal: "folder lokal", model.DestGDrive: "Google Drive"}

// mediaKey identifies the storage medium: type plus host/provider.
func mediaKey(d model.Destination) string {
	switch d.Type {
	case model.DestS3:
		return "s3|" + strings.ToLower(restic.EndpointURL(d.Config))
	case model.DestSFTP, model.DestFTP:
		return "ssh|" + strings.ToLower(d.Config.Host)
	case model.DestRest:
		return "rest|" + strings.ToLower(kit.StorageName(d.Type, d.Config))
	case model.DestGDrive:
		if d.Config.TeamDrive != "" {
			return "gdrive|" + d.Config.TeamDrive
		}
		return "gdrive"
	}
	return "local"
}

// ruleInput is what the 3-2-1-1-0 rule needs about one job.
type ruleInput struct {
	job         model.Job
	dests       []model.Destination // primary first
	verify      *checkResult        // last restic check of the primary
	restoreTest *checkResult        // last restore test of the primary
	lastRun     *model.Run
}

func evalJob(in ruleInput, now time.Time) []RuleItem {
	items := []RuleItem{
		{Key: "copies", Label: "3 salinan"},
		{Key: "media", Label: "2 media"},
		{Key: "offsite", Label: "1 offsite"},
		{Key: "immutable", Label: "1 immutable"},
		{Key: "errors", Label: "0 error"},
	}
	n := len(in.dests)
	if n >= 2 {
		items[0].OK, items[0].Detail = true, fmt.Sprintf("Data asli + %d tujuan backup", n)
	} else {
		items[0].Detail = "Data asli + 1 tujuan backup. Tambahkan tujuan salinan."
	}

	media := map[string]bool{}
	var mediaNames []string
	for _, d := range in.dests {
		k := mediaKey(d)
		if !media[k] {
			media[k] = true
			mediaNames = appendUnique(mediaNames, typeNames[d.Type])
		}
	}
	if len(media) >= 2 {
		items[1].OK = true
		if len(mediaNames) >= 2 {
			items[1].Detail = strings.Join(mediaNames, " dan ")
		} else {
			items[1].Detail = fmt.Sprintf("%d %s di penyedia berbeda", len(media), mediaNames[0])
		}
	} else {
		items[1].Detail = "Semua salinan di satu media"
	}

	for _, d := range in.dests {
		if d.Type != model.DestLocal {
			items[2].OK, items[2].Detail = true, d.Name+" di luar VM ini"
			break
		}
	}
	if !items[2].OK {
		items[2].Detail = "Semua backup ada di VM ini"
	}

	for _, d := range in.dests {
		if d.Check != nil && d.Check.Immutable {
			items[3].OK = true
			if p := kit.ProtectionDetail(d.Check); p != "" {
				items[3].Detail = strings.ToUpper(p[:1]) + p[1:]
				if d.Check.AppendOnly {
					items[3].Detail = "rest-server append-only"
				}
			} else {
				items[3].Detail = d.Name + " tidak bisa dihapus dari VM ini"
			}
			break
		}
	}
	if !items[3].OK {
		items[3].Detail = "Belum ada tujuan yang terbukti tidak bisa dihapus"
	}

	switch {
	case in.lastRun != nil && in.lastRun.Status == model.RunFailed:
		items[4].Detail = "Backup terakhir gagal"
	case in.verify == nil:
		items[4].Detail = "Verifikasi repository belum pernah dijalankan"
	case !in.verify.OK:
		items[4].Detail = "Verifikasi repository terakhir gagal"
	case in.restoreTest == nil:
		items[4].Detail = "Uji restore belum pernah dijalankan"
	case !in.restoreTest.OK:
		items[4].Detail = "Uji restore terakhir gagal"
	case now.Sub(in.restoreTest.At) > 35*24*time.Hour:
		items[4].Detail = "Uji restore terakhir lebih dari 35 hari lalu"
	default:
		items[4].OK, items[4].Detail = true, "Verifikasi dan uji restore terakhir lolos"
	}
	return items
}

// Evaluate32110 combines per-job results: a rule holds only if it holds for
// every enabled job; the detail of the first failing job is shown.
func Evaluate32110(inputs []ruleInput, now time.Time) Rule32110 {
	r := Rule32110{Max: 5}
	if len(inputs) == 0 {
		r.Items = evalJob(ruleInput{}, now)
		for i := range r.Items {
			r.Items[i].OK = false
			r.Items[i].Detail = "Belum ada jadwal backup"
		}
		return r
	}
	r.Items = evalJob(inputs[0], now)
	for _, in := range inputs[1:] {
		for i, it := range evalJob(in, now) {
			if r.Items[i].OK && !it.OK {
				r.Items[i] = it
				if len(inputs) > 1 {
					r.Items[i].Detail = in.job.Name + ": " + it.Detail
				}
			}
		}
	}
	for _, it := range r.Items {
		if it.OK {
			r.Score++
		}
	}
	return r
}

// JobSummary is a job without sources/hooks plus a sources label.
type JobSummary struct {
	ID                 string          `json:"id"`
	Name               string          `json:"name"`
	Template           string          `json:"template"`
	Description        string          `json:"description"`
	Enabled            bool            `json:"enabled"`
	Schedule           model.Schedule  `json:"schedule"`
	Retention          model.Retention `json:"retention"`
	DestinationID      string          `json:"destinationId"`
	CopyDestinationIDs []string        `json:"copyDestinationIds"`
	CreatedAt          time.Time       `json:"createdAt"`
	Last               *model.JobLast  `json:"last"`
	Next               *time.Time      `json:"next"`
	SourcesLabel       string          `json:"sourcesLabel"`
}

func summarize(j model.Job) JobSummary {
	return JobSummary{j.ID, j.Name, j.Template, j.Description, j.Enabled, j.Schedule, j.Retention,
		j.DestinationID, nonNil(j.CopyDestinationIDs), j.CreatedAt, j.Last, j.Next, sourcesLabel(j)}
}

func (e *Engine) result(key string) *checkResult {
	var r checkResult
	if ok, _ := e.store.GetKV(key, &r); ok {
		return &r
	}
	return nil
}

// Overview is GET /v1/overview.
func (e *Engine) Overview(ctx context.Context) (map[string]any, error) {
	now := time.Now()
	loc := e.Location()
	recs, err := e.store.ListJobs()
	if err != nil {
		return nil, err
	}
	dests, err := e.store.ListDestinations()
	if err != nil {
		return nil, err
	}
	destByID := map[string]model.Destination{}
	for _, d := range dests {
		destByID[d.ID] = d
	}
	last, err := e.store.LastFinishedRuns()
	if err != nil {
		return nil, err
	}

	var jobs []model.Job
	summaries := []JobSummary{}
	var inputs []ruleInput
	for _, r := range recs {
		j := e.jobView(r, last)
		jobs = append(jobs, j)
		summaries = append(summaries, summarize(j))
		if !j.Enabled {
			continue
		}
		in := ruleInput{job: j}
		for _, id := range append([]string{j.DestinationID}, j.CopyDestinationIDs...) {
			if d, ok := destByID[id]; ok {
				in.dests = append(in.dests, d)
			}
		}
		in.verify = e.result("verify:" + j.DestinationID)
		in.restoreTest = e.result("restoretest:" + j.DestinationID)
		if run, ok := last[j.ID]; ok {
			in.lastRun = &run
		}
		inputs = append(inputs, in)
	}

	// Last finished run and next scheduled run.
	var lastRun *model.Run
	for _, r := range last {
		if lastRun == nil || r.FinishedAt.After(*lastRun.FinishedAt) {
			r := r
			lastRun = &r
		}
	}
	var next map[string]any
	var nextAt time.Time
	active := 0
	for _, j := range jobs {
		if !j.Enabled {
			continue
		}
		active++
		if j.Next != nil && (nextAt.IsZero() || j.Next.Before(nextAt)) {
			nextAt = *j.Next
			next = map[string]any{"jobId": j.ID, "jobName": j.Name, "at": j.Next}
		}
	}
	if next != nil {
		next["activeJobs"] = active
	}

	// History of the last 7 days in the settings time zone.
	y, m, d := now.In(loc).Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, loc)
	start := today.AddDate(0, 0, -6)
	runs, err := e.store.RunsSince(start.Add(-time.Hour))
	if err != nil {
		return nil, err
	}
	days := make([]map[string]any, 7)
	idx := map[string]int{}
	for i := 0; i < 7; i++ {
		day := start.AddDate(0, 0, i).Format("2006-01-02")
		days[i] = map[string]any{"date": day, "success": 0, "failed": 0}
		idx[day] = i
	}
	succ, fail := 0, 0
	var lastFailure map[string]any
	for _, r := range runs {
		if r.FinishedAt == nil || r.StartedAt == nil {
			continue
		}
		i, ok := idx[r.StartedAt.In(loc).Format("2006-01-02")]
		if !ok {
			continue
		}
		switch r.Status {
		case model.RunSuccess:
			days[i]["success"] = days[i]["success"].(int) + 1
			succ++
		case model.RunFailed, model.RunPartial:
			days[i]["failed"] = days[i]["failed"].(int) + 1
			fail++
			recovered := false
			for _, later := range runs {
				if later.JobID == r.JobID && later.Status == model.RunSuccess && later.StartedAt != nil && later.StartedAt.After(*r.StartedAt) {
					recovered = true
					break
				}
			}
			lastFailure = map[string]any{"runId": r.ID, "jobName": r.JobName, "at": r.FinishedAt, "error": r.Error, "recovered": recovered}
		}
	}

	// Restore points from the snapshot caches (refreshed in the background).
	pointCount, pointJobs := 0, 0
	var bytes int64
	seenDest := map[string]bool{}
	for _, j := range jobs {
		snaps, ok, fresh := e.points.peek(j.DestinationID)
		if !fresh {
			id := j.DestinationID
			e.background(func(ctx context.Context) {
				ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
				defer cancel()
				_, _ = e.snapshots(ctx, id)
			})
		}
		if ok {
			if n := len(e.groupPoints(snaps, j.ID)); n > 0 {
				pointCount += n
				pointJobs++
			}
		}
		if d, ok := destByID[j.DestinationID]; ok && !seenDest[d.ID] && d.Stats != nil {
			seenDest[d.ID] = true
			bytes += d.Stats.Bytes
		}
	}

	var primary map[string]any
	if pd, err := e.kitDestination(""); err == nil {
		primary = map[string]any{"id": pd.ID, "name": pd.Name, "detail": destDetail(pd)}
	}

	immutable := false
	for _, in := range inputs {
		for _, d := range in.dests {
			if d.Check != nil && d.Check.Immutable {
				immutable = true
			}
		}
	}

	var lastRunView any
	if lastRun != nil {
		lastRunView = map[string]any{"id": lastRun.ID, "jobId": lastRun.JobID, "jobName": lastRun.JobName, "status": lastRun.Status,
			"startedAt": lastRun.StartedAt, "finishedAt": lastRun.FinishedAt, "durationMs": lastRun.DurationMs}
	}
	confirmed := e.kitConfirmedAt()
	kitView := map[string]any{"confirmedAt": confirmed, "daysAgo": nil, "due": true}
	if confirmed != nil {
		days := int(now.Sub(*confirmed).Hours() / 24)
		kitView["daysAgo"] = days
		kitView["due"] = days > 90
	}

	return map[string]any{
		"host":               map[string]any{"hostname": e.Hostname(), "os": e.osName},
		"protection":         e.protection(len(dests), jobs, last, lastRun, nextAt, immutable, now, loc),
		"lastRun":            lastRunView,
		"nextRun":            next,
		"restorePoints":      map[string]any{"count": pointCount, "jobs": pointJobs, "bytes": bytes},
		"primaryDestination": primary,
		"history":            map[string]any{"days": days, "success": succ, "failed": fail, "lastFailure": lastFailure},
		"rule32110":          Evaluate32110(inputs, now),
		"recoveryKit":        kitView,
		"notifications":      e.notificationSummary(),
		"jobs":               summaries,
	}, nil
}

func destDetail(d model.Destination) string {
	c := d.Check
	switch {
	case c == nil:
		return "Belum dicek"
	case c.Error != "":
		return "Bermasalah: " + c.Error
	case c.ObjectLock != nil && c.ObjectLock.Enabled && c.ObjectLock.Days > 0:
		return fmt.Sprintf("Object Lock aktif · %d hari", c.ObjectLock.Days)
	case c.AppendOnly:
		return "Append-only aktif"
	case c.Immutable:
		return "Tanpa izin hapus"
	}
	return "Terhubung"
}

func (e *Engine) protection(nDest int, jobs []model.Job, last map[string]model.Run, lastRun *model.Run, nextAt time.Time, immutable bool, now time.Time, loc *time.Location) map[string]any {
	p := map[string]any{"immutable": immutable}
	set := func(state, title, msg string) map[string]any {
		p["state"], p["title"], p["message"] = state, title, msg
		return p
	}
	if nDest == 0 || len(jobs) == 0 {
		return set("unconfigured", "Backup belum diatur", "Tambahkan tujuan backup dan jadwal supaya data Anda terlindungi.")
	}
	var enabled []model.Job
	for _, j := range jobs {
		if j.Enabled {
			enabled = append(enabled, j)
		}
	}
	if len(enabled) == 0 {
		return set("warning", "Semua jadwal dijeda", "Tidak ada backup yang akan berjalan sampai jadwal diaktifkan lagi.")
	}
	nextText := ""
	if !nextAt.IsZero() {
		nextText = " Backup berikutnya " + labels.When(nextAt, now, loc) + "."
	}
	var failed, partial, warned []string
	var failRun *model.Run
	for _, j := range enabled {
		r, ok := last[j.ID]
		if !ok {
			continue
		}
		switch r.Status {
		case model.RunFailed:
			failed = append(failed, j.Name)
			if failRun == nil {
				r := r
				failRun = &r
			}
		case model.RunPartial:
			partial = append(partial, j.Name)
		case model.RunSuccess:
			if len(r.Warnings) > 0 {
				warned = append(warned, j.Name)
			}
		}
	}
	if len(failed) > 0 {
		msg := fmt.Sprintf("%s gagal %s", failRun.JobName, labels.When(*failRun.FinishedAt, now, loc))
		if failRun.Error != "" {
			msg += ": " + failRun.Error
		}
		return set("danger", "Backup terakhir gagal", msg+"."+nextText)
	}
	for _, j := range enabled {
		r, ok := last[j.ID]
		if !ok || r.FinishedAt == nil || e.queue.Has("job:"+j.ID) {
			continue
		}
		// Overdue: the first activation after the last run passed over an
		// hour ago without a new run finishing.
		if due, ok := sched.Next(j.Schedule.Cron, *r.FinishedAt, loc); ok && now.Sub(due) > time.Hour {
			return set("warning", "Backup terlambat", fmt.Sprintf("%s seharusnya berjalan %s, tapi belum ada backup baru. Backup terakhir %s.", j.Name, labels.When(due, now, loc), labels.When(*r.FinishedAt, now, loc)))
		}
	}
	if len(partial) > 0 {
		return set("warning", "Sebagian data tidak ikut dibackup", fmt.Sprintf("Backup terakhir %s selesai sebagian. Buka log untuk melihat yang gagal.%s", strings.Join(partial, ", "), nextText))
	}
	if len(warned) > 0 {
		return set("warning", "Retention tidak berjalan", fmt.Sprintf("Backup terakhir %s berhasil, tapi restore point lama belum terhapus, jadi storage bisa penuh. Buka log untuk melihat penyebabnya.%s", strings.Join(warned, ", "), nextText))
	}
	if lastRun == nil {
		return set("warning", "Belum ada backup yang selesai", "Jadwal sudah diatur."+nextText+" Anda juga bisa menekan Backup sekarang.")
	}
	return set("ok", "Data Anda terlindungi", "Backup terakhir berhasil "+labels.When(*lastRun.FinishedAt, now, loc)+"."+nextText)
}

func (e *Engine) notificationSummary() []map[string]any {
	n, _, err := e.store.GetNotifications(defaultNotifications())
	if err != nil {
		return []map[string]any{}
	}
	detail := func(enabled bool, mode string) string {
		if !enabled {
			return "Nonaktif"
		}
		if mode == "failures" {
			return "Aktif · hanya gagal"
		}
		return "Aktif"
	}
	out := []map[string]any{
		{"key": "telegram", "label": "Telegram", "enabled": n.Telegram.Enabled, "detail": detail(n.Telegram.Enabled, n.Telegram.Mode)},
		{"key": "email", "label": "Email", "enabled": n.Email.Enabled, "detail": detail(n.Email.Enabled, n.Email.Mode)},
		{"key": "discord", "label": "Discord", "enabled": n.Discord.Enabled, "detail": detail(n.Discord.Enabled, n.Discord.Mode)},
		{"key": "webhook", "label": "Webhook", "enabled": n.Webhook.Enabled, "detail": detail(n.Webhook.Enabled, n.Webhook.Mode)},
	}
	hc := map[string]any{"key": "healthchecks", "label": "Dead man's switch", "enabled": n.Healthchecks.Enabled,
		"detail": detail(n.Healthchecks.Enabled, ""), "lastPingAt": n.Healthchecks.LastPingAt}
	if n.Healthchecks.Enabled && n.Healthchecks.LastPingOK != nil && !*n.Healthchecks.LastPingOK {
		hc["detail"] = "Ping terakhir gagal"
	}
	out = append(out, hc)
	sort.SliceStable(out, func(i, j int) bool { return out[i]["enabled"].(bool) && !out[j]["enabled"].(bool) })
	return out
}
