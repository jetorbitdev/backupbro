// Package model holds the data types shared between the store, the engine
// and the HTTP API. JSON tags follow docs/ENGINE-API.md.
package model

import (
	"strings"
	"time"
)

// Destination types.
const (
	DestS3    = "s3"
	DestSFTP  = "sftp"
	DestFTP   = "ftp"
	DestRest  = "rest"
	DestLocal = "local"
	// DestGDrive is Google Drive, reached by restic through rclone.
	DestGDrive = "gdrive"
)

// Secrets is a flat map of secret field name → value.
type Secrets map[string]string

// DestConfig is the union of all per-type destination settings. Only the
// fields relevant for the type are emitted by View.
type DestConfig struct {
	// s3
	Endpoint string `json:"endpoint,omitempty"`
	Bucket   string `json:"bucket,omitempty"`
	Prefix   string `json:"prefix,omitempty"`
	Region   string `json:"region,omitempty"`
	Provider string `json:"provider,omitempty"`
	// sftp / ftp / local
	Host string `json:"host,omitempty"`
	Port int    `json:"port,omitempty"`
	User string `json:"user,omitempty"`
	Path string `json:"path,omitempty"`
	TLS  bool   `json:"tls,omitempty"`
	// rest
	URL string `json:"url,omitempty"`
	// gdrive (Path is the folder inside Drive)
	RootFolderID string `json:"rootFolderId,omitempty"`
	TeamDrive    string `json:"teamDrive,omitempty"`
	ClientID     string `json:"clientId,omitempty"`
}

// IsR2 reports whether an S3 config points at Cloudflare R2. Destinations
// saved before R2 became its own provider have provider "other", so the
// endpoint is checked too.
func (c DestConfig) IsR2() bool {
	return c.Provider == "r2" || strings.Contains(strings.ToLower(c.Endpoint), ".r2.cloudflarestorage.com")
}

// View returns the config fields for the given type, always including the
// empty ones so the panel can rely on their presence.
func (c DestConfig) View(typ string) map[string]any {
	switch typ {
	case DestS3:
		return map[string]any{"endpoint": c.Endpoint, "bucket": c.Bucket, "prefix": c.Prefix, "region": c.Region, "provider": c.Provider}
	case DestSFTP:
		return map[string]any{"host": c.Host, "port": c.Port, "user": c.User, "path": c.Path}
	case DestFTP:
		return map[string]any{"host": c.Host, "port": c.Port, "user": c.User, "path": c.Path, "tls": c.TLS}
	case DestRest:
		return map[string]any{"url": c.URL, "user": c.User}
	case DestLocal:
		return map[string]any{"path": c.Path}
	case DestGDrive:
		return map[string]any{"path": c.Path, "rootFolderId": c.RootFolderID, "teamDrive": c.TeamDrive, "clientId": c.ClientID}
	}
	return map[string]any{}
}

// ObjectLock describes S3 Object Lock default retention.
type ObjectLock struct {
	Enabled bool   `json:"enabled"`
	Mode    string `json:"mode"`
	Days    int    `json:"days"`
}

// CheckResult is the outcome of a destination permission probe.
type CheckResult struct {
	At              time.Time   `json:"at"`
	OK              bool        `json:"ok"`
	CanWrite        bool        `json:"canWrite"`
	CanRead         bool        `json:"canRead"`
	CanDelete       bool        `json:"canDelete"`
	ObjectLock      *ObjectLock `json:"objectLock"`
	AppendOnly      bool        `json:"appendOnly"`
	Immutable       bool        `json:"immutable"`
	RepoInitialized bool        `json:"repoInitialized"`
	Messages        []string    `json:"messages"`
	Error           string      `json:"error"`
}

// RepoStats is the cached size of a repository.
type RepoStats struct {
	Bytes     int64     `json:"bytes"`
	Snapshots int       `json:"snapshots"`
	At        time.Time `json:"at"`
}

// Destination is one restic repository. Secrets includes repoPassword.
type Destination struct {
	ID        string
	Name      string
	Type      string
	Config    DestConfig
	Secrets   Secrets
	CreatedAt time.Time
	Check     *CheckResult
	Stats     *RepoStats
}

