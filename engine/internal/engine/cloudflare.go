package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"backupbro/engine/internal/check"
	"backupbro/engine/internal/cloudflare"
	"backupbro/engine/internal/model"
)

// cfBaseURL is overridden in tests.
var cfBaseURL = cloudflare.DefaultBaseURL

// cfWaitReady waits for a new R2 key to become usable; replaced in tests.
var cfWaitReady = func(ctx context.Context, cfg model.DestConfig, sec model.Secrets) error {
	return check.WaitS3Ready(ctx, cfg, sec, 45*time.Second)
}

func cfClient(token string) (*cloudflare.Client, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, badRequest("Tempel token Cloudflare terlebih dahulu")
	}
	c := cloudflare.New(token)
	c.BaseURL = cfBaseURL
	return c, nil
}

// cfError turns a Cloudflare API failure into an API error. step says what
// was being done, so a missing permission points at the right checkbox.
func cfError(err error, step, permission string) error {
	var ae *cloudflare.APIError
	if errors.As(err, &ae) {
		if ae.Unauthorized() {
			msg := "Token Cloudflare ditolak saat " + step + "."
			if permission != "" {
				msg += " Pastikan token punya izin " + permission + "."
			}
			return errf(400, "cloudflare_denied", "%s (%s)", msg, ae.Message)
		}
		return errf(400, "cloudflare_error", "Gagal %s: %s", step, ae.Error())
	}
	return errf(502, "cloudflare_unreachable", "Gagal %s: %v", step, err)
}

// CFInspectInput is POST /v1/cloudflare/r2/inspect.
type CFInspectInput struct {
	Token        string `json:"token"`
	AccountID    string `json:"accountId"`
	Jurisdiction string `json:"jurisdiction"`
}

// CFInspectResult lists what the token can reach. Buckets is filled once the
// account is known (given, or the token sees exactly one).
type CFInspectResult struct {
	Accounts  []cloudflare.Account `json:"accounts"`
	AccountID string               `json:"accountId"`
	Buckets   []cloudflare.Bucket  `json:"buckets"`
}

// CloudflareInspect is POST /v1/cloudflare/r2/inspect.
func (e *Engine) CloudflareInspect(ctx context.Context, in CFInspectInput) (CFInspectResult, error) {
	c, err := cfClient(in.Token)
	if err != nil {
		return CFInspectResult{}, err
	}
	res := CFInspectResult{Accounts: []cloudflare.Account{}, Buckets: []cloudflare.Bucket{}, AccountID: strings.TrimSpace(in.AccountID)}
	if res.AccountID == "" {
		accts, err := c.Accounts(ctx)
		if err != nil {
			return res, cfError(err, "membaca daftar akun", "")
		}
		res.Accounts = accts
		switch len(accts) {
		case 0:
			return res, errf(400, "cloudflare_account_needed", "Token ini tidak bisa melihat akun Cloudflare. Isi account ID (ada di URL dashboard Cloudflare, setelah dash.cloudflare.com/).")
		case 1:
			res.AccountID = accts[0].ID
		default:
			return res, nil
		}
	}
	buckets, err := c.Buckets(ctx, res.AccountID, in.Jurisdiction)
	if err != nil {
		return res, cfError(err, "membaca daftar bucket R2", "Workers R2 Storage: Edit")
	}
	res.Buckets = buckets
	return res, nil
}

// CFSetupInput is POST /v1/cloudflare/r2/setup.
type CFSetupInput struct {
	Token        string `json:"token"`
	AccountID    string `json:"accountId"`
	Jurisdiction string `json:"jurisdiction"`
	Bucket       string `json:"bucket"`
	Create       bool   `json:"create"`
	LocationHint string `json:"locationHint"`
	Prefix       string `json:"prefix"`
	LockDays     int    `json:"lockDays"`
}

// CFSetupResult is a ready-to-test destination config with fresh,
// bucket-scoped S3 credentials.
type CFSetupResult struct {
	Config    map[string]any    `json:"config"`
	Secrets   map[string]string `json:"secrets"`
	TokenName string            `json:"tokenName"`
	Created   bool              `json:"createdBucket"`
	LockDays  int               `json:"lockDays"`
	Ready     bool              `json:"ready"`
	Messages  []string          `json:"messages"`
}

var locationHints = map[string]bool{"": true, "apac": true, "eeur": true, "enam": true, "weur": true, "wnam": true, "oc": true}

