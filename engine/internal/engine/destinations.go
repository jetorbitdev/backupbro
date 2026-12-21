package engine

import (
	"context"
	"log/slog"
	"path"
	"path/filepath"
	"strings"
	"time"

	"backupbro/engine/internal/check"
	"backupbro/engine/internal/gdrive"
	"backupbro/engine/internal/ids"
	"backupbro/engine/internal/kit"
	"backupbro/engine/internal/model"
	"backupbro/engine/internal/restic"
)

// DestinationView is the API shape of a destination (no secret values).
type DestinationView struct {
	ID              string             `json:"id"`
	Name            string             `json:"name"`
	Type            string             `json:"type"`
	Config          map[string]any     `json:"config"`
	SecretsSet      []string           `json:"secretsSet"`
	RepoPasswordSet bool               `json:"repoPasswordSet"`
	Repository      string             `json:"repository"`
	CreatedAt       time.Time          `json:"createdAt"`
	Check           *model.CheckResult `json:"check"`
	Stats           *model.RepoStats   `json:"stats"`
	UsedBy          []string           `json:"usedBy"`
}

// DestinationInput is the body of POST/PUT /v1/destinations.
type DestinationInput struct {
	Name    string           `json:"name"`
	Type    string           `json:"type"`
	Config  model.DestConfig `json:"config"`
	Secrets model.Secrets    `json:"secrets"`
	Init    *bool            `json:"init"`
}

func (e *Engine) destView(d model.Destination, usedBy []string) DestinationView {
	if usedBy == nil {
		usedBy = []string{}
	}
	return DestinationView{
		ID: d.ID, Name: d.Name, Type: d.Type, Config: d.Config.View(d.Type),
		SecretsSet: d.SecretKeys(), RepoPasswordSet: d.Secrets["repoPassword"] != "",
		Repository: restic.Address(d.Type, d.Config), CreatedAt: d.CreatedAt,
		Check: d.Check, Stats: d.Stats, UsedBy: usedBy,
	}
}

func (e *Engine) usage() (map[string][]string, error) {
	jobs, err := e.store.ListJobs()
	if err != nil {
		return nil, err
	}
	used := map[string][]string{}
	for _, j := range jobs {
		seen := map[string]bool{}
		for _, id := range append([]string{j.Job.DestinationID}, j.Job.CopyDestinationIDs...) {
			if id != "" && !seen[id] {
				seen[id] = true
				used[id] = append(used[id], j.Job.ID)
			}
		}
	}
	return used, nil
}

// Destinations is GET /v1/destinations.
func (e *Engine) Destinations() ([]DestinationView, error) {
	ds, err := e.store.ListDestinations()
	if err != nil {
		return nil, err
	}
	used, err := e.usage()
	if err != nil {
		return nil, err
	}
	out := []DestinationView{}
	for _, d := range ds {
		out = append(out, e.destView(d, used[d.ID]))
	}
	return out, nil
}

// Destination is GET /v1/destinations/:id.
func (e *Engine) Destination(id string) (DestinationView, error) {
	d, err := e.store.GetDestination(id)
	if isNotFound(err) {
		return DestinationView{}, notFound("Tujuan")
	}
	if err != nil {
		return DestinationView{}, err
	}
	used, err := e.usage()
	if err != nil {
		return DestinationView{}, err
	}
	return e.destView(d, used[id]), nil
}

func normalizeDest(typ string, c *model.DestConfig) error {
	trim := func(s *string) { *s = strings.TrimSpace(*s) }
	for _, s := range []*string{&c.Endpoint, &c.Bucket, &c.Prefix, &c.Region, &c.Provider, &c.Host, &c.User, &c.Path, &c.URL, &c.RootFolderID, &c.TeamDrive, &c.ClientID} {
		trim(s)
	}
	switch typ {
	case model.DestS3:
		if c.Bucket == "" {
			return badRequest("Nama bucket wajib diisi")
		}
		if c.Endpoint == "" && c.Provider != "aws" {
			return badRequest("Endpoint S3 wajib diisi")
		}
		c.Prefix = strings.Trim(c.Prefix, "/")
		if c.Provider == "" || c.Provider == "other" {
			c.Provider = kit.GuessProvider(c.Endpoint)
		}
		if c.Provider == "r2" {
			if strings.Contains(c.Endpoint, "ACCOUNT_ID") {
				return badRequest("Ganti ACCOUNT_ID di endpoint dengan account ID Cloudflare Anda")
			}
			if c.Region == "" {
				c.Region = "auto"
			}
		}
	case model.DestSFTP, model.DestFTP:
		if c.Host == "" || c.User == "" {
			return badRequest("Host dan user wajib diisi")
		}
		if c.Port == 0 {
			c.Port = map[string]int{model.DestSFTP: 22, model.DestFTP: 21}[typ]
		}
		if typ == model.DestSFTP {
			if c.Path == "" {
				return badRequest("Path folder di server wajib diisi")
			}
		} else if c.Path == "" {
			c.Path = "backupbro"
		}
	case model.DestRest:
		u := strings.TrimPrefix(c.URL, "rest:")
		if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
			return badRequest("URL rest-server harus diawali http:// atau https://")
		}
		c.URL = strings.TrimRight(u, "/")
	case model.DestLocal:
		if !strings.HasPrefix(c.Path, "/") {
			return badRequest("Path folder lokal harus absolut, misalnya /data/local-repo")
		}
		c.Path = path.Clean(c.Path)
	case model.DestGDrive:
		c.Path = strings.Trim(c.Path, "/")
		if c.Path == "" {
			c.Path = gdrive.DefaultPath
		}
	default:
		return badRequest("Jenis tujuan tidak dikenal: %s", typ)
	}
	return nil
}

