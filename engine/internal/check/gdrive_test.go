package check

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"backupbro/engine/internal/model"
)

// fakeRclone maps the remote BBCHK:<path> onto $FAKE_GDRIVE_ROOT/<path> and
// refuses to run unless the remote and the temporary config file are set
// up the way probeGDrive promises.
const fakeRclone = `#!/bin/sh
[ "$RCLONE_CONFIG_BBCHK_TYPE" = drive ] && [ "$RCLONE_CONFIG_BBCHK_SCOPE" = drive.file ] && [ "$RCLONE_CONFIG_BBCHK_USE_TRASH" = false ] || { echo "ERROR : remote salah" >&2; exit 1; }
case "$RCLONE_CONFIG_BBCHK_TOKEN" in *refresh_token*) ;; *) echo "ERROR : token hilang" >&2; exit 1;; esac
[ -f "$RCLONE_CONFIG" ] || { echo "ERROR : RCLONE_CONFIG tidak ada" >&2; exit 1; }
echo "$RCLONE_CONFIG" >> "$FAKE_GDRIVE_ROOT/.configs"
if [ -n "$FAKE_FAIL" ]; then
  echo "2026/12/21 13:00:00 NOTICE: something" >&2
  echo "2026/12/21 13:00:00 ERROR : Attempt 1/1 failed with 1 errors and: $FAKE_FAIL" >&2
  exit 1
fi
cmd=$1; shift
p() { echo "$FAKE_GDRIVE_ROOT/${1#BBCHK:}"; }
case $cmd in
  mkdir) mkdir -p "$(p "$1")" ;;
  rcat) cat > "$(p "$1")" ;;
  cat) cat "$(p "$1")" ;;
  deletefile) rm "$(p "$1")" ;;
  lsf) shift 3; ls -p "$(p "$1")" | grep -v / ;;
  about) [ -n "$FAKE_NO_ABOUT" ] && exit 1; echo '{"total":16106127360,"used":2899102924,"free":13207024436}' ;;
  *) exit 2 ;;
esac
`

func fakeRcloneBin(t *testing.T) (bin, root string) {
	t.Helper()
	dir := t.TempDir()
	bin = filepath.Join(dir, "rclone")
	if err := os.WriteFile(bin, []byte(fakeRclone), 0o755); err != nil {
		t.Fatal(err)
	}
	root = t.TempDir()
	t.Setenv("FAKE_GDRIVE_ROOT", root)
	return bin, root
}

const testToken = `{"access_token":"a","token_type":"Bearer","refresh_token":"1//r"}`

