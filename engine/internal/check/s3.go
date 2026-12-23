package check

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"backupbro/engine/internal/model"
)

func probeS3(ctx context.Context, cfg model.DestConfig, sec model.Secrets, _ Options, res *model.CheckResult) error {
	host, secure, err := parseS3Endpoint(cfg.Endpoint)
	if err != nil {
		return err
	}
	bucket := strings.TrimSpace(cfg.Bucket)
	if bucket == "" {
		return errors.New("Nama bucket wajib diisi.")
	}
	accessKey, secretKey := strings.TrimSpace(sec["accessKeyId"]), strings.TrimSpace(sec["secretAccessKey"])
	if accessKey == "" || secretKey == "" {
		return errors.New("Access key ID dan secret access key wajib diisi.")
	}

	client, err := minio.New(host, &minio.Options{
		Creds:  credentials.NewStaticV4(accessKey, secretKey, ""),
		Secure: secure,
		Region: clientRegion(cfg),
		// minio-go retries 10 times with backoff by default, which would
		// swallow the whole probe timeout on an unreachable endpoint.
		MaxRetries: 2,
	})
	if err != nil {
		return fmt.Errorf("Endpoint S3 tidak valid: %v", err)
	}

	prefix := strings.Trim(cfg.Prefix, "/")
	key := s3Key(prefix, ".backupbro-check", randomHex(16))
	content := testContent()

	// Buckets with Object Lock reject uploads without Content-MD5 (or a
	// checksum header), so always send it.
	_, err = client.PutObject(ctx, bucket, key, bytes.NewReader(content), int64(len(content)), minio.PutObjectOptions{
		ContentType:      "text/plain",
		SendContentMd5:   true,
		DisableMultipart: true,
	})
	if err != nil {
		return s3Error(ctx, host, bucket, err)
	}
	res.CanWrite = true

	data, err := readS3Object(ctx, client, bucket, key)
	switch {
	case err != nil && s3Code(err) == "":
		return s3Error(ctx, host, bucket, err)
	case err != nil && isS3AccessDenied(err):
		fail(res, "Key ini bisa menulis tapi tidak bisa membaca objek. restic butuh izin baca.")
	case err != nil:
		fail(res, "File uji tidak bisa dibaca: "+s3Error(ctx, host, bucket, err).Error())
	case !bytes.Equal(data, content):
		fail(res, "Isi file uji yang dibaca berbeda dari yang ditulis.")
	default:
		res.CanRead = true
	}

	r2 := cfg.IsR2()
	r2Locked := false
	err = client.RemoveObject(ctx, bucket, key, minio.RemoveObjectOptions{})
	switch {
	case err == nil:
		res.CanDelete = true
	case s3Code(err) == "":
		return s3Error(ctx, host, bucket, err)
	case s3Code(err) == "ObjectLockedByBucketPolicy":
		r2Locked = true
	case !isS3AccessDenied(err):
		say(res, "Hapus objek ditolak server (%s); dianggap tidak bisa menghapus.", s3Code(err))
	}

	// R2 has no S3 Object Lock API; its bucket lock rules only show up as
	// a refused delete (ObjectLockedByBucketPolicy).
	var lock *model.ObjectLock
	if !r2 {
		if lock, err = s3ObjectLock(ctx, client, bucket); err != nil {
			return s3Error(ctx, host, bucket, err)
		}
	}
	res.ObjectLock = lock
	locked := lock != nil && lock.Days > 0

	if _, err := client.StatObject(ctx, bucket, s3Key(prefix, "config"), minio.StatObjectOptions{}); err == nil {
		res.RepoInitialized = true
	} else if e := ctxErr(ctx); e != nil {
		return e
	}

	res.Immutable = !res.CanDelete || locked

	if r2 {
		if res.CanDelete {
			say(res, "Token R2 selalu bisa menghapus objek, jadi perlindungan ransomware di R2 datang dari bucket lock. Di dashboard Cloudflare: R2 → bucket ini → Settings → Bucket lock rules → Add rule, tanpa prefix (atau prefix = folder di bucket), retention misalnya 30 hari. Lalu uji lagi.")
		} else if r2Locked {
			say(res, "Bucket lock R2 aktif: objek di bucket ini tidak bisa dihapus sampai masa retention-nya lewat.")
		}
		if !res.CanDelete {
			say(res, "File uji kecil tertinggal di %s karena tidak bisa dihapus. Ini aman.", key)
		}
		return nil
	}

	if !res.CanDelete {
		say(res, "Key ini tidak bisa menghapus objek. Bagus.")
	}
	switch {
	case locked:
		say(res, "Object Lock aktif, retention %d hari (mode %s).", lock.Days, lock.Mode)
		if res.CanDelete {
			say(res, "Key ini bisa menghapus objek, tapi Object Lock menyimpan versi lama selama masa retention.")
		}
	case lock != nil:
		say(res, "Object Lock aktif di bucket, tapi tanpa default retention, jadi objek baru belum terkunci. Atur di pengaturan bucket.")
	}
	if res.CanDelete && !locked {
		say(res, "Key ini bisa menghapus backup. Buat application key tanpa izin hapus supaya tahan ransomware.")
	}
	if !res.CanDelete {
		say(res, "File uji kecil tertinggal di %s karena tidak bisa dihapus. Ini aman.", key)
	}
	return nil
}

