// Package gdrive holds what BackupBro needs to reach Google Drive through
// rclone: the remote definition shared by restic and the destination check,
// token validation, error wording, and the headless OAuth helper.
package gdrive

import (
	"encoding/json"
	"errors"
	"strings"

	"backupbro/engine/internal/model"
)

// Scope is the OAuth scope BackupBro asks for: only files rclone created
// itself, never the rest of the user's Drive.
const Scope = "drive.file"

// DefaultPath is the Drive folder used when none is given.
const DefaultPath = "backupbro"

// ErrBadToken means the token secret is missing or unusable.
var ErrBadToken = errors.New("Token Google Drive tidak valid. Hubungkan ulang akun Google.")

// RcloneValues returns the rclone remote options for a Google Drive
// destination, without the RCLONE_CONFIG_<ALIAS>_ prefix. Empty optional
// values are left out.
func RcloneValues(cfg model.DestConfig, sec model.Secrets) map[string]string {
	vals := map[string]string{
		"TYPE":  "drive",
		"SCOPE": Scope,
		"TOKEN": strings.TrimSpace(sec["token"]),
		// Deleted files go straight away instead of to the trash, so prune
		// actually frees space.
		"USE_TRASH": "false",
	}
	opt := map[string]string{
		"CLIENT_ID":      cfg.ClientID,
		"CLIENT_SECRET":  sec["clientSecret"],
		"ROOT_FOLDER_ID": cfg.RootFolderID,
		"TEAM_DRIVE":     cfg.TeamDrive,
	}
	for k, v := range opt {
		if v = strings.TrimSpace(v); v != "" {
			vals[k] = v
		}
	}
	return vals
}

// ValidToken reports whether tok is an rclone OAuth token JSON object with a
// refresh token, so it keeps working after the access token expires.
func ValidToken(tok string) error {
	var t struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(tok)), &t); err != nil || strings.TrimSpace(t.RefreshToken) == "" {
		return ErrBadToken
	}
	return nil
}

// Friendly turns a Google Drive error reported by rclone into an Indonesian
// sentence. ok is false when the message is not recognised.
func Friendly(msg string) (string, bool) {
	low := strings.ToLower(msg)
	has := func(needles ...string) bool {
		for _, n := range needles {
			if strings.Contains(low, n) {
				return true
			}
		}
		return false
	}
	switch {
	case has("invalid_grant", "token has been expired or revoked", "token expired", "token revoked", "unauthorized_client", "invalid_client", "empty token found", "couldn't decode token"):
		return "Token Google Drive ditolak atau sudah dicabut. Hubungkan ulang akun Google.", true
	case has("storagequotaexceeded", "storage quota", "quota has been exceeded"):
		return "Ruang Google Drive penuh. Kosongkan ruang atau tambah kapasitas akun Google.", true
	case has("ratelimitexceeded", "userratelimitexceeded", "rate limit", "too many requests"):
		return "Google Drive sedang membatasi permintaan (rate limit). Coba lagi beberapa menit lagi.", true
	case has("teamdrivenotfound", "shared drive not found", "drive not found"):
		return "Shared drive tidak ditemukan atau akun Google ini tidak punya akses ke sana.", true
	case has("insufficientpermissions", "insufficient permission", "forbidden"):
		return "Akun Google ini tidak punya izin menulis ke folder tujuan.", true
	case has("no such host", "dial tcp", "i/o timeout", "connection refused", "network is unreachable"):
		return "Tidak bisa terhubung ke Google Drive. Periksa koneksi internet server.", true
	}
	return "", false
}
