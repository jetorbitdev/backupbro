// Package labels turns cron expressions, retention policies and timestamps
// into the Indonesian phrases shown in the panel.
package labels

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"backupbro/engine/internal/model"
)

var dayNames = []string{"Minggu", "Senin", "Selasa", "Rabu", "Kamis", "Jumat", "Sabtu"}
var dayShort = []string{"Min", "Sen", "Sel", "Rab", "Kam", "Jum", "Sab"}
var monthShort = []string{"Jan", "Feb", "Mar", "Apr", "Mei", "Jun", "Jul", "Agu", "Sep", "Okt", "Nov", "Des"}

// Cron returns a human label for a 5-field cron expression, falling back to
// the expression itself when it has no simple phrasing.
func Cron(expr string) string {
	expr = strings.TrimSpace(expr)
	switch expr {
	case "@hourly":
		return "Setiap jam"
	case "@daily", "@midnight":
		return "Setiap hari, 00:00"
	case "@weekly":
		return "Minggu, 00:00"
	case "@monthly":
		return "Tanggal 1 setiap bulan, 00:00"
	}
	f := strings.Fields(expr)
	if len(f) != 5 {
		return expr
	}
	min, hour, dom, mon, dow := f[0], f[1], f[2], f[3], f[4]
	if mon != "*" {
		return expr
	}
	m, minOK := atoi(min)

	// Every N minutes / every hour / every N hours.
	if dom == "*" && dow == "*" {
		if n, ok := step(min); ok && hour == "*" {
			return fmt.Sprintf("Setiap %d menit", n)
		}
		if minOK && hour == "*" {
			if m == 0 {
				return "Setiap jam"
			}
			return fmt.Sprintf("Setiap jam, menit ke-%d", m)
		}
		if n, ok := step(hour); ok && minOK {
			if m == 0 {
				return fmt.Sprintf("Setiap %d jam", n)
			}
			return fmt.Sprintf("Setiap %d jam, menit ke-%d", n, m)
		}
	}
	if !minOK {
		return expr
	}
	times, ok := clockTimes(hour, m)
	if !ok {
		return expr
	}
	switch {
	case dom == "*" && dow == "*":
		return "Setiap hari, " + times
	case dom == "*":
		days, ok := weekdays(dow)
		if !ok {
			return expr
		}
		return days + ", " + times
	case dow == "*":
		d, ok := atoi(dom)
		if !ok {
			return expr
		}
		return fmt.Sprintf("Tanggal %d setiap bulan, %s", d, times)
	}
	return expr
}

func atoi(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil
}

func step(s string) (int, bool) {
	if !strings.HasPrefix(s, "*/") {
		return 0, false
	}
	return atoi(s[2:])
}

func clockTimes(hourField string, minute int) (string, bool) {
	var out []string
	for _, h := range strings.Split(hourField, ",") {
		n, ok := atoi(h)
		if !ok || n < 0 || n > 23 {
			return "", false
		}
		out = append(out, fmt.Sprintf("%02d:%02d", n, minute))
	}
	if len(out) > 1 {
		return strings.Join(out[:len(out)-1], ", ") + " dan " + out[len(out)-1], true
	}
	return out[0], true
}

func weekdays(field string) (string, bool) {
	if field == "1-5" {
		return "Senin–Jumat", true
	}
	if field == "0,6" || field == "6,0" {
		return "Sabtu dan Minggu", true
	}
	var names []string
	for _, p := range strings.Split(field, ",") {
		n, ok := atoi(p)
		if !ok || n < 0 || n > 7 {
			return "", false
		}
		names = append(names, dayNames[n%7])
	}
	if len(names) > 1 {
		return strings.Join(names[:len(names)-1], ", ") + " dan " + names[len(names)-1], true
	}
	return names[0], true
}

// Retention returns a label such as "30 hari terakhir" or
// "7 hari, 4 minggu terakhir".
func Retention(r model.Retention) string {
	if r.Empty() {
		return "Simpan semua"
	}
	var parts []string
	add := func(n int, unit string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, unit))
		}
	}
	add(r.KeepLast, "backup")
	add(r.KeepHourly, "jam")
	add(r.KeepDaily, "hari")
	add(r.KeepWeekly, "minggu")
	add(r.KeepMonthly, "bulan")
	return strings.Join(parts, ", ") + " terakhir"
}

// Date formats t as "15 Des 2026".
func Date(t time.Time) string {
	return fmt.Sprintf("%d %s %d", t.Day(), monthShort[t.Month()-1], t.Year())
}

// DayShort returns the short weekday name ("Sen").
func DayShort(t time.Time) string { return dayShort[t.Weekday()] }

// When phrases t relative to now in loc: "hari ini pukul 06:00",
// "kemarin pukul 18:00", "besok pukul 02:00", "Min 13 Des pukul 03:00".
func When(t, now time.Time, loc *time.Location) string {
	t, now = t.In(loc), now.In(loc)
	clock := t.Format("15:04")
	ty, tm, td := t.Date()
	day := time.Date(ty, tm, td, 0, 0, 0, 0, loc)
	ny, nm, nd := now.Date()
	today := time.Date(ny, nm, nd, 0, 0, 0, 0, loc)
	switch diff := int(math.Round(day.Sub(today).Hours() / 24)); {
	case diff == 0:
		return "hari ini pukul " + clock
	case diff == -1:
		return "kemarin pukul " + clock
	case diff == 1:
		return "besok pukul " + clock
	}
	s := fmt.Sprintf("%s %d %s", dayShort[t.Weekday()], td, monthShort[tm-1])
	if ty != ny {
		s += fmt.Sprintf(" %d", ty)
	}
	return s + " pukul " + clock
}