func readS3Object(ctx context.Context, client *minio.Client, bucket, key string) ([]byte, error) {
	obj, err := client.GetObject(ctx, bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	defer obj.Close()
	return io.ReadAll(io.LimitReader(obj, 1<<20))
}

// s3ObjectLock returns the bucket's Object Lock state, or nil if it is not
// configured. Only network failures are returned as errors.
func s3ObjectLock(ctx context.Context, client *minio.Client, bucket string) (*model.ObjectLock, error) {
	status, mode, validity, unit, err := client.GetObjectLockConfig(ctx, bucket)
	if err != nil {
		if s3Code(err) == "" {
			return nil, err
		}
		return nil, nil
	}
	if status != "Enabled" {
		return nil, nil
	}
	lock := &model.ObjectLock{Enabled: true}
	if mode != nil && *mode != "" && validity != nil && *validity > 0 {
		lock.Mode = strings.ToUpper(string(*mode))
		lock.Days = int(*validity)
		if unit != nil && *unit == minio.Years {
			lock.Days *= 365
		}
	}
	return lock, nil
}

// clientRegion is the signing region. R2 signs with "auto"; leaving it empty
// would make minio-go look the bucket location up first.
func clientRegion(cfg model.DestConfig) string {
	r := strings.TrimSpace(cfg.Region)
	if r == "" && cfg.IsR2() {
		return "auto"
	}
	return r
}

// parseS3Endpoint accepts "host", "host:port", "https://host" or
// "http://host" and returns the host[:port] and whether to use TLS.
func parseS3Endpoint(raw string) (host string, secure bool, err error) {
	host = strings.TrimSpace(raw)
	secure = true
	lower := strings.ToLower(host)
	switch {
	case strings.HasPrefix(lower, "https://"):
		host = host[len("https://"):]
	case strings.HasPrefix(lower, "http://"):
		host = host[len("http://"):]
		secure = false
	}
	if i := strings.IndexByte(host, '/'); i >= 0 {
		host = host[:i]
	}
	if host == "" {
		return "", false, errors.New("Endpoint S3 wajib diisi, misalnya s3.us-west-004.backblazeb2.com.")
	}
	return host, secure, nil
}

// s3Key joins non-empty key parts with "/", never producing a leading slash.
func s3Key(parts ...string) string {
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.Trim(p, "/"); p != "" {
			clean = append(clean, p)
		}
	}
	return strings.Join(clean, "/")
}

// s3Code returns the S3 error code, or "" when err is not a server response
// (network failure, timeout, ...).
func s3Code(err error) string {
	return minio.ToErrorResponse(err).Code
}

func isS3AccessDenied(err error) bool {
	switch s3Code(err) {
	case "AccessDenied", "Forbidden", "Unauthorized", "AllAccessDisabled":
		return true
	}
	return false
}