// SecretKeys returns the names of non-empty secrets except repoPassword.
func (d *Destination) SecretKeys() []string {
	keys := []string{}
	for _, k := range []string{"accessKeyId", "secretAccessKey", "password", "privateKey", "token", "clientSecret"} {
		if d.Secrets[k] != "" {
			keys = append(keys, k)
		}
	}
	return keys
}

// Schedule is the cron expression of a job with a human label.
type Schedule struct {
	Cron  string `json:"cron"`
	Label string `json:"label"`
}

// Retention mirrors restic forget --keep-* flags.
type Retention struct {
	KeepLast    int    `json:"keepLast"`
	KeepHourly  int    `json:"keepHourly"`
	KeepDaily   int    `json:"keepDaily"`
	KeepWeekly  int    `json:"keepWeekly"`
	KeepMonthly int    `json:"keepMonthly"`
	Label       string `json:"label"`
}

// Empty reports whether the retention keeps everything.
func (r Retention) Empty() bool {
	return r.KeepLast == 0 && r.KeepHourly == 0 && r.KeepDaily == 0 && r.KeepWeekly == 0 && r.KeepMonthly == 0
}

// SSHTarget is a server reachable over SSH (key auth).
type SSHTarget struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	User string `json:"user"`
}

// RemoteSource is a set of folders on another server, pulled via ssh+tar.
type RemoteSource struct {
	Name       string   `json:"name"`
	Host       string   `json:"host"`
	Port       int      `json:"port"`
	User       string   `json:"user"`
	Paths      []string `json:"paths"`
	SecretsSet []string `json:"secretsSet"`
}

// Database is one database (or "*" for all) to dump.
type Database struct {
	Name       string     `json:"name"`
	Type       string     `json:"type"` // mysql | postgres | mongo | sqlite
	Host       string     `json:"host,omitempty"`
	Port       int        `json:"port,omitempty"`
	User       string     `json:"user,omitempty"`
	Database   string     `json:"database,omitempty"`
	Path       string     `json:"path,omitempty"`
	SSH        *SSHTarget `json:"ssh"`
	SecretsSet []string   `json:"secretsSet"`
}

// Sources is everything a job backs up.
type Sources struct {
	Paths     []string       `json:"paths"`
	Excludes  []string       `json:"excludes"`
	Remote    []RemoteSource `json:"remote"`
	Databases []Database     `json:"databases"`
}

// Hooks are shell commands run inside the container around a backup.
type Hooks struct {
	Before string `json:"before"`
	After  string `json:"after"`
}

// JobLast summarises the most recent finished run of a job.
type JobLast struct {
	RunID      string    `json:"runId"`
	Status     string    `json:"status"`
	At         time.Time `json:"at"`
	DurationMs int64     `json:"durationMs"`
	Warnings   []string  `json:"warnings"`
}

// Job is a backup schedule.
type Job struct {
	ID                 string     `json:"id"`
	Name               string     `json:"name"`
	Template           string     `json:"template"`
	Description        string     `json:"description"`
	Enabled            bool       `json:"enabled"`
	Schedule           Schedule   `json:"schedule"`
	Retention          Retention  `json:"retention"`
	Sources            Sources    `json:"sources"`
	Hooks              Hooks      `json:"hooks"`
	DestinationID      string     `json:"destinationId"`
	CopyDestinationIDs []string   `json:"copyDestinationIds"`
	CreatedAt          time.Time  `json:"createdAt"`
	Last               *JobLast   `json:"last"`
	Next               *time.Time `json:"next"`
}

// JobSecrets holds per-source secrets keyed by database / remote name.
type JobSecrets struct {
	Databases   map[string]Secrets `json:"databases,omitempty"`
	Remote      map[string]Secrets `json:"remote,omitempty"`
	DatabaseSSH map[string]Secrets `json:"databaseSsh,omitempty"`
}

// Run statuses.
const (
	RunQueued  = "queued"
	RunRunning = "running"
	RunSuccess = "success"
	RunFailed  = "failed"
	RunPartial = "partial"
)

// RunSnapshot is one snapshot created by a run.
type RunSnapshot struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
}

// RunCopy is the result of copying a run to a secondary destination.
type RunCopy struct {
	DestinationID string `json:"destinationId"`
	Status        string `json:"status"`
	Error         string `json:"error"`
}

