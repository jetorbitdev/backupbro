package secret

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestKeyAndSeal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.key")
	k1, err := LoadOrCreateKey(path)
	if err != nil || len(k1) != 32 {
		t.Fatalf("buat key: %v", err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode key %v", fi.Mode().Perm())
	}
	k2, _ := LoadOrCreateKey(path)
	if !bytes.Equal(k1, k2) {
		t.Fatal("key berubah saat dibaca ulang")
	}
	box, _ := New(k1)
	a, b := box.Seal([]byte("rahasia")), box.Seal([]byte("rahasia"))
	if bytes.Equal(a, b) || bytes.Contains(a, []byte("rahasia")) {
		t.Fatal("nonce tidak acak atau plaintext bocor")
	}
	if p, err := box.Open(a); err != nil || string(p) != "rahasia" {
		t.Fatalf("open: %q %v", p, err)
	}
	a[len(a)-1] ^= 1
	if _, err := box.Open(a); err == nil {
		t.Fatal("data rusak harus ditolak")
	}
	other, _ := New(bytes.Repeat([]byte{7}, 32))
	if _, err := other.Open(b); err == nil {
		t.Fatal("key lain tidak boleh bisa membuka")
	}
}
