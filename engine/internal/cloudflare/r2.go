package cloudflare

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

// BucketItemWrite is the permission group of a token that can read, write
// and list objects in specific buckets (R2 "Object Read & Write").
const BucketItemWrite = "Workers R2 Storage Bucket Item Write"

// BucketScope is the resource scope of bucket-level permission groups.
const BucketScope = "com.cloudflare.edge.r2.bucket"

var bucketNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}[a-z0-9]$`)

// ValidBucketName reports whether name is a valid R2 bucket name.
func ValidBucketName(name string) bool { return bucketNameRE.MatchString(name) }

// NormJurisdiction maps "" to "default" and lowercases the rest.
func NormJurisdiction(j string) string {
	j = strings.ToLower(strings.TrimSpace(j))
	if j == "" {
		return "default"
	}
	return j
}

// R2Endpoint is the S3 endpoint (without scheme) for an account and jurisdiction.
func R2Endpoint(account, jurisdiction string) string {
	j := NormJurisdiction(jurisdiction)
	if j == "default" {
		return account + ".r2.cloudflarestorage.com"
	}
	return account + "." + j + ".r2.cloudflarestorage.com"
}

// BucketResource is the token policy resource for one bucket.
func BucketResource(account, jurisdiction, bucket string) string {
	return BucketScope + "." + account + "_" + NormJurisdiction(jurisdiction) + "_" + bucket
}

// S3Credentials derives the R2 S3 access key pair from an API token:
// the key id is the token id, the secret is the SHA-256 (hex) of its value.
func S3Credentials(t Token) (accessKeyID, secretAccessKey string) {
	sum := sha256.Sum256([]byte(t.Value))
	return t.ID, hex.EncodeToString(sum[:])
}

// restic writes these keys under the repository prefix. locks/ is left out
// on purpose: restic must be able to delete its own lock files, otherwise
// every run leaves one behind and later runs read them all.
var lockedParts = []string{"config", "keys/", "data/", "index/", "snapshots/", ".backupbro-check/"}

// RuleIDPrefix marks lock rules created by BackupBro.
const RuleIDPrefix = "backupbro-"

var nonID = regexp.MustCompile(`[^a-z0-9]+`)

func rulePrefixKey(prefix string) string {
	k := strings.Trim(nonID.ReplaceAllString(strings.ToLower(prefix), "-"), "-")
	if k == "" {
		k = "root"
	}
	if len(k) > 40 {
		k = k[:40]
	}
	return k
}

// MergeLockRules returns existing plus age-based rules that lock the restic
// repository at prefix for days. Earlier BackupBro rules for the same prefix
// are replaced; other rules are kept unchanged. days <= 0 only removes them.
func MergeLockRules(existing []LockRule, prefix string, days int) []LockRule {
	prefix = strings.Trim(prefix, "/")
	idBase := RuleIDPrefix + rulePrefixKey(prefix) + "-"
	out := make([]LockRule, 0, len(existing)+len(lockedParts))
	for _, r := range existing {
		if !strings.HasPrefix(r.ID, idBase) {
			out = append(out, r)
		}
	}
	if days <= 0 {
		return out
	}
	base := ""
	if prefix != "" {
		base = prefix + "/"
	}
	for _, part := range lockedParts {
		out = append(out, LockRule{
			ID:        idBase + strings.Trim(nonID.ReplaceAllString(part, "-"), "-"),
			Enabled:   true,
			Prefix:    base + part,
			Condition: LockCondition{Type: "Age", MaxAgeSeconds: int64(days) * 86400},
		})
	}
	return out
}