// Run is one execution of a job.
type Run struct {
	ID           string        `json:"id"`
	JobID        string        `json:"jobId"`
	JobName      string        `json:"jobName"`
	Trigger      string        `json:"trigger"`
	Status       string        `json:"status"`
	StartedAt    *time.Time    `json:"startedAt"`
	FinishedAt   *time.Time    `json:"finishedAt"`
	DurationMs   int64         `json:"durationMs"`
	BytesAdded   int64         `json:"bytesAdded"`
	FilesNew     int64         `json:"filesNew"`
	FilesChanged int64         `json:"filesChanged"`
	Snapshots    []RunSnapshot `json:"snapshots"`
	Copies       []RunCopy     `json:"copies"`
	Error        string        `json:"error"`
	// Warnings are problems that leave the backup itself intact, such as a
	// failed retention.
	Warnings []string `json:"warnings"`
	Log      *string  `json:"log,omitempty"`
}

// Task statuses and kinds.
const (
	TaskRunning = "running"
	TaskSuccess = "success"
	TaskFailed  = "failed"

	TaskRestore     = "restore"
	TaskVerify      = "verify"
	TaskRestoreTest = "restore-test"
	TaskRecover     = "recover"
)

// Task is a long-running non-backup operation.
type Task struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Status     string     `json:"status"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	Progress   float64    `json:"progress"`
	Message    string     `json:"message"`
	Log        string     `json:"log"`
	Error      string     `json:"error"`
}

// VerifySettings controls scheduled repository checks and restore tests.
type VerifySettings struct {
	CheckCron          string `json:"checkCron"`
	CheckSubsetPercent int    `json:"checkSubsetPercent"`
	RestoreTestCron    string `json:"restoreTestCron"`
}

// Settings are global engine settings.
type Settings struct {
	Hostname         string         `json:"hostname"`
	Timezone         string         `json:"timezone"`
	LimitUploadKiB   int            `json:"limitUploadKiB"`
	LimitDownloadKiB int            `json:"limitDownloadKiB"`
	Verify           VerifySettings `json:"verify"`
}

// Notification channel configs. Secrets live in NotifySecrets.
type TelegramConfig struct {
	Enabled    bool     `json:"enabled"`
	ChatID     string   `json:"chatId"`
	Mode       string   `json:"mode"`
	SecretsSet []string `json:"secretsSet"`
}

type EmailConfig struct {
	Enabled    bool     `json:"enabled"`
	SMTPHost   string   `json:"smtpHost"`
	SMTPPort   int      `json:"smtpPort"`
	SMTPUser   string   `json:"smtpUser"`
	From       string   `json:"from"`
	To         string   `json:"to"`
	TLS        string   `json:"tls"` // starttls | tls | none
	Mode       string   `json:"mode"`
	SecretsSet []string `json:"secretsSet"`
}

type DiscordConfig struct {
	Enabled    bool     `json:"enabled"`
	Mode       string   `json:"mode"`
	SecretsSet []string `json:"secretsSet"`
}

type WebhookConfig struct {
	Enabled    bool     `json:"enabled"`
	URL        string   `json:"url"`
	Mode       string   `json:"mode"`
	SecretsSet []string `json:"secretsSet"`
}

type HealthchecksConfig struct {
	Enabled    bool       `json:"enabled"`
	URL        string     `json:"url"`
	GraceHours int        `json:"graceHours"`
	LastPingAt *time.Time `json:"lastPingAt"`
	LastPingOK *bool      `json:"lastPingOk"`
}

type NotifyEvents struct {
	StorageLow  bool `json:"storageLow"`
	RestoreTest bool `json:"restoreTest"`
}

// Notifications is the full notification configuration.
type Notifications struct {
	Telegram     TelegramConfig     `json:"telegram"`
	Email        EmailConfig        `json:"email"`
	Discord      DiscordConfig      `json:"discord"`
	Webhook      WebhookConfig      `json:"webhook"`
	Healthchecks HealthchecksConfig `json:"healthchecks"`
	Events       NotifyEvents       `json:"events"`
}

// NotifySecrets holds channel secrets: telegram.botToken,
// email.smtpPassword, discord.webhookUrl, webhook.secret.
type NotifySecrets struct {
	Telegram Secrets `json:"telegram,omitempty"`
	Email    Secrets `json:"email,omitempty"`
	Discord  Secrets `json:"discord,omitempty"`
	Webhook  Secrets `json:"webhook,omitempty"`
}
