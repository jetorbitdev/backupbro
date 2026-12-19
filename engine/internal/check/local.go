package check

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"backupbro/engine/internal/model"
)

func probeLocal(_ context.Context, cfg model.DestConfig, _ model.Secrets, _ Options, res *model.CheckResult) error {
	dir := cfg.Path
	if dir == "" {
		return errors.New("Path folder wajib diisi.")
	}
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("Path folder harus absolut, misalnya /data/local-repo (sekarang %q).", dir)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("Folder %s tidak bisa dibuat: %s", dir, fsReason(err))
	}

	name := filepath.Join(dir, testFileName())
	content := testContent()
	if err := os.WriteFile(name, content, 0o600); err != nil {
		return fmt.Errorf("Tidak bisa menulis ke folder %s: %s", dir, fsReason(err))
	}
	res.CanWrite = true

	got, err := os.ReadFile(name)
	switch {
	case err != nil:
		fail(res, fmt.Sprintf("File uji tidak bisa dibaca: %s", fsReason(err)))
	case !bytes.Equal(got, content):
		fail(res, "Isi file uji yang dibaca berbeda dari yang ditulis.")
	default:
		res.CanRead = true
	}

	if err := os.Remove(name); err == nil {
		res.CanDelete = true
	} else {
		say(res, "File uji %s tidak bisa dihapus: %s", name, fsReason(err))
	}

	if _, err := os.Stat(filepath.Join(dir, "config")); err == nil {
		res.RepoInitialized = true
	}

	say(res, "Folder lokal di VM ini tidak tahan ransomware: penyerang yang menguasai VM bisa menghapusnya.")
	return nil
}