func validateSecrets(typ string, s model.Secrets) error {
	switch typ {
	case model.DestS3:
		if s["accessKeyId"] == "" || s["secretAccessKey"] == "" {
			return badRequest("Access key dan secret key wajib diisi")
		}
	case model.DestSFTP:
		if s["password"] == "" && s["privateKey"] == "" {
			return badRequest("Isi password atau private key SSH")
		}
	case model.DestFTP:
		if s["password"] == "" {
			return badRequest("Password FTP wajib diisi")
		}
	case model.DestGDrive:
		if err := gdrive.ValidToken(s["token"]); err != nil {
			return errf(400, "invalid_request", "%v", err)
		}
	}
	return nil
}

func (e *Engine) runCheck(ctx context.Context, typ string, cfg model.DestConfig, sec model.Secrets) model.CheckResult {
	return check.Run(ctx, typ, cfg, sec, check.Options{
		DataDir: e.cfg.DataDir, TmpDir: filepath.Join(e.cfg.DataDir, "tmp"), RcloneBin: e.cfg.RcloneBin,
	})
}

// TestDestination is POST /v1/destinations/test.
func (e *Engine) TestDestination(ctx context.Context, in DestinationInput) (model.CheckResult, error) {
	if err := normalizeDest(in.Type, &in.Config); err != nil {
		return model.CheckResult{}, err
	}
	return e.runCheck(ctx, in.Type, in.Config, in.Secrets), nil
}

// CreateDestination is POST /v1/destinations.
func (e *Engine) CreateDestination(ctx context.Context, in DestinationInput) (DestinationView, error) {
	in.Name = strings.TrimSpace(in.Name)
	if err := normalizeDest(in.Type, &in.Config); err != nil {
		return DestinationView{}, err
	}
	if in.Secrets == nil {
		in.Secrets = model.Secrets{}
	}
	if err := validateSecrets(in.Type, in.Secrets); err != nil {
		return DestinationView{}, err
	}
	if in.Name == "" {
		in.Name = kit.StorageName(in.Type, in.Config)
	}
	if in.Secrets["repoPassword"] == "" {
		in.Secrets["repoPassword"] = kit.Password()
	}
	d := model.Destination{ID: ids.New(), Name: in.Name, Type: in.Type, Config: in.Config, Secrets: in.Secrets, CreatedAt: time.Now().UTC()}
	init := in.Init == nil || *in.Init
	if err := e.prepareRepo(ctx, &d, init); err != nil {
		return DestinationView{}, err
	}
	if err := e.store.SaveDestination(d); err != nil {
		return DestinationView{}, err
	}
	e.configChanged()
	return e.Destination(d.ID)
}

// prepareRepo checks d, verifies the password of an existing repository and
// initialises a new one when asked.
func (e *Engine) prepareRepo(ctx context.Context, d *model.Destination, init bool) error {
	chk := e.runCheck(ctx, d.Type, d.Config, d.Secrets)
	d.Check = &chk
	if chk.RepoInitialized {
		if err := e.openAndCheckPassword(ctx, *d); err != nil {
			return err
		}
	} else if init {
		if !chk.OK && chk.Error != "" {
			return errf(400, "check_failed", "Tujuan belum bisa dipakai: %s", chk.Error)
		}
		repo, err := e.restic.Open(ctx, *d, false)
		if err != nil {
			return badRequest("%v", err)
		}
		defer repo.Close()
		var buf strings.Builder
		if err := e.restic.Init(ctx, repo, &buf); err != nil {
			slog.Warn("restic init gagal", "dest", d.Name, "out", buf.String())
			return errf(400, "init_failed", "Gagal membuat repository: %v", err)
		}
		chk.RepoInitialized = true
		chk.Messages = append(chk.Messages, "Repository restic baru dibuat.")
	}
	if chk.RepoInitialized {
		e.refreshStats(ctx, d)
	}
	return nil
}

