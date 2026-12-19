package restic

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"backupbro/engine/internal/model"
)

func envMap(env []string) map[string]string {
	m := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = v
	}
	return m
}

func TestOpenS3PrimaryAndSecondary(t *testing.T) {
	c := New("restic", "rclone", t.TempDir(), t.TempDir(), t.TempDir())
	d := model.Destination{Type: model.DestS3, Config: model.DestConfig{Endpoint: "s3.us-west-004.backblazeb2.com", Bucket: "toko", Prefix: "vps1", Region: "us-west-004", Provider: "b2"},
		Secrets: model.Secrets{"repoPassword": "pw", "accessKeyId": "AK", "secretAccessKey": "SK"}}
	r, err := c.Open(context.Background(), d, false)
	if err != nil {
		t.Fatal(err)
	}
	env := envMap(r.Env)
	if r.URL != "s3:https://s3.us-west-004.backblazeb2.com/toko/vps1" || env["AWS_ACCESS_KEY_ID"] != "AK" || env["AWS_DEFAULT_REGION"] != "us-west-004" {
		t.Fatalf("primary: %s %v", r.URL, r.Env)
	}
	r2, err := c.Open(context.Background(), d, true)
	if err != nil {
		t.Fatal(err)
	}
	env = envMap(r2.Env)
	if r2.URL != "rclone:bbdst:toko/vps1" || env["RCLONE_CONFIG_BBDST_TYPE"] != "s3" || env["RCLONE_CONFIG_BBDST_SECRET_ACCESS_KEY"] != "SK" || env["AWS_ACCESS_KEY_ID"] != "" {
		t.Fatalf("secondary: %s %v", r2.URL, r2.Env)
	}
}

func TestOpenSFTPKeyWritesTempFile(t *testing.T) {
	tmp := t.TempDir()
	c := New("restic", "rclone", t.TempDir(), tmp, "/data")
	d := model.Destination{Type: model.DestSFTP, Config: model.DestConfig{Host: "10.0.0.5", Port: 2222, User: "backup", Path: "/srv/restic"},
		Secrets: model.Secrets{"repoPassword": "pw", "privateKey": "-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----"}}
	r, err := c.Open(context.Background(), d, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.URL != "sftp:backup@10.0.0.5:/srv/restic" || len(r.Opts) != 2 || !strings.Contains(r.Opts[1], "ssh -p 2222 -i ") ||
		!strings.Contains(r.Opts[1], "UserKnownHostsFile=/data/known_hosts") || !strings.HasSuffix(r.Opts[1], "backup@10.0.0.5 -s sftp") {
		t.Fatalf("sftp: %s %v", r.URL, r.Opts)
	}
	entries, _ := os.ReadDir(tmp)
	if len(entries) != 1 {
		t.Fatalf("harap 1 file kunci, ada %d", len(entries))
	}
	fi, _ := entries[0].Info()
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode kunci %v", fi.Mode().Perm())
	}
	r.Close()
	if entries, _ = os.ReadDir(tmp); len(entries) != 0 {
		t.Fatal("file kunci tidak dihapus")
	}
	if Address(d.Type, d.Config) != "sftp://backup@10.0.0.5:2222/srv/restic" {
		t.Fatalf("alamat: %s", Address(d.Type, d.Config))
	}
}

func TestOpenRestAndFTP(t *testing.T) {
	c := New("restic", "rclone", t.TempDir(), t.TempDir(), t.TempDir())
	d := model.Destination{Type: model.DestRest, Config: model.DestConfig{URL: "https://backup.example.com:8000/toko", User: "toko"},
		Secrets: model.Secrets{"repoPassword": "pw", "password": "p@ss"}}
	r, err := c.Open(context.Background(), d, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.URL != "rest:https://toko:p%40ss@backup.example.com:8000/toko" {
		t.Fatalf("rest: %s", r.URL)
	}
	if Address(d.Type, d.Config) != "rest:https://backup.example.com:8000/toko" {
		t.Fatal("alamat rest tidak boleh memuat password")
	}
	if _, err := exec.LookPath("rclone"); err != nil {
		t.Skip("rclone tidak ada")
	}
	f := model.Destination{Type: model.DestFTP, Config: model.DestConfig{Host: "ftp.example.com", Port: 21, User: "u", Path: "backupbro", TLS: true},
		Secrets: model.Secrets{"repoPassword": "pw", "password": "rahasia"}}
	r, err = c.Open(context.Background(), f, false)
	if err != nil {
		t.Fatal(err)
	}
	env := envMap(r.Env)
	if r.URL != "rclone:bbsrc:backupbro" || env["RCLONE_CONFIG_BBSRC_TYPE"] != "ftp" || env["RCLONE_CONFIG_BBSRC_EXPLICIT_TLS"] != "true" ||
		env["RCLONE_CONFIG_BBSRC_PASS"] == "" || env["RCLONE_CONFIG_BBSRC_PASS"] == "rahasia" {
		t.Fatalf("ftp: %s %v", r.URL, r.Env)
	}
}
