// Package hostinfo reads the identity of the host machine through HOST_ROOT.
package hostinfo

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// Hostname returns override, else HOST_ROOT/etc/hostname, else os.Hostname.
func Hostname(override, hostRoot string) string {
	if override != "" {
		return override
	}
	if b, err := os.ReadFile(filepath.Join(hostRoot, "etc/hostname")); err == nil {
		if h := strings.TrimSpace(string(b)); h != "" {
			return h
		}
	}
	h, _ := os.Hostname()
	return h
}

// OS returns PRETTY_NAME from HOST_ROOT/etc/os-release, or "".
func OS(hostRoot string) string {
	for _, p := range []string{"etc/os-release", "usr/lib/os-release"} {
		f, err := os.Open(filepath.Join(hostRoot, p))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if v, ok := strings.CutPrefix(sc.Text(), "PRETTY_NAME="); ok {
				f.Close()
				v = strings.Trim(v, `"'`)
				return prettify(v)
			}
		}
		f.Close()
	}
	return ""
}

// prettify drops the patch level and codename ("Ubuntu 24.04.1 LTS" →
// "Ubuntu 24.04") to match the compact header in the designs.
func prettify(v string) string {
	f := strings.Fields(v)
	if len(f) >= 2 && f[0] == "Ubuntu" {
		parts := strings.Split(f[1], ".")
		if len(parts) > 2 {
			parts = parts[:2]
		}
		return "Ubuntu " + strings.Join(parts, ".")
	}
	return v
}