func (e *Engine) openAndCheckPassword(ctx context.Context, d model.Destination) error {
	repo, err := e.restic.Open(ctx, d, false)
	if err != nil {
		return badRequest("%v", err)
	}
	defer repo.Close()
	err = e.restic.CatConfig(ctx, repo)
	if err == nil {
		return nil
	}
	switch restic.Code(err) {
	case restic.ExitWrongPasswd:
		return errf(409, "wrong_repo_password", "Repository sudah ada di alamat ini, tapi password backup salah.")
	case restic.ExitNoRepo:
		return nil
	}
	return errf(400, "repo_error", "Repository tidak bisa dibuka: %v", err)
}

func (e *Engine) refreshStats(ctx context.Context, d *model.Destination) {
	repo, err := e.restic.Open(ctx, *d, false)
	if err != nil {
		return
	}
	defer repo.Close()
	sctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	bytes, n, err := e.restic.Stats(sctx, repo)
	if err != nil {
		slog.Warn("restic stats gagal", "dest", d.Name, "err", err)
		return
	}
	d.Stats = &model.RepoStats{Bytes: bytes, Snapshots: n, At: time.Now().UTC()}
}

func mergeSecrets(old, in model.Secrets) model.Secrets {
	out := model.Secrets{}
	for k, v := range old {
		out[k] = v
	}
	for k, v := range in {
		if v != "" {
			out[k] = v
		}
	}
	return out
}

// UpdateDestination is PUT /v1/destinations/:id.
func (e *Engine) UpdateDestination(ctx context.Context, id string, in DestinationInput) (DestinationView, error) {
	d, err := e.store.GetDestination(id)
	if isNotFound(err) {
		return DestinationView{}, notFound("Tujuan")
	}
	if err != nil {
		return DestinationView{}, err
	}
	if in.Type == "" {
		in.Type = d.Type
	}
	if err := normalizeDest(in.Type, &in.Config); err != nil {
		return DestinationView{}, err
	}
	d.Secrets = mergeSecrets(d.Secrets, in.Secrets)
	if err := validateSecrets(in.Type, d.Secrets); err != nil {
		return DestinationView{}, err
	}
	if n := strings.TrimSpace(in.Name); n != "" {
		d.Name = n
	}
	d.Type, d.Config = in.Type, in.Config
	if err := e.prepareRepo(ctx, &d, false); err != nil {
		return DestinationView{}, err
	}
	if err := e.store.SaveDestination(d); err != nil {
		return DestinationView{}, err
	}
	e.points.invalidate(id)
	e.configChanged()
	return e.Destination(id)
}

// DeleteDestination is DELETE /v1/destinations/:id.
func (e *Engine) DeleteDestination(id string) error {
	if _, err := e.store.GetDestination(id); isNotFound(err) {
		return notFound("Tujuan")
	}
	used, err := e.usage()
	if err != nil {
		return err
	}
	if len(used[id]) > 0 {
		return errf(409, "in_use", "Tujuan ini masih dipakai %d jadwal. Ubah atau hapus jadwalnya dulu.", len(used[id]))
	}
	if err := e.store.DeleteDestination(id); err != nil {
		return err
	}
	e.points.invalidate(id)
	e.configChanged()
	return nil
}

// CheckDestination is POST /v1/destinations/:id/check.
func (e *Engine) CheckDestination(ctx context.Context, id string) (DestinationView, error) {
	d, err := e.store.GetDestination(id)
	if isNotFound(err) {
		return DestinationView{}, notFound("Tujuan")
	}
	if err != nil {
		return DestinationView{}, err
	}
	chk := e.runCheck(ctx, d.Type, d.Config, d.Secrets)
	d.Check = &chk
	if chk.RepoInitialized {
		if err := e.openAndCheckPassword(ctx, d); err != nil {
			chk.OK = false
			chk.Error = err.Error()
		} else {
			e.refreshStats(ctx, &d)
		}
	}
	if err := e.store.SaveDestination(d); err != nil {
		return DestinationView{}, err
	}
	return e.Destination(id)
}

// saveStats refreshes and stores repository stats after a run.
func (e *Engine) saveStats(ctx context.Context, id string) {
	d, err := e.store.GetDestination(id)
	if err != nil {
		return
	}
	e.refreshStats(ctx, &d)
	if fresh, err := e.store.GetDestination(id); err == nil {
		fresh.Stats = d.Stats
		_ = e.store.SaveDestination(fresh)
	}
}
