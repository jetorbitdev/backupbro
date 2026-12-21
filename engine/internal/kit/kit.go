// Package kit generates and parses the Recovery Kit text and the readable
// repository passwords.
package kit

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"backupbro/engine/internal/labels"
	"backupbro/engine/internal/model"
)

// Kit is the machine-readable part of a Recovery Kit.
type Kit struct {
	V            int              `json:"v"`
	Type         string           `json:"type"`
	Config       model.DestConfig `json:"config"`
	RepoPassword string           `json:"repoPassword"`
	Hostname     string           `json:"hostname"`
	CreatedAt    time.Time        `json:"createdAt"`
	Secrets      model.Secrets    `json:"secrets,omitempty"`
}

const (
	beginMarker = "-----BEGIN BACKUPBRO KIT-----"
	endMarker   = "-----END BACKUPBRO KIT-----"
)

// ErrInvalid is returned when a text is not a readable Recovery Kit.
var ErrInvalid = errors.New("Recovery Kit tidak terbaca. Pastikan seluruh isi file ikut disalin, termasuk baris \"Alamat backup\" dan \"Password backup\".")

// ProviderLabel returns the storage brand for an S3 config.
func ProviderLabel(cfg model.DestConfig) string {
	p := cfg.Provider
	if p == "" || p == "other" {
		p = GuessProvider(cfg.Endpoint)
	}
	switch p {
	case "b2":
		return "Backblaze B2"
	case "wasabi":
		return "Wasabi"
	case "aws":
		return "Amazon S3"
	case "minio":
		return "MinIO"
	case "r2":
		return "Cloudflare R2"
	}
	return "S3"
}

// GuessProvider infers the provider key from an S3 endpoint.
func GuessProvider(endpoint string) string {
	e := strings.ToLower(endpoint)
	switch {
	case strings.Contains(e, "backblazeb2.com"):
		return "b2"
	case strings.Contains(e, "wasabisys.com"):
		return "wasabi"
	case strings.Contains(e, "amazonaws.com"):
		return "aws"
	case strings.Contains(e, ".r2.cloudflarestorage.com"):
		return "r2"
	}
	return "other"
}

// StorageName is the short storage description ("Backblaze B2", "SFTP · host").
func StorageName(typ string, cfg model.DestConfig) string {
	switch typ {
	case model.DestS3:
		return ProviderLabel(cfg)
	case model.DestSFTP:
		return "SFTP · " + cfg.Host
	case model.DestFTP:
		return "FTP · " + cfg.Host
	case model.DestRest:
		if u, err := url.Parse(strings.TrimPrefix(cfg.URL, "rest:")); err == nil && u.Host != "" {
			return "rest-server · " + u.Hostname()
		}
		return "rest-server"
	case model.DestLocal:
		return "Folder lokal"
	case model.DestGDrive:
		return "Google Drive"
	}
	return typ
}

// ProtectionDetail describes the ransomware protection found by a check
// ("Object Lock 30 hari", "append-only"), or "".
func ProtectionDetail(c *model.CheckResult) string {
	if c == nil {
		return ""
	}
	switch {
	case c.ObjectLock != nil && c.ObjectLock.Enabled && c.ObjectLock.Days > 0:
		return fmt.Sprintf("Object Lock %d hari", c.ObjectLock.Days)
	case c.AppendOnly:
		return "append-only"
	case c.Immutable:
		return "tanpa izin hapus"
	}
	return ""
}

// StorageLabel joins name and protection with " · ".
func StorageLabel(typ string, cfg model.DestConfig, c *model.CheckResult) string {
	s := StorageName(typ, cfg)
	if p := ProtectionDetail(c); p != "" {
		s += " · " + p
	}
	return s
}

