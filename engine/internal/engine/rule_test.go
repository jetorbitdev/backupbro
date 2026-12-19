package engine

import (
	"testing"
	"time"

	"backupbro/engine/internal/model"
)

func ruleMap(r Rule32110) map[string]RuleItem {
	m := map[string]RuleItem{}
	for _, it := range r.Items {
		m[it.Key] = it
	}
	return m
}

func TestEvaluate32110(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	b2 := model.Destination{ID: "d1", Name: "Backblaze B2", Type: model.DestS3,
		Config: model.DestConfig{Endpoint: "s3.us-west-004.backblazeb2.com", Bucket: "x"},
		Check:  &model.CheckResult{Immutable: true, ObjectLock: &model.ObjectLock{Enabled: true, Mode: "COMPLIANCE", Days: 30}}}
	sftp := model.Destination{ID: "d2", Name: "Server cadangan", Type: model.DestSFTP, Config: model.DestConfig{Host: "10.0.0.9"}, Check: &model.CheckResult{CanDelete: true}}
	local := model.Destination{ID: "d3", Name: "Disk", Type: model.DestLocal, Config: model.DestConfig{Path: "/data/repo"}, Check: &model.CheckResult{CanDelete: true}}
	ok := &checkResult{At: now.Add(-24 * time.Hour), OK: true}
	success := &model.Run{Status: model.RunSuccess}

	full := Evaluate32110([]ruleInput{{job: model.Job{Name: "Web"}, dests: []model.Destination{b2, sftp}, verify: ok, restoreTest: ok, lastRun: success}}, now)
	if full.Score != 5 || full.Max != 5 {
		t.Fatalf("harap 5/5: %+v", full)
	}
	m := ruleMap(full)
	if m["media"].Detail != "S3 dan SFTP" || m["immutable"].Detail != "Object Lock 30 hari" || m["copies"].Detail != "Data asli + 2 tujuan backup" || m["offsite"].Detail != "Backblaze B2 di luar VM ini" {
		t.Fatalf("detail: %+v", full.Items)
	}

	onlyLocal := Evaluate32110([]ruleInput{{job: model.Job{Name: "Web"}, dests: []model.Destination{local}, lastRun: success}}, now)
	m = ruleMap(onlyLocal)
	if onlyLocal.Score != 0 || m["errors"].Detail != "Verifikasi repository belum pernah dijalankan" {
		t.Fatalf("lokal saja: %+v", onlyLocal)
	}

	// Two S3 providers count as two media; an old restore test fails "0 error".
	wasabi := model.Destination{ID: "d4", Name: "Wasabi", Type: model.DestS3, Config: model.DestConfig{Endpoint: "s3.wasabisys.com", Bucket: "y"}}
	stale := &checkResult{At: now.Add(-40 * 24 * time.Hour), OK: true}
	r := Evaluate32110([]ruleInput{{job: model.Job{Name: "Web"}, dests: []model.Destination{b2, wasabi}, verify: ok, restoreTest: stale, lastRun: success}}, now)
	m = ruleMap(r)
	if !m["media"].OK || m["errors"].OK || m["errors"].Detail != "Uji restore terakhir lebih dari 35 hari lalu" {
		t.Fatalf("dua provider S3: %+v", r.Items)
	}

	// A rule holds only when it holds for every job.
	multi := Evaluate32110([]ruleInput{
		{job: model.Job{Name: "Web"}, dests: []model.Destination{b2, sftp}, verify: ok, restoreTest: ok, lastRun: success},
		{job: model.Job{Name: "Docker"}, dests: []model.Destination{b2}, verify: ok, restoreTest: ok, lastRun: &model.Run{Status: model.RunFailed}},
	}, now)
	m = ruleMap(multi)
	if m["copies"].OK || m["copies"].Detail != "Docker: Data asli + 1 tujuan backup. Tambahkan tujuan salinan." || m["errors"].OK || multi.Score != 2 {
		t.Fatalf("multi job: %+v", multi)
	}

	if none := Evaluate32110(nil, now); none.Score != 0 || len(none.Items) != 5 {
		t.Fatalf("tanpa jadwal: %+v", none)
	}
}
