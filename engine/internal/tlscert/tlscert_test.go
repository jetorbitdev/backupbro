package tlscert

import (
	"os"
	"testing"
)

func TestEnsure(t *testing.T) {
	dir := t.TempDir()
	cert, key, err := Ensure(dir, []string{"203.0.113.7", "backup.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(key)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("key mode %v", st.Mode().Perm())
	}
	c, err := load(cert)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"203.0.113.7", "backup.example.com", "localhost", "127.0.0.1"} {
		if err := c.VerifyHostname(h); err != nil {
			t.Fatalf("%s: %v", h, err)
		}
	}
	fp := Fingerprint(cert)
	// Same hosts: kept. New host: regenerated.
	if _, _, err := Ensure(dir, []string{"backup.example.com", "203.0.113.7"}); err != nil || Fingerprint(cert) != fp {
		t.Fatal("certificate should be reused")
	}
	if _, _, err := Ensure(dir, []string{"198.51.100.1"}); err != nil || Fingerprint(cert) == fp {
		t.Fatal("certificate should be regenerated for a new host")
	}
	if len(fp) != 95 {
		t.Fatalf("fingerprint %q", fp)
	}
}
