package notify

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

var monthsID = [...]string{"Jan", "Feb", "Mar", "Apr", "Mei", "Jun", "Jul", "Agu", "Sep", "Okt", "Nov", "Des"}

// RunMessage builds the message for a finished backup run. status is
// "success" | "partial" | "failed".
func RunMessage(hostname, jobName, status string, started time.Time, duration time.Duration, bytesAdded int64, errText string, warnings []string, loc *time.Location) Message {
	var title string
	switch status {
	case "success":
		title = "Backup berhasil: " + jobName
		if len(warnings) > 0 {
			title = "Backup berhasil dengan peringatan: " + jobName
		}
	case "partial":
		title = "Backup sebagian gagal: " + jobName
	default:
		title = "Backup gagal: " + jobName
	}

	lines := []string{
		"Server: " + hostname,
		"Waktu: " + FormatDateTime(started, loc),
		"Durasi: " + HumanDuration(duration),
	}
	if status != "failed" || bytesAdded > 0 {
		lines = append(lines, "Data baru: "+HumanBytes(bytesAdded))
	}
	errText = strings.TrimSpace(errText)
	if errText != "" {
		lines = append(lines, "Penyebab: "+errText)
	}
	for _, w := range warnings {
		lines = append(lines, "Peringatan: "+w)
	}
	if warnings == nil {
		warnings = []string{}
	}

	return Message{
		Event:   "run",
		Success: status == "success",
		Warning: len(warnings) > 0,
		Title:   title,
		Text:    strings.Join(lines, "\n"),
		Data: map[string]any{
			"hostname":   hostname,
			"job":        jobName,
			"status":     status,
			"startedAt":  started.UTC().Format(time.RFC3339),
			"durationMs": duration.Milliseconds(),
			"bytesAdded": bytesAdded,
			"error":      errText,
			"warnings":   warnings,
		},
	}
}

// TestMessage builds the message sent by the "Kirim notifikasi uji" button.
func TestMessage(hostname string) Message {
	return Message{
		Event:   "test",
		Success: true,
		Title:   "Notifikasi uji dari BackupBro",
		Text: "Jika pesan ini sampai, notifikasi BackupBro sudah berfungsi.\n" +
			"Server: " + hostname,
		Data: map[string]any{"hostname": hostname},
	}
}

// HumanBytes formats n with binary multiples and an Indonesian decimal comma,
// e.g. "84 MB", "18,4 GB", "4 KB", "0 B".
func HumanBytes(n int64) string {
	if n < 0 {
		return "-" + HumanBytes(-n)
	}
	if n < 1024 {
		return strconv.FormatInt(n, 10) + " B"
	}
	units := []string{"KB", "MB", "GB", "TB", "PB", "EB"}
	v := float64(n) / 1024
	i := 0
	for {
		decimals := v < 10 || i >= 2
		r := roundTo(v, decimals)
		if r < 1024 || i == len(units)-1 {
			s := strconv.FormatFloat(r, 'f', 0, 64)
			if decimals {
				s = strings.TrimSuffix(strconv.FormatFloat(r, 'f', 1, 64), ".0")
			}
			return strings.Replace(s, ".", ",", 1) + " " + units[i]
		}
		v /= 1024
		i++
	}
}

func roundTo(v float64, oneDecimal bool) float64 {
	if oneDecimal {
		return float64(int64(v*10+0.5)) / 10
	}
	return float64(int64(v + 0.5))
}

// HumanDuration formats d in Indonesian: "48 detik", "3 menit 5 detik",
// "1 jam 2 menit".
func HumanDuration(d time.Duration) string {
	if d < 0 {
		d = -d
	}
	if d < time.Second {
		if d == 0 {
			return "0 detik"
		}
		return "kurang dari 1 detik"
	}
	secs := int64(d.Round(time.Second) / time.Second)
	days := secs / 86400
	hours := secs % 86400 / 3600
	mins := secs % 3600 / 60
	s := secs % 60

	part := func(n int64, unit string) string { return fmt.Sprintf("%d %s", n, unit) }
	switch {
	case days > 0:
		if hours > 0 {
			return part(days, "hari") + " " + part(hours, "jam")
		}
		return part(days, "hari")
	case hours > 0:
		if mins > 0 {
			return part(hours, "jam") + " " + part(mins, "menit")
		}
		return part(hours, "jam")
	case mins > 0:
		if s > 0 {
			return part(mins, "menit") + " " + part(s, "detik")
		}
		return part(mins, "menit")
	}
	return part(s, "detik")
}

// FormatDateTime renders t as "15 Des 2026 02:00" in loc (t's own location
// when loc is nil).
func FormatDateTime(t time.Time, loc *time.Location) string {
	if loc != nil {
		t = t.In(loc)
	}
	return fmt.Sprintf("%d %s %d %02d:%02d", t.Day(), monthsID[t.Month()-1], t.Year(), t.Hour(), t.Minute())
}
