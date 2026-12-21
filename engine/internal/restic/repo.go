package restic

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"backupbro/engine/internal/gdrive"
	"backupbro/engine/internal/model"
)

// Repo is an opened repository location: the -r string plus everything the
// backend needs in the environment. Close removes temporary key files.
type Repo struct {
	URL      string
	Password string
	Env      []string
	Opts     []string
	cleanup  []string
}

// Close removes temporary files created for the repository.
func (r *Repo) Close() {
	for _, f := range r.cleanup {
		os.Remove(f)
	}
	r.cleanup = nil
}

// EndpointURL returns the S3 endpoint with a scheme (https by default).
func EndpointURL(cfg model.DestConfig) string {
	ep := strings.TrimRight(cfg.Endpoint, "/")
	if ep == "" {
		if cfg.Region != "" {
			ep = "s3." + cfg.Region + ".amazonaws.com"
		} else {
			ep = "s3.amazonaws.com"
		}
	}
	if !strings.HasPrefix(ep, "http://") && !strings.HasPrefix(ep, "https://") {
		ep = "https://" + ep
	}
	return ep
}

func joinKey(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.Trim(p, "/"); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "/")
}

func port(p, def int) int {
	if p <= 0 {
		return def
	}
	return p
}

// Address is the repository string shown to users and written into the
// Recovery Kit. It is the restic -r value for s3, rest, local and sftp; FTP
// is shown as ftp://user@host:port/path and Google Drive as gdrive:<folder>
// because restic reaches them through an rclone remote that only exists in
// the engine's environment.
func Address(typ string, cfg model.DestConfig) string {
	switch typ {
	case model.DestS3:
		return "s3:" + EndpointURL(cfg) + "/" + joinKey(cfg.Bucket, cfg.Prefix)
	case model.DestSFTP:
		p := cfg.Path
		if p == "" {
			p = "/"
		}
		if port(cfg.Port, 22) != 22 {
			return fmt.Sprintf("sftp://%s@%s:%d/%s", cfg.User, cfg.Host, cfg.Port, strings.TrimPrefix(p, "/"))
		}
		return fmt.Sprintf("sftp:%s@%s:%s", cfg.User, cfg.Host, p)
	case model.DestFTP:
		return fmt.Sprintf("ftp://%s@%s:%d/%s", cfg.User, cfg.Host, port(cfg.Port, 21), strings.TrimPrefix(cfg.Path, "/"))
	case model.DestRest:
		return "rest:" + strings.TrimPrefix(cfg.URL, "rest:")
	case model.DestLocal:
		return cfg.Path
	case model.DestGDrive:
		return "gdrive:" + gdrivePath(cfg)
	}
	return ""
}

// Open prepares a destination for restic. A secondary repo is the target of
// `restic copy`: its backend must not share environment variables or global
// -o options with the primary, so S3 and SFTP go through rclone remotes.
func (c *Client) Open(ctx context.Context, d model.Destination, secondary bool) (*Repo, error) {
	r := &Repo{Password: d.Secrets["repoPassword"]}
	if r.Password == "" {
		return nil, errors.New("password repository belum diisi")
	}
	alias := "bbsrc"
	if secondary {
		alias = "bbdst"
	}
	cfg := d.Config
	switch d.Type {
	case model.DestLocal:
		if cfg.Path == "" {
			return nil, errors.New("path folder lokal belum diisi")
		}
		r.URL = cfg.Path
	case model.DestS3:
		if secondary {
			provider := map[string]string{"aws": "AWS", "wasabi": "Wasabi", "minio": "Minio", "r2": "Cloudflare"}[cfg.Provider]
			if cfg.IsR2() {
				provider = "Cloudflare"
			}
			if provider == "" {
				provider = "Other"
			}
			r.URL = "rclone:" + alias + ":" + joinKey(cfg.Bucket, cfg.Prefix)
			r.Env = c.rcloneEnv(alias, map[string]string{
				"TYPE": "s3", "PROVIDER": provider, "ENDPOINT": EndpointURL(cfg), "REGION": cfg.Region,
				"ACCESS_KEY_ID": d.Secrets["accessKeyId"], "SECRET_ACCESS_KEY": d.Secrets["secretAccessKey"],
				"NO_CHECK_BUCKET": "true",
			})
			r.Opts = c.rcloneOpts()
			break
		}
		r.URL = Address(d.Type, cfg)
		r.Env = []string{"AWS_ACCESS_KEY_ID=" + d.Secrets["accessKeyId"], "AWS_SECRET_ACCESS_KEY=" + d.Secrets["secretAccessKey"]}
		if cfg.Region == "" && cfg.IsR2() {
			cfg.Region = "auto"
		}
		if cfg.Region != "" {
			r.Env = append(r.Env, "AWS_DEFAULT_REGION="+cfg.Region)
		}
	case model.DestSFTP:
		key := d.Secrets["privateKey"]
		if key != "" && !secondary {
			kf, err := WriteKeyFile(c.TmpDir, key)
			if err != nil {
				return nil, err
			}
			r.cleanup = append(r.cleanup, kf)
			r.URL = fmt.Sprintf("sftp:%s@%s:%s", cfg.User, cfg.Host, cfg.Path)
			sshCmd := joinCommandLine(SSHArgs(c.DataDir, kf, cfg.User, cfg.Host, port(cfg.Port, 22))) + " -s sftp"
			r.Opts = []string{"-o", "sftp.command=" + sshCmd}
			break
		}
		vals := map[string]string{"TYPE": "sftp", "HOST": cfg.Host, "PORT": strconv.Itoa(port(cfg.Port, 22)), "USER": cfg.User}
		if key != "" {
			vals["KEY_PEM"] = strings.ReplaceAll(strings.TrimSpace(key), "\n", `\n`)
		} else {
			pass, err := c.Obscure(ctx, d.Secrets["password"])
			if err != nil {
				return nil, err
			}
			vals["PASS"] = pass
		}
		if kh := filepath.Join(c.DataDir, "known_hosts"); fileExists(kh) {
			vals["KNOWN_HOSTS_FILE"] = kh
		}
		r.URL = "rclone:" + alias + ":" + cfg.Path
		r.Env = c.rcloneEnv(alias, vals)
		r.Opts = c.rcloneOpts()
	case model.DestFTP:
		pass, err := c.Obscure(ctx, d.Secrets["password"])
		if err != nil {
			return nil, err
		}
		vals := map[string]string{"TYPE": "ftp", "HOST": cfg.Host, "PORT": strconv.Itoa(port(cfg.Port, 21)), "USER": cfg.User, "PASS": pass}
		if cfg.TLS {
			vals["EXPLICIT_TLS"] = "true"
		}
		r.URL = "rclone:" + alias + ":" + cfg.Path
		r.Env = c.rcloneEnv(alias, vals)
		r.Opts = c.rcloneOpts()
	case model.DestGDrive:
		if err := gdrive.ValidToken(d.Secrets["token"]); err != nil {
			return nil, err
		}
		// rclone writes a refreshed access token back to its config file.
		// Point it at a throwaway file so tokens never land in $HOME; the
		// refresh token itself does not change. When both sides of a copy are
		// Google Drive the last RCLONE_CONFIG wins, which is fine: each
		// remote keeps its own section and the env values take precedence.
		conf, err := writeTempFile(c.TmpDir, "rclone-*.conf", "")
		if err != nil {
			return nil, err
		}
		r.cleanup = append(r.cleanup, conf)
		r.URL = "rclone:" + alias + ":" + gdrivePath(cfg)
		r.Env = append(c.rcloneEnv(alias, gdrive.RcloneValues(cfg, d.Secrets)), "RCLONE_CONFIG="+conf)
		r.Opts = c.rcloneOpts()
	case model.DestRest:
		u, err := url.Parse(strings.TrimPrefix(cfg.URL, "rest:"))
		if err != nil || u.Host == "" {
			return nil, errors.New("URL rest-server tidak valid")
		}
		// Credentials go in the URL rather than RESTIC_REST_* so a rest
		// primary and a rest copy target can hold different accounts.
		if cfg.User != "" {
			u.User = url.UserPassword(cfg.User, d.Secrets["password"])
		}
		r.URL = "rest:" + u.String()
	default:
		return nil, fmt.Errorf("jenis tujuan tidak dikenal: %s", d.Type)
	}
	return r, nil
}

