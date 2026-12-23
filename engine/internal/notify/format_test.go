package notify

import (
	"strings"
	"testing"
	"time"
)

func TestHumanBytes(t *testing.T) {
	cases := []struct {
		n    int64
		want string
	}{
		{0, "0 B"},
		{512, "512 B"},
		{4 * 1024, "4 KB"},
		{1536, "1,5 KB"},
		{84 * 1024 * 1024, "84 MB"},
		{184 * 1024 * 1024 * 1024 / 10, "18,4 GB"},
		{17 * 1024 * 1024 * 1024 / 10, "1,7 GB"},
		{2 * 1024 * 1024 * 1024, "2 GB"},
		{1023*1024 + 1000, "1 MB"},
		{3 * 1024 * 1024 * 1024 * 1024, "3 TB"},
	}
	for _, c := range cases {
		if got := HumanBytes(c.n); got != c.want {
			t.Errorf("HumanBytes(%d) = %q, want %q", c.n, got, c.want)
		}
	}
}

func TestHumanDuration(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{0, "0 detik"},
		{300 * time.Millisecond, "kurang dari 1 detik"},
		{48 * time.Second, "48 detik"},
		{3*time.Minute + 5*time.Second, "3 menit 5 detik"},
		{2 * time.Minute, "2 menit"},
		{time.Hour + 2*time.Minute + 30*time.Second, "1 jam 2 menit"},
		{5 * time.Hour, "5 jam"},
		{26 * time.Hour, "1 hari 2 jam"},
	}
	for _, c := range cases {
		if got := HumanDuration(c.d); got != c.want {
			t.Errorf("HumanDuration(%v) = %q, want %q", c.d, got, c.want)
		}
	}
}

func TestFormatDateTime(t *testing.T) {
	jakarta := time.FixedZone("WIB", 7*3600)
	ts := time.Date(2026, 12, 14, 19, 0, 0, 0, time.UTC)
	if got := FormatDateTime(ts, jakarta); got != "15 Des 2026 02:00" {
		t.Errorf("got %q", got)
	}
	if got := FormatDateTime(time.Date(2026, 8, 5, 9, 7, 0, 0, time.UTC), nil); got != "5 Agu 2026 09:07" {
		t.Errorf("got %q", got)
	}
}

func TestRunMessage(t *testing.T) {
	start := time.Date(2026, 12, 14, 19, 0, 0, 0, time.UTC)
	loc := time.FixedZone("WIB", 7*3600)

	m := RunMessage("vps-toko-01", "Website", "success", start, 48*time.Second, 84<<20, "", nil, loc)
	want := "Server: vps-toko-01\nWaktu: 15 Des 2026 02:00\nDurasi: 48 detik\nData baru: 84 MB"
	if m.Title != "Backup berhasil: Website" || !m.Success || m.Event != "run" || m.Text != want {
		t.Errorf("success message = %+v", m)
	}

	m = RunMessage("vps", "DB", "partial", start, time.Minute, 0, "1 database gagal di-dump", nil, loc)
	if m.Title != "Backup sebagian gagal: DB" || m.Success || !strings.HasSuffix(m.Text, "Penyebab: 1 database gagal di-dump") {
		t.Errorf("partial message = %+v", m)
	}

	m = RunMessage("vps", "DB", "failed", start, time.Second, 0, "repo terkunci", nil, loc)
	if m.Title != "Backup gagal: DB" || strings.Contains(m.Text, "Data baru") {
		t.Errorf("failed message = %+v", m)
	}

	m = RunMessage("vps", "DB", "success", start, time.Second, 0, "", []string{"Retention gagal di B2"}, loc)
	if m.Title != "Backup berhasil dengan peringatan: DB" || !m.Success || !m.Warning || !strings.HasSuffix(m.Text, "Peringatan: Retention gagal di B2") {
		t.Errorf("warning message = %+v", m)
	}
}
