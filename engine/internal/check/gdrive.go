package check

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"time"

	"backupbro/engine/internal/gdrive"
	"backupbro/engine/internal/model"
	"backupbro/engine/internal/notify"
)

// gdriveTimeout is the default probe timeout for Google Drive: every step is
// a separate rclone process that refreshes the access token first.
const gdriveTimeout = 60 * time.Second

const gdriveAlias = "BBCHK"

// rcloneRunner runs rclone against the check remote, defined only in the
// environment, with a throwaway config file for refreshed tokens.
type rcloneRunner struct {
	bin string
	env []string
}

func (r *rcloneRunner) run(ctx context.Context, stdin []byte, args ...string) (string, error) {
	args = append(args, "--retries", "1", "--low-level-retries", "2", "--contimeout", "15s", "--timeout", "30s")
	cmd := exec.CommandContext(ctx, r.bin, args...)
	cmd.Env = r.env
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		if e := ctxErr(ctx); e != nil {
			return "", e
		}
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return "", errors.New("Program rclone tidak ditemukan di server ini.")
		}
		return "", &rcloneError{msg: rcloneMessage(stderr.String(), err)}
	}
	return out.String(), nil
}

type rcloneError struct{ msg string }

func (e *rcloneError) Error() string { return e.msg }

// rcloneMessage picks the most useful line from rclone's log output.
func rcloneMessage(stderr string, err error) string {
	var last string
	for _, l := range strings.Split(stderr, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if i := strings.Index(l, "ERROR : "); i >= 0 {
			l = l[i+len("ERROR : "):]
		} else if i := strings.Index(l, "Fatal error: "); i >= 0 {
			l = l[i+len("Fatal error: "):]
		} else if strings.Contains(l, "NOTICE:") || strings.Contains(l, "INFO  :") {
			continue
		}
		last = l
	}
	if last == "" {
		return err.Error()
	}
	return last
}

// gdriveReason explains an rclone failure in Indonesian.
func gdriveReason(err error) string {
	var re *rcloneError
	if !errors.As(err, &re) {
		return err.Error()
	}
	// The raw rclone line suggests "rclone config reconnect", which does not
	// apply here, so a recognised error is shown in Indonesian only.
	if msg, ok := gdrive.Friendly(re.msg); ok {
		return msg
	}
	return re.msg
}

func gdriveEnv(cfg model.DestConfig, sec model.Secrets, confFile string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "RCLONE_") {
			env = append(env, kv)
		}
	}
	prefix := "RCLONE_CONFIG_" + gdriveAlias + "_"
	for k, v := range gdrive.RcloneValues(cfg, sec) {
		env = append(env, prefix+k+"="+v)
	}
	return append(env, "RCLONE_CONFIG="+confFile)
}

func probeGDrive(ctx context.Context, cfg model.DestConfig, sec model.Secrets, opt Options, res *model.CheckResult) error {
	if err := gdrive.ValidToken(sec["token"]); err != nil {
		return err
	}
	dir := strings.Trim(cfg.Path, "/")
	if dir == "" {
		dir = gdrive.DefaultPath
	}
	conf, err := os.CreateTemp(opt.TmpDir, "rclone-check-*.conf")
	if err != nil {
		return fmt.Errorf("File sementara tidak bisa dibuat: %s", fsReason(err))
	}
	conf.Close()
	defer os.Remove(conf.Name())
	_ = os.Chmod(conf.Name(), 0o600)

	bin := opt.RcloneBin
	if bin == "" {
		bin = "rclone"
	}
	rc := &rcloneRunner{bin: bin, env: gdriveEnv(cfg, sec, conf.Name())}
	remote := gdriveAlias + ":" + dir

	if _, err := rc.run(ctx, nil, "mkdir", remote); err != nil {
		var re *rcloneError
		if !errors.As(err, &re) {
			return err
		}
		return fmt.Errorf("Folder %s di Google Drive tidak bisa dibuat: %s", dir, gdriveReason(err))
	}

	name := testFileName()
	file := remote + "/" + name
	content := testContent()
	if _, err := rc.run(ctx, content, "rcat", file); err != nil {
		if e := ctxErr(ctx); e != nil {
			return e
		}
		return fmt.Errorf("Tidak bisa menulis ke folder %s di Google Drive: %s", dir, gdriveReason(err))
	}
	res.CanWrite = true

	got, err := rc.run(ctx, nil, "cat", file)
	switch {
	case err != nil:
		if e := ctxErr(ctx); e != nil {
			return e
		}
		fail(res, "File uji tidak bisa dibaca: "+gdriveReason(err))
	case got != string(content):
		fail(res, "Isi file uji yang dibaca berbeda dari yang ditulis.")
	default:
		res.CanRead = true
	}

	if _, err := rc.run(ctx, nil, "deletefile", file); err == nil {
		res.CanDelete = true
	} else if e := ctxErr(ctx); e != nil {
		return e
	} else {
		say(res, "File uji %s/%s tidak bisa dihapus: %s", dir, name, gdriveReason(err))
	}

	if out, err := rc.run(ctx, nil, "lsf", "--files-only", "--max-depth", "1", remote); err == nil {
		for _, l := range strings.Split(out, "\n") {
			if strings.TrimSpace(l) == "config" {
				res.RepoInitialized = true
			}
		}
	} else if e := ctxErr(ctx); e != nil {
		return e
	}

	if out, err := rc.run(ctx, nil, "about", gdriveAlias+":", "--json"); err == nil {
		if msg := aboutMessage(out); msg != "" {
			say(res, "%s", msg)
		}
	}

	res.Immutable = false
	say(res, "Token Google Drive selalu bisa menghapus file. Google Drive tidak tahan ransomware; pakai sebagai salinan tambahan, bukan satu-satunya tujuan.")
	return nil
}

// aboutMessage formats `rclone about --json` as remaining space, or "" when
// the drive does not report it (shared drives have no fixed quota).
func aboutMessage(out string) string {
	var a struct {
		Total *int64 `json:"total"`
		Used  *int64 `json:"used"`
		Free  *int64 `json:"free"`
	}
	if json.Unmarshal([]byte(out), &a) != nil || a.Total == nil || *a.Total <= 0 {
		return ""
	}
	free := int64(0)
	switch {
	case a.Free != nil:
		free = *a.Free
	case a.Used != nil:
		free = *a.Total - *a.Used
	default:
		return ""
	}
	if free < 0 {
		free = 0
	}
	return fmt.Sprintf("Sisa ruang Google Drive: %s dari %s.", notify.HumanBytes(free), notify.HumanBytes(*a.Total))
}
