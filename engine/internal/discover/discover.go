// Package discover scans the host (through HOST_ROOT) for things worth
// backing up: WordPress sites, Docker volumes, SQLite files and config dirs.
package discover

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// WordPress is one detected installation.
type WordPress struct {
	Path   string `json:"path"`
	DBName string `json:"dbName"`
	DBUser string `json:"dbUser"`
	DBHost string `json:"dbHost"`
}

// Volume is a Docker named volume.
type Volume struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

// Result is the response of GET /v1/discover.
type Result struct {
	WordPress     []WordPress `json:"wordpress"`
	DockerVolumes []Volume    `json:"dockerVolumes"`
	ConfigPaths   []string    `json:"configPaths"`
	SQLite        []string    `json:"sqlite"`
}

// Scan inspects hostRoot. All returned paths are host paths (without hostRoot).
func Scan(hostRoot string) Result {
	r := Result{WordPress: []WordPress{}, DockerVolumes: []Volume{}, ConfigPaths: []string{}, SQLite: []string{}}
	host := func(p string) string {
		rel, err := filepath.Rel(hostRoot, p)
		if err != nil {
			return p
		}
		return "/" + filepath.ToSlash(rel)
	}

	seen := map[string]bool{}
	for _, pat := range []string{"var/www/*/wp-config.php", "var/www/*/*/wp-config.php", "home/*/public_html/wp-config.php", "home/*/*/public_html/wp-config.php", "srv/*/wp-config.php", "srv/*/*/wp-config.php"} {
		matches, _ := filepath.Glob(filepath.Join(hostRoot, pat))
		for _, m := range matches {
			dir := filepath.Dir(m)
			if seen[dir] {
				continue
			}
			seen[dir] = true
			wp := parseWPConfig(m)
			wp.Path = host(dir)
			r.WordPress = append(r.WordPress, wp)
		}
	}

	vols, _ := filepath.Glob(filepath.Join(hostRoot, "var/lib/docker/volumes/*/_data"))
	for _, v := range vols {
		name := filepath.Base(filepath.Dir(v))
		if len(name) == 64 && isHex(name) {
			continue // anonymous volumes
		}
		r.DockerVolumes = append(r.DockerVolumes, Volume{Name: name, Path: host(v)})
	}

	for _, p := range []string{"/etc", "/var/spool/cron", "/etc/cron.d", "/etc/nginx", "/etc/apache2", "/etc/httpd", "/etc/caddy", "/etc/letsencrypt", "/etc/systemd/system", "/root/.ssh", "/usr/local/etc"} {
		if fi, err := os.Stat(filepath.Join(hostRoot, p)); err == nil && fi.IsDir() {
			r.ConfigPaths = append(r.ConfigPaths, p)
		}
	}

	r.SQLite = findSQLite(hostRoot, host)
	return r
}

var hexRe = regexp.MustCompile(`^[0-9a-f]+$`)

func isHex(s string) bool { return hexRe.MatchString(s) }

var defineRe = regexp.MustCompile(`define\(\s*['"](DB_NAME|DB_USER|DB_HOST)['"]\s*,\s*['"]([^'"]*)['"]\s*\)`)

func parseWPConfig(path string) WordPress {
	var wp WordPress
	f, err := os.Open(path)
	if err != nil {
		return wp
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		for _, m := range defineRe.FindAllStringSubmatch(sc.Text(), -1) {
			switch m[1] {
			case "DB_NAME":
				wp.DBName = m[2]
			case "DB_USER":
				wp.DBUser = m[2]
			case "DB_HOST":
				wp.DBHost = m[2]
			}
		}
	}
	return wp
}

// findSQLite looks two levels deep in common data directories for files with
// a SQLite header. It deliberately stays shallow to remain cheap.
func findSQLite(hostRoot string, host func(string) string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, base := range []string{"var/lib", "srv", "opt", "home", "root", "var/www"} {
		for _, pat := range []string{"*", "*/*", "*/*/*"} {
			matches, _ := filepath.Glob(filepath.Join(hostRoot, base, pat))
			for _, m := range matches {
				ext := strings.ToLower(filepath.Ext(m))
				if ext != ".db" && ext != ".sqlite" && ext != ".sqlite3" {
					continue
				}
				if strings.Contains(m, "/docker/overlay2/") || seen[m] || !isSQLite(m) {
					continue
				}
				seen[m] = true
				out = append(out, host(m))
				if len(out) >= 50 {
					sort.Strings(out)
					return out
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func isSQLite(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 16)
	n, _ := f.Read(buf)
	return n == 16 && string(buf[:15]) == "SQLite format 3"
}