// Text renders the downloadable Recovery Kit.
func Text(k Kit, repository string, check *model.CheckResult, loc *time.Location) (string, error) {
	k.V = 1
	raw, err := json.Marshal(k)
	if err != nil {
		return "", err
	}
	storage := StorageName(k.Type, k.Config)
	if p := ProtectionDetail(check); p != "" {
		storage += " (" + p + ")"
	}
	var b strings.Builder
	b.WriteString("BACKUPBRO RECOVERY KIT\n")
	fmt.Fprintf(&b, "Alamat backup: %s\n", repository)
	fmt.Fprintf(&b, "Jenis storage: %s\n", storage)
	fmt.Fprintf(&b, "Password backup: %s\n", k.RepoPassword)
	fmt.Fprintf(&b, "Dibuat: %s dari %s\n", labels.Date(k.CreatedAt.In(loc)), k.Hostname)
	if len(k.Secrets) > 0 {
		b.WriteString("\nFile ini MENYERTAKAN kredensial storage. Simpan seperti password.\n")
	} else {
		b.WriteString("\nFile ini tidak menyertakan kredensial storage. Saat memulihkan,\nsiapkan key/password storage yang bisa membaca backup ini.\n")
	}
	b.WriteString("\nLangkah restore: buat VM baru, pasang BackupBro, pilih \"Pulihkan dari\nbackup yang sudah ada\", lalu tempel seluruh isi file ini.\n\n")
	b.WriteString(beginMarker + "\n")
	enc := base64.StdEncoding.EncodeToString(raw)
	for len(enc) > 64 {
		b.WriteString(enc[:64] + "\n")
		enc = enc[64:]
	}
	b.WriteString(enc + "\n" + endMarker + "\n")
	return b.String(), nil
}

// Parse reads a Recovery Kit. The base64 block wins; without it the
// "Alamat backup:" and "Password backup:" lines are enough.
func Parse(text string) (Kit, error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if i := strings.Index(text, beginMarker); i >= 0 {
		rest := text[i+len(beginMarker):]
		if j := strings.Index(rest, endMarker); j >= 0 {
			blob := strings.Join(strings.Fields(rest[:j]), "")
			raw, err := base64.StdEncoding.DecodeString(blob)
			if err != nil {
				raw, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(blob, "="))
			}
			if err == nil {
				var k Kit
				if json.Unmarshal(raw, &k) == nil && k.Type != "" && k.RepoPassword != "" {
					return k, nil
				}
			}
		}
	}
	var k Kit
	var addr string
	for _, line := range strings.Split(text, "\n") {
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "alamat backup":
			addr = val
		case "password backup":
			k.RepoPassword = val
		case "dibuat":
			if _, host, ok := strings.Cut(val, " dari "); ok {
				k.Hostname = strings.TrimSpace(host)
			}
			k.CreatedAt = parseDate(val)
		}
	}
	if addr == "" || k.RepoPassword == "" {
		return k, ErrInvalid
	}
	typ, cfg, err := FromAddress(addr)
	if err != nil {
		return k, err
	}
	k.V, k.Type, k.Config = 1, typ, cfg
	return k, nil
}

var monthIdx = map[string]time.Month{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "mei": 5, "jun": 6, "jul": 7, "agu": 8, "sep": 9, "okt": 10, "nov": 11, "des": 12}

