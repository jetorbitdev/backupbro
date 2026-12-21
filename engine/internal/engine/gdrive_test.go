package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"backupbro/engine/internal/gdrive"
	"backupbro/engine/internal/model"
)

func TestNormalizeGDrive(t *testing.T) {
	cases := map[string]string{"": "backupbro", " / ": "backupbro", "/backupbro/vps-toko-01/": "backupbro/vps-toko-01", "Cadangan": "Cadangan"}
	for in, want := range cases {
		c := model.DestConfig{Path: in, RootFolderID: " 1AbC ", TeamDrive: " 0AXyz", ClientID: "cid "}
		if err := normalizeDest(model.DestGDrive, &c); err != nil {
			t.Fatal(err)
		}
		if c.Path != want || c.RootFolderID != "1AbC" || c.TeamDrive != "0AXyz" || c.ClientID != "cid" {
			t.Errorf("%q → %+v", in, c)
		}
	}
	v := model.DestConfig{Path: "backupbro", Host: "x"}.View(model.DestGDrive)
	if len(v) != 4 || v["path"] != "backupbro" || v["rootFolderId"] != "" || v["teamDrive"] != "" || v["clientId"] != "" {
		t.Fatalf("view: %v", v)
	}
}

func TestValidateGDriveSecrets(t *testing.T) {
	if err := validateSecrets(model.DestGDrive, model.Secrets{"token": `{"access_token":"a","refresh_token":"1//r"}`}); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{"", "bukan json", `{"access_token":"a"}`} {
		err := validateSecrets(model.DestGDrive, model.Secrets{"token": tok})
		var ee *Error
		if !errors.As(err, &ee) || ee.Status != 400 || !strings.Contains(ee.Msg, "Hubungkan ulang akun Google") {
			t.Errorf("%q: %v", tok, err)
		}
	}
	d := model.Destination{Secrets: model.Secrets{"token": "t", "clientSecret": "c", "repoPassword": "p"}}
	if k := d.SecretKeys(); len(k) != 2 || k[0] != "token" || k[1] != "clientSecret" {
		t.Fatalf("secretKeys: %v", k)
	}
}

func TestGDriveRule(t *testing.T) {
	gd := model.Destination{ID: "g", Name: "Google Drive", Type: model.DestGDrive, Config: model.DestConfig{Path: "backupbro"}, Check: &model.CheckResult{CanDelete: true}}
	local := model.Destination{ID: "l", Name: "Disk", Type: model.DestLocal, Config: model.DestConfig{Path: "/data/repo"}}
	m := ruleMap(Evaluate32110([]ruleInput{{job: model.Job{Name: "Web"}, dests: []model.Destination{local, gd}}}, time.Now()))
	if !m["media"].OK || m["media"].Detail != "folder lokal dan Google Drive" || !m["offsite"].OK || m["immutable"].OK {
		t.Fatalf("rule: %+v", m)
	}
	team := gd
	team.Config.TeamDrive = "0AB"
	if mediaKey(gd) == mediaKey(team) {
		t.Fatal("shared drive harus media berbeda")
	}
}

func TestGDriveAuthFinishErrors(t *testing.T) {
	e := &Engine{gauth: &gdrive.Authorizer{}}
	_, err := e.GDriveAuthFinish(context.Background(), GDriveFinishInput{SessionID: "x", RedirectURL: "code=1"})
	var ee *Error
	if !errors.As(err, &ee) || ee.Status != 404 || ee.Code != "gdrive_session_expired" {
		t.Fatalf("%v", err)
	}
	e = &Engine{gauth: &gdrive.Authorizer{Bin: "/nonexistent/rclone"}}
	_, err = e.GDriveAuthStart(context.Background(), GDriveStartInput{})
	if !errors.As(err, &ee) || ee.Code != "gdrive_auth_unavailable" || !strings.Contains(ee.Msg, "rclone") {
		t.Fatalf("%v", err)
	}
}
