package discover

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScan(t *testing.T) {
	root := t.TempDir()
	mk := func(p, content string) {
		os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755)
		os.WriteFile(filepath.Join(root, p), []byte(content), 0o644)
	}
	mk("var/www/toko/wp-config.php", "<?php\ndefine( 'DB_NAME', 'toko_db' );\ndefine('DB_USER', \"toko\");\ndefine('DB_HOST', 'localhost');\n")
	mk("var/lib/docker/volumes/app_data/_data/x", "1")
	mk("var/lib/docker/volumes/0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef/_data/x", "1")
	mk("var/lib/app/app.db", "SQLite format 3\x00rest")
	mk("var/lib/app/fake.db", "bukan sqlite")
	mk("etc/nginx/nginx.conf", "")
	r := Scan(root)
	if len(r.WordPress) != 1 || r.WordPress[0] != (WordPress{Path: "/var/www/toko", DBName: "toko_db", DBUser: "toko", DBHost: "localhost"}) {
		t.Fatalf("wordpress: %+v", r.WordPress)
	}
	if len(r.DockerVolumes) != 1 || r.DockerVolumes[0].Path != "/var/lib/docker/volumes/app_data/_data" {
		t.Fatalf("volume: %+v", r.DockerVolumes)
	}
	if len(r.SQLite) != 1 || r.SQLite[0] != "/var/lib/app/app.db" {
		t.Fatalf("sqlite: %+v", r.SQLite)
	}
	if len(r.ConfigPaths) != 2 || r.ConfigPaths[0] != "/etc" || r.ConfigPaths[1] != "/etc/nginx" {
		t.Fatalf("config: %+v", r.ConfigPaths)
	}
}
