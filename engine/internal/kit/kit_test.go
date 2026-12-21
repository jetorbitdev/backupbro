package kit

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"backupbro/engine/internal/model"
)

func TestPasswordFormat(t *testing.T) {
	re := regexp.MustCompile(`^[a-z]+-[a-z]+-[2-9][A-Z]-[a-z]+-[a-z]+-[1-9][0-9]$`)
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		p := Password()
		if !re.MatchString(p) {
			t.Fatalf("format password salah: %q", p)
		}
		if seen[p] {
			t.Fatalf("password berulang: %q", p)
		}
		seen[p] = true
	}
}

func TestTextRoundTrip(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Jakarta")
	k := Kit{
		Type:         model.DestS3,
		Config:       model.DestConfig{Endpoint: "s3.us-west-004.backblazeb2.com", Bucket: "backupbro-toko", Region: "us-west-004", Provider: "b2"},
		RepoPassword: "tebing-mangga-7Q-sepatu-arus-41",
		Hostname:     "vps-toko-01",
		CreatedAt:    time.Date(2026, 12, 15, 2, 0, 0, 0, time.UTC),
		Secrets:      model.Secrets{"accessKeyId": "K1", "secretAccessKey": "S1"},
	}
	chk := &model.CheckResult{ObjectLock: &model.ObjectLock{Enabled: true, Mode: "COMPLIANCE", Days: 30}, Immutable: true}
	text, err := Text(k, "s3:https://s3.us-west-004.backblazeb2.com/backupbro-toko", chk, loc)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"BACKUPBRO RECOVERY KIT\n",
		"Alamat backup: s3:https://s3.us-west-004.backblazeb2.com/backupbro-toko\n",
		"Jenis storage: Backblaze B2 (Object Lock 30 hari)\n",
		"Password backup: tebing-mangga-7Q-sepatu-arus-41\n",
		"Dibuat: 15 Des 2026 dari vps-toko-01\n",
		"-----BEGIN BACKUPBRO KIT-----\n",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("teks kit tidak memuat %q:\n%s", want, text)
		}
	}
	got, err := Parse("tempelan dari email:\r\n" + strings.ReplaceAll(text, "\n", "\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != k.Type || got.Config != k.Config || got.RepoPassword != k.RepoPassword || got.Hostname != k.Hostname ||
		!got.CreatedAt.Equal(k.CreatedAt) || got.Secrets["secretAccessKey"] != "S1" {
		t.Fatalf("hasil parse berbeda: %+v", got)
	}
	if len(NeedsSecrets(got)) != 0 {
		t.Fatalf("kit dengan kredensial tidak butuh rahasia: %v", NeedsSecrets(got))
	}
}

func TestParseLinesOnly(t *testing.T) {
	// Exactly what the design shows, without the base64 block.
	text := `BACKUPBRO RECOVERY KIT
Alamat backup: s3:s3.us-west-004.backblazeb2.com/backupbro-toko
Jenis storage: Backblaze B2 (Object Lock 30 hari)
Password backup: tebing-mangga-7Q-sepatu-arus-41
Dibuat: 15 Des 2026 dari vps-toko-01`
	k, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	want := model.DestConfig{Endpoint: "s3.us-west-004.backblazeb2.com", Bucket: "backupbro-toko", Region: "us-west-004", Provider: "b2"}
	if k.Type != model.DestS3 || k.Config != want || k.RepoPassword != "tebing-mangga-7Q-sepatu-arus-41" || k.Hostname != "vps-toko-01" {
		t.Fatalf("parse: %+v", k)
	}
	if k.CreatedAt.Year() != 2026 || k.CreatedAt.Month() != 12 || k.CreatedAt.Day() != 15 {
		t.Fatalf("tanggal: %v", k.CreatedAt)
	}
	if n := NeedsSecrets(k); len(n) != 2 || n[0] != "accessKeyId" {
		t.Fatalf("needsSecrets: %v", n)
	}
}

func TestFromAddress(t *testing.T) {
	cases := []struct {
		addr string
		typ  string
		cfg  model.DestConfig
	}{
		{"s3:https://s3.eu-central-1.wasabisys.com/b/pre/fix", model.DestS3, model.DestConfig{Endpoint: "s3.eu-central-1.wasabisys.com", Bucket: "b", Prefix: "pre/fix", Region: "eu-central-1", Provider: "wasabi"}},
		{"s3:https://0123abcd.r2.cloudflarestorage.com/backup/vps1", model.DestS3, model.DestConfig{Endpoint: "0123abcd.r2.cloudflarestorage.com", Bucket: "backup", Prefix: "vps1", Region: "auto", Provider: "r2"}},
		{"s3:http://minio.lan:9000/bucket", model.DestS3, model.DestConfig{Endpoint: "http://minio.lan:9000", Bucket: "bucket", Provider: "other"}},
		{"sftp:backup@10.0.0.5:/srv/restic", model.DestSFTP, model.DestConfig{Host: "10.0.0.5", Port: 22, User: "backup", Path: "/srv/restic"}},
		{"sftp://backup@10.0.0.5:2222//srv/restic", model.DestSFTP, model.DestConfig{Host: "10.0.0.5", Port: 2222, User: "backup", Path: "/srv/restic"}},
		{"ftp://u@ftp.example.com:21/backupbro", model.DestFTP, model.DestConfig{Host: "ftp.example.com", Port: 21, User: "u", Path: "/backupbro"}},
		{"rest:https://toko:rahasia@backup.example.com:8000/toko", model.DestRest, model.DestConfig{URL: "https://backup.example.com:8000/toko", User: "toko"}},
		{"/data/local-repo", model.DestLocal, model.DestConfig{Path: "/data/local-repo"}},
		{"gdrive:backupbro/vps-toko-01", model.DestGDrive, model.DestConfig{Path: "backupbro/vps-toko-01"}},
		{"gdrive:", model.DestGDrive, model.DestConfig{Path: "backupbro"}},
	}
	for _, c := range cases {
		typ, cfg, err := FromAddress(c.addr)
		if err != nil || typ != c.typ || cfg != c.cfg {
			t.Errorf("%s → %s %+v %v; harap %s %+v", c.addr, typ, cfg, err, c.typ, c.cfg)
		}
	}
	if _, _, err := FromAddress("rclone:bbftp:/x"); err == nil {
		t.Error("alamat rclone harus ditolak dengan penjelasan")
	}
	if _, err := Parse("bukan recovery kit"); err != ErrInvalid {
		t.Errorf("teks acak: %v", err)
	}
}

func TestGDriveRoundTrip(t *testing.T) {
	tok := `{"access_token":"ya29","token_type":"Bearer","refresh_token":"1//rt","expiry":"2026-12-21T14:42:45+07:00"}`
	k := Kit{
		Type:         model.DestGDrive,
		Config:       model.DestConfig{Path: "backupbro/vps-toko-01", RootFolderID: "1AbC", TeamDrive: "0AXyz", ClientID: "cid.apps.googleusercontent.com"},
		RepoPassword: "tebing-mangga-7Q-sepatu-arus-41",
		Hostname:     "vps-toko-01",
		CreatedAt:    time.Date(2026, 12, 15, 2, 0, 0, 0, time.UTC),
		Secrets:      model.Secrets{"token": tok, "clientSecret": "cs"},
	}
	text, err := Text(k, "gdrive:backupbro/vps-toko-01", &model.CheckResult{}, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "Alamat backup: gdrive:backupbro/vps-toko-01\n") || !strings.Contains(text, "Jenis storage: Google Drive\n") {
		t.Fatalf("teks:\n%s", text)
	}
	got, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != model.DestGDrive || got.Config != k.Config || got.Secrets["token"] != tok || got.Secrets["clientSecret"] != "cs" {
		t.Fatalf("parse: %+v", got)
	}
	if n := NeedsSecrets(got); len(n) != 0 {
		t.Fatalf("needsSecrets: %v", n)
	}
	if StorageName(got.Type, got.Config) != "Google Drive" {
		t.Fatal(StorageName(got.Type, got.Config))
	}

	// Without credentials the token is asked for.
	k.Secrets = nil
	text, _ = Text(k, "gdrive:backupbro/vps-toko-01", nil, time.UTC)
	got, err = Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	if n := NeedsSecrets(got); len(n) != 1 || n[0] != "token" {
		t.Fatalf("needsSecrets: %v", n)
	}
	// Address lines alone still give the folder.
	got, err = Parse("Alamat backup: gdrive:backupbro/vps-toko-01\nPassword backup: pw\n")
	if err != nil || got.Type != model.DestGDrive || got.Config.Path != "backupbro/vps-toko-01" {
		t.Fatalf("baris saja: %+v %v", got, err)
	}
}
