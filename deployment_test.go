package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseConfig(t *testing.T) {
	t.Setenv("GATE_DSN", "inherited:bad@tcp(old:3306)/wrong")
	t.Setenv("GATE_ADMIN_PASSWORD", "wrong")
	file := filepath.Join(t.TempDir(), ".env")
	t.Setenv("ENV_FILE", file)
	if _, err := loadSettings(); err == nil {
		t.Fatal("missing file fell back to inherited values")
	}
	if err := os.WriteFile(file, []byte("GATE_DSN='user:p$a#ss@tcp(db:3306)/gate'\nGATE_ADMIN_ADDR=127.0.0.1:9091\n"), 0600); err != nil {
		t.Fatal(err)
	}
	v, err := loadSettings()
	if err != nil || v.dsn.DBName != "gate" || v.dsn.Passwd != "p$a#ss" || v.password != "" || v.admin != "127.0.0.1:9091" {
		t.Fatal("AEC settings not authoritative")
	}
	if err := os.WriteFile(file, []byte("GATE_DSN='private-data'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSettings(); err == nil || strings.Contains(err.Error(), "private-data") {
		t.Fatal("invalid or leaked DSN")
	}
}
func TestSQLCheckOffline(t *testing.T) {
	t.Setenv("ENV_FILE", "not-found")
	if err := executeSQL(t.Context(), []string{"--file", "sqls/release/v0.0.1.sql", "--check"}); err != nil {
		t.Fatal(err)
	}
}
func TestDeploymentHealth(t *testing.T) {
	w := httptest.NewRecorder()
	management(http.NotFoundHandler()).ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != version {
		t.Fatal("no version probe")
	}
}

func TestProxyPort(t *testing.T) {
	for _, addr := range []string{":0", "not-an-address", ":65536", "localhost:22;bad", "0.0.0.0:not-port"} {
		if _, err := listenPort(addr); err == nil {
			t.Errorf("accepted %s", addr)
		}
	}
	if port, err := listenPort("[::]:18080"); port != 18080 || err != nil {
		t.Fatal(port, err)
	}
}

func TestSplitDBConfig(t *testing.T) {
	file := filepath.Join(t.TempDir(), ".env")
	t.Setenv("ENV_FILE", file)
	t.Setenv("GATE_DSN", "ignored:bad@tcp(ignored:3306)/wrong")
	for _, tc := range []struct {
		data, addr string
		valid      bool
	}{
		{"DB_HOST=db\nDB_PORT=3310\nDB_USER=gate\nDB_PASSWORD='p$#&@:/?='\nDB_NAME=qiuxs_gate\n", "db:3310", true},
		{"DB_HOST=::1\nDB_USER=gate\nDB_PASSWORD='p$#&@:/?='\n", "[::1]:3306", true},
		{"DB_HOST=server\nDB_PORT=65536\nDB_USER=gate\n", "", false},
		{"DB_HOST=server\nDB_PORT=invalid\nDB_USER=gate\n", "", false},
		{"DB_USER=gate\nDB_PASSWORD=private-data\nGATE_DSN=old:pwd@tcp(old:3306)/old\n", "", false},
		{"DB_HOST=server\nDB_PASSWORD=private-data\nDB_NAME=qiuxs_gate\n", "", false},
	} {
		if err := os.WriteFile(file, []byte(tc.data), 0600); err != nil {
			t.Fatal(err)
		}
		v, err := loadSettings()
		if !tc.valid {
			if err == nil || strings.Contains(err.Error(), "private-data") {
				t.Fatal("invalid split config accepted or leaked")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if v.dsn.Addr != tc.addr || v.dsn.Net != "tcp" || v.dsn.DBName != "qiuxs_gate" || v.dsn.User != "gate" || v.dsn.Passwd != "p$#&@:/?=" || !v.dsn.ParseTime {
			t.Fatal("split values not preserved")
		}
	}
}
