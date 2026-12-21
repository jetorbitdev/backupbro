package check

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"backupbro/engine/internal/model"
)

func TestUnknownType(t *testing.T) {
	res := Run(context.Background(), "onedrive", model.DestConfig{}, nil, Options{})
	if res.OK || res.Error != "Jenis tujuan tidak dikenal" {
		t.Fatalf("got %+v", res)
	}
	if res.Messages == nil || res.At.IsZero() || res.At.Location() != time.UTC {
		t.Fatalf("Messages/At not set: %+v", res)
	}
}

func TestLocal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "repo")
	res := Run(context.Background(), model.DestLocal, model.DestConfig{Path: dir}, nil, Options{})
	if !res.OK || !res.CanWrite || !res.CanRead || !res.CanDelete || res.Error != "" {
		t.Fatalf("got %+v", res)
	}
	if res.Immutable || res.RepoInitialized || res.ObjectLock != nil {
		t.Fatalf("unexpected flags: %+v", res)
	}
	if len(res.Messages) == 0 || !strings.Contains(res.Messages[0], "tidak tahan ransomware") {
		t.Fatalf("messages: %v", res.Messages)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("test file left behind: %v %v", entries, err)
	}

	if err := os.WriteFile(filepath.Join(dir, "config"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	res = Run(context.Background(), model.DestLocal, model.DestConfig{Path: dir}, nil, Options{})
	if !res.OK || !res.RepoInitialized {
		t.Fatalf("expected initialized repo: %+v", res)
	}
}

func TestLocalValidation(t *testing.T) {
	for _, p := range []string{"", "relative/path"} {
		res := Run(context.Background(), model.DestLocal, model.DestConfig{Path: p}, nil, Options{})
		if res.OK || res.Error == "" || res.CanWrite {
			t.Fatalf("path %q: got %+v", p, res)
		}
	}
}

func TestLocalNotWritable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	res := Run(context.Background(), model.DestLocal, model.DestConfig{Path: dir}, nil, Options{})
	if res.OK || res.CanWrite || !strings.Contains(res.Error, "izin ditolak") {
		t.Fatalf("got %+v", res)
	}
}