func gdrivePath(cfg model.DestConfig) string {
	if p := strings.Trim(cfg.Path, "/"); p != "" {
		return p
	}
	return gdrive.DefaultPath
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func (c *Client) rcloneEnv(alias string, vals map[string]string) []string {
	prefix := "RCLONE_CONFIG_" + strings.ToUpper(alias) + "_"
	var env []string
	for k, v := range vals {
		if v != "" {
			env = append(env, prefix+k+"="+v)
		}
	}
	return env
}

func (c *Client) rcloneOpts() []string {
	if c.RcloneBin == "" || c.RcloneBin == "rclone" {
		return nil
	}
	return []string{"-o", "rclone.program=" + c.RcloneBin}
}

// Obscure converts a password into rclone's obscured form. The password is
// passed on stdin so it never shows up in a process listing.
func (c *Client) Obscure(ctx context.Context, password string) (string, error) {
	if password == "" {
		return "", errors.New("password belum diisi")
	}
	bin := c.RcloneBin
	if bin == "" {
		bin = "rclone"
	}
	cmd := exec.CommandContext(ctx, bin, "obscure", "-")
	cmd.Stdin = strings.NewReader(password)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("rclone obscure gagal: %v %s", err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// WriteKeyFile writes a private key to a 0600 temp file under dir.
func WriteKeyFile(dir, key string) (string, error) {
	key = strings.ReplaceAll(key, "\r\n", "\n")
	if !strings.HasSuffix(key, "\n") {
		key += "\n"
	}
	return writeTempFile(dir, "sshkey-*", key)
}

// writeTempFile creates a 0600 file under dir holding content.
func writeTempFile(dir, pattern, content string) (string, error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", err
	}
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), f.Close()
}

// SSHArgs returns the ssh command line (without remote command) used for
// sftp, remote sources and remote database dumps.
func SSHArgs(dataDir, keyFile, user, host string, port int) []string {
	args := []string{"ssh", "-p", strconv.Itoa(port)}
	if keyFile != "" {
		args = append(args, "-i", keyFile, "-o", "IdentitiesOnly=yes")
	}
	args = append(args,
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "UserKnownHostsFile="+filepath.Join(dataDir, "known_hosts"),
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=20",
		"-o", "ServerAliveInterval=30",
	)
	target := host
	if user != "" {
		target = user + "@" + host
	}
	return append(args, target)
}

// joinCommandLine quotes args the way restic's sftp.command parser splits them.
func joinCommandLine(args []string) string {
	out := make([]string, len(args))
	for i, a := range args {
		if strings.ContainsAny(a, " \t\"'\\") {
			a = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(a) + `"`
		}
		out[i] = a
	}
	return strings.Join(out, " ")
}
