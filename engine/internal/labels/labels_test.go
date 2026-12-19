package labels

import (
	"testing"
	"time"

	"backupbro/engine/internal/model"
)

func TestCron(t *testing.T) {
	cases := map[string]string{
		"0 2 * * *":    "Setiap hari, 02:00",
		"0 3 * * 0":    "Minggu, 03:00",
		"30 1 * * 1":   "Senin, 01:30",
		"0 */6 * * *":  "Setiap 6 jam",
		"15 */4 * * *": "Setiap 4 jam, menit ke-15",
		"0 * * * *":    "Setiap jam",
		"*/15 * * * *": "Setiap 15 menit",
		"0 5 1 * *":    "Tanggal 1 setiap bulan, 05:00",
		"0 2,14 * * *": "Setiap hari, 02:00 dan 14:00",
		"0 22 * * 1-5": "Senin–Jumat, 22:00",
		"0 4 * * 0,6":  "Sabtu dan Minggu, 04:00",
		"@daily":       "Setiap hari, 00:00",
		"0 2 1 6 *":    "0 2 1 6 *",
	}
	for in, want := range cases {
		if got := Cron(in); got != want {
			t.Errorf("Cron(%q) = %q, harap %q", in, got, want)
		}
	}
}

func TestRetention(t *testing.T) {
	cases := []struct {
		r    model.Retention
		want string
	}{
		{model.Retention{KeepDaily: 30}, "30 hari terakhir"},
		{model.Retention{KeepWeekly: 8}, "8 minggu terakhir"},
		{model.Retention{KeepDaily: 7}, "7 hari terakhir"},
		{model.Retention{KeepDaily: 7, KeepWeekly: 4, KeepMonthly: 6}, "7 hari, 4 minggu, 6 bulan terakhir"},
		{model.Retention{KeepLast: 10}, "10 backup terakhir"},
		{model.Retention{}, "Simpan semua"},
	}
	for _, c := range cases {
		if got := Retention(c.r); got != c.want {
			t.Errorf("Retention(%+v) = %q, harap %q", c.r, got, c.want)
		}
	}
}

func TestWhen(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Jakarta")
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, loc)
	cases := map[time.Time]string{
		time.Date(2026, 12, 15, 6, 0, 0, 0, loc):  "hari ini pukul 06:00",
		time.Date(2026, 12, 14, 18, 0, 0, 0, loc): "kemarin pukul 18:00",
		time.Date(2026, 12, 16, 2, 0, 0, 0, loc):  "besok pukul 02:00",
		time.Date(2026, 12, 13, 3, 0, 0, 0, loc):  "Min 13 Des pukul 03:00",
		time.Date(2025, 12, 13, 3, 0, 0, 0, loc):  "Sab 13 Des 2025 pukul 03:00",
	}
	for in, want := range cases {
		if got := When(in.UTC(), now, loc); got != want {
			t.Errorf("When(%v) = %q, harap %q", in, got, want)
		}
	}
	if Date(now) != "15 Des 2026" {
		t.Errorf("Date: %q", Date(now))
	}
}