// CloudflareSetup is POST /v1/cloudflare/r2/setup: create the bucket if
// asked, lock the restic repository with bucket lock rules, and mint an API
// token limited to this bucket. The setup token is not kept.
func (e *Engine) CloudflareSetup(ctx context.Context, in CFSetupInput) (CFSetupResult, error) {
	c, err := cfClient(in.Token)
	if err != nil {
		return CFSetupResult{}, err
	}
	acct := strings.TrimSpace(in.AccountID)
	bucket := strings.TrimSpace(in.Bucket)
	jur := cloudflare.NormJurisdiction(in.Jurisdiction)
	prefix := strings.Trim(strings.TrimSpace(in.Prefix), "/")
	switch {
	case acct == "":
		return CFSetupResult{}, badRequest("Pilih akun Cloudflare")
	case !cloudflare.ValidBucketName(bucket):
		return CFSetupResult{}, badRequest("Nama bucket R2 harus 3–64 karakter: huruf kecil, angka, dan tanda minus, tidak diawali atau diakhiri minus")
	case jur != "default" && jur != "eu":
		return CFSetupResult{}, badRequest("Jurisdiksi R2 harus otomatis atau eu")
	case !locationHints[in.LocationHint]:
		return CFSetupResult{}, badRequest("Lokasi bucket tidak dikenal: %s", in.LocationHint)
	case in.LockDays < 0 || in.LockDays > 3650:
		return CFSetupResult{}, badRequest("Masa bucket lock harus 0–3650 hari")
	}
	res := CFSetupResult{LockDays: in.LockDays, Messages: []string{}}

	if in.Create {
		if _, err := c.CreateBucket(ctx, acct, jur, bucket, in.LocationHint); err != nil {
			var ae *cloudflare.APIError
			// 10004: the bucket already exists in this account; just use it.
			if !errors.As(err, &ae) || ae.Code != 10004 {
				return res, cfError(err, "membuat bucket "+bucket, "Workers R2 Storage: Edit")
			}
			res.Messages = append(res.Messages, fmt.Sprintf("Bucket %s sudah ada; bucket itu yang dipakai.", bucket))
		} else {
			res.Created = true
			res.Messages = append(res.Messages, fmt.Sprintf("Bucket %s dibuat.", bucket))
		}
	}

	if in.LockDays > 0 {
		existing, err := c.LockRules(ctx, acct, jur, bucket)
		if err != nil {
			return res, cfError(err, "membaca bucket lock", "Workers R2 Storage: Edit")
		}
		if err := c.PutLockRules(ctx, acct, jur, bucket, cloudflare.MergeLockRules(existing, prefix, in.LockDays)); err != nil {
			return res, cfError(err, "memasang bucket lock", "Workers R2 Storage: Edit")
		}
		res.Messages = append(res.Messages, fmt.Sprintf("Bucket lock %d hari dipasang untuk data backup. Selama itu backup tidak bisa dihapus, termasuk oleh Anda.", in.LockDays))
	} else {
		res.Messages = append(res.Messages, "Bucket lock tidak dipasang, jadi backup di R2 bisa dihapus dari VM ini.")
	}

	group, err := c.PermissionGroupID(ctx, acct, cloudflare.BucketItemWrite, cloudflare.BucketScope)
	if err != nil {
		return res, cfError(err, "mencari izin token R2", "Account API Tokens: Edit")
	}
	res.TokenName = truncate("BackupBro "+e.Hostname()+" · "+bucket, 120)
	tok, err := c.CreateAccountToken(ctx, acct, res.TokenName, []cloudflare.Policy{
		cloudflare.NewPolicy(map[string]string{cloudflare.BucketResource(acct, jur, bucket): "*"}, group),
	})
	if err != nil {
		return res, cfError(err, "membuat token R2 untuk bucket "+bucket, "Account API Tokens: Edit")
	}
	keyID, secretKey := cloudflare.S3Credentials(tok)
	cfg := model.DestConfig{Endpoint: cloudflare.R2Endpoint(acct, jur), Bucket: bucket, Prefix: prefix, Region: "auto", Provider: "r2"}
	res.Config = cfg.View(model.DestS3)
	res.Secrets = map[string]string{"accessKeyId": keyID, "secretAccessKey": secretKey}
	res.Messages = append(res.Messages, fmt.Sprintf("Token %q dibuat, hanya untuk bucket %s.", res.TokenName, bucket))

	if err := cfWaitReady(ctx, cfg, model.Secrets(res.Secrets)); err != nil {
		slog.Warn("token R2 baru belum aktif", "bucket", bucket, "err", err)
		res.Messages = append(res.Messages, "Token baru belum aktif di R2. Tunggu sebentar, lalu tekan Uji koneksi.")
	} else {
		res.Ready = true
	}
	return res, nil
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
