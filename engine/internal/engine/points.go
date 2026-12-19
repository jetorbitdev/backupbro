package engine

import (
	"context"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"backupbro/engine/internal/dump"
	"backupbro/engine/internal/restic"
	"backupbro/engine/internal/runner"
)

const pointsMaxAge = 5 * time.Minute

type pointsEntry struct {
	mu    sync.Mutex
	at    time.Time
	errAt time.Time
	snaps []restic.Snapshot
}

type pointsCache struct {
	mu      sync.Mutex
	entries map[string]*pointsEntry
}

func (c *pointsCache) entry(id string) *pointsEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	en, ok := c.entries[id]
	if !ok {
		en = &pointsEntry{}
		c.entries[id] = en
	}
	return en
}

func (c *pointsCache) invalidate(id string) {
	en := c.entry(id)
	en.mu.Lock()
	en.at = time.Time{}
	en.mu.Unlock()
}

// peek returns cached snapshots without refreshing, and whether they're fresh.
func (c *pointsCache) peek(id string) ([]restic.Snapshot, bool, bool) {
	en := c.entry(id)
	en.mu.Lock()
	defer en.mu.Unlock()
	// A recent failure counts as fresh so an unreachable destination is not
	// hammered by every overview request.
	return en.snaps, en.snaps != nil, time.Since(en.at) < pointsMaxAge || time.Since(en.errAt) < time.Minute
}

// snapshots returns all BackupBro snapshots of a destination, cached for up
// to five minutes. Concurrent callers share one restic invocation.
func (e *Engine) snapshots(ctx context.Context, destID string) ([]restic.Snapshot, error) {
	en := e.points.entry(destID)
	en.mu.Lock()
	defer en.mu.Unlock()
	if en.snaps != nil && time.Since(en.at) < pointsMaxAge {
		return en.snaps, nil
	}
	d, err := e.store.GetDestination(destID)
	if isNotFound(err) {
		return nil, notFound("Tujuan")
	}
	if err != nil {
		return nil, err
	}
	repo, err := e.restic.Open(ctx, d, false)
	if err != nil {
		return nil, badRequest("%v", err)
	}
	defer repo.Close()
	snaps, err := e.restic.Snapshots(ctx, repo, "bb")
	if err != nil {
		en.errAt = time.Now()
		return nil, errf(502, "restic_error", "Gagal membaca titik pemulihan dari %s: %v", d.Name, err)
	}
	sort.Slice(snaps, func(i, j int) bool { return snaps[i].Time.Before(snaps[j].Time) })
	en.snaps, en.at = snaps, time.Now()
	return snaps, nil
}

// PointItem is one snapshot inside a restore point.
type PointItem struct {
	SnapshotID string   `json:"snapshotId"`
	Kind       string   `json:"kind"`
	Label      string   `json:"label"`
	DBType     string   `json:"dbType,omitempty"`
	DBName     string   `json:"dbName,omitempty"`
	Path       string   `json:"path,omitempty"`
	Paths      []string `json:"paths,omitempty"`
	Bytes      int64    `json:"bytes"`
}

// Point is one run as seen in the repository.
type Point struct {
	RunID      string      `json:"runId"`
	Time       time.Time   `json:"time"`
	Trigger    string      `json:"trigger"`
	BytesAdded int64       `json:"bytesAdded"`
	TotalBytes int64       `json:"totalBytes"`
	Note       string      `json:"note"`
	Items      []PointItem `json:"items"`
}

// Points is the response of GET /v1/jobs/:id/points.
type Points struct {
	DestinationID string  `json:"destinationId"`
	Total         int     `json:"total"`
	Points        []Point `json:"points"`
}

func (e *Engine) snapRoot(s restic.Snapshot) string { return runner.SnapshotRoot(s, e.cfg.HostRoot) }

func hostPath(root, p string) string {
	if root == "" || root == "/" {
		return p
	}
	if p == root {
		return "/"
	}
	if rest, ok := strings.CutPrefix(p, root+"/"); ok {
		return "/" + rest
	}
	return p
}

