package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"backupbro/engine/internal/model"
)

func TestSecretsEncryptedAndMasked(t *testing.T) {
	e := newTestEngine(t, t.TempDir())
	d := localDest(t, e, "Lokal", filepath.Join(t.TempDir(), "repo"), "password-repo-rahasia")
	job, err := e.CreateJob(JobInput{
		Job: model.Job{Name: "DB", Template: "mysql", DestinationID: d.ID, Sources: model.Sources{
			Databases: []model.Database{{Name: "toko_db", Type: "mysql", Host: "127.0.0.1", User: "root", Database: "toko_db",
				SSH: &model.SSHTarget{Host: "10.0.0.5", Port: 22, User: "root"}}},
		}},
		Secrets: &model.JobSecrets{
			Databases:   map[string]model.Secrets{"toko_db": {"password": "db-pass-rahasia"}},
			DatabaseSSH: map[string]model.Secrets{"toko_db": {"privateKey": "KUNCI-SSH-RAHASIA"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ss := job.Sources.Databases[0].SecretsSet
	if len(ss) != 2 || ss[0] != "password" || ss[1] != "sshPrivateKey" {
		t.Fatalf("secretsSet: %v", ss)
	}
	_, err = e.UpdateNotifications(NotificationsInput{
		Notifications: model.Notifications{Telegram: model.TelegramConfig{Enabled: true, ChatID: "1", Mode: "all"}},
		Secrets:       model.NotifySecrets{Telegram: model.Secrets{"botToken": "BOT-TOKEN-RAHASIA"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Nothing returned by the read endpoints contains a secret value.
	dv, _ := e.Destination(d.ID)
	jv, _ := e.Job(job.ID)
	nv, _ := e.Notifications()
	out, _ := json.Marshal([]any{dv, jv, nv})
	for _, s := range []string{"password-repo-rahasia", "db-pass-rahasia", "KUNCI-SSH-RAHASIA", "BOT-TOKEN-RAHASIA"} {
		if strings.Contains(string(out), s) {
			t.Fatalf("respons GET membocorkan %q", s)
		}
	}
	if !strings.Contains(string(out), `"secretsSet":["botToken"]`) || !dv.RepoPasswordSet {
		t.Fatalf("secretsSet tidak muncul: %s", out)
	}

	// Nor does the database file.
	db, err := sql.Open("sqlite", filepath.Join(e.cfg.DataDir, "engine.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{"SELECT CAST(secrets AS TEXT) FROM destinations", "SELECT CAST(secrets AS TEXT) FROM jobs", "SELECT CAST(secrets AS TEXT) FROM notifications"} {
		var raw sql.NullString
		if err := db.QueryRow(q).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(raw.String, "rahasia") || strings.Contains(raw.String, "RAHASIA") {
			t.Fatalf("rahasia tersimpan tanpa enkripsi: %s", q)
		}
	}

	// PUT with empty secrets keeps the old values.
	in := JobInput{Job: jv, Secrets: &model.JobSecrets{Databases: map[string]model.Secrets{"toko_db": {"password": ""}}}}
	if _, err := e.UpdateJob(job.ID, in); err != nil {
		t.Fatal(err)
	}
	rec, _ := e.store.GetJob(job.ID)
	if rec.Secrets.Databases["toko_db"]["password"] != "db-pass-rahasia" || rec.Secrets.DatabaseSSH["toko_db"]["privateKey"] != "KUNCI-SSH-RAHASIA" {
		t.Fatalf("rahasia hilang setelah PUT: %+v", rec.Secrets)
	}
	if _, err := e.UpdateDestination(context.Background(), d.ID, DestinationInput{Name: "Lokal 2", Config: model.DestConfig{Path: d.Config["path"].(string)}}); err != nil {
		t.Fatal(err)
	}
	sd, _ := e.store.GetDestination(d.ID)
	if sd.Secrets["repoPassword"] != "password-repo-rahasia" || sd.Name != "Lokal 2" {
		t.Fatalf("password repo hilang setelah PUT: %+v", sd)
	}
	_, err = e.UpdateDestination(context.Background(), d.ID, DestinationInput{Config: model.DestConfig{Path: d.Config["path"].(string)}, Secrets: model.Secrets{"repoPassword": "salah"}})
	if apiCode(err) != "wrong_repo_password" {
		t.Fatalf("ganti ke password salah harus ditolak: %v", err)
	}
	ns, sec, _ := e.store.GetNotifications(defaultNotifications())
	if _, err := e.UpdateNotifications(NotificationsInput{Notifications: ns}); err != nil || sec.Telegram["botToken"] != "BOT-TOKEN-RAHASIA" {
		t.Fatalf("token bot hilang: %v", err)
	}
	if _, sec, _ = e.store.GetNotifications(defaultNotifications()); sec.Telegram["botToken"] != "BOT-TOKEN-RAHASIA" {
		t.Fatal("token bot hilang setelah PUT kosong")
	}
}
