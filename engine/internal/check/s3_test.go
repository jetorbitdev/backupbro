package check

import (
	"context"
	"strings"
	"testing"

	"backupbro/engine/internal/model"
)

func TestS3Validation(t *testing.T) {
	keys := model.Secrets{"accessKeyId": "AK", "secretAccessKey": "SK"}
	cases := []struct {
		name string
		cfg  model.DestConfig
		sec  model.Secrets
		want string
	}{
		{"no endpoint", model.DestConfig{Bucket: "b"}, keys, "Endpoint S3 wajib diisi"},
		{"scheme only", model.DestConfig{Endpoint: "https://", Bucket: "b"}, keys, "Endpoint S3 wajib diisi"},
		{"no bucket", model.DestConfig{Endpoint: "s3.example.com"}, keys, "Nama bucket wajib diisi"},
		{"no keys", model.DestConfig{Endpoint: "s3.example.com", Bucket: "b"}, nil, "Access key ID"},
		{"no secret", model.DestConfig{Endpoint: "s3.example.com", Bucket: "b"}, model.Secrets{"accessKeyId": "AK"}, "Access key ID"},
	}
	for _, c := range cases {
		res := Run(context.Background(), model.DestS3, c.cfg, c.sec, Options{})
		if res.OK || !strings.Contains(res.Error, c.want) {
			t.Errorf("%s: got %+v", c.name, res)
		}
	}
}

func TestParseS3Endpoint(t *testing.T) {
	cases := []struct {
		in     string
		host   string
		secure bool
	}{
		{"s3.us-west-004.backblazeb2.com", "s3.us-west-004.backblazeb2.com", true},
		{"minio.local:9000", "minio.local:9000", true},
		{"https://s3.wasabisys.com/", "s3.wasabisys.com", true},
		{"HTTP://10.0.0.5:9000", "10.0.0.5:9000", false},
		{" http://minio:9000/some/path ", "minio:9000", false},
	}
	for _, c := range cases {
		host, secure, err := parseS3Endpoint(c.in)
		if err != nil || host != c.host || secure != c.secure {
			t.Errorf("parseS3Endpoint(%q) = %q, %v, %v; want %q, %v", c.in, host, secure, err, c.host, c.secure)
		}
	}
}

func TestS3Key(t *testing.T) {
	cases := map[string][]string{
		".backupbro-check/abc":      {"", ".backupbro-check", "abc"},
		"toko/.backupbro-check/abc": {"toko", ".backupbro-check", "abc"},
		"a/b/.backupbro-check/abc":  {"/a/b/", ".backupbro-check", "abc"},
		"config":                    {"", "config"},
		"repo/config":               {"repo//", "config"},
	}
	for want, parts := range cases {
		if got := s3Key(parts...); got != want {
			t.Errorf("s3Key(%q) = %q; want %q", parts, got, want)
		}
	}
}