func parseDate(s string) time.Time {
	f := strings.Fields(s)
	if len(f) < 3 {
		return time.Time{}
	}
	d, err1 := strconv.Atoi(f[0])
	y, err2 := strconv.Atoi(f[2])
	m, ok := monthIdx[strings.ToLower(f[1])]
	if err1 != nil || err2 != nil || !ok {
		return time.Time{}
	}
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// FromAddress maps a repository string back to a destination config.
func FromAddress(addr string) (string, model.DestConfig, error) {
	var cfg model.DestConfig
	switch {
	case strings.HasPrefix(addr, "s3:"):
		rest := strings.TrimPrefix(addr, "s3:")
		scheme := ""
		for _, s := range []string{"https://", "http://"} {
			if strings.HasPrefix(rest, s) {
				scheme, rest = s, strings.TrimPrefix(rest, s)
			}
		}
		parts := strings.SplitN(strings.Trim(rest, "/"), "/", 3)
		if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
			return "", cfg, ErrInvalid
		}
		cfg.Endpoint = parts[0]
		if scheme == "http://" {
			cfg.Endpoint = scheme + parts[0]
		}
		cfg.Bucket = parts[1]
		if len(parts) == 3 {
			cfg.Prefix = parts[2]
		}
		cfg.Provider = GuessProvider(cfg.Endpoint)
		cfg.Region = s3Region(cfg.Endpoint)
		if cfg.Provider == "r2" {
			cfg.Region = "auto"
		}
		return model.DestS3, cfg, nil
	case strings.HasPrefix(addr, "sftp://"):
		u, err := url.Parse(addr)
		if err != nil || u.Host == "" {
			return "", cfg, ErrInvalid
		}
		cfg.Host = u.Hostname()
		cfg.Port, _ = strconv.Atoi(u.Port())
		if cfg.Port == 0 {
			cfg.Port = 22
		}
		cfg.User = u.User.Username()
		cfg.Path = u.Path
		if strings.HasPrefix(cfg.Path, "//") {
			cfg.Path = cfg.Path[1:]
		}
		return model.DestSFTP, cfg, nil
	case strings.HasPrefix(addr, "sftp:"):
		rest := strings.TrimPrefix(addr, "sftp:")
		userHost, p, ok := strings.Cut(rest, ":")
		if !ok {
			return "", cfg, ErrInvalid
		}
		if u, h, ok := strings.Cut(userHost, "@"); ok {
			cfg.User, cfg.Host = u, h
		} else {
			cfg.Host = userHost
		}
		cfg.Port, cfg.Path = 22, p
		return model.DestSFTP, cfg, nil
	case strings.HasPrefix(addr, "ftp://"), strings.HasPrefix(addr, "ftps://"):
		u, err := url.Parse(addr)
		if err != nil || u.Host == "" {
			return "", cfg, ErrInvalid
		}
		cfg.Host = u.Hostname()
		cfg.Port, _ = strconv.Atoi(u.Port())
		if cfg.Port == 0 {
			cfg.Port = 21
		}
		cfg.User = u.User.Username()
		cfg.Path = u.Path
		cfg.TLS = u.Scheme == "ftps"
		return model.DestFTP, cfg, nil
	case strings.HasPrefix(addr, "rest:"):
		u, err := url.Parse(strings.TrimPrefix(addr, "rest:"))
		if err != nil || u.Host == "" {
			return "", cfg, ErrInvalid
		}
		cfg.User = u.User.Username()
		u.User = nil
		cfg.URL = u.String()
		return model.DestRest, cfg, nil
	case strings.HasPrefix(addr, "gdrive:"):
		cfg.Path = strings.Trim(strings.TrimPrefix(addr, "gdrive:"), "/")
		if cfg.Path == "" {
			cfg.Path = "backupbro"
		}
		return model.DestGDrive, cfg, nil
	case strings.HasPrefix(addr, "rclone:"):
		return "", cfg, errors.New("alamat rclone tidak menyimpan host server. Gunakan Recovery Kit lengkap (dengan blok BEGIN BACKUPBRO KIT)")
	case strings.HasPrefix(addr, "/"):
		cfg.Path = addr
		return model.DestLocal, cfg, nil
	}
	return "", cfg, ErrInvalid
}

func s3Region(endpoint string) string {
	// s3.us-west-004.backblazeb2.com, s3.eu-central-1.wasabisys.com, s3.eu-west-1.amazonaws.com
	parts := strings.Split(endpoint, ".")
	if len(parts) >= 4 && parts[0] == "s3" {
		return parts[1]
	}
	return ""
}

// NeedsSecrets lists the storage secrets a kit lacks for its type.
func NeedsSecrets(k Kit) []string {
	need := []string{}
	has := func(key string) bool { return k.Secrets[key] != "" }
	switch k.Type {
	case model.DestS3:
		for _, key := range []string{"accessKeyId", "secretAccessKey"} {
			if !has(key) {
				need = append(need, key)
			}
		}
	case model.DestSFTP:
		if !has("password") && !has("privateKey") {
			need = append(need, "privateKey", "password")
		}
	case model.DestFTP:
		if !has("password") {
			need = append(need, "password")
		}
	case model.DestRest:
		if k.Config.User != "" && !has("password") {
			need = append(need, "password")
		}
	case model.DestGDrive:
		if !has("token") {
			need = append(need, "token")
		}
	}
	return need
}
