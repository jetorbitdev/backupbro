package dump

import (
	"os"
	"os/exec"
	"testing"
)

func TestPipedFeedsSecretOnStdin(t *testing.T) {
	secret := `it's "x" $HOME ; rm -rf /`
	argv := Piped(Target{}, `IFS= read -r p; printf '%s' "$p"`)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = append(os.Environ(), "BB_SECRET="+secret)
	out, err := cmd.Output()
	if err != nil || string(out) != secret {
		t.Fatalf("got %q, %v", out, err)
	}
}

func TestSnapshotPaths(t *testing.T) {
	if p := SnapshotPath("mysql", "toko/db"); p != "/db/mysql/toko_db.sql" {
		t.Fatal(p)
	}
	typ, name, ok := ParseSnapshotPath("/db/postgres/app.dump")
	if !ok || typ != "postgres" || name != "app" {
		t.Fatal(typ, name, ok)
	}
	if l := (Target{Type: "mongo", Password: "a'b"}).SecretLine(); l != "password: 'a''b'" {
		t.Fatal(l)
	}
}