func (e *Engine) pointItem(s restic.Snapshot) PointItem {
	it := PointItem{SnapshotID: s.ShortID, Kind: s.Tag("bb-kind")}
	if s.Summary != nil {
		it.Bytes = s.Summary.TotalBytesProcessed
	}
	switch it.Kind {
	case "db":
		if len(s.Paths) > 0 {
			typ, name, _ := dump.ParseSnapshotPath(s.Paths[0])
			it.DBType, it.DBName, it.Path = typ, name, s.Paths[0]
			it.Label = name + " (" + dump.TypeLabel(typ) + ")"
			if name == dump.AllMongo {
				it.Label = "Semua database (MongoDB)"
			}
		}
	case "remote":
		if len(s.Paths) > 0 {
			it.Path = s.Paths[0]
			it.Label = strings.TrimSuffix(path.Base(s.Paths[0]), ".tar") + " (SSH)"
		}
	default:
		it.Label = "File"
		for _, p := range s.Paths {
			it.Paths = append(it.Paths, hostPath(e.snapRoot(s), p))
		}
	}
	return it
}

// groupPoints groups the snapshots of one job by bb-run, newest first.
func (e *Engine) groupPoints(snaps []restic.Snapshot, jobID string) []Point {
	byRun := map[string]*Point{}
	var order []string
	for _, s := range snaps {
		if s.Tag("bb-job") != jobID || s.Tag("bb-kind") == "config" {
			continue
		}
		runID := s.Tag("bb-run")
		p, ok := byRun[runID]
		if !ok {
			p = &Point{RunID: runID, Time: s.Time.UTC(), Trigger: s.Tag("bb-trigger"), Items: []PointItem{}}
			byRun[runID] = p
			order = append(order, runID)
		}
		if s.Time.Before(p.Time) {
			p.Time = s.Time.UTC()
		}
		if s.Summary != nil {
			p.BytesAdded += s.Summary.DataAdded
			p.TotalBytes += s.Summary.TotalBytesProcessed
		}
		p.Items = append(p.Items, e.pointItem(s))
	}
	out := make([]Point, 0, len(order))
	for _, id := range order {
		p := byRun[id]
		// Databases first, then files, like the restore screen.
		sort.SliceStable(p.Items, func(i, j int) bool { return p.Items[i].Kind == "db" && p.Items[j].Kind != "db" })
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out
}

// JobPoints is GET /v1/jobs/:id/points.
func (e *Engine) JobPoints(ctx context.Context, jobID string, limit int, before time.Time) (Points, error) {
	rec, err := e.store.GetJob(jobID)
	if isNotFound(err) {
		return Points{}, notFound("Jadwal")
	}
	if err != nil {
		return Points{}, err
	}
	snaps, err := e.snapshots(ctx, rec.Job.DestinationID)
	if err != nil {
		return Points{}, err
	}
	all := e.groupPoints(snaps, jobID)
	tested := e.restoreTestedRuns()
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	res := Points{DestinationID: rec.Job.DestinationID, Total: len(all), Points: []Point{}}
	for _, p := range all {
		if !before.IsZero() && !p.Time.Before(before) {
			continue
		}
		switch {
		case tested[p.RunID]:
			p.Note = "Uji restore lolos"
		case p.Trigger == "manual":
			p.Note = "Backup manual"
		}
		res.Points = append(res.Points, p)
		if len(res.Points) >= limit {
			break
		}
	}
	return res, nil
}

func (e *Engine) restoreTestedRuns() map[string]bool {
	var ids []string
	_, _ = e.store.GetKV("restoreTestedRuns", &ids)
	out := map[string]bool{}
	for _, id := range ids {
		out[id] = true
	}
	return out
}

// Entry is one file or folder in a snapshot listing.
type Entry struct {
	Name  string    `json:"name"`
	Path  string    `json:"path"`
	Type  string    `json:"type"`
	Size  int64     `json:"size"`
	Mtime time.Time `json:"mtime"`
}

func (e *Engine) findSnapshot(ctx context.Context, destID, snapID string) (restic.Snapshot, error) {
	snaps, err := e.snapshots(ctx, destID)
	if err != nil {
		return restic.Snapshot{}, err
	}
	for _, s := range snaps {
		if s.ShortID == snapID || s.ID == snapID || (len(snapID) >= 8 && strings.HasPrefix(s.ID, snapID)) {
			return s, nil
		}
	}
	return restic.Snapshot{}, notFound("Snapshot")
}

func (e *Engine) repoFor(ctx context.Context, destID string) (*restic.Repo, error) {
	d, err := e.store.GetDestination(destID)
	if isNotFound(err) {
		return nil, notFound("Tujuan")
	}
	if err != nil {
		return nil, err
	}
	repo, err := e.restic.Open(ctx, d, false)
	if err != nil {
		return nil, badRequest("%v", err)
	}
	return repo, nil
}

func toEntry(root string, n restic.Node) Entry {
	return Entry{Name: n.Name, Path: hostPath(root, n.Path), Type: n.Type, Size: n.Size, Mtime: n.Mtime.UTC()}
}

// snapPath maps a host path to the path inside snap.
func (e *Engine) snapPath(snap restic.Snapshot, p string) string {
	if s := snap.Tag("bb-kind"); s == "db" || s == "remote" || s == "config" {
		return p
	}
	return runner.MapHostPath(e.snapRoot(snap), p)
}

// Ls is GET /v1/snapshots/:dest/:snap/ls.
func (e *Engine) Ls(ctx context.Context, destID, snapID, p string) (map[string]any, error) {
	snap, err := e.findSnapshot(ctx, destID, snapID)
	if err != nil {
		return nil, err
	}
	repo, err := e.repoFor(ctx, destID)
	if err != nil {
		return nil, err
	}
	defer repo.Close()
	root := e.snapRoot(snap)
	entries := []Entry{}
	if p == "" {
		// Top level: the source paths of the snapshot.
		want := map[string]bool{}
		for _, sp := range snap.Paths {
			want[sp] = true
		}
		err = e.restic.Ls(ctx, repo, snap.ID, "", false, func(n restic.Node) bool {
			if want[n.Path] {
				entries = append(entries, toEntry(root, n))
				delete(want, n.Path)
			}
			return len(want) > 0
		})
		if err != nil {
			return nil, errf(502, "restic_error", "Gagal membaca isi snapshot: %v", err)
		}
		return map[string]any{"path": "", "entries": entries}, nil
	}
	p = path.Clean("/" + p)
	dir := e.snapPath(snap, p)
	err = e.restic.Ls(ctx, repo, snap.ID, dir, false, func(n restic.Node) bool {
		if path.Dir(n.Path) == dir && n.Path != dir {
			entries = append(entries, toEntry(root, n))
		}
		return len(entries) < 5000
	})
	if err != nil {
		return nil, errf(502, "restic_error", "Gagal membaca isi snapshot: %v", err)
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if (entries[i].Type == "dir") != (entries[j].Type == "dir") {
			return entries[i].Type == "dir"
		}
		return entries[i].Name < entries[j].Name
	})
	return map[string]any{"path": p, "entries": entries}, nil
}

// Find is GET /v1/snapshots/:dest/:snap/find. It streams the whole tree and
// stops after 200 matches.
func (e *Engine) Find(ctx context.Context, destID, snapID, q string) (map[string]any, error) {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return nil, badRequest("Kata kunci pencarian kosong")
	}
	snap, err := e.findSnapshot(ctx, destID, snapID)
	if err != nil {
		return nil, err
	}
	repo, err := e.repoFor(ctx, destID)
	if err != nil {
		return nil, err
	}
	defer repo.Close()
	root := e.snapRoot(snap)
	entries := []Entry{}
	err = e.restic.Ls(ctx, repo, snap.ID, "", true, func(n restic.Node) bool {
		if strings.Contains(strings.ToLower(n.Name), q) {
			entries = append(entries, toEntry(root, n))
		}
		return len(entries) < 200
	})
	if err != nil {
		return nil, errf(502, "restic_error", "Gagal mencari di snapshot: %v", err)
	}
	return map[string]any{"entries": entries}, nil
}