func s3Error(ctx context.Context, host, bucket string, err error) error {
	if e := ctxErr(ctx); e != nil {
		return e
	}
	resp := minio.ToErrorResponse(err)
	switch resp.Code {
	case "":
		return connectErr(ctx, host, err)
	case "NoSuchBucket":
		return fmt.Errorf("Bucket tidak ditemukan: %q tidak ada di %s.", bucket, host)
	case "InvalidAccessKeyId", "SignatureDoesNotMatch", "InvalidToken", "ExpiredToken", "InvalidSecurity",
		"AccessDenied", "Forbidden", "Unauthorized", "AllAccessDisabled":
		return fmt.Errorf("Kredensial ditolak oleh %s (%s). Periksa access key, secret key, dan izin key untuk bucket %q.", host, resp.Code, bucket)
	case "AuthorizationHeaderMalformed", "PermanentRedirect", "IllegalLocationConstraintException", "InvalidRegion":
		return fmt.Errorf("Region tidak cocok dengan bucket %q (%s). Isi region yang benar.", bucket, resp.Code)
	}
	msg := resp.Message
	if msg == "" {
		msg = err.Error()
	}
	return fmt.Errorf("Server S3 menolak permintaan: %s (%s).", msg, resp.Code)
}

// CanOpen is a quick, read-only test that the credentials can read an existing
// restic repository. restic itself retries S3 errors for many minutes, so a
// wrong key would otherwise look like a hang. Only S3 needs this; the other
// backends fail fast on bad credentials.
func CanOpen(ctx context.Context, typ string, cfg model.DestConfig, sec model.Secrets) error {
	if typ != model.DestS3 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	host, secure, err := parseS3Endpoint(cfg.Endpoint)
	if err != nil {
		return err
	}
	bucket := strings.TrimSpace(cfg.Bucket)
	accessKey, secretKey := strings.TrimSpace(sec["accessKeyId"]), strings.TrimSpace(sec["secretAccessKey"])
	if accessKey == "" || secretKey == "" {
		return errors.New("Access key ID dan secret access key wajib diisi.")
	}
	client, err := minio.New(host, &minio.Options{
		Creds:      credentials.NewStaticV4(accessKey, secretKey, ""),
		Secure:     secure,
		Region:     clientRegion(cfg),
		MaxRetries: 1,
	})
	if err != nil {
		return fmt.Errorf("Endpoint S3 tidak valid: %v", err)
	}
	_, err = client.StatObject(ctx, bucket, s3Key(strings.Trim(cfg.Prefix, "/"), "config"), minio.StatObjectOptions{})
	if err == nil {
		return nil
	}
	if s3Code(err) == "NoSuchKey" {
		return fmt.Errorf("Tidak ada backup di bucket %q%s.", bucket, map[bool]string{true: "", false: " dengan prefix " + cfg.Prefix}[cfg.Prefix == ""])
	}
	return s3Error(ctx, host, bucket, err)
}

// WaitS3Ready polls until the S3 credentials can list the bucket, for keys
// that were just created and may take a few seconds to become valid.
func WaitS3Ready(ctx context.Context, cfg model.DestConfig, sec model.Secrets, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	host, secure, err := parseS3Endpoint(cfg.Endpoint)
	if err != nil {
		return err
	}
	client, err := minio.New(host, &minio.Options{
		Creds:      credentials.NewStaticV4(sec["accessKeyId"], sec["secretAccessKey"], ""),
		Secure:     secure,
		Region:     clientRegion(cfg),
		MaxRetries: 1,
	})
	if err != nil {
		return fmt.Errorf("Endpoint S3 tidak valid: %v", err)
	}
	prefix := strings.Trim(cfg.Prefix, "/")
	if prefix != "" {
		prefix += "/"
	}
	for {
		var lerr error
		for obj := range client.ListObjects(ctx, cfg.Bucket, minio.ListObjectsOptions{Prefix: prefix, MaxKeys: 1}) {
			lerr = obj.Err
			break
		}
		if lerr == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return s3Error(context.Background(), host, cfg.Bucket, lerr)
		case <-time.After(2 * time.Second):
		}
	}
}