func TestGDriveProbe(t *testing.T) {
	bin, root := fakeRcloneBin(t)
	tmp := t.TempDir()
	opt := Options{RcloneBin: bin, TmpDir: tmp, Timeout: 20 * time.Second}
	cfg := model.DestConfig{Path: "backupbro/vps1"}
	res := Run(context.Background(), model.DestGDrive, cfg, model.Secrets{"token": testToken}, opt)
	if !res.OK || !res.CanWrite || !res.CanRead || !res.CanDelete || res.Immutable || res.RepoInitialized || res.Error != "" {
		t.Fatalf("got %+v", res)
	}
	msgs := strings.Join(res.Messages, "\n")
	if !strings.Contains(msgs, "Sisa ruang Google Drive: 12,3 GB dari 15 GB.") || !strings.Contains(msgs, "Google Drive tidak tahan ransomware") {
		t.Fatalf("messages: %v", res.Messages)
	}
	entries, _ := os.ReadDir(filepath.Join(root, "backupbro/vps1"))
	if len(entries) != 0 {
		t.Fatalf("file uji tertinggal: %v", entries)
	}
	// Every call used a config file under TmpDir, removed afterwards.
	confs, _ := os.ReadFile(filepath.Join(root, ".configs"))
	for _, c := range strings.Fields(string(confs)) {
		if !strings.HasPrefix(c, tmp) {
			t.Fatalf("RCLONE_CONFIG di luar TmpDir: %s", c)
		}
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Fatalf("config sementara tertinggal: %v", left)
	}

	if err := os.WriteFile(filepath.Join(root, "backupbro/vps1/config"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_NO_ABOUT", "1")
	res = Run(context.Background(), model.DestGDrive, cfg, model.Secrets{"token": testToken}, opt)
	if !res.OK || !res.RepoInitialized || strings.Contains(strings.Join(res.Messages, "\n"), "Sisa ruang") {
		t.Fatalf("repo ada: %+v", res)
	}
}

func TestGDriveProbeErrors(t *testing.T) {
	bin, _ := fakeRcloneBin(t)
	opt := Options{RcloneBin: bin, TmpDir: t.TempDir(), Timeout: 20 * time.Second}
	cfg := model.DestConfig{Path: "backupbro"}

	res := Run(context.Background(), model.DestGDrive, cfg, model.Secrets{"token": `{"access_token":"a"}`}, opt)
	if res.OK || !strings.Contains(res.Error, "Hubungkan ulang akun Google") {
		t.Fatalf("token tanpa refresh: %+v", res)
	}

	cases := map[string]string{
		`couldn't fetch token: invalid_grant: maybe token expired? - try refreshing`:                    "Token Google Drive ditolak atau sudah dicabut. Hubungkan ulang akun Google.",
		`googleapi: Error 403: The user's Drive storage quota has been exceeded., storageQuotaExceeded`: "Ruang Google Drive penuh",
		`googleapi: Error 403: Rate Limit Exceeded, rateLimitExceeded`:                                  "Coba lagi beberapa menit lagi",
	}
	for fail, want := range cases {
		t.Setenv("FAKE_FAIL", fail)
		res := Run(context.Background(), model.DestGDrive, cfg, model.Secrets{"token": testToken}, opt)
		if res.OK || res.CanWrite || !strings.Contains(res.Error, want) || !strings.Contains(res.Error, "Folder backupbro") {
			t.Errorf("%q → %+v", fail, res)
		}
	}
	t.Setenv("FAKE_FAIL", "")

	res = Run(context.Background(), model.DestGDrive, cfg, model.Secrets{"token": testToken}, Options{RcloneBin: "/nonexistent/rclone", Timeout: 5 * time.Second})
	if !strings.Contains(res.Error, "rclone tidak ditemukan") {
		t.Fatalf("tanpa rclone: %+v", res)
	}
}

func TestGDriveProbeTimeout(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "rclone")
	os.WriteFile(bin, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755)
	start := time.Now()
	res := Run(context.Background(), model.DestGDrive, model.DestConfig{Path: "x"}, model.Secrets{"token": testToken}, Options{RcloneBin: bin, Timeout: 500 * time.Millisecond})
	if res.OK || !strings.Contains(res.Error, "Waktu pemeriksaan habis") || time.Since(start) > 5*time.Second {
		t.Fatalf("timeout: %+v (%s)", res, time.Since(start))
	}
}

func TestAboutMessage(t *testing.T) {
	cases := map[string]string{
		`{"total":16106127360,"used":2899102924,"free":13207024436}`: "Sisa ruang Google Drive: 12,3 GB dari 15 GB.",
		`{"total":16106127360,"used":16106127360}`:                   "Sisa ruang Google Drive: 0 B dari 15 GB.",
		`{"used":1000}`: "",
		`bukan json`:    "",
	}
	for in, want := range cases {
		if got := aboutMessage(in); got != want {
			t.Errorf("%s → %q, harap %q", in, got, want)
		}
	}
}

func TestRcloneMessage(t *testing.T) {
	stderr := "2026/12/21 13:00:00 NOTICE: Config file not found\n2026/12/21 13:00:00 ERROR : Attempt 1/1 failed: boom\n"
	if got := rcloneMessage(stderr, errors.New("exit status 1")); got != "Attempt 1/1 failed: boom" {
		t.Fatal(got)
	}
	if got := rcloneMessage("", errors.New("exit status 1")); got != "exit status 1" {
		t.Fatal(got)
	}
}
