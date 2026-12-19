// Package dump builds the shell scripts that dump, list and restore
// databases. Every script reads one line from stdin first (the password, or
// for MongoDB a YAML config line) so secrets never appear in argv, locally or
// on a remote server reached over SSH.
package dump

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"backupbro/engine/internal/restic"
)

// SSH is a server that runs the client tools for a remote database.
type SSH struct {
	Host    string
	Port    int
	User    string
	KeyFile string
}

// Target describes how to reach one database server (or SQLite file).
type Target struct {
	Type     string // mysql | postgres | mongo | sqlite
	Host     string
	Port     int
	User     string
	Password string
	Path     string // sqlite: path on the host (without HOST_ROOT)
	SSH      *SSH
	HostRoot string
	DataDir  string
}

// Q single-quotes s for POSIX sh.
func Q(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// TypeLabel returns the display name of a database type.
func TypeLabel(t string) string {
	switch t {
	case "mysql":
		return "MySQL"
	case "postgres":
		return "PostgreSQL"
	case "mongo":
		return "MongoDB"
	case "sqlite":
		return "SQLite"
	}
	return t
}

// Ext returns the file extension used inside snapshots.
func Ext(t string) string {
	switch t {
	case "postgres":
		return "dump"
	case "mongo":
		return "archive"
	}
	return "sql"
}

// SnapshotPath is where a dump lives inside its snapshot.
func SnapshotPath(typ, name string) string {
	name = strings.NewReplacer("/", "_", "\\", "_", " ", "_").Replace(name)
	return path.Join("/db", typ, name+"."+Ext(typ))
}

// ParseSnapshotPath extracts type and name from /db/<type>/<name>.<ext>.
func ParseSnapshotPath(p string) (typ, name string, ok bool) {
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	if len(parts) != 3 || parts[0] != "db" {
		return "", "", false
	}
	typ = parts[1]
	name = strings.TrimSuffix(parts[2], "."+Ext(typ))
	return typ, name, true
}

// AllMongo is the snapshot name used when every MongoDB database is dumped
// as one archive (the image ships no mongo shell to list databases).
const AllMongo = "_semua"

func (t Target) local() bool { return t.SSH == nil }

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// HostPath maps a host path into the container for local targets.
func (t Target) HostPath(p string) string {
	if !t.local() || t.HostRoot == "" || t.HostRoot == "/" {
		return p
	}
	return filepath.Join(t.HostRoot, p)
}

func (t Target) mysqlConn() string {
	var a []string
	host := t.Host
	if t.local() && (host == "" || host == "localhost") {
		for _, s := range []string{"run/mysqld/mysqld.sock", "var/run/mysqld/mysqld.sock", "var/lib/mysql/mysql.sock", "tmp/mysql.sock"} {
			if p := filepath.Join(t.HostRoot, s); exists(p) {
				a = append(a, "--socket="+Q(p))
				break
			}
		}
		if len(a) == 0 {
			host = "127.0.0.1"
		}
	}
	if len(a) == 0 && host != "" {
		a = append(a, "-h", Q(host))
	}
	if t.Port > 0 && len(a) > 0 && a[0] == "-h" {
		a = append(a, "-P", strconv.Itoa(t.Port))
	}
	if t.User != "" {
		a = append(a, "-u", Q(t.User))
	}
	return strings.Join(a, " ")
}

func (t Target) pgConn() string {
	var a []string
	host := t.Host
	if t.local() && (host == "" || host == "localhost") {
		host = "127.0.0.1"
		for _, s := range []string{"var/run/postgresql", "run/postgresql", "tmp"} {
			if p := filepath.Join(t.HostRoot, s); exists(filepath.Join(p, ".s.PGSQL."+strconv.Itoa(portOr(t.Port, 5432)))) {
				host = p
				break
			}
		}
	}
	if host != "" {
		a = append(a, "-h", Q(host))
	}
	if t.Port > 0 {
		a = append(a, "-p", strconv.Itoa(t.Port))
	}
	if t.User != "" {
		a = append(a, "-U", Q(t.User))
	}
	return strings.Join(a, " ")
}

func (t Target) mongoConn() string {
	var a []string
	host := t.Host
	if host == "" {
		host = "127.0.0.1"
	}
	a = append(a, "--host="+Q(host))
	if t.Port > 0 {
		a = append(a, "--port="+strconv.Itoa(t.Port))
	}
	if t.User != "" {
		a = append(a, "--username="+Q(t.User), "--authenticationDatabase=admin")
	}
	return strings.Join(a, " ")
}

func portOr(p, def int) int {
	if p > 0 {
		return p
	}
	return def
}

const readPW = `IFS= read -r p || true; `
const mysqlPW = readPW + `if [ -n "$p" ]; then MYSQL_PWD=$p; export MYSQL_PWD; fi; `
const pgPW = readPW + `if [ -n "$p" ]; then PGPASSWORD=$p; export PGPASSWORD; fi; `

// Mongo tools only take the password from argv or a config file; the YAML
// line arrives on stdin and goes into a private temp file.
const mongoPW = readPW + `f=; set --; if [ -n "$p" ]; then f=$(mktemp) && chmod 600 "$f" && printf '%s\n' "$p" > "$f" && set -- --config="$f"; fi; `
const mongoEnd = `rc=$?; [ -n "$f" ] && rm -f "$f"; exit $rc`

const mysqlBins = `if command -v mariadb-dump >/dev/null 2>&1; then D=mariadb-dump; M=mariadb; else D=mysqldump; M=mysql; fi; `

// SecretLine is the first stdin line every script expects.
func (t Target) SecretLine() string {
	if t.Type == "mongo" && t.Password != "" {
		return "password: '" + strings.ReplaceAll(t.Password, "'", "''") + "'"
	}
	if strings.ContainsAny(t.Password, "\r\n") {
		return ""
	}
	return t.Password
}

// DumpScript writes database db to stdout.
func DumpScript(t Target, db string) (string, error) {
	switch t.Type {
	case "mysql":
		return mysqlPW + mysqlBins + `exec "$D" ` + t.mysqlConn() + ` --single-transaction --routines --triggers --events --hex-blob ` + Q(db), nil
	case "postgres":
		return pgPW + `exec pg_dump ` + t.pgConn() + ` -Fc -d ` + Q(db), nil
	case "mongo":
		sel := ""
		if db != "*" && db != "" {
			sel = " --db=" + Q(db)
		}
		return mongoPW + `mongodump ` + t.mongoConn() + ` "$@" --archive` + sel + `; ` + mongoEnd, nil
	case "sqlite":
		if t.Path == "" {
			return "", fmt.Errorf("path file SQLite belum diisi")
		}
		return readPW + `exec sqlite3 -readonly ` + Q(t.HostPath(t.Path)) + ` .dump`, nil
	}
	return "", fmt.Errorf("jenis database tidak dikenal: %s", t.Type)
}

// ListScript prints one visible database name per line.
func ListScript(t Target) (string, error) {
	switch t.Type {
	case "mysql":
		return mysqlPW + mysqlBins + `"$M" ` + t.mysqlConn() + ` -N -B -e 'SHOW DATABASES'`, nil
	case "postgres":
		return pgPW + `exec psql ` + t.pgConn() + ` -d postgres -At -c "SELECT datname FROM pg_database WHERE NOT datistemplate AND datname <> 'postgres' ORDER BY 1"`, nil
	case "mongo":
		// Without a mongo shell, a dump of a nonexistent collection proves
		// that the server is reachable and the credentials work.
		return mongoPW + `mongodump ` + t.mongoConn() + ` "$@" --db=admin --collection=__backupbro_probe --archive=/dev/null; ` + mongoEnd, nil
	case "sqlite":
		return readPW + `sqlite3 -readonly ` + Q(t.HostPath(t.Path)) + ` 'SELECT 1' >/dev/null && echo ` + Q(path.Base(t.Path)), nil
	}
	return "", fmt.Errorf("jenis database tidak dikenal: %s", t.Type)
}

// SystemDatabase reports databases skipped when dumping "*".
func SystemDatabase(typ, name string) bool {
	switch typ {
	case "mysql":
		switch name {
		case "information_schema", "performance_schema", "mysql", "sys":
			return true
		}
	case "postgres":
		return name == "postgres" || strings.HasPrefix(name, "template")
	}
	return false
}

// RestoreScript loads a dump from stdin (after the secret line) into
// database target. srcDB is the original name (needed for MongoDB renames).
// For SQLite, target is the destination file path on the host.
func RestoreScript(t Target, srcDB, target string, original bool) (string, error) {
	switch t.Type {
	case "mysql":
		create := "CREATE DATABASE IF NOT EXISTS `" + strings.ReplaceAll(target, "`", "``") + "`"
		return mysqlPW + mysqlBins + `"$M" ` + t.mysqlConn() + ` -e ` + Q(create) + ` && exec "$M" ` + t.mysqlConn() + ` ` + Q(target), nil
	case "postgres":
		if original {
			return pgPW + `createdb ` + t.pgConn() + ` ` + Q(target) + ` 2>/dev/null; exec pg_restore ` + t.pgConn() + ` --clean --if-exists --no-owner -d ` + Q(target), nil
		}
		return pgPW + `createdb ` + t.pgConn() + ` ` + Q(target) + ` && exec pg_restore ` + t.pgConn() + ` --no-owner -d ` + Q(target), nil
	case "mongo":
		args := ""
		switch {
		case original:
			args = " --drop"
		case srcDB == AllMongo:
			suffix := strings.TrimPrefix(target, AllMongo)
			args = " --nsFrom=" + Q("$db$.$col$") + " --nsTo=" + Q("$db$"+suffix+".$col$")
		default:
			args = " --nsFrom=" + Q(srcDB+".*") + " --nsTo=" + Q(target+".*")
		}
		return mongoPW + `mongorestore ` + t.mongoConn() + ` "$@" --archive` + args + `; ` + mongoEnd, nil
	case "sqlite":
		file := t.HostPath(target)
		s := readPW + `mkdir -p ` + Q(filepath.Dir(file)) + ` && `
		if original {
			s += `if [ -e ` + Q(file) + ` ]; then mv ` + Q(file) + ` ` + Q(file) + `.sebelum-pulih-$(date +%Y%m%d%H%M%S); fi && `
		} else {
			s += `rm -f ` + Q(file) + ` && `
		}
		return s + `exec sqlite3 ` + Q(file), nil
	}
	return "", fmt.Errorf("jenis database tidak dikenal: %s", t.Type)
}

func joinArgs(args []string) string {
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = Q(a)
	}
	return strings.Join(out, " ")
}

// Command returns argv running script locally (sh -c) or on t.SSH.
func Command(t Target, script string) []string {
	if t.local() {
		return []string{"sh", "-c", script}
	}
	args := restic.SSHArgs(t.DataDir, t.SSH.KeyFile, t.SSH.User, t.SSH.Host, portOr(t.SSH.Port, 22))
	return append(args, "sh -c "+Q(script))
}

// Piped returns argv for restic --stdin-from-command. restic gives the child
// no stdin, so a wrapper shell feeds $BB_SECRET (set in restic's environment)
// as the first line.
func Piped(t Target, script string) []string {
	return []string{"sh", "-c", `printf '%s\n' "$BB_SECRET" | ` + joinArgs(Command(t, script))}
}
